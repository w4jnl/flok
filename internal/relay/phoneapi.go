package relay

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/w4jnl/flok/internal/link/wire"
)

// Pairing and forgetting phones; the records and codes are in phones.go.

type pairReq struct {
	Code string `json:"code"`
	Name string `json:"name,omitempty"`
}

// handlePair is how a phone gets its key: the code the terminal shows (flok phone pair), scanned
// or typed, for a token of its own. One answer covers a code unknown, used or expired, and an
// address that keeps guessing is slowed (ipLimiter); the code is 40 bits and lives five minutes.
func (s *Server) handlePair(w http.ResponseWriter, r *http.Request) {
	ip, now := clientIP(r), time.Now()
	key := rateKey(ip)
	if ok, retry := s.pairLimit.allow(key, now); !ok {
		retry = retry.Round(time.Second)
		if retry < time.Second {
			retry = time.Second
		}
		w.Header().Set("Retry-After", fmt.Sprint(int(retry.Seconds())))
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "too many attempts: try again in " + retry.String()})
		return
	}
	var req pairReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "a pairing code is needed (code, and the phone's name)"})
		return
	}
	code := NormalizeCode(req.Code)
	if len(code) != PairCodeLen {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "a pairing code is eight letters and digits, as flok phone pair shows it"})
		return
	}
	t, instance, reqID, ok := s.redeemCode(code, now)
	if !ok {
		s.pairLimit.failed(key, now)
		s.cfg.Logf("pair: a code from %s was not valid", ip)
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "that code is not valid any more: run flok phone pair again"})
		return
	}
	s.pairLimit.succeeded(key)
	tok := NewToken()
	p := phone{ID: newPhoneID(), Tenant: t.id, Name: phoneName(req.Name), TokenSHA256: hashToken(tok), Paired: now, LastSeen: now, Instance: instance}
	if err := s.phones.add(p); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	info := p.info()
	s.mu.Lock()
	if in := t.instances[instance]; in != nil && in.online { // the terminal that shows the code hears it was taken
		s.cfg.Logf("phone %s (%s) paired through %s", p.Name, p.ID, in.label())
		in.send(wire.Frame{Type: wire.TypePhone, ID: reqID, Phone: &wire.Phone{Op: "paired", Phone: &info}})
	} else {
		s.cfg.Logf("phone %s (%s) paired through %s", p.Name, p.ID, instance)
	}
	s.mu.Unlock()
	writeJSON(w, http.StatusCreated, map[string]any{"token": tok, "phone": map[string]any{"id": p.ID, "name": p.Name},
		"tenant": map[string]any{"id": t.id, "name": t.Name()}, "relay": map[string]any{"version": s.cfg.Version}})
}

// phoneOp answers an instance's phone frame: pair mints its code, list says what is paired,
// forget revokes a phone. The reply goes back under the frame's id.
func (s *Server) phoneOp(in *instance, gen uint64, id string, p wire.Phone) {
	reply := wire.Frame{Type: wire.TypePhone, ID: id, Phone: &wire.Phone{Op: p.Op}}
	now := time.Now()
	switch p.Op {
	case "pair":
		s.mu.Lock()
		code, expires := s.mintCodeLocked(in, id, now)
		s.mu.Unlock()
		reply.Phone.Code, reply.Phone.ExpiresAt = FormatCode(code), expires
		s.cfg.Logf("pair: %s shows a code, good for %s", in.label(), s.cfg.PairTTL)
	case "list":
		reply.Phone.Phones = s.phoneInfos(in.tenant.id)
	case "forget":
		ph, ok := s.phones.find(in.tenant.id, p.Name)
		switch {
		case strings.TrimSpace(p.Name) == "":
			reply.Error = "a phone's name or id is needed (flok phone list)"
		case !ok:
			reply.Error = "no phone " + strings.TrimSpace(p.Name) + " (flok phone list; two of one name go by id)"
		default:
			old, _, err := s.forgetPhone(ph.ID)
			if err != nil {
				reply.Error = notForgotten(ph.Name, err)
				break
			}
			info := old.info()
			reply.Phone.Phone = &info
			reply.Phone.Phones = s.phoneInfos(in.tenant.id)
			s.cfg.Logf("phone %s (%s) forgotten by %s", old.Name, old.ID, in.label())
		}
	default:
		reply.Error = "unknown phone request " + p.Op
	}
	s.replyTo(in, gen, reply)
}

// notForgotten is the reply when a key could not be taken out of the relay's files.
func notForgotten(name string, err error) string {
	return name + " is not forgotten, its key still works: the relay could not save it (" + err.Error() + "); try again once that is fixed"
}

// forgetPhone revokes a phone: its key stops working, the devices it registered go (its pushes
// stop) and its open streams are closed with wire.CloseForgotten, outside s.mu (a close shakes
// hands). False when there is no such phone; an error (logged) when the files could not be
// written, and the phone is still paired then.
func (s *Server) forgetPhone(id string) (phone, bool, error) {
	devs, err := s.devices.removeByPhone(id) // first: without its phone nothing would take them out again
	for _, d := range devs {
		s.forgetLiveOf(d)
		s.cfg.Logf("device %s removed with its phone", d.label())
	}
	var p phone
	ok := true
	if err == nil {
		p, ok, err = s.phones.remove(id)
	}
	if err != nil {
		s.cfg.Logf("phone %s not forgotten: %v", id, err)
		return p, true, err
	}
	if !ok {
		return phone{}, false, nil
	}
	s.mu.Lock()
	var conns []frameConn
	for a := range s.apps {
		if a.phone == id && a.conn != nil {
			conns = append(conns, a.conn)
		}
	}
	s.mu.Unlock()
	for _, c := range conns {
		go c.Close(websocket.StatusPolicyViolation, wire.CloseForgotten)
	}
	return p, true, nil
}
