package ui

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/unxed/vtinput"
	"github.com/unxed/vtui"

	"github.com/vpoluyaktov/lvm-explorer/internal/diagnose"
	"github.com/vpoluyaktov/lvm-explorer/internal/manage"
	"github.com/vpoluyaktov/lvm-explorer/internal/model"
)

const (
	volumeMenu      = "Vol&ume"
	readOnlyMessage = "Read-only. Run with sudo to change volumes."
)

var opLabels = map[manage.Op]string{
	manage.Extend: "&Extend...", manage.Create: "&Create volume...", manage.Snapshot: "&Snapshot...",
	manage.Reduce: "Re&duce...", manage.Remove: "&Remove...",
}

// opKeys are the keys that start a change without going through the menu.
var opKeys = map[manage.Op]struct {
	code uint16
	name string
}{
	manage.Extend: {vtinput.VK_F2, "F2"}, manage.Reduce: {vtinput.VK_F3, "F3"},
	manage.Create: {vtinput.VK_F4, "F4"}, manage.Snapshot: {vtinput.VK_F6, "F6"},
	manage.Remove: {vtinput.VK_F8, "F8"},
}

// available reports whether a change can be asked for on the selected node.
func (a *app) available(op manage.Op) bool {
	return a.opts.Runner != nil && a.busy == "" && slices.Contains(manage.Ops(a.selectedNode()), op)
}

var allOps = []manage.Op{manage.Extend, manage.Create, manage.Snapshot, manage.Reduce, manage.Remove}

func (a *app) actionItems() []vtui.MenuItem {
	var items []vtui.MenuItem
	for _, op := range allOps {
		items = append(items, vtui.MenuItem{
			Text: opLabels[op], Shortcut: opKeys[op].name, OnClick: a.safe(func() { a.act(op) }),
			Disabled: !a.available(op),
		})
	}
	return items
}

// canChange explains why nothing can be changed, when that is so.
func (a *app) canChange() bool {
	switch {
	case a.frame.tooSmall():
		// The commands could not be shown in full, so nothing is offered.
	case a.opts.Runner == nil:
		a.message("Read-only", readOnlyMessage)
	case a.busy != "":
		a.message("Busy", "Still running: "+a.busy)
	case len(manage.Ops(a.selectedNode())) == 0:
		a.message("Volume", "Select a volume group, logical volume, thin pool or snapshot.")
	default:
		return true
	}
	return false
}

// openActions drops down the Volume menu.
func (a *app) openActions() {
	if !a.canChange() {
		return
	}
	a.updateMenu()
	i := slices.IndexFunc(a.menu.Items, func(m vtui.MenuBarItem) bool { return m.Label == volumeMenu })
	a.menu.Active = true
	a.menu.ActivateSubMenu(i)
}

// act asks for what the change needs, unless it can be refused right away.
func (a *app) act(op manage.Op) {
	if !a.canChange() {
		return
	}
	n := a.selectedNode()
	req := manage.Request{Op: op, Node: n.ID}
	switch _, err := manage.Make(a.snap, req); {
	case errors.Is(err, manage.ErrNeedInput):
		a.form(n, req)
	case err != nil:
		a.refused(err)
	default:
		a.propose(req)
	}
}

func (a *app) refused(err error) {
	a.message("Refused", capital(err.Error())+".")
}

// freeIn is what the volume group of a node has left.
func (a *app) freeIn(n *model.Node) uint64 {
	name := n.Name
	if n.LV != nil {
		name = n.LV.VG
	}
	if vg := a.snap.Nodes["vg:"+name]; vg != nil && vg.VG != nil {
		return vg.VG.Free
	}
	return 0
}

type field struct {
	label, value string
	set          func(string)
}

// form asks for the name, size and filesystem a change needs.
func (a *app) form(n *model.Node, req manage.Request) {
	var fields []field
	name := field{label: "Name:", set: func(s string) { req.Name = s }}
	size := field{label: "Size (500M, 2G, 50%FREE):", set: func(s string) { req.Size = s }}
	title, filesystems := "", []string(nil)
	switch req.Op {
	case manage.Extend:
		title, size.label = "Extend "+n.Name, "Add (500M, 2G, 50%FREE):"
		fields = []field{size}
	case manage.Reduce:
		title, size.label = "Reduce "+n.Name, "New size (500M, 2G):"
		fields = []field{size}
	case manage.Create:
		title = "Create volume in " + n.Name
		if n.Kind == model.KindThinPool {
			size.label = "Virtual size (500M, 2G):"
		}
		fields = []field{name, size}
		filesystems = []string{"none", "ext4", "xfs"}
	case manage.Snapshot:
		title, name.value = "Snapshot "+n.Name, n.Name+"-snap"
		fields = []field{name}
		if n.Kind != model.KindThinLV {
			// A tenth of the origin is a usual start, if the group has it.
			size.value = diagnose.Size(min(max(n.Size/10, 256<<20), max(a.freeIn(n), 4<<20)))
			fields = append(fields, size)
		}
	}

	info := "Size now " + diagnose.Size(n.Size) + ", " + diagnose.Size(a.freeIn(n)) + " free in the group."
	height := 5 + 2*len(fields)
	if filesystems != nil {
		height += 2
	}
	width := min(a.frame.width-4, 60)
	dlg := vtui.NewCenteredDialog(width, height, " "+escapeHotkey(title)+" ")
	dlg.ShowClose = true
	y := dlg.Y1 + 1
	dlg.AddItem(vtui.NewText(dlg.X1+3, y, vtui.TruncateString(info, width-6, "…"), vtui.Palette[vtui.ColDialogText]))
	y++
	edits := make([]*vtui.Edit, len(fields))
	for i, f := range fields {
		edits[i] = vtui.NewEdit(dlg.X1+3, y+1, width-6, f.value)
		dlg.AddItem(vtui.NewLabel(dlg.X1+3, y, f.label, edits[i]))
		dlg.AddItem(edits[i])
		y += 2
	}
	var radio *vtui.RadioGroup
	if filesystems != nil {
		radio = vtui.NewRadioGroup(dlg.X1+3, y+1, 3, filesystems)
		radio.Selected = 1
		dlg.AddItem(vtui.NewLabel(dlg.X1+3, y, "Filesystem:", radio))
		dlg.AddItem(radio)
	}
	ok := vtui.NewButton(dlg.X1+width/2-12, dlg.Y2-1, "&Next")
	ok.IsDefault = true
	ok.OnClick = a.safe(func() {
		for i, f := range fields {
			f.set(strings.TrimSpace(edits[i].GetText()))
		}
		if radio != nil && radio.Selected > 0 {
			req.FSType = filesystems[radio.Selected]
		}
		dlg.SetExitCode(1)
		a.propose(req)
	})
	cancel := vtui.NewButton(dlg.X1+width/2+2, dlg.Y2-1, "&Cancel")
	cancel.OnClick = a.safe(func() { dlg.SetExitCode(-1) })
	dlg.AddItem(ok)
	dlg.AddItem(cancel)
	push(dlg)
}

func planDocument(p manage.Plan) document {
	var d document
	d.add(styleText, 0, "These commands will run:")
	for _, argv := range p.Commands {
		d.add(styleHeading, 1, "%s", strings.Join(argv, " "))
	}
	d.add(styleText, 0, "")
	for _, e := range p.Effects {
		d.add(styleText, 0, "%s", e)
	}
	for _, w := range p.Warnings {
		d.add(styleWarning, 0, "%s", w)
	}
	return d
}

// propose shows the commands of a change and waits for confirmation.
func (a *app) propose(req manage.Request) {
	plan, err := manage.Make(a.snap, req)
	if errors.Is(err, manage.ErrNeedInput) {
		err = errors.New("fill in every field")
	}
	if err != nil {
		a.refused(err)
		return
	}
	doc := planDocument(plan)
	width := min(a.frame.width-4, 76)
	extra := 0
	if plan.Confirm != "" {
		extra = 2
	}
	height := min(a.frame.height-2, max(10, len(doc)+extra+6))
	dlg := vtui.NewCenteredDialog(width, height, " "+escapeHotkey(plan.Title)+"? ")
	dlg.ShowClose = true
	// Cancel comes first so that it has the focus: Enter alone changes nothing.
	cancel := vtui.NewButton(dlg.X1+width/2-12, dlg.Y2-1, "&Cancel")
	cancel.OnClick = a.safe(func() { dlg.SetExitCode(-1) })
	// No hot key: a stray letter must not start a change.
	run := vtui.NewButton(dlg.X1+width/2+2, dlg.Y2-1, "Run")
	pane := newTextPane(dialogColor)
	pane.SetPosition(dlg.X1+2, dlg.Y1+1, dlg.X2-2, dlg.Y2-3-extra)
	pane.setDocument(doc, false)

	var edit *vtui.Edit
	if plan.Confirm != "" {
		edit = vtui.NewEdit(dlg.X1+3, dlg.Y2-3, width-6, "")
		dlg.AddItem(vtui.NewLabel(dlg.X1+3, dlg.Y2-4, escapeHotkey("This destroys data. Type "+plan.Confirm+" to confirm:"), edit))
		dlg.AddItem(edit)
	}
	run.OnClick = a.safe(func() {
		typed := ""
		if edit != nil {
			typed = strings.TrimSpace(edit.GetText())
		}
		dlg.SetExitCode(1)
		if a.frame.tooSmall() {
			a.message("Not run", "Enlarge the terminal so that the commands can be read.")
			return
		}
		if typed != plan.Confirm {
			a.message("Not confirmed", "The name did not match. Nothing was done.")
			return
		}
		a.execute(req, plan)
	})
	dlg.AddItem(cancel)
	dlg.AddItem(run)
	dlg.AddItem(pane)
	push(dlg)
}

// execute reads the storage again, and runs the confirmed commands only if the
// same request still leads to the same ones. It stops at the first failure.
func (a *app) execute(req manage.Request, confirmed manage.Plan) {
	if a.busy != "" || a.opts.Runner == nil {
		return
	}
	a.busy = strings.ToLower(confirmed.Title[:1]) + confirmed.Title[1:]
	a.updateMenu()
	a.changes.Add(1)
	go func() {
		defer a.changes.Done()
		defer a.guardWorker()
		doc, failed := a.apply(req, confirmed)
		vtui.FrameManager.PostTask(a.safe(func() {
			a.busy = ""
			a.updateMenu()
			title := "Done"
			if failed {
				title = "Failed"
			}
			a.showText(title+": "+confirmed.Title, doc)
			a.reload()
		}))
	}()
}

// apply runs off the UI goroutine and reports what happened.
func (a *app) apply(req manage.Request, confirmed manage.Plan) (doc document, failed bool) {
	ctx, cancel := context.WithTimeout(a.ctx, collectTimeout)
	defer cancel()
	snap, err := a.opts.Source.Collect(ctx)
	if err != nil {
		doc.add(styleError, 0, "Nothing was run: the storage could not be read again: %v", err)
		return doc, true
	}
	now, err := manage.Make(snap, req)
	if err != nil || !now.Equal(confirmed) {
		reason := "it would now do something different"
		if err != nil {
			reason = err.Error()
		}
		doc.add(styleError, 0, "Nothing was run: the storage changed since you confirmed, and %s.", reason)
		return doc, true
	}
	for i, argv := range confirmed.Commands {
		doc.add(styleHeading, 0, "%s", strings.Join(argv, " "))
		output, err := a.opts.Runner.Change(argv)
		for _, l := range strings.Split(output, "\n") {
			if l != "" {
				doc.add(styleText, 1, "%s", l)
			}
		}
		if err != nil {
			if output == "" {
				doc.add(styleError, 1, "%v", err)
			}
			doc.add(styleError, 0, "The command failed.")
			for _, rest := range confirmed.Commands[i+1:] {
				doc.add(styleWarning, 0, "Not run: %s", strings.Join(rest, " "))
			}
			return doc, true
		}
	}
	doc.add(styleOK, 0, "Finished without errors.")
	return doc, false
}
