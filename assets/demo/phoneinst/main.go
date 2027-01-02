// Command phoneinst links two made-up flok instances, home and office, to a relay for the
// README's phone screenshots (assets/demo/phone.sh): agents in every state, a remote host, and
// the screens and feeds of assets/demo/screens for whoever looks at a pane, so nothing real is on
// screen.
// It answers an answer with an ack and runs until interrupted.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"image"
	"image/color"
	"image/png"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/w4jnl/flok/internal/agent"
	"github.com/w4jnl/flok/internal/answer"
	"github.com/w4jnl/flok/internal/feed"
	"github.com/w4jnl/flok/internal/link"
	"github.com/w4jnl/flok/internal/link/wire"
	"github.com/w4jnl/flok/internal/sessionlog"
	"github.com/w4jnl/flok/internal/snapshot"
)

type pane struct {
	a      snapshot.Agent
	screen string // file in the screens dir
}

func main() {
	url := flag.String("url", "", "the relay (http://127.0.0.1:8080)")
	token := flag.String("token", "", "an instance token of the relay")
	screens := flag.String("screens", "assets/demo/screens", "the screen fixtures")
	flag.Parse()
	if *url == "" || *token == "" {
		log.Fatal("usage: phoneinst -url <relay> -token <instance token> [-screens dir]")
	}
	now := time.Now()
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	ag := func(id, host, sess, name string, st agent.State) snapshot.Agent {
		return snapshot.Agent{PaneID: id, Host: host, SessionID: "$" + id[1:], SessionName: sess, WindowID: "@" + id[1:], Name: name,
			Kind: "claude", State: st, HasHooks: true}
	}
	home := []pane{
		{with(ag("%3", "", "api", "api", agent.Blocked), "permission:Bash", "Bash", "npm run db:reset && npm test", 1, ago(2*time.Minute)), "api-blocked.txt"},
		{with(ag("%5", "", "web", "web", agent.Working), "", "Read", "src/pages/checkout.tsx", 0, ago(42*time.Second)), "web.txt"},
		{with(ag("%7", "", "docs", "docs", agent.Done), "", "", "", 1, ago(6*time.Minute)), "docs.txt"},
		{with(ag("%2", "beta", "build", "build", agent.Working), "", "Bash", "npm run build", 0, ago(3*time.Minute)), "api-working.txt"},
	}
	office := []pane{
		{with(ag("%4", "", "infra", "infra", agent.Working), "", "Bash", "terraform plan", 0, ago(95*time.Second)), "api-working.txt"},
		{with(ag("%1", "", "billing", "billing", agent.Idle), "", "", "", 0, ago(25*time.Minute)), "docs.txt"},
	}
	sent, err := demoPictures()
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(filepath.Dir(sent[0].Path))
	run(*url, *token, *screens, "home", "mac-studio", home, []snapshot.Host{{Name: "beta", Mode: "full", State: "connected", Agents: 1}}, nil)
	run(*url, *token, *screens, "office", "mbp-office", office, nil, sent)
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	<-sig
}

func with(a snapshot.Agent, reason, tool, detail string, unseen int, since time.Time) snapshot.Agent {
	a.Reason, a.Tool, a.Detail, a.Unseen, a.StateSince = reason, tool, detail, unseen, since
	if a.State == agent.Blocked {
		a.Ask = detail
	}
	return a
}

// feedOf is a screen fixture as the feed the app opens with: the prompt, the text, the tool calls.
// An agent that waits gets a note alone, which makes the app show its screen: that is the picture
// the README has.
func feedOf(p pane, screen string) feed.Feed {
	if p.a.State == agent.Blocked {
		return feed.Feed{Reset: true, Note: "shown as its screen"}
	}
	f := feed.Feed{Reset: true}
	for i, line := range strings.Split(screen, "\n") {
		it := feed.Item{ID: strconv.Itoa(i), Kind: feed.KindText, At: p.a.StateSince}
		if text, ok := strings.CutPrefix(line, "❯ "); ok {
			it.Kind, it.Text = feed.KindPrompt, text
		} else if text, ok := strings.CutPrefix(line, "⏺ "); ok {
			it.Text = text
			if tool, arg, ok := strings.Cut(text, "("); ok && !strings.Contains(tool, " ") {
				it.Kind, it.Tool, it.Text = feed.KindTool, tool, tool+" "+strings.TrimSuffix(arg, ")")
			}
		}
		if strings.TrimSpace(it.Text) != "" {
			f.Items = append(f.Items, it)
		}
	}
	return f
}

// logOf is a made-up session log with a turn of every kind, the same for each agent.
func logOf(q wire.LogQuery, f feed.Feed) sessionlog.Answer {
	now := time.Now()
	turn := func(id string, ago, took time.Duration, from, prompt, reply string, tools int) feed.Turn {
		at := now.Add(-ago)
		return feed.Turn{Cursor: id, Prompts: []feed.Prompt{{At: at, From: from, Text: prompt}}, Reply: reply, Ended: at.Add(took), State: feed.TurnDone, Tools: tools}
	}
	turns := []feed.Turn{
		turn("1", 26*time.Hour, 6*time.Minute, "", "The checkout page is slow on phones. Find out why, no changes yet.", "Most of the time goes into one image: the banner is 4 MB and loads before the form.", 14),
		turn("2", 25*time.Hour, 40*time.Second, "", "ok, fix it", "Done: the banner is 180 KB now and loads after the form.", 5),
		turn("3", 80*time.Minute, 11*time.Minute, "", "Add Apple Pay to the checkout", "Apple Pay works in the sandbox. The merchant id for production is still missing.", 31),
		turn("4", 50*time.Minute, 90*time.Second, "docs", "I am writing the payment page. Which cards does the checkout take?", "Visa, Mastercard and American Express, and Apple Pay from this release on.", 2),
		turn("5", 30*time.Minute, 20*time.Second, "", "also rename the whole module", "", 3),
		turn("6", 42*time.Second, 0, "", "Write a test for a declined payment, and one for a card that expired", "", 4),
	}
	turns[2].Cleared = now.Add(-85 * time.Minute)
	turns[2].Later, turns[2].LaterAt = "The end-to-end tests are green on all browsers.", now.Add(-60*time.Minute)
	turns[4].State = feed.TurnInterrupted
	turns[5].State, turns[5].Ended, turns[5].Doing = feed.TurnOpen, time.Time{}, "Read checkout.tsx"
	if q.Turn != "" {
		return sessionlog.Answer{Detail: &feed.Detail{Turn: turns[5], Items: f.Items}}
	}
	return sessionlog.Answer{Kind: "claude", State: agent.Working, Tag: "demo", Same: q.Tag == "demo", Page: &feed.Page{Turns: turns}}
}

// demoPictures draws what an agent could have sent: a wide picture and a long one.
func demoPictures() ([]feed.Image, error) {
	dir, err := os.MkdirTemp("", "flok-demo")
	if err != nil {
		return nil, err
	}
	var out []feed.Image
	for i, size := range []image.Point{{1600, 1000}, {1200, 2600}} {
		m := image.NewRGBA(image.Rectangle{Max: size})
		for y := range size.Y {
			for x := range size.X {
				c := color.RGBA{40, 42, 54, 255}
				switch bar := x / 200; {
				case x%200 > 40 && y > size.Y*(bar*37%70+15)/100 && y < size.Y-80:
					c = color.RGBA{139, 233, 253, 255}
				case y < 120:
					c = color.RGBA{189, 147, 249, 255}
				}
				m.SetRGBA(x, y, c)
			}
		}
		name := []string{"invoices-per-month.png", "invoice-page.png"}[i]
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		if err := errors.Join(png.Encode(f, m), f.Close()); err != nil {
			return nil, err
		}
		out = append(out, feed.Image{Name: name, Path: f.Name()})
	}
	return out, nil
}

// run links one instance: its snapshot, then a screen and a feed for every subscription and an
// ack for every answer.
func run(url, token, dir, name, hostname string, panes []pane, hosts []snapshot.Host, sent []feed.Image) {
	cl := link.New(link.Config{URL: url, Token: token, Name: name, Version: "0.7.0", Hostname: hostname})
	s := snapshot.Snapshot{Hosts: hosts}
	screens, feeds := map[string]string{}, map[string]feed.Feed{}
	sessions := map[string]bool{}
	for _, p := range panes {
		s.Agents = append(s.Agents, p.a)
		s.Unseen += p.a.Unseen
		ref := p.a.PaneID
		if p.a.Host != "" {
			ref = p.a.Host + ":" + ref
		}
		if b, err := os.ReadFile(filepath.Join(dir, p.screen)); err == nil {
			screens[ref], feeds[ref] = string(b), feedOf(p, string(b))
		}
		if len(sent) > 0 && ref == "%1" {
			fd := feeds[ref]
			fd.Items = append(fd.Items, feed.Item{ID: "sent", Kind: feed.KindImages, At: p.a.StateSince, Text: "The invoices per month, and the new page", Images: sent})
			feeds[ref] = fd
		}
		if !sessions[p.a.Host+p.a.SessionName] {
			sessions[p.a.Host+p.a.SessionName] = true
			s.Sessions = append(s.Sessions, snapshot.Session{ID: p.a.SessionID, Host: p.a.Host, Name: p.a.SessionName, Rollup: p.a.State, Agents: 1})
		}
	}
	cl.Publish(s)
	cl.Start()
	go func() {
		for m := range cl.Messages() {
			switch {
			case m.Status != nil:
				log.Printf("%s: %s %s", name, m.Status.State, m.Status.Detail)
			case m.Command != nil && m.Command.Kind == "subscribe" && m.Command.On:
				cl.Forget(m.Command.Pane)
				sc := wire.Screen{Pane: m.Command.Pane, Text: screens[m.Command.Pane]}
				if name == "home" && sc.Pane == "%7" {
					sc.Suggest = "yes, commit it and open a PR"
				}
				if name == "office" && sc.Pane == "%4" {
					if b, err := os.ReadFile(filepath.Join(dir, "model.txt")); err == nil {
						sc.Text = string(b)
					}
				}
				sc.Menu = answer.ParseMenu(sc.Text)
				cl.Screen(sc)
				cl.Feed(m.Command.Pane, feeds[m.Command.Pane])
			case m.Command != nil && m.Command.Kind == "log":
				ans := logOf(m.Command.Log, feeds[m.Command.Pane])
				if q := m.Command.Log; q.Item != "" && q.Index < len(sent) {
					p, err := sent[q.Index].Read(q.Small)
					if err != nil {
						cl.Ack(m.Command.ID, err.Error())
						continue
					}
					ans = sessionlog.Answer{Image: &p}
				}
				page, _ := json.Marshal(ans)
				cl.Log(m.Command.ID, page)
			case m.Command != nil && (m.Command.Kind == "answer" || m.Command.Kind == "seen"):
				cl.Ack(m.Command.ID, "")
			}
		}
	}()
}
