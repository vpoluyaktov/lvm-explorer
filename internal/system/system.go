// Package system is the only way the program reaches the machine: it runs
// commands with an argument vector, never through a shell, and reads files.
package system

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// System runs tools and reads kernel files.
type System interface {
	// Run returns standard output. On failure it returns what was printed
	// together with a *CommandError.
	Run(ctx context.Context, name string, args ...string) ([]byte, error)
	// ReadFile reads an absolute path.
	ReadFile(path string) ([]byte, error)
}

// ErrNotInstalled reports a tool that is not on the machine.
var ErrNotInstalled = errors.New("not installed")

// CommandError is a command that ran and failed.
type CommandError struct {
	Argv   []string
	Code   int
	Stderr string
	Err    error
}

func (e *CommandError) Error() string {
	msg := strings.TrimSpace(e.Stderr)
	if msg == "" {
		msg = e.Err.Error()
	}
	return fmt.Sprintf("%s: %s", e.Argv[0], msg)
}

func (e *CommandError) Unwrap() error { return e.Err }

// Host is the machine the program runs on.
type Host struct{}

// sbin holds the storage tools; it is often missing from a user's PATH.
var sbin = []string{"/usr/sbin", "/sbin", "/usr/local/sbin", "/usr/bin", "/bin"}

func find(name string) (string, error) {
	// Root must not pick up a tool from a directory in the caller's PATH.
	for _, dir := range sbin {
		path := filepath.Join(dir, name)
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
			return path, nil
		}
	}
	if os.Geteuid() != 0 {
		if path, err := exec.LookPath(name); err == nil {
			return path, nil
		}
	}
	return "", fmt.Errorf("%s: %w", name, ErrNotInstalled)
}

// Run implements System.
func (Host) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	path, err := find(name)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, path, args...) //nolint:gosec // fixed tool names, no shell
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LVM_SUPPRESS_FD_WARNINGS=1")
	cmd.WaitDelay = 2 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		code := -1
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			code = exit.ExitCode()
		}
		return stdout.Bytes(), &CommandError{Argv: append([]string{name}, args...), Code: code, Stderr: stderr.String(), Err: err}
	}
	return stdout.Bytes(), nil
}

// ReadFile implements System.
func (Host) ReadFile(path string) ([]byte, error) { return os.ReadFile(path) } //nolint:gosec // fixed kernel paths

// Files replays captured output from a directory tree. Command output is in
// cmd/<name>.out, optionally cmd/<name>.err and cmd/<name>.code; files keep
// their path under root/.
type Files struct{ FS fs.FS }

// Key names the capture of a command.
func Key(name string, args ...string) string {
	if name == "smartctl" && len(args) > 0 {
		return name + "-" + filepath.Base(args[len(args)-1])
	}
	return name
}

// Run implements System.
func (f Files) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	key := "cmd/" + Key(name, args...)
	out, err := fs.ReadFile(f.FS, key+".out")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s: %w", name, ErrNotInstalled)
	}
	if err != nil {
		return nil, err
	}
	if msg, err := fs.ReadFile(f.FS, key+".err"); err == nil {
		return out, &CommandError{Argv: append([]string{name}, args...), Code: 5, Stderr: string(msg), Err: errors.New("exit status")}
	}
	return out, nil
}

// ReadFile implements System.
func (f Files) ReadFile(path string) ([]byte, error) {
	return fs.ReadFile(f.FS, "root/"+strings.TrimPrefix(filepath.Clean(path), "/"))
}
