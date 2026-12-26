//go:build darwin

package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"fyne.io/systray"
	"github.com/fsnotify/fsnotify"

	"github.com/w4jnl/flok/assets/icons"
	"github.com/w4jnl/flok/internal/bar"
	"github.com/w4jnl/flok/internal/config"
	"github.com/w4jnl/flok/internal/snapshot"
)

// goneAfter is how long the bar stays after flok disappeared before quitting itself
// (FLOK_BAR_GONE_AFTER=<seconds> overrides it for tests).
var goneAfter = 30 * time.Second

type slot struct {
	item  *systray.MenuItem
	mu    sync.Mutex
	pane  string
	last  string // last title pushed to AppKit
	shown bool
}

type menuBar struct {
	dir  string
	flok string        // the flok CLI used for clicks
	wake chan struct{} // asks the watch loop, the one goroutine that renders, for a refresh

	header, show, keepAwake, relay, edit, reload, quit, about, repo *systray.MenuItem
	slots                                                           []*slot
	hostSlots                                                       []*slot           // the servers (local, then the hosts), under the agents; hidden without a host
	hostsGap, hostsHead                                             *systray.MenuItem // a blank row and a "servers" caption over the host rows
	hostsHeadShown                                                  bool
	moreAgents, moreHosts                                           moreRow

	mu          sync.Mutex
	cfg         config.Config // read through config(): refresh replaces it while the loops run
	failure     string        // what the last clicked command said when it failed, for the header
	failedAt    time.Time
	snap        snapshot.Snapshot
	fresh       snapshot.Freshness
	frame       int
	solidIcon   bool   // the solid (waiting) icon is on screen
	iconColor   string // palette token the icon is tinted with ("" = template)
	blink       int    // blink phase, advanced by the blink loop while something waits
	goneSince   time.Time
	lastTitle   string
	lastHead    string
	lastSpoken  string
	showOn      bool
	keepChecked bool // "Keep awake" row as pushed to AppKit
	keepEnabled bool
	relayRow    [3]string // "Relay link" row as pushed to AppKit: title, tooltip, checked ("1")
	relayShown  bool
	lastTip     string
	cfgMtime    time.Time
}

// moreRow is the disabled "+N more" line under a list that is longer than its rows.
type moreRow struct {
	item *systray.MenuItem
	last string // as pushed to AppKit; "" = hidden
}

func newMoreRow() moreRow {
	r := moreRow{item: systray.AddMenuItem("", "flok's sidebar and its menus list them all")}
	r.item.Disable()
	r.item.Hide()
	return r
}

func (r *moreRow) set(text string) {
	if text == r.last {
		return
	}
	if text == "" {
		r.item.Hide()
	} else {
		r.item.SetTitle("  " + text)
		if r.last == "" {
			r.item.Show()
		}
	}
	r.last = text
}

// failureShown is how long the header keeps what a failed click said.
const failureShown = time.Minute

func newBar(cfg config.Config, dir string) *menuBar {
	if v, err := strconv.Atoi(os.Getenv("FLOK_BAR_GONE_AFTER")); err == nil && v > 0 {
		goneAfter = time.Duration(v) * time.Second
	}
	return &menuBar{cfg: cfg, dir: dir, flok: flokPath(), fresh: snapshot.Gone, wake: make(chan struct{}, 1)}
}

// flokPath finds the CLI next to our own executable, else on PATH.
func flokPath() string {
	if exe, err := os.Executable(); err == nil {
		if p := filepath.Join(filepath.Dir(exe), "flok"); fileExists(p) {
			return p
		}
	}
	return "flok"
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

func (b *menuBar) config() config.Config {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

func (b *menuBar) maxRows() int {
	if n := b.config().Bar.MaxRows; n > 0 {
		return n
	}
	return 16
}

func (b *menuBar) onReady() {
	setTemplateIcon(icons.Flok, b.config().Bar.IconSize, "")
	systray.SetTitle("–")
	systray.SetTooltip("flok")
	b.lastTip = "flok"
	b.header = systray.AddMenuItem("flok", "")
	b.header.Disable()
	for i := 0; i < b.maxRows(); i++ {
		s := &slot{item: systray.AddMenuItem("", "")}
		s.item.Hide()
		b.slots = append(b.slots, s)
		go b.slotClicks(s)
	}
	b.moreAgents = newMoreRow()
	// a systray separator cannot be hidden later, so the servers block is set off by a blank
	// disabled row and a caption that show with the first host
	b.hostsGap = systray.AddMenuItem(" ", "")
	b.hostsGap.Disable()
	b.hostsGap.Hide()
	b.hostsHead = systray.AddMenuItem("servers", "")
	b.hostsHead.Disable()
	b.hostsHead.Hide()
	for i := 0; i < maxHostRows; i++ { // the menu cannot grow later: the host rows exist from the start
		s := &slot{item: systray.AddMenuItem("", "bring this host's work pane next to the sidebar")}
		s.item.Hide()
		b.hostSlots = append(b.hostSlots, s)
		go b.hostClicks(s)
	}
	b.moreHosts = newMoreRow()
	systray.AddSeparator()
	b.show = systray.AddMenuItem("Show flok", "bring the flok terminal window to the front")
	b.show.Disable() // until a snapshot says flok runs
	b.keepAwake = systray.AddMenuItemCheckbox("Keep awake", "keep the Mac awake with the display on while flok runs (flok keep-awake)", false)
	b.keepEnabled = true
	b.relay = systray.AddMenuItemCheckbox("Relay link", "this flok's connection to your relay, for the phone app (flok link)", false)
	b.relay.Hide() // shown while the sidebar runs a relay link
	b.edit = systray.AddMenuItem("Edit config…", "open ~/.config/flok/config.toml; the bar re-reads it, the sidebar needs Reload")
	b.reload = systray.AddMenuItem("Reload sidebar", "restart the sidebar pane to apply config.toml changes")
	b.reload.Disable()
	systray.AddSeparator()
	// two flat rows rather than a submenu: on macOS a row that owns a submenu never receives a
	// click, and the version row should open the notes directly. Their icons sit inside the
	// title (macOS 27 does not draw menu item images in this menu).
	ver := "flok " + strings.TrimPrefix(version, "v")
	b.about = systray.AddMenuItem(ver, "release notes: CHANGELOG.md on GitHub")
	setMenuItemTitleIcon(ver, icons.Flok)
	b.repo = systray.AddMenuItem("GitHub repository", repoURL)
	setMenuItemTitleIcon("GitHub repository", icons.GitHubMark)
	systray.AddSeparator()
	b.quit = systray.AddMenuItem("Quit flok-bar", "flok itself keeps running") // last, as in every Mac menu
	go b.staticClicks()
	go b.watch()
	go b.animate()
	go b.blinkLoop()
	b.refresh()
	if os.Getenv("FLOK_BAR_DEBUG") != "" { // list the menu on stderr without opening it
		time.AfterFunc(1500*time.Millisecond, debugDumpMenu)
	}
	if dir := os.Getenv("FLOK_BAR_SHOT"); dir != "" { // README screenshots: open the menu, report frames
		debugShot(dir, 2.5)
	}
}

func (b *menuBar) onExit() {}

// watch re-reads the snapshot when the sidebar writes it, and every 2 s as a safety net.
func (b *menuBar) watch() {
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	if w, err := fsnotify.NewWatcher(); err == nil && w.Add(b.dir) == nil {
		go func() {
			for ev := range w.Events {
				if filepath.Base(ev.Name) == snapshot.FileName || filepath.Base(ev.Name) == "runtime.json" {
					b.poke()
				}
			}
		}()
	}
	for {
		select {
		case <-b.wake:
			time.Sleep(50 * time.Millisecond) // let the rename settle
		case <-tick.C:
		}
		b.refresh()
	}
}

// poke asks for a refresh soon; one that is already asked for is enough.
func (b *menuBar) poke() {
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

// refresh loads the snapshot and updates title, icon, header and rows.
func (b *menuBar) refresh() {
	now := time.Now()
	s, f := snapshot.Load(b.dir, now)
	// a crashed sidebar's last snapshot must not show ⚡ until it goes stale
	s.KeepAwake = s.KeepAwakeHeld()
	if fi, err := os.Stat(config.ConfigFile()); err == nil && !fi.ModTime().Equal(b.cfgMtime) { // hot edits of [bar]
		if cfg, err := config.Load(""); err == nil {
			b.mu.Lock()
			b.cfg = cfg
			b.mu.Unlock()
			b.cfgMtime = fi.ModTime()
		}
	}
	b.mu.Lock()
	b.snap, b.fresh = s, f
	if f == snapshot.Gone {
		if b.goneSince.IsZero() {
			b.goneSince = now
		} else if now.Sub(b.goneSince) > goneAfter {
			b.mu.Unlock()
			systray.Quit()
			return
		}
	} else {
		b.goneSince = time.Time{}
	}
	b.mu.Unlock()
	refreshMotion()
	b.render(now)
}

func (b *menuBar) options() bar.Options {
	cfg := b.config()
	return bar.Options{Animate: cfg.Bar.Animate && !reduceMotion(), Badge: cfg.Bar.Badge, MaxRows: b.maxRows()}
}

func (b *menuBar) render(now time.Time) {
	b.mu.Lock()
	s, f, frame := b.snap, b.fresh, b.frame
	head := bar.Header(s, f)
	if b.failure != "" && now.Sub(b.failedAt) < failureShown {
		head = b.failure
	}
	b.mu.Unlock()
	b.setTitle(bar.TitleRuns(s, f, frame, b.options()))
	if spoken := bar.Spoken(s, f); spoken != b.lastSpoken {
		setAccessibilityLabel(spoken)
		b.lastSpoken = spoken
	}
	if head != b.lastHead { // every AppKit call below is diffed: most
		b.header.SetTitle(head) // refreshes change nothing and must cost nothing
		b.lastHead = head
	}
	b.mu.Lock()
	phase := b.blink
	b.mu.Unlock()
	pending := f == snapshot.Fresh && bar.Pending(s) > 0
	b.showIcon(bar.Solid(pending, b.blinks(), b.terminalFocused(), phase), b.iconTint(pending, f == snapshot.Fresh && bar.Working(s)))
	refreshIconAppearance() // light/dark switch since the icon was set: re-tint, else a no-op
	rows := []bar.Row{}
	if f == snapshot.Fresh {
		rows = bar.Rows(s, now, len(b.slots))
		b.moreAgents.set(bar.MoreAgents(s, len(b.slots)))
	} else {
		b.moreAgents.set("")
	}
	for i, sl := range b.slots {
		if i >= len(rows) {
			sl.mu.Lock()
			sl.pane = ""
			sl.mu.Unlock()
			if sl.shown {
				sl.item.Hide()
				sl.shown, sl.last = false, ""
			}
			continue
		}
		r := rows[i]
		mark := "  "
		if r.Attention {
			mark = "● "
		}
		sl.mu.Lock()
		sl.pane = r.PaneID
		sl.mu.Unlock()
		title := mark + r.Label + "    " + r.Detail
		if title != sl.last {
			sl.item.SetTitle(title)
			sl.last = title
		}
		if !sl.shown {
			sl.item.Show()
			sl.shown = true
		}
	}
	hostRows := []bar.HostRow{}
	if f == snapshot.Fresh {
		hostRows = bar.HostRows(s)
	}
	b.moreHosts.set(bar.MoreHosts(hostRows, len(b.hostSlots)))
	if on := len(hostRows) > 0; on != b.hostsHeadShown {
		if on {
			b.hostsGap.Show()
			b.hostsHead.Show()
		} else {
			b.hostsGap.Hide()
			b.hostsHead.Hide()
		}
		b.hostsHeadShown = on
	}
	for i, sl := range b.hostSlots {
		if i >= len(hostRows) {
			sl.mu.Lock()
			sl.pane = ""
			sl.mu.Unlock()
			if sl.shown {
				sl.item.Hide()
				sl.shown, sl.last = false, ""
			}
			continue
		}
		r := hostRows[i]
		mark := "  "
		switch {
		case r.Front:
			mark = "▸ "
		case r.Attention:
			mark = "● "
		}
		sl.mu.Lock()
		sl.pane = r.Name
		sl.mu.Unlock()
		if title := mark + r.Label; title != sl.last {
			sl.item.SetTitle(title)
			sl.last = title
		}
		if !sl.shown {
			sl.item.Show()
			sl.shown = true
		}
	}
	if on := f == snapshot.Fresh; on != b.showOn { // both rows start disabled
		if on {
			b.show.Enable()
			b.reload.Enable()
		} else {
			b.show.Disable()
			b.reload.Disable()
		}
		b.showOn = on
	}
	b.renderKeepAwake(f == snapshot.Fresh, f == snapshot.Fresh && s.KeepAwake, s.KeepAwakePresence)
	b.renderRelay(bar.LinkRow(s, f))
}

// renderRelay mirrors the relay link on its row (bar.LinkRow); AppKit is told only what changed.
func (b *menuBar) renderRelay(title, tip string, checked, shown bool) {
	if shown != b.relayShown {
		if shown {
			b.relay.Show()
		} else {
			b.relay.Hide()
		}
		b.relayShown = shown
	}
	on := ""
	if checked {
		on = "1"
	}
	row := [3]string{title, tip, on}
	if row == b.relayRow {
		return
	}
	if row[0] != b.relayRow[0] {
		b.relay.SetTitle(title)
	}
	if row[1] != b.relayRow[1] {
		b.relay.SetTooltip(tip)
	}
	if row[2] != b.relayRow[2] {
		if checked {
			b.relay.Check()
		} else {
			b.relay.Uncheck()
		}
	}
	b.relayRow = row
}

// renderKeepAwake mirrors what the sidebar holds on the "Keep awake" row and in the tooltip; the
// row is disabled while flok is not running (there is no sidebar to hold anything).
func (b *menuBar) renderKeepAwake(running, on bool, presence string) {
	if on != b.keepChecked {
		if on {
			b.keepAwake.Check()
		} else {
			b.keepAwake.Uncheck()
		}
		b.keepChecked = on
	}
	if running != b.keepEnabled {
		if running {
			b.keepAwake.Enable()
		} else {
			b.keepAwake.Disable()
		}
		b.keepEnabled = running
	}
	tip := "flok"
	switch {
	case on && presence == "active":
		tip = "flok · keeping the Mac awake and you active"
	case on && presence == "blocked":
		tip = "flok · keeping the Mac awake (presence blocked: see flok doctor)"
	case on:
		tip = "flok · keeping the Mac awake"
	}
	if tip != b.lastTip {
		systray.SetTooltip(tip)
		b.lastTip = tip
	}
}

// setTitle pushes the title once per change: as coloured runs ([bar] color, the state palette
// via an attributed title) or as systray's plain title. Both cost one AppKit redraw.
func (b *menuBar) setTitle(runs []bar.Run) {
	key := bar.Join(runs)
	for _, r := range runs {
		key += "\x00" + r.Color
	}
	b.mu.Lock()
	changed := key != b.lastTitle
	b.lastTitle = key
	b.mu.Unlock()
	if !changed {
		return
	}
	if b.config().Bar.Color {
		setColoredTitle(runs)
	} else {
		systray.SetTitle(bar.Join(runs))
	}
}

// iconTint is the palette token for the icon ([bar] color): orange while an agent waits, teal
// while one works, the plain template at rest.
func (b *menuBar) iconTint(pending, working bool) string {
	if !b.config().Bar.Color {
		return ""
	}
	return bar.IconColor(pending, working)
}

// showIcon switches between the outline and the solid icon and their tint, once per change
// (an icon can be set but never removed, and every set is an AppKit redraw).
func (b *menuBar) showIcon(solid bool, color string) {
	b.mu.Lock()
	swap := solid != b.solidIcon || color != b.iconColor
	b.solidIcon, b.iconColor = solid, color
	b.mu.Unlock()
	if !swap {
		return
	}
	img := icons.Flok
	if solid {
		img = icons.FlokDot
	}
	setTemplateIcon(img, b.config().Bar.IconSize, color)
}

// terminalFocused reads the marker the outer tmux's client-focus hooks write (missing = focused).
func (b *menuBar) terminalFocused() bool {
	data, err := os.ReadFile(filepath.Join(b.dir, "terminal-focus"))
	return err != nil || strings.TrimSpace(string(data)) != "0"
}

// blinks says whether a waiting agent makes the icon blink: [bar] blink, unless macOS is set to
// reduce motion; the solid icon and the badge say the same without moving.
func (b *menuBar) blinks() bool { return b.config().Bar.Blink && !reduceMotion() }

// blinkLoop alternates the two icons every 1150 ms while an agent waits and the terminal is
// unfocused (see bar.Solid); render() shows the static icon in every other situation.
func (b *menuBar) blinkLoop() {
	tick := time.NewTicker(1150 * time.Millisecond)
	defer tick.Stop()
	for range tick.C {
		b.mu.Lock()
		pending := b.fresh == snapshot.Fresh && bar.Pending(b.snap) > 0
		working := b.fresh == snapshot.Fresh && bar.Working(b.snap)
		if pending {
			b.blink++
		}
		phase := b.blink
		b.mu.Unlock()
		if pending && b.blinks() {
			b.showIcon(bar.Solid(true, true, b.terminalFocused(), phase), b.iconTint(pending, working))
		}
	}
}

// animate advances the spinner while an agent is working, in step with the sidebar's spinner
// ([sidebar] spinner_ms, 250 ms) unless [bar] animate_ms says otherwise. Every frame redraws the
// status item (AppKit lays the menu bar out again), so a slower interval saves CPU.
func (b *menuBar) animate() {
	cfg := b.config()
	ms := cfg.Bar.AnimateMs
	if ms < 100 {
		ms = cfg.Sidebar.SpinnerMs
	}
	if ms < 100 {
		ms = 250
	}
	tick := time.NewTicker(time.Duration(ms) * time.Millisecond)
	defer tick.Stop()
	for range tick.C {
		b.mu.Lock()
		working := b.fresh == snapshot.Fresh && bar.Working(b.snap) && b.cfg.Bar.Animate && !reduceMotion()
		if working {
			b.frame++
		}
		s, f, frame := b.snap, b.fresh, b.frame
		b.mu.Unlock()
		if working {
			b.setTitle(bar.TitleRuns(s, f, frame, b.options()))
		}
	}
}

func (b *menuBar) slotClicks(s *slot) {
	for range s.item.ClickedCh {
		s.mu.Lock()
		pane := s.pane
		s.mu.Unlock()
		if pane != "" {
			b.goto_(pane)
		}
	}
}

// maxHostRows is the number of pre-created server rows, local plus eight hosts (systray menus
// cannot grow).
const maxHostRows = 9

// hostClicks brings a host's work pane to the front and raises the terminal window.
func (b *menuBar) hostClicks(s *slot) {
	for range s.item.ClickedCh {
		s.mu.Lock()
		host := s.pane
		s.mu.Unlock()
		if host != "" {
			b.run("host", "front", host, "--focus")
		}
	}
}

func (b *menuBar) staticClicks() {
	for {
		select {
		case <-b.show.ClickedCh:
			b.goto_("")
		case <-b.keepAwake.ClickedCh:
			b.run("keep-awake", "toggle") // the row follows once the sidebar confirms via the snapshot
		case <-b.relay.ClickedCh:
			b.run("link", "toggle")
		case <-b.edit.ClickedCh:
			b.run("edit-config")
		case <-b.reload.ClickedCh:
			b.run("reload")
		case <-b.about.ClickedCh:
			_ = exec.Command("open", changelogURL).Start()
		case <-b.repo.ClickedCh:
			_ = exec.Command("open", repoURL).Start()
		case <-b.quit.ClickedCh:
			systray.Quit()
			return
		}
	}
}

// Links behind the version row. The changelog lists every release newest first, so it also
// serves a HEAD or dev build, which has no release page of its own.
const (
	repoURL      = "https://github.com/w4jnl/flok"
	changelogURL = repoURL + "/blob/main/CHANGELOG.md"
)

// run executes a flok subcommand detached from the bar. A click has no terminal to complain to:
// what a failed command says goes into the header for a minute, or until a click works.
func (b *menuBar) run(args ...string) {
	cmd := exec.Command(b.flok, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.WaitDelay = time.Second // a program the command left running may hold stderr open
	if err := cmd.Start(); err != nil {
		b.report("", err)
		return
	}
	go func() {
		err := cmd.Wait()
		if errors.Is(err, exec.ErrWaitDelay) {
			err = nil // it exited 0
		}
		b.report(stderr.String(), err)
	}()
}

// report puts a failed command's message into the header; a nil err takes the last one away.
func (b *menuBar) report(stderr string, err error) {
	b.mu.Lock()
	b.failure = ""
	if err != nil {
		b.failure, b.failedAt = bar.Failure(stderr, err), time.Now()
	}
	b.mu.Unlock()
	b.poke()
}

// goto_ runs `flok goto [pane]` detached; the CLI switches the client and focuses the terminal.
func (b *menuBar) goto_(pane string) {
	if pane != "" {
		b.run("goto", pane)
		return
	}
	b.run("goto")
}
