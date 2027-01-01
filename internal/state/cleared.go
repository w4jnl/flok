package state

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Cleared is the session a /clear left behind: the agent goes on in a new file, and the log of
// the pane goes on across it.
type Cleared struct {
	Transcript string    `json:"transcript"`
	At         time.Time `json:"at"`
}

func (s *Store) clearedDir() string { return filepath.Join(s.Dir, "cleared") }

// clearedPath is by the new session's file name, which is its id.
func (s *Store) clearedPath(transcript string) string {
	return filepath.Join(s.clearedDir(), strings.TrimSuffix(filepath.Base(transcript), filepath.Ext(transcript))+".json")
}

// SetCleared notes that the session in next followed the one in prev, and forgets the notes
// about sessions whose file is gone. It is the hook's: one small write, on a /clear alone.
func (s *Store) SetCleared(next, prev string, now time.Time) error {
	if err := os.MkdirAll(s.clearedDir(), 0o700); err != nil {
		return err
	}
	old, _ := filepath.Glob(filepath.Join(s.clearedDir(), "*.json"))
	for _, p := range old {
		var c Cleared
		if data, err := os.ReadFile(p); err == nil && json.Unmarshal(data, &c) == nil {
			if _, err := os.Stat(c.Transcript); os.IsNotExist(err) {
				_ = os.Remove(p)
			}
		}
	}
	return writeJSON(s.clearedPath(next), Cleared{Transcript: prev, At: now})
}

// Cleared returns the session before the one in transcript, when a /clear ended it and its file
// is still there.
func (s *Store) Cleared(transcript string) (Cleared, bool) {
	var c Cleared
	data, err := os.ReadFile(s.clearedPath(transcript))
	if err != nil || json.Unmarshal(data, &c) != nil || c.Transcript == "" || c.Transcript == transcript {
		return Cleared{}, false
	}
	if _, err := os.Stat(c.Transcript); err != nil {
		return Cleared{}, false
	}
	return c, true
}
