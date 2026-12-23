// Package demo is the made-up machine behind --demo. Its data was captured from
// the test VM and renamed by test/vm/anonymize.py.
package demo

import (
	"embed"
	"io/fs"

	"github.com/vpoluyaktov/lvm-explorer/internal/system"
)

//go:embed data
var data embed.FS

// System answers as the demo machine does to root, or to a regular user.
func System(root bool) system.Files {
	dir := "data/user"
	if root {
		dir = "data/root"
	}
	sub, err := fs.Sub(data, dir)
	if err != nil {
		panic(err) // the directory is embedded in this binary
	}
	return system.Files{FS: sub}
}

// Runner pretends to make changes. The demo data stays as it is.
type Runner struct{}

// Change runs nothing.
func (Runner) Change([]string) (string, error) {
	return "Demo: nothing was run, and the data does not change.", nil
}
