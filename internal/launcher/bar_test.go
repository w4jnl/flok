package launcher

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
)

// TestMain lets a copy of this test binary named flok-bar stand in for the bar: it holds the lock.
func TestMain(m *testing.M) {
	if path := os.Getenv("FLOK_TEST_BAR_LOCK"); path != "" {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
		if err != nil || syscall.Flock(int(f.Fd()), syscall.LOCK_EX) != nil {
			os.Exit(1)
		}
		_, _ = os.Stdout.WriteString("held\n")
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestStopBarSignalsOnlyTheBar(t *testing.T) {
	t.Setenv("FLOK_STATE", t.TempDir())
	other := exec.Command("sleep", "60") // took over the pid of a bar that died
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	gone := make(chan struct{})
	go func() { _ = other.Wait(); close(gone) }()
	defer func() { _ = other.Process.Kill(); <-gone }()
	stale := []byte(strconv.Itoa(other.Process.Pid))
	alive := func() {
		t.Helper()
		select {
		case <-gone:
			t.Fatal("a process that is not flok-bar was ended")
		case <-time.After(100 * time.Millisecond):
		}
	}

	_ = os.WriteFile(barPIDFile(), stale, 0o644)
	if pid, running := BarRunning(); running || pid != 0 {
		t.Fatalf("a stale pid counts as a bar: %d %v", pid, running)
	}
	StopBar()
	alive()

	bar := startTestBar(t)
	_ = os.WriteFile(barPIDFile(), stale, 0o644) // a bar runs, the file still names the other
	if pid, running := BarRunning(); !running || pid != 0 {
		t.Fatalf("a held lock is a running bar, the pid unknown: %d %v", pid, running)
	}
	StopBar()
	alive()

	_ = os.WriteFile(barPIDFile(), []byte(strconv.Itoa(bar.Process.Pid)), 0o644)
	if pid, running := BarRunning(); !running || pid != bar.Process.Pid {
		t.Fatalf("the bar: %d %v", pid, running)
	}
	StopBar()
	if _, running := BarRunning(); running {
		t.Fatal("the bar still runs after StopBar")
	}
	_ = bar.Wait()
}

func startTestBar(t *testing.T) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.Open(exe)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	path := filepath.Join(t.TempDir(), "flok-bar")
	dst, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(dst, src); err != nil {
		t.Fatal(err)
	}
	_ = dst.Close()
	bar := exec.Command(path)
	bar.Env = append(os.Environ(), "FLOK_TEST_BAR_LOCK="+barLockFile())
	out, _ := bar.StdoutPipe()
	if err := bar.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = bar.Process.Kill() })
	if _, err := io.ReadFull(out, make([]byte, 5)); err != nil {
		t.Fatalf("the stand-in bar did not take the lock: %v", err)
	}
	return bar
}
