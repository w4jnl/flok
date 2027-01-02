package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode"

	"github.com/w4jnl/flok/internal/config"
	"github.com/w4jnl/flok/internal/ui"
)

// keepPictures is how long the copies made for the viewer stay: it reads them again while its
// window is open, so they cannot go when it starts.
const keepPictures = 24 * time.Hour

// showPictures opens the pictures together, in Preview on a Mac and in the desktop's own viewer
// elsewhere. They are copies: nothing done in the viewer reaches the agent's files.
func showPictures(ctx context.Context, pics []ui.LogPicture) error {
	if runtime.GOOS != "darwin" && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return errors.New("no desktop here to show a picture on")
	}
	paths, err := savePictures(filepath.Join(config.StateDir(), "pictures"), pics, time.Now())
	if err != nil {
		return err
	}
	if runtime.GOOS == "darwin" {
		return runViewer(ctx, "open", append([]string{"-a", "Preview"}, paths...)...)
	}
	for _, p := range paths { // it takes one file
		if err := runViewer(ctx, "xdg-open", p); err != nil {
			return err
		}
	}
	return nil
}

func runViewer(ctx context.Context, name string, args ...string) error {
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err == nil {
		return nil
	}
	if s := strings.TrimSpace(string(out)); s != "" {
		return fmt.Errorf("%s: %s", name, s)
	}
	return fmt.Errorf("%s: %w", name, err)
}

// pictureExt by what the data is. A name comes from the agent's machine and decides nothing about
// how a file is opened.
var pictureExt = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp", "image/heic": ".heic"}

// savePictures writes them under their own names into a new directory in dir, and drops the
// directories of earlier times.
func savePictures(dir string, pics []ui.LogPicture, now time.Time) ([]string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if old, err := os.ReadDir(dir); err == nil {
		for _, e := range old {
			if info, err := e.Info(); err == nil && e.IsDir() && now.Sub(info.ModTime()) > keepPictures {
				_ = os.RemoveAll(filepath.Join(dir, e.Name()))
			}
		}
	}
	to, err := os.MkdirTemp(dir, now.Format("20060102-150405-"))
	if err != nil {
		return nil, err
	}
	var paths []string
	used := map[string]bool{}
	for _, p := range pics {
		ext, ok := pictureExt[p.Mime]
		if !ok {
			return nil, fmt.Errorf("a picture of a kind flok does not open (%s)", ui.Plain(p.Mime))
		}
		base := pictureName(p.Name)
		name := base + ext
		for i := 2; used[strings.ToLower(name)]; i++ {
			name = fmt.Sprintf("%s %d%s", base, i, ext)
		}
		used[strings.ToLower(name)] = true
		path := filepath.Join(to, name)
		if err := os.WriteFile(path, p.Data, 0o600); err != nil {
			return nil, err
		}
		paths = append(paths, path)
	}
	return paths, nil
}

// pictureName is a name without its extension, safe as a file's.
func pictureName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == ':' || unicode.IsControl(r) {
			return '-'
		}
		return r
	}, strings.ToValidUTF8(name, "-"))
	name = strings.TrimLeft(strings.TrimSuffix(name, filepath.Ext(name)), ". ")
	if r := []rune(name); len(r) > 60 {
		name = string(r[:60])
	}
	if name == "" {
		return "picture"
	}
	return name
}
