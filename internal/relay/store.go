package relay

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// The relay's state is a handful of JSON lists in its data dir (devices, phones, tenants,
// instances), each read once at the start and written whole on a change.

// loadList reads the JSON list file name in dir into v and returns its path for saveList; a
// missing file is an empty list, no dir means in memory only (path "").
func loadList(dir, name string, v any) (string, error) {
	if dir == "" {
		return "", nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return path, nil
	}
	if err != nil {
		return "", err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return "", errors.New(path + ": " + err.Error())
	}
	return path, nil
}

// saveList writes a JSON list file (0600): a temp file, flushed to the disk before it takes the
// name. Without the flush a power cut can leave an empty file under the name, and the relay
// refuses to start on that. No path means in memory only.
func saveList(path string, v any) error {
	if path == "" {
		return nil
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if d, err := os.Open(filepath.Dir(path)); err == nil { // the rename itself; not every filesystem takes it
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}
