package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/w4jnl/flok/internal/feed"
	"github.com/w4jnl/flok/internal/ui"
)

func TestSavePictures(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "pictures")
	pic := func(name, mime string) ui.LogPicture {
		return ui.LogPicture{Name: name, Picture: feed.Picture{Mime: mime, Data: []byte(name)}}
	}
	save := func(now time.Time, pics ...ui.LogPicture) []string {
		t.Helper()
		paths, err := savePictures(dir, pics, now)
		if err != nil {
			t.Fatal(err)
		}
		return paths
	}
	now := time.Now()
	paths := save(now, pic("home.png", "image/png"), pic("Home.PNG", "image/jpeg"), pic("home.jpeg", "image/jpeg"),
		pic("../../evil.command", "image/png"), pic(".png", "image/gif"), pic(strings.Repeat("é", 300)+".png", "image/png"))
	var names []string
	for _, p := range paths {
		if filepath.Dir(p) != filepath.Dir(paths[0]) || filepath.Dir(filepath.Dir(p)) != dir {
			t.Errorf("outside its directory: %s", p)
		}
		if st, err := os.Stat(p); err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", p, st, err)
		}
		names = append(names, filepath.Base(p))
	}
	want := "home.png|Home.jpg|home 2.jpg|-..-evil.png|picture.gif|" + strings.Repeat("é", 60) + ".png"
	if got := strings.Join(names, "|"); got != want {
		t.Errorf("names\n got %s\nwant %s", got, want)
	}
	if _, err := savePictures(dir, []ui.LogPicture{pic("a.html", "text/html")}, now); err == nil {
		t.Error("something that is no picture was written")
	}
	// the copies stay while a viewer may have them open, then go
	save(now.Add(time.Hour), pic("b.png", "image/png"))
	if _, err := os.Stat(paths[0]); err != nil {
		t.Errorf("gone after an hour: %v", err)
	}
	save(now.Add(25*time.Hour), pic("c.png", "image/png"))
	if _, err := os.Stat(paths[0]); !os.IsNotExist(err) {
		t.Errorf("still there after a day: %v", err)
	}
}
