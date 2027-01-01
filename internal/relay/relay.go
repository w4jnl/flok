// Package relay is flok-relay: the small service between flok instances and the phone. Each
// instance dials in over a WebSocket (/link, bearer instance token; or /link/tls, the same frames
// inside TLS to the relay's own key, for a network whose proxy reads HTTPS) and streams its snapshot,
// events and captured screens; the app connects the same way (/api/ws, bearer device token) or
// calls the HTTP API, sees every instance in one place, answers prompts and gets pushes through
// APNs. The relay keeps the last snapshot per instance for an instant first paint and never
// originates a command: everything the app may do is answer, seen, subscribe.
package relay

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/w4jnl/flok/internal/link/wire"
	"github.com/w4jnl/flok/internal/relay/apns"
)

// Pusher sends one alert to one device; apns.Client is the real one.
type Pusher interface {
	Send(ctx context.Context, d apns.Device, n apns.Notification) error
}

// Config of the relay.
type Config struct {
	InstanceTokens []string // static tokens instances dial in with ([link] token), into the relay's own tenant; optional once floks join by code
	AdminTokens    []string // like instance tokens, and a flok linking with one manages the tenants (flok tenant …)
	DeviceTokens   []string // static tokens the API takes besides the paired phones' own (curl, scripts); optional
	DataDir        string   // devices.json, phones.json, instances.json and tenants.json live here; "" = in memory
	Push           Pusher   // nil = no pushes
	Logf           func(string, ...any)
	// AnswerWait bounds how long an answer waits for the instance's ack; 0 = 8 s.
	AnswerWait time.Duration
	// PairTTL is how long a pairing code lives; 0 = 5 min.
	PairTTL time.Duration
	// SyncDelay gathers the agents that stopped waiting into one silent sync push; 0 = 3 s.
	SyncDelay time.Duration
	// LiveDelay gathers snapshot changes into one round of Live Activity pushes; 0 = 1.5 s.
	LiveDelay time.Duration
	// QuietEnd ends the overview activity after nothing works, waits or is unseen; 0 = 2 min.
	QuietEnd time.Duration
	// AgentLinger keeps a followed agent's finished activity on the Lock Screen; 0 = 10 min.
	AgentLinger time.Duration
	// EndRetry resends an activity's end while the phone still lists the activity; 0 = 2 min.
	// EndGiveUp drops the activity when the phone has not reported it gone by then; 0 = 10 min.
	EndRetry, EndGiveUp time.Duration
	// LinkKey is the relay's own key for the encrypted link (/link/tls, tunnel.LoadOrCreate);
	// nil = no encrypted link. TunnelOnly refuses the plain /link.
	LinkKey    *tls.Certificate
	TunnelOnly bool
	Version    string
}

// Server is one relay.
type Server struct {
	cfg       Config
	mu        sync.Mutex
	tenants   map[string]*tenant // by id: the live side of every tenant something belongs to
	apps      map[*app]struct{}
	devices   *deviceStore
	phones    *phoneStore
	tstore    *tenantStore
	istore    *instanceStore
	pending   map[string]*joining // enrollment id → a flok waiting for its join to be approved
	pairLimit *ipLimiter          // wrong pairing codes and join requests, per address
	codeLimit *ipLimiter          // wrong join codes, per approver
	started   time.Time

	// Live Activities (live.go), by token, so one map serves every tenant
	liveSent    map[string]string         // activity token → the content last sent
	liveWaiting map[string]int            // activity token → its waiting count last sent (a rise is urgent)
	liveStarted map[string]time.Time      // device token → a start push the phone has not answered yet
	liveEnding  map[string]liveEnd        // activity token → its end on its way (resent until the phone reports it gone)
	liveAlert   map[string][]pendingAlert // device token → finished agents' pushes for its overview's next update
}

// tenant is the live side of one tenant: its instances, their pairing codes, and the timers of
// what its phones get as a whole (the sync push, the overview activity).
type tenant struct {
	id        string
	nm        atomic.Pointer[string] // its name: renamed under s.mu, read anywhere (label)
	instances map[string]*instance   // by name
	codes     map[string]pairCode    // instance → its live pairing code
	syncDue   *time.Timer            // a sync push is on its way
	fresh     bool                   // made by an approval nobody accepted yet: it goes when that join does

	liveDue        *time.Timer // a round of activity pushes is on its way
	liveWasActive  bool        // something worked or waited in the last round
	liveQuietSince time.Time   // since when nothing works, waits or is unseen
}

// Name is the tenant's name as it is now.
func (t *tenant) Name() string { return *t.nm.Load() }

func (t *tenant) setName(name string) { t.nm.Store(&name) }

func (t *tenant) info() wire.TenantInfo {
	return wire.TenantInfo{ID: t.id, Name: t.Name(), Static: t.id == DefaultTenant}
}

// ErrNothingLinks is New's answer to a relay nothing could ever link in to.
var ErrNothingLinks = errors.New("nothing could link in: set instance_tokens or admin_tokens (flok-relay token prints one); floks then join with flok link join, phones pair with flok phone pair")

// New builds a relay.
func New(cfg Config) (*Server, error) {
	if cfg.Logf == nil {
		cfg.Logf = func(string, ...any) {}
	}
	if cfg.AnswerWait <= 0 {
		cfg.AnswerWait = 8 * time.Second
	}
	if cfg.SyncDelay <= 0 {
		cfg.SyncDelay = 3 * time.Second
	}
	if cfg.LiveDelay <= 0 {
		cfg.LiveDelay = 1500 * time.Millisecond
	}
	if cfg.QuietEnd <= 0 {
		cfg.QuietEnd = 2 * time.Minute
	}
	if cfg.AgentLinger <= 0 {
		cfg.AgentLinger = 10 * time.Minute
	}
	if cfg.EndRetry <= 0 {
		cfg.EndRetry = 2 * time.Minute
	}
	if cfg.EndGiveUp <= 0 {
		cfg.EndGiveUp = 10 * time.Minute
	}
	if cfg.PairTTL <= 0 {
		cfg.PairTTL = 5 * time.Minute
	}
	ds, err := loadDevices(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	ps, err := loadPhones(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	ts, err := loadTenants(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	is, err := loadInstances(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	if len(cfg.InstanceTokens) == 0 && len(cfg.AdminTokens) == 0 && is.count() == 0 {
		return nil, ErrNothingLinks
	}
	s := &Server{cfg: cfg, tenants: map[string]*tenant{}, apps: map[*app]struct{}{}, devices: ds, phones: ps, tstore: ts, istore: is, started: time.Now(),
		pending: map[string]*joining{}, pairLimit: newIPLimiter(5, 30*time.Second, 15*time.Minute), codeLimit: newIPLimiter(5, 30*time.Second, 15*time.Minute),
		liveSent: map[string]string{}, liveWaiting: map[string]int{}, liveStarted: map[string]time.Time{}, liveAlert: map[string][]pendingAlert{}, liveEnding: map[string]liveEnd{}}
	for _, t := range ts.list() { // every tenant is live from the start, so its lists and badge exist before a member links
		s.tenantLocked(t.ID)
	}
	s.seedInstances()
	return s, nil
}

// tenantLocked is a tenant's live side, made on first use for an id the store knows (the
// default always). The caller holds s.mu (or is New).
func (s *Server) tenantLocked(id string) *tenant {
	if t := s.tenants[id]; t != nil {
		return t
	}
	rec, ok := s.tstore.get(id)
	if !ok {
		return nil
	}
	t := &tenant{id: rec.ID, instances: map[string]*instance{}, codes: map[string]pairCode{}}
	t.setName(rec.Name)
	s.tenants[id] = t
	return t
}

// Handler is the HTTP surface.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /link", s.handleLink)
	mux.HandleFunc("GET /link/tls", s.handleLinkTunnel)
	mux.HandleFunc("POST /api/pair", s.handlePair) // the one API call without a token: it is how a phone gets one
	// a flok joining: no key yet, so these take none (the poll secret stands in); its approver
	// signs in as the app does
	mux.HandleFunc("POST /api/enroll", s.handleEnrollStart)
	mux.HandleFunc("GET /api/enroll/{id}", s.handleEnrollPoll)
	mux.HandleFunc("POST /api/enroll/{id}/accept", s.handleEnrollAccept)
	mux.HandleFunc("DELETE /api/enroll/{id}", s.handleEnrollDecline)
	mux.HandleFunc("GET /api/enroll/code/{code}", s.withDevice(s.handleEnrollLookup))
	mux.HandleFunc("POST /api/enroll/approve", s.withDevice(s.handleEnrollApprove))
	mux.HandleFunc("GET /api/ws", s.withDevice(s.handleAppWS))
	mux.HandleFunc("GET /api/instances", s.withDevice(s.handleInstances))
	mux.HandleFunc("POST /api/answer", s.withDevice(s.handleAnswer))
	mux.HandleFunc("POST /api/seen", s.withDevice(s.handleSeen))
	mux.HandleFunc("GET /api/devices", s.withDevice(s.handleDevicesList))
	mux.HandleFunc("POST /api/devices", s.withDevice(s.handleDeviceAdd))
	mux.HandleFunc("DELETE /api/devices/{token}", s.withDevice(s.handleDeviceRemove))
	mux.HandleFunc("PUT /api/devices/{token}/prefs", s.withDevice(s.handleDevicePrefs))
	mux.HandleFunc("PUT /api/devices/{token}/activity", s.withDevice(s.handleDeviceActivity))
	mux.HandleFunc("GET /api/screen", s.withDevice(s.handleScreen))
	mux.HandleFunc("GET /api/log", s.withDevice(s.handleLog))
	return mux
}

func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if strings.HasPrefix(strings.ToLower(h), "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

func tokenIn(tok string, list []string) bool {
	if tok == "" {
		return false
	}
	ok := false
	for _, t := range list {
		if t != "" && subtle.ConstantTimeCompare([]byte(t), []byte(tok)) == 1 {
			ok = true
		}
	}
	return ok
}

// withDevice lets a request through with a static device token (the relay's own tenant) or a
// paired phone's own key (its tenant); who it is rides in the context (callerOf) so what it
// registers and sees is its tenant's.
func (s *Server) withDevice(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok := bearer(r)
		var who apiCaller
		switch p, ok := s.phones.byToken(tok); {
		case tokenIn(tok, s.cfg.DeviceTokens):
			who = apiCaller{tenant: DefaultTenant}
		case ok:
			who = apiCaller{tenant: p.Tenant, phone: p.ID, name: p.Name}
		default:
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "a device token is needed (Authorization: Bearer …): pair this phone with flok phone pair"})
			return
		}
		s.mu.Lock()
		who.t = s.tenantLocked(who.tenant)
		s.mu.Unlock()
		if who.t == nil { // a phone of a tenant that is gone: its key goes with it
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "this phone's tenant is gone from the relay: pair this phone with flok phone pair"})
			return
		}
		h(w, r.WithContext(context.WithValue(r.Context(), callerKey{}, who)))
	}
}

// apiCaller is who an API request signed in as: a tenant always, a paired phone when it was one.
type apiCaller struct {
	tenant string
	t      *tenant
	phone  string // the paired phone's id; "" for a static device token
	name   string // its name
}

type callerKey struct{}

// callerOf is who a request signed in as (withDevice put it there).
func callerOf(r *http.Request) apiCaller {
	who, _ := r.Context().Value(callerKey{}).(apiCaller)
	return who
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	n, online := 0, 0
	for _, t := range s.tenants {
		n += len(t.instances)
		for _, in := range t.instances {
			if in.online {
				online++
			}
		}
	}
	tenants := len(s.tenants)
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "service": "flok-relay", "version": s.cfg.Version, "instances": n, "online": online,
		"tenants": tenants, "push": s.cfg.Push != nil, "uptime_s": int(time.Since(s.started).Seconds())})
}

// NewToken is a fresh random token for the config (flok-relay token).
func NewToken() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
