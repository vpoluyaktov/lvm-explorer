package system

import (
	"errors"
	"os"
	"strings"
	"testing"
	"testing/fstest"
)

func TestHostRun(t *testing.T) {
	h := Host{}
	out, err := h.Run(t.Context(), "echo", "a b", "$HOME", ";")
	if err != nil || string(out) != "a b $HOME ;\n" {
		t.Fatalf("arguments must arrive untouched: %q, %v", out, err)
	}
	var failed *CommandError
	if _, err := h.Run(t.Context(), "cat", "/nonexistent"); !errors.As(err, &failed) || !strings.Contains(err.Error(), "No such file") {
		t.Fatalf("error = %v", err)
	}
	if _, err := h.Run(t.Context(), "no-such-tool-here"); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("error = %v", err)
	}
}

func TestHostChange(t *testing.T) {
	// A change runs in its own session, so a hangup does not reach it.
	out, err := Host{}.Change([]string{"cat", "/proc/self/stat"})
	if err != nil {
		t.Fatal(err)
	}
	f := strings.Fields(out)
	if len(f) < 6 || f[0] != f[5] {
		t.Fatalf("not a session leader: %q", out)
	}
	if out, err := (Host{}).Change([]string{"cat", "/nonexistent"}); err == nil || !strings.Contains(out, "No such file") {
		t.Fatalf("out %q, error %v", out, err)
	}
	if _, err := (Host{}).Change(nil); err == nil {
		t.Fatal("no command must fail")
	}
}

func TestRecordAndReplay(t *testing.T) {
	dir := t.TempDir()
	r := Recorder{System: Host{}, Dir: dir}
	if _, err := r.Run(t.Context(), "echo", "hello"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Run(t.Context(), "cat", "/nonexistent"); err == nil {
		t.Fatal("the failure must be passed on")
	}
	if _, err := r.ReadFile("/proc/sys/kernel/ostype"); err != nil {
		t.Fatal(err)
	}
	replay := Files{FS: os.DirFS(dir)}
	if out, err := replay.Run(t.Context(), "echo"); err != nil || string(out) != "hello\n" {
		t.Fatalf("%q, %v", out, err)
	}
	var failed *CommandError
	if _, err := replay.Run(t.Context(), "cat"); !errors.As(err, &failed) {
		t.Fatalf("error = %v", err)
	}
	if data, err := replay.ReadFile("/proc/sys/kernel/ostype"); err != nil || string(data) != "Linux\n" {
		t.Fatalf("%q, %v", data, err)
	}
	if _, err := (Files{FS: fstest.MapFS{}}).Run(t.Context(), "lvs"); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("error = %v", err)
	}
}
