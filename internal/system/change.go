package system

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

// Change runs a command that modifies storage and returns everything it
// printed. It is never cancelled or timed out, and it runs in its own session:
// a resize must not be killed half way because an SSH connection dropped.
func (Host) Change(argv []string) (string, error) {
	if len(argv) == 0 {
		return "", errors.New("no command")
	}
	path, err := find(argv[0])
	if err != nil {
		return "", err
	}
	cmd := exec.Command(path, argv[1:]...) //nolint:gosec,noctx // built by manage from checked names; must not be cancelled
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LVM_SUPPRESS_FD_WARNINGS=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	// A file, not a pipe: the command must not die of SIGPIPE if this program
	// ends before it does.
	out, err := os.CreateTemp("", "lvm-explorer-*.log")
	if err != nil {
		return "", err
	}
	defer func() {
		// The log has been read; a leftover in the temporary directory is harmless.
		_ = out.Close()
		_ = os.Remove(out.Name())
	}()
	cmd.Stdout, cmd.Stderr = out, out
	err = cmd.Run()
	printed, readErr := os.ReadFile(out.Name())
	if readErr != nil {
		err = errors.Join(err, readErr)
	}
	text := strings.TrimSpace(string(printed))
	if err != nil {
		var exit *exec.ExitError
		code := -1
		if errors.As(err, &exit) {
			code = exit.ExitCode()
		}
		return text, &CommandError{Argv: argv, Code: code, Stderr: text, Err: err}
	}
	return text, nil
}
