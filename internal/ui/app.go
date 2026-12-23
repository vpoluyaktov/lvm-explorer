package ui

import (
	"context"
	"sync"
	"time"

	"github.com/unxed/vtui"

	"github.com/vpoluyaktov/lvm-explorer/internal/model"
)

const collectTimeout = 30 * time.Second

// app is the UI state. All fields are owned by the UI goroutine.
type app struct {
	ctx  context.Context
	opts Options
	wg   sync.WaitGroup

	changes sync.WaitGroup // commands that modify storage
	busy    string         // the change in flight

	frame *mainFrame
	menu  *vtui.MenuBar
	g     glyphs
	fatal error

	snap       *model.Snapshot
	collectErr error
	loading    bool
	again      bool
	forget     bool
	shown      string // row key the details belong to
}

func newApp(ctx context.Context, opts Options) *app {
	a := &app{ctx: ctx, opts: opts, g: blockGlyphs}
	if opts.ASCII {
		a.g = asciiGlyphs
	}
	return a
}

func (a *app) start() {
	a.refresh()
	if a.opts.refreshEvery <= 0 {
		return
	}
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		defer a.guardWorker()
		ticker := time.NewTicker(a.opts.refreshEvery)
		defer ticker.Stop()
		for {
			select {
			case <-a.ctx.Done():
				return
			case <-ticker.C:
				vtui.FrameManager.PostTask(a.safe(a.refresh))
			}
		}
	}()
}

// reload is a refresh the user asked for: cached drive health is read again.
func (a *app) reload() {
	a.forget = true
	a.refresh()
}

// refresh collects off the UI goroutine and applies the result on it. A
// request made while collecting runs once more afterwards.
func (a *app) refresh() {
	if a.loading {
		a.again = true
		return
	}
	a.loading = true
	forget := a.forget
	a.forget = false
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		defer a.guardWorker()
		ctx, cancel := context.WithTimeout(a.ctx, collectTimeout)
		defer cancel()
		if forget {
			a.opts.Source.Forget()
		}
		snap, err := a.opts.Source.Collect(ctx)
		vtui.FrameManager.PostTask(a.safe(func() { a.collected(snap, err) }))
	}()
}

func (a *app) collected(snap *model.Snapshot, err error) {
	a.loading = false
	a.collectErr = err
	if err == nil && snap != nil {
		first := a.snap == nil
		a.snap = snap
		a.frame.tree.setSnapshot(snap)
		a.frame.notices.set(snap.Problems)
		a.frame.layout()
		// Start at the most urgent problem.
		if first && len(snap.Problems) > 0 && snap.Problems[0].Severity > model.Info {
			a.frame.tree.reveal(snap.Problems[0].NodeID)
		}
	}
	a.showDetails(true)
	a.updateMenu()
	if a.again {
		a.again = false
		a.refresh()
	}
}

// selectedNode is the node under the tree cursor, or nil.
func (a *app) selectedNode() *model.Node {
	if a.snap == nil {
		return nil
	}
	return a.snap.Nodes[a.frame.tree.selected().id]
}

// syncSelection updates the details after input moved the cursor.
func (a *app) syncSelection() {
	if a.frame.tree.selected().key != a.shown {
		a.showDetails(false)
		a.updateMenu()
	}
}

func (a *app) showDetails(keepScroll bool) {
	key := a.frame.tree.selected().key
	keepScroll = keepScroll && key == a.shown
	a.shown = key
	d := describer{snap: a.snap, g: a.g, width: a.frame.details.X2 - a.frame.details.X1 - 1}
	switch n := a.selectedNode(); {
	case n != nil:
		d.node(n)
	case a.collectErr != nil:
		d.add(styleError, 0, "Cannot read the storage: %v", a.collectErr)
	case a.snap == nil:
		d.add(styleText, 0, "Loading...")
	default:
		d.add(styleText, 0, "No block devices found.")
	}
	a.frame.details.setDocument(d.document, keepScroll)
}

// jump selects a node and puts the focus on the tree.
func (a *app) jump(id string) {
	a.frame.tree.reveal(id)
	a.frame.focus = focusTree
	a.syncSelection()
}
