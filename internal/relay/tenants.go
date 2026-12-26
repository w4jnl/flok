package relay

import (
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/w4jnl/flok/internal/link/wire"
)

// A tenant is the set of floks and phones that see each other on one relay. Membership is held
// by keys the relay issues: a flok's own key (instances.json, from flok link join), a phone's own
// key (phones.json, from flok phone pair). The relay's own tenant, DefaultTenant, is where the
// static tokens of its config link and sign in, and where every record from before tenants
// belongs; it needs no file.

// DefaultTenant is the id and name of the relay's own tenant.
const DefaultTenant = "default"

// tenantRec is one tenant as tenants.json keeps it.
type tenantRec struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Created time.Time `json:"created"`
	By      string    `json:"by,omitempty"` // who made it: the admin flok's name
}

// instanceRec is a flok that joined a tenant by code: its key, kept as a hash, and what it
// said about itself. A flok linking with a token from the relay's config has no record.
type instanceRec struct {
	ID         string    `json:"id"`
	Tenant     string    `json:"tenant"`
	Name       string    `json:"name"`
	KeySHA256  string    `json:"key_sha256"`
	Hostname   string    `json:"hostname,omitempty"`
	Version    string    `json:"version,omitempty"`
	Joined     time.Time `json:"joined"`
	LastSeen   time.Time `json:"last_seen,omitzero"`
	ApprovedBy string    `json:"approved_by,omitempty"` // "phone Jaro's iPhone", "flok home", "admin home"
}

func (r instanceRec) info() wire.InstanceInfo {
	return wire.InstanceInfo{ID: r.ID, Name: r.Name, Hostname: r.Hostname, Version: r.Version, Joined: r.Joined, LastSeen: r.LastSeen, ApprovedBy: r.ApprovedBy}
}

// tenantNameShape is what a tenant may be called: a word a shell and a URL take as it is.
var tenantNameShape = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// ValidTenantName says whether a name may name a tenant.
func ValidTenantName(s string) bool { return tenantNameShape.MatchString(s) }

// tenantStore keeps the tenants in tenants.json under the data dir (in memory without one). The
// default tenant is always there; the file holds a record for it only once it was renamed.
type tenantStore struct {
	path string
	mu   sync.Mutex
	byID map[string]tenantRec // the others
	def  string               // the default tenant's name when renamed; "" = DefaultTenant
}

func loadTenants(dir string) (*tenantStore, error) {
	ts := &tenantStore{byID: map[string]tenantRec{}}
	var list []tenantRec
	var err error
	if ts.path, err = loadList(dir, "tenants.json", &list); err != nil {
		return nil, err
	}
	for _, t := range list {
		if t.ID == DefaultTenant {
			if t.Name != "" && t.Name != DefaultTenant {
				ts.def = t.Name
			}
			continue
		}
		ts.byID[t.ID] = t
	}
	return ts, nil
}

// defaultLocked is the default tenant's record, under whatever name it has.
func (ts *tenantStore) defaultLocked() tenantRec {
	name := ts.def
	if name == "" {
		name = DefaultTenant
	}
	return tenantRec{ID: DefaultTenant, Name: name}
}

// get is the tenant with this id; the default tenant always exists.
func (ts *tenantStore) get(id string) (tenantRec, bool) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if id == DefaultTenant {
		return ts.defaultLocked(), true
	}
	t, ok := ts.byID[id]
	return t, ok
}

// find is the tenant with this id, else the one with this name (case does not matter); the
// default answers to its id as well as its name.
func (ts *tenantStore) find(nameOrID string) (tenantRec, bool) {
	nameOrID = strings.TrimSpace(nameOrID)
	if nameOrID == "" {
		return tenantRec{}, false
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if def := ts.defaultLocked(); strings.EqualFold(nameOrID, DefaultTenant) || strings.EqualFold(nameOrID, def.Name) {
		return def, true
	}
	if t, ok := ts.byID[nameOrID]; ok {
		return t, true
	}
	for _, t := range ts.byID {
		if strings.EqualFold(t.Name, nameOrID) {
			return t, true
		}
	}
	return tenantRec{}, false
}

// list is every tenant, the default first, then by creation.
func (ts *tenantStore) list() []tenantRec {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	out := make([]tenantRec, 0, len(ts.byID)+1)
	out = append(out, ts.defaultLocked())
	rest := make([]tenantRec, 0, len(ts.byID))
	for _, t := range ts.byID {
		rest = append(rest, t)
	}
	sort.Slice(rest, func(i, j int) bool { return rest[i].Created.Before(rest[j].Created) })
	return append(out, rest...)
}

// rename gives a tenant a new name; the default tenant too (its record then goes into the
// file). The reason it cannot be done is returned as text.
func (ts *tenantStore) rename(id, name string) (tenantRec, string) {
	name = strings.TrimSpace(name)
	if !ValidTenantName(name) {
		return tenantRec{}, "a tenant's name is letters, digits, dots, dashes and underscores, at most 64"
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if strings.EqualFold(name, DefaultTenant) && id != DefaultTenant {
		return tenantRec{}, "default is the relay's own tenant's name"
	}
	for _, t := range ts.byID {
		if t.ID != id && strings.EqualFold(t.Name, name) {
			return tenantRec{}, "a tenant is called " + t.Name + " already"
		}
	}
	if def := ts.defaultLocked(); id != DefaultTenant && strings.EqualFold(def.Name, name) {
		return tenantRec{}, "the relay's own tenant is called " + def.Name + " already"
	}
	var rec tenantRec
	if id == DefaultTenant {
		old := ts.def
		ts.def = name
		if name == DefaultTenant {
			ts.def = ""
		}
		if err := ts.saveLocked(); err != nil {
			ts.def = old
			return tenantRec{}, err.Error()
		}
		rec = ts.defaultLocked()
	} else {
		t, ok := ts.byID[id]
		if !ok {
			return tenantRec{}, "no such tenant"
		}
		old := t
		t.Name = name
		ts.byID[id] = t
		if err := ts.saveLocked(); err != nil {
			ts.byID[id] = old
			return tenantRec{}, err.Error()
		}
		rec = t
	}
	return rec, ""
}

func (ts *tenantStore) count() int {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return len(ts.byID) + 1
}

func (ts *tenantStore) add(t tenantRec) error {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.byID[t.ID] = t
	if err := ts.saveLocked(); err != nil {
		delete(ts.byID, t.ID)
		return err
	}
	return nil
}

// remove takes a tenant out; one the file still holds is not removed (it would be back after a
// restart), so a failed save leaves it and says so.
func (ts *tenantStore) remove(id string) error {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	t, ok := ts.byID[id]
	if !ok {
		return nil
	}
	delete(ts.byID, id)
	if err := ts.saveLocked(); err != nil {
		ts.byID[id] = t
		return err
	}
	return nil
}

func (ts *tenantStore) saveLocked() error {
	list := make([]tenantRec, 0, len(ts.byID)+1)
	for _, t := range ts.byID {
		list = append(list, t)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Created.Before(list[j].Created) })
	if ts.def != "" { // the default, once renamed, has a record for its name alone
		list = append([]tenantRec{ts.defaultLocked()}, list...)
	}
	return saveList(ts.path, list)
}

// instanceStore keeps the floks that joined by code in instances.json under the data dir (in
// memory without one).
type instanceStore struct {
	path   string
	mu     sync.Mutex
	byID   map[string]instanceRec
	byHash map[string]string    // key sha256 → id
	seen   map[string]time.Time // id → LastSeen as the file has it
}

func loadInstances(dir string) (*instanceStore, error) {
	is := &instanceStore{byID: map[string]instanceRec{}, byHash: map[string]string{}, seen: map[string]time.Time{}}
	var list []instanceRec
	var err error
	if is.path, err = loadList(dir, "instances.json", &list); err != nil {
		return nil, err
	}
	for _, r := range list {
		if r.Tenant == "" {
			r.Tenant = DefaultTenant
		}
		is.byID[r.ID] = r
		is.byHash[r.KeySHA256] = r.ID
		is.seen[r.ID] = r.LastSeen
	}
	return is, nil
}

// ListInstances reads the floks a relay's data dir holds, for flok-relay instances.
func ListInstances(dir string) ([]instanceRec, error) {
	is, err := loadInstances(dir)
	if err != nil {
		return nil, err
	}
	return is.list(""), nil
}

// ListTenants reads the tenants a relay's data dir holds, the default first, for flok-relay tenants.
func ListTenants(dir string) ([]wire.TenantInfo, error) {
	ts, err := loadTenants(dir)
	if err != nil {
		return nil, err
	}
	is, err := loadInstances(dir)
	if err != nil {
		return nil, err
	}
	ps, err := loadPhones(dir)
	if err != nil {
		return nil, err
	}
	var out []wire.TenantInfo
	for _, t := range ts.list() {
		info := wire.TenantInfo{ID: t.ID, Name: t.Name, Created: t.Created, Static: t.ID == DefaultTenant}
		info.Instances = len(is.list(t.ID))
		info.Phones = len(ps.listTenant(t.ID))
		out = append(out, info)
	}
	return out, nil
}

// list is the floks of a tenant ("" = all) in the order they joined.
func (is *instanceStore) list(tenant string) []instanceRec {
	is.mu.Lock()
	defer is.mu.Unlock()
	out := make([]instanceRec, 0, len(is.byID))
	for _, r := range is.byID {
		if tenant == "" || r.Tenant == tenant {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Joined.Before(out[j].Joined) })
	return out
}

func (is *instanceStore) count() int {
	is.mu.Lock()
	defer is.mu.Unlock()
	return len(is.byID)
}

// put keeps a flok that joined and drops every other record of its tenant and name, in one
// save: the same machine set up again, whose old keys end with the new one's start. A failed
// save changes nothing: a flok the file does not hold has not joined.
func (is *instanceStore) put(r instanceRec) error {
	is.mu.Lock()
	defer is.mu.Unlock()
	old := is.takeNamedLocked(r.Tenant, r.Name)
	is.setLocked(r)
	if err := is.saveLocked(); err != nil {
		is.dropLocked(r)
		for _, o := range old {
			is.setLocked(o)
		}
		return err
	}
	return nil
}

// removeNamed drops every record of a tenant's flok: there is one, but an older relay could
// keep an old key beside its replacement. A failed save leaves them all and says so, since they
// would be back after a restart.
func (is *instanceStore) removeNamed(tenant, name string) error {
	is.mu.Lock()
	defer is.mu.Unlock()
	old := is.takeNamedLocked(tenant, name)
	if len(old) == 0 {
		return nil
	}
	if err := is.saveLocked(); err != nil {
		for _, o := range old {
			is.setLocked(o)
		}
		return err
	}
	return nil
}

func (is *instanceStore) takeNamedLocked(tenant, name string) []instanceRec {
	var out []instanceRec
	for _, r := range is.byID {
		if r.Tenant == tenant && r.Name == name {
			out = append(out, r)
		}
	}
	for _, r := range out {
		is.dropLocked(r)
	}
	return out
}

func (is *instanceStore) setLocked(r instanceRec) {
	is.byID[r.ID], is.byHash[r.KeySHA256] = r, r.ID
	if _, ok := is.seen[r.ID]; !ok {
		is.seen[r.ID] = r.LastSeen
	}
}

func (is *instanceStore) dropLocked(r instanceRec) {
	delete(is.byID, r.ID)
	delete(is.byHash, r.KeySHA256)
	delete(is.seen, r.ID)
}

// byKey is the flok a bearer key belongs to.
func (is *instanceStore) byKey(tok string) (instanceRec, bool) {
	if tok == "" {
		return instanceRec{}, false
	}
	is.mu.Lock()
	defer is.mu.Unlock()
	id, ok := is.byHash[hashToken(tok)]
	if !ok {
		return instanceRec{}, false
	}
	r, ok := is.byID[id]
	return r, ok
}

func (is *instanceStore) get(id string) (instanceRec, bool) {
	is.mu.Lock()
	defer is.mu.Unlock()
	r, ok := is.byID[id]
	return r, ok
}

// find is a tenant's flok with this id, else the one with this name (as typed, else in any case).
func (is *instanceStore) find(tenant, nameOrID string) (instanceRec, bool) {
	nameOrID = strings.TrimSpace(nameOrID)
	if nameOrID == "" {
		return instanceRec{}, false
	}
	is.mu.Lock()
	defer is.mu.Unlock()
	if r, ok := is.byID[nameOrID]; ok && r.Tenant == tenant {
		return r, true
	}
	var found instanceRec
	ok := false
	for _, r := range is.byID {
		if r.Tenant != tenant || !strings.EqualFold(r.Name, nameOrID) {
			continue
		}
		if found, ok = r, true; r.Name == nameOrID {
			break
		}
	}
	return found, ok
}

// linked notes a flok's hello: its name, machine and version as they are now, and that it was
// seen; the file is rewritten at most every few minutes for a mere seen, at once for a change.
func (is *instanceStore) linked(id, name, hostname, version string, now time.Time) {
	is.mu.Lock()
	defer is.mu.Unlock()
	r, ok := is.byID[id]
	if !ok {
		return
	}
	changed := r.Name != name || r.Hostname != hostname || r.Version != version
	r.Name, r.Hostname, r.Version, r.LastSeen = name, hostname, version, now
	is.byID[id] = r
	if !changed && now.Sub(is.seen[id]) < 5*time.Minute {
		return
	}
	if is.saveLocked() == nil {
		is.seen[id] = now
	}
}

func (is *instanceStore) saveLocked() error {
	list := make([]instanceRec, 0, len(is.byID))
	for _, r := range is.byID {
		list = append(list, r)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Joined.Before(list[j].Joined) })
	return saveList(is.path, list)
}

func newTenantID() string { return newPhoneID() }
