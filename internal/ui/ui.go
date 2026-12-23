// Package ui is the vtui front end of lvm-explorer.
package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime/debug"
	"time"

	"github.com/unxed/vtinput"
	"github.com/unxed/vtui"
	"golang.org/x/term"

	"github.com/vpoluyaktov/lvm-explorer/internal/explain"
	"github.com/vpoluyaktov/lvm-explorer/internal/model"
)

// Source collects the storage stack.
type Source interface {
	Collect(ctx context.Context) (*model.Snapshot, error)
	Forget() // drop cached data before an explicit reload
}

// Runner carries out changes to storage.
type Runner interface {
	Change(argv []string) (output string, err error)
}

// Options configures Run.
type Options struct {
	Source    Source
	Runner    Runner            // nil: read-only
	Explainer explain.Explainer // nil: no AI menu item
	Root      bool              // running as root: read-write
	Demo      bool              // simulated data, shown as such
	ASCII     bool              // draw bars with ASCII only
	Version   string

	refreshEvery time.Duration // 0: no periodic refresh
}

// Run shows the UI until the user quits or ctx is cancelled. The terminal is
// restored before it returns.
func Run(ctx context.Context, opts Options) (err error) {
	if opts.Source == nil {
		return errors.New("ui: nothing to read the storage with")
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		return errors.New("ui: standard input and output must be a terminal")
	}
	opts.refreshEvery = 5 * time.Second

	cleanup, crashErr := setupVTUI()
	defer cleanup()
	if crashErr != nil {
		// Shown once the terminal is restored as well as before it is taken.
		defer func() { err = errors.Join(err, crashErr) }()
	}

	restore, err := vtui.PrepareTerminal()
	if err != nil {
		return fmt.Errorf("ui: prepare terminal: %w", err)
	}
	defer restore()

	width, height, err := vtui.GetTerminalSize()
	if err != nil || width <= 0 || height <= 0 {
		width, height = 80, 24
	}
	scr := vtui.NewScreenBuf()
	scr.AllocBuf(width, height)
	vtui.FrameManager.Init(scr)

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	a := newApp(ctx, opts)
	defer func() {
		cancel()
		// A change in flight is waited for however long it takes.
		a.changes.Wait()
		a.waitWorkers(time.Second)
		if a.fatal != nil {
			err = a.fatal
		}
	}()
	a.mount(width, height)

	// Told after the terminal is restored what is still being waited for.
	defer func() {
		if a.busy != "" {
			err = errors.Join(err, fmt.Errorf("quit while running: %s (it was allowed to finish)", a.busy))
		}
	}()
	stop := context.AfterFunc(ctx, func() {
		vtui.FrameManager.PostTask(a.quit)
	})
	defer stop()

	a.start()
	vtui.FrameManager.Run(vtinput.NewReader(os.Stdin, false))
	return nil
}

// waitWorkers gives background goroutines a bounded time to stop: a hung
// command must not stop the program from exiting.
func (a *app) waitWorkers(limit time.Duration) {
	done := make(chan struct{})
	go func() {
		a.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(limit):
	}
}

func (a *app) quit() { vtui.FrameManager.Shutdown() }

// requestQuit is quitting by key or menu, which waits for a running change.
func (a *app) requestQuit() {
	if a.busy != "" {
		a.message("Busy", "Still running: "+a.busy+". Quit when it has finished.")
		return
	}
	a.quit()
}

// fail records the first fatal error and stops the UI.
func (a *app) fail(err error) {
	if a.fatal == nil {
		a.fatal = err
	}
	a.quit()
}

// guard turns a panic in UI code into an error returned by Run, after the
// terminal is restored. It must be deferred directly.
func (a *app) guard() {
	if r := recover(); r != nil {
		a.fail(fmt.Errorf("ui: panic: %v\n%s", r, debug.Stack()))
	}
}

// guardWorker forwards a panic of a background goroutine to the UI goroutine.
func (a *app) guardWorker() {
	if r := recover(); r != nil {
		err := fmt.Errorf("ui: panic: %v\n%s", r, debug.Stack())
		vtui.FrameManager.PostTask(func() { a.fail(err) })
	}
}

func (a *app) safe(f func()) func() {
	return func() {
		defer a.guard()
		f()
	}
}
