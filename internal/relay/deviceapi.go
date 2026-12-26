package relay

import (
	"encoding/json"
	"net/http"
	"slices"
	"time"
)

// The calls that register a phone for pushes and set what it gets; the records are in devices.go.

type deviceReq struct {
	Token   string `json:"token"`
	Name    string `json:"name,omitempty"`
	Sandbox bool   `json:"sandbox,omitempty"`
	Prefs   *Prefs `json:"prefs,omitempty"`
}

func (s *Server) handleDevicesList(w http.ResponseWriter, r *http.Request) {
	list := s.devices.listTenant(callerOf(r).tenant)
	out := make([]map[string]any, 0, len(list))
	for _, d := range list {
		out = append(out, map[string]any{"token": short(d.Token), "name": d.Name, "sandbox": d.Sandbox, "added": d.Added, "prefs": d.Prefs, "phone": d.Phone})
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": out, "push": s.cfg.Push != nil})
}

// ownDevice is the caller's tenant's device under a path token; false (and a 404 written) when
// there is none, so a tenant never touches another's phones.
func (s *Server) ownDevice(w http.ResponseWriter, r *http.Request) (device, bool) {
	d, ok := s.devices.get(r.PathValue("token"))
	if !ok || d.Tenant != callerOf(r).tenant {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "no such device"})
		return device{}, false
	}
	return d, true
}

func (s *Server) handleDeviceAdd(w http.ResponseWriter, r *http.Request) {
	var req deviceReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil || len(req.Token) < 8 || len(req.Token) > 512 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "a device token is needed"})
		return
	}
	if !req.Prefs.valid() {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "prefs: unknown kind or sound, or a mute without instance and agent"})
		return
	}
	req.Prefs.prune(time.Now())
	who := callerOf(r)
	prev, had := s.devices.get(req.Token)
	if had && prev.Tenant != who.tenant && who.phone == "" { // a static token never takes a phone from another tenant
		writeJSON(w, http.StatusConflict, map[string]any{"error": "this device is registered with another tenant"})
		return
	}
	d := device{Token: req.Token, Name: req.Name, Sandbox: req.Sandbox, Added: time.Now(), Prefs: req.Prefs, Phone: who.phone, Tenant: who.tenant}
	if had && prev.Tenant != who.tenant { // the same phone paired into another tenant: it moves, with nothing of the old
		d.Prefs, d.ActivityStart, d.Activities = req.Prefs, "", nil
		if _, err := s.dropDevice(req.Token); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		had = false
		if prev.Phone != "" && !s.devices.anyFor(prev.Phone) {
			if old, ok, err := s.forgetPhone(prev.Phone); ok && err == nil {
				s.cfg.Logf("phone %s (%s) paired again in another tenant: the old pairing is forgotten", old.Name, old.ID)
			}
		}
	}
	if err := s.devices.add(d); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.cfg.Logf("device %s registered", d.label())
	// the same push token under a new pairing is the same phone paired again: the old pairing,
	// with no device left to it, is forgotten, so its key stops working
	if had && prev.Phone != "" && d.Phone != "" && prev.Phone != d.Phone && !s.devices.anyFor(prev.Phone) {
		if old, ok, err := s.forgetPhone(prev.Phone); ok && err == nil {
			s.cfg.Logf("phone %s (%s) paired again as %s: the old pairing is forgotten", old.Name, old.ID, d.Phone)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "push": s.cfg.Push != nil})
}

// dropDevice takes a device out, with what the activity rounds remember of it; false when it is
// not registered, an error (logged) when the file could not be written and it still is.
func (s *Server) dropDevice(tok string) (bool, error) {
	d, ok, err := s.devices.remove(tok)
	if err != nil {
		s.cfg.Logf("device %s not removed: %v", d.label(), err)
		return ok, err
	}
	if ok {
		s.forgetLiveOf(d)
	}
	return ok, nil
}

// handleDevicePrefs replaces a phone's notification settings (the app sends them whole).
func (s *Server) handleDevicePrefs(w http.ResponseWriter, r *http.Request) {
	var p Prefs
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&p); err != nil || !p.valid() {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "prefs: not JSON, an unknown kind or sound, or a mute without instance and agent"})
		return
	}
	p.prune(time.Now())
	if _, ok := s.ownDevice(w, r); !ok {
		return
	}
	tok := r.PathValue("token")
	found, err := s.devices.setPrefs(tok, &p)
	switch {
	case !found:
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "no such device"})
		return
	case err != nil:
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.cfg.Logf("device %s: notification settings, %d kinds set, %d mutes", short(tok), len(p.Kinds), len(p.Mutes))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

type activityReq struct {
	Start      string     `json:"start_token,omitempty"`
	Activities []Activity `json:"activities"`
}

// handleDeviceActivity takes a phone's Live Activity tokens (sent whole): its push-to-start
// token and the activities running, overview or agent, with their update tokens.
func (s *Server) handleDeviceActivity(w http.ResponseWriter, r *http.Request) {
	var req activityReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil || len(req.Activities) > 20 || len(req.Start) > 512 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "activity: not JSON, or too many"})
		return
	}
	for _, a := range req.Activities {
		if a.ID == "" || a.Token == "" || len(a.Token) > 512 || (a.Kind != liveOverview && a.Kind != liveAgent) || (a.Kind == liveAgent && (a.Instance == "" || a.Pane == "")) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "activity: id, token and kind (overview, or agent with instance and pane) are needed"})
			return
		}
	}
	before, ok := s.ownDevice(w, r)
	if !ok {
		return
	}
	tok := r.PathValue("token")
	found, err := s.devices.setActivities(tok, req.Start, req.Activities)
	switch {
	case !found:
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "no such device"})
		return
	case err != nil:
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.mu.Lock()
	delete(s.liveStarted, tok) // the phone answered: what it runs is known now
	for _, a := range before.Activities {
		if !slices.ContainsFunc(req.Activities, func(b Activity) bool { return b.Token == a.Token }) {
			s.endDoneLocked(a.Token)
		}
	}
	s.liveSoonLocked(callerOf(r).t) // a new activity gets the current state at once
	s.mu.Unlock()
	s.cfg.Logf("device %s: %d live activities, start token %v", short(tok), len(req.Activities), req.Start != "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeviceRemove(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.ownDevice(w, r); !ok {
		return
	}
	tok := r.PathValue("token")
	switch ok, err := s.dropDevice(tok); {
	case err != nil:
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	case !ok:
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "no such device"})
		return
	}
	s.cfg.Logf("device %s removed", short(tok))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// label names a device in the log: its name, the start of its token and its APNs service, so
// two registrations of one phone (an Xcode and a TestFlight build) tell apart.
func (d device) label() string {
	name := d.Name
	if name == "" {
		name = "device"
	}
	return name + " " + short(d.Token) + " " + service(d.Sandbox)
}

// service names the APNs service a device's token belongs to, for the log.
func service(sandbox bool) string {
	if sandbox {
		return "sandbox"
	}
	return "production"
}

func short(tok string) string {
	if len(tok) > 8 {
		return tok[:8] + "…"
	}
	return tok
}
