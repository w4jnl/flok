package relay

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"

	"github.com/w4jnl/flok/internal/answer"
	"github.com/w4jnl/flok/internal/link/wire"
)

// What the relay does when things go wrong: restarts, full disks, slow and dropped links, phones
// that ask for too much.

func serve(t *testing.T, cfg Config) (*Server, *httptest.Server) {
	t.Helper()
	cfg.Logf = testLog(t)
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return s, srv
}

// joinAs takes a flok through a join approved with the static device token, to its key.
func joinAs(t *testing.T, srv *httptest.Server, name string) string {
	t.Helper()
	id, secret, code := startJoin(t, srv, name, name+"-box")
	if st, out := api(t, srv, "dev-tok", "POST", "/api/enroll/approve", map[string]any{"code": code}); st != http.StatusOK {
		t.Fatalf("approve %s: %d %v", name, st, out)
	}
	st, out := api(t, srv, secret, "POST", "/api/enroll/"+id+"/accept", nil)
	if st != http.StatusCreated {
		t.Fatalf("accept %s: %d %v", name, st, out)
	}
	return out["token"].(string)
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("never: " + what)
		}
	}
}

func isOnline(s *Server, name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	in := s.tenants[DefaultTenant].instances[name]
	return in != nil && in.online
}

// breakSaves makes every save into the data dir fail (a directory sits where the temp file goes)
// until the returned func.
func breakSaves(t *testing.T, dir string, names ...string) func() {
	t.Helper()
	for _, n := range names {
		if err := os.Mkdir(filepath.Join(dir, n+".tmp"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, n+".tmp", "x"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return func() {
		for _, n := range names {
			_ = os.RemoveAll(filepath.Join(dir, n+".tmp"))
		}
	}
}

// After a restart the joined floks are listed, offline, and a rejoin under a name ends the old
// key as it does without one.
func TestRejoinAfterARestart(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{InstanceTokens: []string{"inst-tok"}, DeviceTokens: []string{"dev-tok"}, DataDir: dir}
	_, srv := serve(t, cfg)
	oldKey := joinAs(t, srv, "mac")

	s, srv := serve(t, cfg)
	st, out := api(t, srv, "dev-tok", "GET", "/api/instances", nil)
	list, _ := out["instances"].([]any)
	if st != 200 || len(list) != 1 {
		t.Fatalf("instances after the restart: %d %v", st, out)
	}
	if in := list[0].(map[string]any); in["name"] != "mac" || in["online"] != false || in["hostname"] != "mac-box" || in["version"] != "v9" {
		t.Fatalf("mac after the restart: %v", in)
	}
	if why := refusedLink(t, srv, "inst-tok", "mac"); !strings.Contains(why, "joined by code") {
		t.Fatalf("a config token under its name: %q", why)
	}
	if st, out := api(t, srv, "dev-tok", "POST", "/api/answer", map[string]any{"instance": "mac", "pane": "%1", "text": "a\nb"}); st != http.StatusBadGateway || out["error"] != "mac is offline" {
		t.Fatalf("an answer to it: %d %v", st, out)
	}
	newKey := joinAs(t, srv, "mac")
	if why := refusedLink(t, srv, oldKey, "mac"); why != "401" {
		t.Fatalf("the old key after the rejoin: %q", why)
	}
	if n := s.istore.count(); n != 1 {
		t.Fatalf("%d records, want the new one alone", n)
	}
	linkRaw(t, srv, newKey, "mac")
	eventually(t, "the new key links", func() bool { return isOnline(s, "mac") })
}

// Two keys of one name, as an older relay could keep them: the later join has the name, the
// earlier key is gone from the start. A forget takes every record of the name.
func TestTwoKeysOfOneName(t *testing.T) {
	dir := t.TempDir()
	rec := func(id string, joined time.Time) instanceRec {
		return instanceRec{ID: id, Tenant: DefaultTenant, Name: "mac", KeySHA256: hashToken("key-" + id), Joined: joined}
	}
	now := time.Now()
	if err := saveList(filepath.Join(dir, "instances.json"), []instanceRec{rec("a", now.Add(-time.Hour)), rec("b", now)}); err != nil {
		t.Fatal(err)
	}
	s, srv := serve(t, Config{InstanceTokens: []string{"inst-tok"}, DataDir: dir})
	if why := refusedLink(t, srv, "key-a", "mac"); why != "401" {
		t.Fatalf("the replaced key: %q", why)
	}
	if _, ok := s.istore.byKey("key-b"); !ok {
		t.Fatal("the later key went too")
	}
	s.istore.setLocked(rec("c", now)) // and should two be there all the same
	home := linkRaw(t, srv, "inst-tok", "home")
	home.send(t, wire.Frame{Type: wire.TypeEnroll, ID: "f", Enroll: &wire.Enroll{Op: "forget", Name: "mac"}})
	if f := home.next(t, enrollReply("f")); f.Error != "" {
		t.Fatalf("forget: %q", f.Error)
	}
	if left, _ := ListInstances(dir); len(left) != 0 {
		t.Fatalf("records left: %+v", left)
	}
}

// A flok that leaves (forgets itself) hears that it worked before its link closes.
func TestAFlokForgetsItself(t *testing.T) {
	_, srv := serve(t, Config{InstanceTokens: []string{"inst-tok"}, DeviceTokens: []string{"dev-tok"}, DataDir: t.TempDir()})
	in := linkRaw(t, srv, joinAs(t, srv, "mac"), "mac")
	in.send(t, wire.Frame{Type: wire.TypeEnroll, ID: "f", Enroll: &wire.Enroll{Op: "forget", Name: "mac"}})
	if f := in.next(t, enrollReply("f")); f.Error != "" || f.Enroll.Instance == nil || f.Enroll.Instance.Name != "mac" {
		t.Fatalf("forget: %+v %q", f.Enroll, f.Error)
	}
	if why := closeReasonOf(t, in); why != wire.CloseInstanceForgotten {
		t.Fatalf("closed with %q", why)
	}
}

// A forget the disk refuses is reported, and nothing is forgotten in memory alone: the key would
// be back after a restart.
func TestAFailedSaveIsNotAForget(t *testing.T) {
	dir := t.TempDir()
	s, srv := serve(t, Config{InstanceTokens: []string{"inst-tok"}, AdminTokens: []string{"admin-tok"}, DeviceTokens: []string{"dev-tok"}, DataDir: dir})
	home := linkRaw(t, srv, "admin-tok", "home")
	phoneTok, _ := pairThrough(t, srv, home, "p", "iPhone")
	key := joinAs(t, srv, "mac")
	repair := breakSaves(t, dir, "phones.json", "instances.json", "devices.json")

	phone := wire.Frame{Type: wire.TypePhone, Phone: &wire.Phone{Op: "forget", Name: "iPhone"}}
	flok := wire.Frame{Type: wire.TypeEnroll, Enroll: &wire.Enroll{Op: "forget", Name: "mac"}}
	phone.ID, flok.ID = "p1", "f1"
	home.send(t, phone)
	if f := home.next(t, phoneReply("p1")); !strings.Contains(f.Error, "iPhone is not forgotten, its key still works") {
		t.Fatalf("phone: %q", f.Error)
	}
	if st, _ := api(t, srv, phoneTok, "GET", "/api/instances", nil); st != 200 {
		t.Fatalf("the phone's key: %d", st)
	}
	home.send(t, flok)
	if f := home.next(t, enrollReply("f1")); !strings.Contains(f.Error, "mac is not forgotten, its key still works") {
		t.Fatalf("flok: %q", f.Error)
	}
	if _, ok := s.istore.byKey(key); !ok {
		t.Fatal("mac's key went from memory though the file holds it")
	}

	repair()
	phone.ID, flok.ID = "p2", "f2"
	home.send(t, phone)
	home.send(t, flok)
	if f := home.next(t, phoneReply("p2")); f.Error != "" {
		t.Fatalf("phone, once it can save: %q", f.Error)
	}
	if f := home.next(t, enrollReply("f2")); f.Error != "" {
		t.Fatalf("flok, once it can save: %q", f.Error)
	}
	if st, _ := api(t, srv, phoneTok, "GET", "/api/instances", nil); st != http.StatusUnauthorized {
		t.Fatalf("the phone's key after the forget: %d", st)
	}
	if _, err := os.Stat(filepath.Join(dir, "phones.json.tmp")); !os.IsNotExist(err) {
		t.Fatalf("a temp file stayed: %v", err)
	}
}

// However many panes are watched, an instance that links in again is taken at once: its
// subscriptions wait in the queue before anybody reads it, under the server's lock.
func TestReconnectWithManySubscriptions(t *testing.T) {
	s, srv := serve(t, Config{InstanceTokens: []string{"inst-tok"}, DeviceTokens: []string{"dev-tok"}})
	subs := map[string]int{}
	for i := range 700 {
		subs[fmt.Sprintf("%%%d", i)] = 1
	}
	place(s, &instance{name: "home", subs: subs})
	in := linkRaw(t, srv, "inst-tok", "home")
	for range 700 {
		in.next(t, func(f wire.Frame) bool { return f.Type == wire.TypeSubscribe && f.On })
	}
	if st, _ := api(t, srv, "", "GET", "/healthz", nil); st != 200 {
		t.Fatalf("healthz: %d", st)
	}
}

// One app looks at so many panes and no more, and only at what a pane is called.
func TestSubscriptionLimits(t *testing.T) {
	s, srv := serve(t, Config{InstanceTokens: []string{"inst-tok"}, DeviceTokens: []string{"dev-tok"}})
	linkRaw(t, srv, "inst-tok", "home")
	eventually(t, "home online", func() bool { return isOnline(s, "home") })
	app := dialApp(t, srv, "dev-tok")
	sub := func(instance, pane string, on bool) {
		app.send(t, wire.Frame{Type: wire.TypeSubscribe, Instance: instance, Pane: pane, On: on})
	}
	settled := func() (panes int, instances int) { // an answer to nobody comes back once the frames before it are through
		app.send(t, wire.Frame{Type: wire.TypeAnswer, ID: "sync", Instance: "nobody"})
		app.next(t, func(f wire.Frame) bool { return f.Type == wire.TypeAck && f.ID == "sync" })
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.tenants[DefaultTenant].instances["home"].subs), len(s.tenants[DefaultTenant].instances)
	}
	for _, bad := range []string{"home", "%", "%1;x", "../%1", strings.Repeat("a", 40) + ":%1", "%" + strings.Repeat("1", 80)} {
		sub("home", bad, true)
	}
	sub("later", "%1", true) // a flok not seen yet: remembered while someone waits for it
	if panes, instances := settled(); panes != 0 || instances != 2 {
		t.Fatalf("after nonsense: %d panes, %d instances", panes, instances)
	}
	sub("later", "%1", false)
	for i := range maxSubs + 10 {
		sub("home", fmt.Sprintf("beta:%%%d", i), true)
	}
	if panes, instances := settled(); panes != maxSubs || instances != 1 {
		t.Fatalf("%d panes watched, want %d; %d instances, want home alone", panes, maxSubs, instances)
	}
	sub("home", "beta:%0", false)
	sub("home", "%99", true)
	if panes, _ := settled(); panes != maxSubs {
		t.Fatalf("one let go, one more: %d", panes)
	}
}

// A forgotten flok takes the subscriptions to it along: the next one of that name is asked afresh.
func TestSubscriptionsEndWithTheirInstance(t *testing.T) {
	s, srv := serve(t, Config{InstanceTokens: []string{"inst-tok"}, DeviceTokens: []string{"dev-tok"}, DataDir: t.TempDir()})
	home := linkRaw(t, srv, "inst-tok", "home")
	mac := linkRaw(t, srv, joinAs(t, srv, "mac"), "mac")
	eventually(t, "mac online", func() bool { return isOnline(s, "mac") })
	app := dialApp(t, srv, "dev-tok")
	on := wire.Frame{Type: wire.TypeSubscribe, Instance: "mac", Pane: "%1", On: true}
	isSub := func(f wire.Frame) bool { return f.Type == wire.TypeSubscribe && f.On && f.Pane == "%1" }
	app.send(t, on)
	mac.next(t, isSub)
	home.send(t, wire.Frame{Type: wire.TypeEnroll, ID: "f", Enroll: &wire.Enroll{Op: "forget", Name: "mac"}})
	home.next(t, enrollReply("f"))
	mac = linkRaw(t, srv, joinAs(t, srv, "mac"), "mac")
	eventually(t, "mac online again", func() bool { return isOnline(s, "mac") })
	app.send(t, on)
	mac.next(t, isSub)
}

// An answer the instance does not confirm in time, or whose link drops meanwhile, may have been
// typed: 504 and unconfirmed, on the stream too. A refusal is a plain 502.
func TestUnconfirmedAnswers(t *testing.T) {
	s, srv := serve(t, Config{InstanceTokens: []string{"inst-tok"}, DeviceTokens: []string{"dev-tok"}, AnswerWait: 150 * time.Millisecond})
	in := linkRaw(t, srv, "inst-tok", "home")
	eventually(t, "home online", func() bool { return isOnline(s, "home") })
	since := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	body := map[string]any{"instance": "home", "pane": "%1", "keys": []string{"Enter"}, "force": true,
		"expect": map[string]any{"state": "blocked", "reason": "permission:Bash", "since": since}}
	isAnswer := func(f wire.Frame) bool { return f.Type == wire.TypeAnswer }
	const want = "sent, but home did not confirm it: look at the agent before sending again"

	st, out := api(t, srv, "dev-tok", "POST", "/api/answer", body)
	if st != http.StatusGatewayTimeout || out["unconfirmed"] != true || out["error"] != want {
		t.Fatalf("a slow instance: %d %v", st, out)
	}
	f := in.next(t, isAnswer)
	if e := f.Answer.Expect; e == nil || e.State != "blocked" || e.Reason != "permission:Bash" || !e.Since.Equal(since) || !f.Answer.Force {
		t.Fatalf("expect and force on the way: %+v", f.Answer)
	}

	app := dialApp(t, srv, "dev-tok")
	app.send(t, wire.Frame{Type: wire.TypeAnswer, ID: "w1", Instance: "home", Answer: &answer.Answer{Pane: "%1", Keys: []string{"Enter"}, Expect: &answer.Expect{State: "idle"}}})
	if f := in.next(t, isAnswer); f.Answer.Expect == nil || f.Answer.Expect.State != "idle" {
		t.Fatalf("expect from the stream: %+v", f.Answer)
	}
	if f := app.next(t, func(f wire.Frame) bool { return f.Type == wire.TypeAck && f.ID == "w1" }); !f.Unconfirmed || f.Error != want {
		t.Fatalf("the stream's ack: %+v", f)
	}

	go func() {
		f := in.next(t, isAnswer)
		in.send(t, wire.Frame{Type: wire.TypeAck, ID: f.ID, Error: answer.ErrPromptGone.Error()})
	}()
	if st, out := api(t, srv, "dev-tok", "POST", "/api/answer", body); st != http.StatusBadGateway || out["unconfirmed"] != nil || out["error"] != answer.ErrPromptGone.Error() {
		t.Fatalf("a refusal: %d %v", st, out)
	}

	go func() { // one of the instance's hosts did not say
		f := in.next(t, isAnswer)
		in.send(t, wire.Frame{Type: wire.TypeAck, ID: f.ID, Error: answer.Unconfirmed + ": host beta did not answer in time"})
	}()
	if st, out := api(t, srv, "dev-tok", "POST", "/api/answer", body); st != http.StatusGatewayTimeout || out["unconfirmed"] != true || !strings.Contains(fmt.Sprint(out["error"]), "host beta") {
		t.Fatalf("a host that did not say: %d %v", st, out)
	}

	s.cfg.AnswerWait = time.Minute
	go func() {
		in.next(t, isAnswer)
		in.conn.CloseNow()
	}()
	if st, out := api(t, srv, "dev-tok", "POST", "/api/answer", body); st != http.StatusGatewayTimeout || out["unconfirmed"] != true || out["error"] != want {
		t.Fatalf("a link that drops: %d %v", st, out)
	}
}

func TestAnswerWaitScales(t *testing.T) {
	s, _ := New(Config{InstanceTokens: []string{"i"}})
	files := func(n, size int) *answer.Answer {
		a := &answer.Answer{}
		for range n {
			a.Files = append(a.Files, answer.File{Data: make([]byte, size)})
		}
		return a
	}
	for _, c := range []struct {
		what string
		a    *answer.Answer
		want time.Duration
	}{
		{"a seen mark", nil, 8 * time.Second},
		{"a text", &answer.Answer{Text: "x"}, 8 * time.Second},
		{"a form", &answer.Answer{Form: &answer.FormAnswer{}}, 30 * time.Second},
		{"a small file", files(1, 1000), 30 * time.Second},
		{"16 MB", files(4, 4_000_000), 40 * time.Second},
		{"all there may be", files(answer.MaxFiles, answer.MaxFile), 58 * time.Second},
	} {
		if got := s.waitFor(wire.Frame{Answer: c.a}).Truncate(time.Second); got != c.want {
			t.Errorf("%s: %s, want %s", c.what, got, c.want)
		}
	}
}

// stuckConn is a connection whose other end stopped reading.
type stuckConn struct{ closed chan struct{} }

func (c stuckConn) Read(ctx context.Context) ([]byte, error)     { <-ctx.Done(); return nil, ctx.Err() }
func (c stuckConn) Write(ctx context.Context, _ []byte) error    { <-ctx.Done(); return ctx.Err() }
func (c stuckConn) Close(_ websocket.StatusCode, _ string) error { return nil }
func (c stuckConn) CloseNow() error                              { close(c.closed); return nil }

// A queue that runs over closes its connection, once: what was dropped comes with the reconnect.
func TestAFullQueueClosesTheConnection(t *testing.T) {
	s, _ := New(Config{InstanceTokens: []string{"i"}})
	ac, ic := stuckConn{make(chan struct{})}, stuckConn{make(chan struct{})}
	a := &app{out: make(chan wire.Frame, 1), conn: ac}
	in := place(s, &instance{name: "home", online: true, out: make(chan wire.Frame, 1), conn: ic, subs: map[string]int{}, pending: map[string]chan outcome{}})
	for range 3 {
		a.send(wire.Frame{})
	}
	s.mu.Lock()
	in.send(wire.Frame{})
	s.mu.Unlock()
	err := s.request(in.tenant, "home", wire.Frame{Type: wire.TypeSeen, Pane: "%1"})
	if err == nil || !strings.HasPrefix(err.Error(), "not sent: ") {
		t.Fatalf("a request that did not fit: %v", err)
	}
	for _, c := range []stuckConn{ac, ic} {
		select {
		case <-c.closed:
		case <-time.After(2 * time.Second):
			t.Fatal("the connection stayed open")
		}
	}
}

// A refusal too long for a close frame arrives in full as an error frame, and the close carries
// as much as fits.
func TestALongRefusalArrives(t *testing.T) {
	_, srv := serve(t, Config{InstanceTokens: []string{"inst-tok"}, DeviceTokens: []string{"dev-tok"}, DataDir: t.TempDir()})
	name := strings.Repeat("ü", 60)
	joinAs(t, srv, name)
	in := linkRaw(t, srv, "inst-tok", name)
	f := in.next(t, func(f wire.Frame) bool { return f.Type == wire.TypeError })
	if !strings.HasSuffix(f.Error, "flok link forget "+name) {
		t.Fatalf("the error frame: %q", f.Error)
	}
	why := closeReasonOf(t, in)
	if !utf8.ValidString(why) || len(why) > maxCloseReason || len(why) < maxCloseReason-4 || !strings.HasSuffix(why, "…") {
		t.Fatalf("the close: %q (%d bytes)", why, len(why))
	}
	if clip("short", 10) != "short" || clip("aaüü", 5) != "aa…" || clip("aaüüü", 7) != "aaü…" {
		t.Fatal("clip")
	}
}

// A key forgotten between the sign-in and the hello does not link.
func TestAKeyForgottenDuringTheHandshake(t *testing.T) {
	s, srv := serve(t, Config{InstanceTokens: []string{"inst-tok"}, DeviceTokens: []string{"dev-tok"}, DataDir: t.TempDir()})
	key := joinAs(t, srv, "mac")
	who, ok := s.linkAuth(key, "")
	if !ok {
		t.Fatal("the key signs in")
	}
	if _, _, why := s.forgetInstance(s.tenants[DefaultTenant], "mac"); why != "" {
		t.Fatal(why)
	}
	if _, _, _, _, why := s.register(who, wire.Hello{Name: "mac"}, nil, "test"); why != linkRefused {
		t.Fatalf("registered with a forgotten key: %q", why)
	}
}

// Two agents finish in one round: the failure lights up the overview, the other is a
// notification; neither is lost.
func TestTwoFinishesInOneRound(t *testing.T) {
	push := &fakePush{}
	s, _ := New(Config{InstanceTokens: []string{"i"}, Push: push, LiveDelay: 80 * time.Millisecond, SyncDelay: time.Hour, QuietEnd: time.Hour, Logf: testLog(t)})
	in := place(s, &instance{name: "home", subs: map[string]int{}, gen: 1, online: true})
	_ = s.devices.add(device{Token: "phone1", Added: time.Now(), Activities: []Activity{{ID: "A", Token: "ovtok", Kind: liveOverview}}})
	s.event(in, 1, wire.Event{Pane: "%1", Agent: "docs", Kind: "done", At: time.Now()})
	s.event(in, 1, wire.Event{Pane: "%2", Agent: "api", Kind: "error", At: time.Now()})
	got := map[string]string{} // body by where it went
	eventually(t, "both finishes", func() bool {
		push.mu.Lock()
		defer push.mu.Unlock()
		for i, n := range push.sent {
			if n.Title != "" {
				got[push.to[i].Token] = n.Title + " " + n.Body
			}
		}
		return len(got) == 2
	})
	if got["ovtok"] != "api ✗ failed · home" || got["phone1"] != "docs ✓ done" {
		t.Fatalf("pushes: %v", got)
	}
}

// A device that goes takes along what the activity rounds remembered of it.
func TestAForgottenDeviceLeavesNothing(t *testing.T) {
	s, srv := serve(t, Config{InstanceTokens: []string{"i"}, DeviceTokens: []string{"dev-tok"}, Push: &fakePush{}, LiveDelay: time.Hour})
	_ = s.devices.add(device{Token: "phonetoken01", Tenant: DefaultTenant, Activities: []Activity{{ID: "A", Token: "tokA", Kind: liveOverview}, {ID: "B", Token: "tokB", Kind: liveOverview}}})
	s.mu.Lock()
	for _, tok := range []string{"tokA", "tokB"} {
		s.liveSent[tok], s.liveWaiting[tok] = "x", 1
	}
	s.liveStarted["phonetoken01"] = time.Now()
	s.liveAlert["phonetoken01"] = []pendingAlert{{}}
	s.mu.Unlock()
	remembered := func() int {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.liveSent) + len(s.liveWaiting) + len(s.liveStarted) + len(s.liveAlert) + len(s.liveEnding)
	}
	if st, _ := api(t, srv, "dev-tok", "PUT", "/api/devices/phonetoken01/activity", map[string]any{"activities": []any{map[string]any{"id": "B", "token": "tokB", "kind": "overview"}}}); st != 200 {
		t.Fatalf("activity: %d", st)
	}
	if n := remembered(); n != 3 { // B's two, and the alert
		t.Fatalf("after A ended: %d entries", n)
	}
	if st, _ := api(t, srv, "dev-tok", "DELETE", "/api/devices/phonetoken01", nil); st != 200 {
		t.Fatalf("delete: %d", st)
	}
	if n := remembered(); n != 0 {
		t.Fatalf("after the device went: %d entries", n)
	}
}

// A tenant made by an approval goes with it when nobody accepts: withdrawn, or out of time.
func TestATenantNobodyJoined(t *testing.T) {
	s, srv := serve(t, Config{AdminTokens: []string{"admin-tok"}, DataDir: t.TempDir(), PairTTL: 400 * time.Millisecond})
	home := linkRaw(t, srv, "admin-tok", "home")
	approve := func(req, name, code string) {
		home.send(t, wire.Frame{Type: wire.TypeTenant, ID: req, Tenant: &wire.Tenant{Op: "approve", Code: code, Name: name}})
		if f := home.next(t, enrollReply(req)); f.Error != "" {
			t.Fatalf("approve %s: %q", name, f.Error)
		}
	}
	id, secret, code := startJoin(t, srv, "one", "")
	approve("a", "acme", code)
	home.send(t, wire.Frame{Type: wire.TypeTenant, ID: "b", Tenant: &wire.Tenant{Op: "approve", Code: code, Name: "other"}})
	if f := home.next(t, enrollReply("b")); f.Error == "" || s.tstore.count() != 2 {
		t.Fatalf("approved twice: %q, %d tenants", f.Error, s.tstore.count())
	}
	if st, _ := api(t, srv, secret, "DELETE", "/api/enroll/"+id, nil); st != 200 || s.tstore.count() != 1 {
		t.Fatalf("withdrawn: %d, %d tenants", st, s.tstore.count())
	}
	_, _, code = startJoin(t, srv, "two", "")
	approve("c", "acme", code)
	eventually(t, "the tenant goes when the time is up", func() bool { return s.tstore.count() == 1 })

	id, secret, code = startJoin(t, srv, "three", "")
	approve("d", "acme", code)
	if st, _ := api(t, srv, secret, "POST", "/api/enroll/"+id+"/accept", nil); st != http.StatusCreated {
		t.Fatalf("accept: %d", st)
	}
	time.Sleep(500 * time.Millisecond)
	if s.tstore.count() != 2 {
		t.Fatal("a tenant somebody joined went too")
	}
}

func TestRateKey(t *testing.T) {
	for in, want := range map[string]string{
		"192.0.2.7": "192.0.2.7", "::ffff:192.0.2.7": "::ffff:192.0.2.7",
		"2001:db8:1:2:aaaa::1": "2001:db8:1:2::/64", "2001:db8:1:2:bbbb::9": "2001:db8:1:2::/64", "fe80::1%eth0": "fe80::/64", "nonsense": "nonsense",
	} {
		if got := rateKey(in); got != want {
			t.Errorf("rateKey(%q) = %q, want %q", in, got, want)
		}
	}
}

// The event's since rides in the push, for the answer's expect.
func TestPushCarriesSince(t *testing.T) {
	since := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	n := Alert("home", wire.Event{Pane: "%1", Agent: "api", Kind: "blocked", Reason: "permission:Bash", Since: since}, 0, "")
	data, _ := json.Marshal(n.Data)
	if !strings.Contains(string(data), `"since":"2026-12-26T10:00:00Z"`) {
		t.Fatalf("data: %s", data)
	}
}
