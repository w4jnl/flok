package apns

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testKey(t *testing.T) (*ecdsa.PrivateKey, []byte) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return k, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
}

func TestSendOverHTTP2WithProviderToken(t *testing.T) {
	key, pemKey := testKey(t)
	type got struct {
		proto, path, auth, topic, collapse, pushType, priority string
		body                                                   map[string]any
	}
	rec := make(chan got, 4)
	status := http.StatusOK
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(data, &body)
		rec <- got{r.Proto, r.URL.Path, r.Header.Get("authorization"), r.Header.Get("apns-topic"), r.Header.Get("apns-collapse-id"), r.Header.Get("apns-push-type"), r.Header.Get("apns-priority"), body}
		w.WriteHeader(status)
		if status != http.StatusOK {
			io.WriteString(w, `{"reason":"Unregistered"}`)
		}
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	c, err := New(Config{Key: pemKey, KeyID: "KEY1234567", TeamID: "TEAM123456", Topic: "nl.w4j.flok", URL: srv.URL, HTTP: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	badge := 2
	err = c.Send(context.Background(), Device{Token: "abc123"}, Notification{Title: "api", Subtitle: "home · Hugo", Body: "● wants to run Bash", Category: "FLOK_PERMISSION",
		ThreadID: "home", CollapseID: "home:%1", Badge: &badge, Sound: "flok-request.caf", TimeSensitive: true, Mutable: true, Data: map[string]any{"pane": "%1", "aps": "ignored"}})
	if err != nil {
		t.Fatal(err)
	}
	g := <-rec
	if g.proto != "HTTP/2.0" || g.path != "/3/device/abc123" || g.topic != "nl.w4j.flok" || g.collapse != "home:%1" || g.pushType != "alert" {
		t.Fatalf("request: %+v", g)
	}
	aps := g.body["aps"].(map[string]any)
	alert := aps["alert"].(map[string]any)
	if alert["title"] != "api" || alert["subtitle"] != "home · Hugo" || aps["category"] != "FLOK_PERMISSION" || aps["badge"].(float64) != 2 ||
		aps["interruption-level"] != "time-sensitive" || aps["sound"] != "flok-request.caf" || aps["mutable-content"].(float64) != 1 || g.body["pane"] != "%1" {
		t.Fatalf("payload: %+v", g.body)
	}
	// the provider token: ES256 over header.claims, verifiable with the key's public half
	tok := strings.TrimPrefix(g.auth, "bearer ")
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		t.Fatalf("jwt: %q", tok)
	}
	hdr, _ := base64.RawURLEncoding.DecodeString(parts[0])
	claims, _ := base64.RawURLEncoding.DecodeString(parts[1])
	if !strings.Contains(string(hdr), `"kid":"KEY1234567"`) || !strings.Contains(string(claims), `"iss":"TEAM123456"`) {
		t.Fatalf("jwt header %s claims %s", hdr, claims)
	}
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if len(sig) != 64 || !ecdsa.Verify(&key.PublicKey, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("signature does not verify")
	}
	// the token is reused, not re-signed per push
	_ = c.Send(context.Background(), Device{Token: "abc123"}, Notification{Title: "x", Body: "y"})
	if g2 := <-rec; g2.auth != g.auth {
		t.Fatal("token was re-signed within its lifetime")
	}
	c.tokenAt = time.Now().Add(-time.Hour)
	_ = c.Send(context.Background(), Device{Token: "abc123"}, Notification{Title: "x", Body: "y"})
	if g3 := <-rec; g3.auth == g.auth {
		t.Fatal("an hour-old token must be refreshed")
	}
	// a silent sync: content-available only, push type background at priority 5
	_ = c.Send(context.Background(), Device{Token: "abc123"}, Notification{Background: true, Data: map[string]any{"flok_sync": 1}})
	if g4 := <-rec; g4.pushType != "background" || g4.body["aps"].(map[string]any)["content-available"].(float64) != 1 || g4.body["aps"].(map[string]any)["alert"] != nil || g4.body["flok_sync"].(float64) != 1 {
		t.Fatalf("background: %+v", g4)
	}
	// a Live Activity: its own push type and topic, the content state, start fields only on a start
	_ = c.Send(context.Background(), Device{Token: "act1"}, Notification{Title: "flok", Body: "1 working", Live: &Live{Event: "start", ContentState: map[string]int{"working": 1},
		AttributesType: "FlokActivityAttributes", Attributes: map[string]string{"kind": "overview"}, Urgent: true}})
	g5 := <-rec
	aps5 := g5.body["aps"].(map[string]any)
	if g5.pushType != "liveactivity" || g5.topic != "nl.w4j.flok.push-type.liveactivity" || aps5["event"] != "start" || aps5["attributes-type"] != "FlokActivityAttributes" ||
		aps5["content-state"].(map[string]any)["working"].(float64) != 1 || aps5["alert"].(map[string]any)["body"] != "1 working" || aps5["timestamp"].(float64) < 1e9 {
		t.Fatalf("live start: %+v", g5)
	}
	end := time.Unix(1_800_000_000, 0)
	_ = c.Send(context.Background(), Device{Token: "act1"}, Notification{Live: &Live{Event: "end", ContentState: map[string]int{}, Dismissal: end}})
	g6 := <-rec
	aps6 := g6.body["aps"].(map[string]any)
	if aps6["event"] != "end" || aps6["dismissal-date"].(float64) != 1_800_000_000 || aps6["alert"] != nil || aps6["attributes"] != nil {
		t.Fatalf("live end: %+v", g6)
	}
	// an update that carries a finished agent's alert: the sound inside the alert, priority 10
	_ = c.Send(context.Background(), Device{Token: "act1"}, Notification{Title: "api", Body: "✓ done · home", Sound: "flok-done.caf",
		Live: &Live{Event: "update", ContentState: map[string]int{"done": 1}, Urgent: true}})
	g7 := <-rec
	aps7 := g7.body["aps"].(map[string]any)
	al7, _ := aps7["alert"].(map[string]any)
	if aps7["event"] != "update" || al7["title"] != "api" || al7["body"] != "✓ done · home" || al7["sound"] != "flok-done.caf" || aps7["sound"] != nil ||
		g7.priority != "10" || aps7["attributes"] != nil {
		t.Fatalf("live update with an alert: %+v", g7)
	}
	// a badge-only push shows nothing: no alert at all
	badge = 3
	_ = c.Send(context.Background(), Device{Token: "abc123"}, Notification{Badge: &badge})
	g8 := <-rec
	aps8 := g8.body["aps"].(map[string]any)
	if aps8["alert"] != nil || aps8["badge"].(float64) != 3 || aps8["sound"] != nil || g8.pushType != "alert" {
		t.Fatalf("badge only: %+v", g8)
	}
	status = http.StatusGone
	if err := c.Send(context.Background(), Device{Token: "abc123"}, Notification{Title: "x", Body: "y"}); err != ErrUnregistered {
		t.Fatalf("410: %v", err)
	}
	<-rec
}

// One key, two services: each device goes to the one its token came from.
func TestSendPicksTheDevicesService(t *testing.T) {
	_, pemKey := testKey(t)
	paths := make(chan string, 4)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { paths <- r.URL.Path }))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	c, err := New(Config{Key: pemKey, KeyID: "KEY1234567", TeamID: "TEAM123456", Topic: "nl.w4j.flok",
		URL: srv.URL + "/production", SandboxURL: srv.URL + "/sandbox", HTTP: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []Device{{Token: "fromxcode", Sandbox: true}, {Token: "fromtestflight"}} {
		if err := c.Send(context.Background(), d, Notification{Title: "x", Body: "y"}); err != nil {
			t.Fatal(err)
		}
	}
	if a, b := <-paths, <-paths; a != "/sandbox/3/device/fromxcode" || b != "/production/3/device/fromtestflight" {
		t.Fatalf("paths: %s, %s", a, b)
	}
	// without overrides: Apple's two hosts
	c, _ = New(Config{Key: pemKey, KeyID: "KEY1234567", TeamID: "TEAM123456", Topic: "nl.w4j.flok"})
	if c.base != ProductionHost || c.sandbox != SandboxHost {
		t.Fatalf("hosts: %s %s", c.base, c.sandbox)
	}
	// one override (the e2e stand-in) serves both
	c, _ = New(Config{Key: pemKey, KeyID: "KEY1234567", TeamID: "TEAM123456", Topic: "nl.w4j.flok", URL: "http://127.0.0.1:1"})
	if c.base != "http://127.0.0.1:1" || c.sandbox != "http://127.0.0.1:1" {
		t.Fatalf("hosts with URL: %s %s", c.base, c.sandbox)
	}
}

func TestNewRefuses(t *testing.T) {
	if c, err := New(Config{}); c != nil || err != nil {
		t.Fatal("no key: off, no error")
	}
	_, pemKey := testKey(t)
	if _, err := New(Config{Key: pemKey}); err == nil {
		t.Fatal("ids are needed")
	}
	if _, err := New(Config{Key: []byte("junk"), KeyID: "k", TeamID: "t", Topic: "x"}); err == nil {
		t.Fatal("junk key accepted")
	}
}

// A connection that a firewall dropped in silence: the ping finds out, and the push goes again on
// a new one, under the same id.
func TestSendSurvivesADeadConnection(t *testing.T) {
	_, pemKey := testKey(t)
	ids := make(chan string, 4)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { ids <- r.Header.Get("apns-id") }))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()

	// a proxy that can go deaf on the connections it has while it takes new ones
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var deaf, conns atomic.Int64 // connections up to this number carry nothing any more
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			n := conns.Add(1)
			up, err := net.Dial("tcp", srv.Listener.Addr().String())
			if err != nil {
				return
			}
			pipe := func(dst, src net.Conn) {
				buf := make([]byte, 32<<10)
				for {
					k, err := src.Read(buf)
					if err != nil {
						dst.Close()
						return
					}
					if n > deaf.Load() {
						_, _ = dst.Write(buf[:k])
					}
				}
			}
			go pipe(up, c)
			go pipe(c, up)
		}
	}()

	tr := transport(150*time.Millisecond, 100*time.Millisecond)
	tr.TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig
	c, err := New(Config{Key: pemKey, KeyID: "KEY1234567", TeamID: "TEAM123456", Topic: "nl.w4j.flok", URL: "https://" + ln.Addr().String(), HTTP: &http.Client{Transport: tr}})
	if err != nil {
		t.Fatal(err)
	}
	c.retryIn = time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Send(ctx, Device{Token: "a"}, Notification{Title: "x"}); err != nil {
		t.Fatal(err)
	}
	first := <-ids
	deaf.Store(conns.Load())
	if err := c.Send(ctx, Device{Token: "a"}, Notification{Title: "x"}); err != nil {
		t.Fatalf("over a dead connection: %v", err)
	}
	if id := <-ids; id == first || len(id) != 36 || conns.Load() != 2 {
		t.Fatalf("id %q after %q, %d connections", id, first, conns.Load())
	}
}

// Trouble at the service is worth one more try, with the same id; a refusal is not, nor is a
// silent push.
func TestSendRetriesOnce(t *testing.T) {
	_, pemKey := testKey(t)
	var ids []string
	answers := []int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ids = append(ids, r.Header.Get("apns-id"))
		w.WriteHeader(answers[min(len(ids), len(answers))-1])
	}))
	defer srv.Close()
	c, _ := New(Config{Key: pemKey, KeyID: "KEY1234567", TeamID: "TEAM123456", Topic: "nl.w4j.flok", URL: srv.URL})
	c.retryIn = time.Millisecond
	for _, tc := range []struct {
		answers []int
		n       Notification
		tries   int
		ok      bool
	}{
		{[]int{503, 200}, Notification{Title: "x"}, 2, true},
		{[]int{429, 200}, Notification{Title: "x"}, 2, true},
		{[]int{500, 500, 200}, Notification{Title: "x"}, 2, false},
		{[]int{400, 200}, Notification{Title: "x"}, 1, false},
		{[]int{503, 200}, Notification{Background: true}, 1, false},
	} {
		ids, answers = nil, tc.answers
		err := c.Send(context.Background(), Device{Token: "a"}, tc.n)
		if len(ids) != tc.tries || (err == nil) != tc.ok || ids[0] != ids[len(ids)-1] {
			t.Errorf("%v: tries %v, %v", tc.answers, ids, err)
		}
	}
	ids, answers = nil, []int{503}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	c.retryIn = time.Minute
	if err := c.Send(ctx, Device{Token: "a"}, Notification{Title: "x"}); err == nil || len(ids) != 1 {
		t.Errorf("a retry past the deadline: %v, %d tries", err, len(ids))
	}
}
