package system

import (
	"context"
	"errors"
	"os"
	"path/filepath"
)

// Recorder passes through to another System and saves what it returned, in the
// layout Files reads. It is used to capture test fixtures.
type Recorder struct {
	System
	Dir string
}

func (r Recorder) save(name string, data []byte) error {
	path := filepath.Join(r.Dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

// Run implements System.
func (r Recorder) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	out, err := r.System.Run(ctx, name, args...)
	var failed *CommandError
	if err != nil && !errors.As(err, &failed) {
		return out, err
	}
	key := "cmd/" + Key(name, args...)
	saveErr := r.save(key+".out", out)
	if failed != nil {
		saveErr = errors.Join(saveErr, r.save(key+".err", []byte(failed.Stderr)))
	}
	return out, errors.Join(err, saveErr)
}

// ReadFile implements System.
func (r Recorder) ReadFile(path string) ([]byte, error) {
	data, err := r.System.ReadFile(path)
	if err != nil {
		return data, err
	}
	return data, r.save("root"+filepath.Clean(path), data)
}
