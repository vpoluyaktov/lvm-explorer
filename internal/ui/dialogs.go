package ui

import "github.com/unxed/vtui"

var helpText = []string{
	"The storage stack: disks, partitions, RAID, LUKS, LVM,",
	"filesystems and mounts.",
	"",
	"Keys:",
	"  Up/Down      select, or scroll",
	"  Left/Right   close or open a branch",
	"  Enter        open or close; on ^ go to the full entry",
	"  Tab          tree, details, warnings",
	"  Enter        on a warning: go to the device",
	"  F2, F3       extend, reduce the selected volume (root)",
	"  F4, F6       create a volume, take a snapshot (root)",
	"  F8           remove (root)",
	"  F5           reload, including drive health",
	"  F7           all changes for the selected item (root)",
	"  F9, Alt+key  menu",
	"  F10, Ctrl+C  quit",
	"",
	"In the tree:",
	"  !            has a warning",
	"  ^            shown in full above (RAID, volume group)",
	"  sudo         needs root to measure",
	"",
	"Bars: green, yellow (80%) and red (95%) show space that can",
	"run out. Cyan shows space that is allocated or partitioned.",
	"",
	"Changing volumes (root only):",
	"  A dimmed key does not apply to the selected item. The",
	"  exact commands are shown first. Removing and shrinking ask",
	"  you to type the volume name. Unsafe changes are refused.",
	"",
	"Without sudo the program only reads what any user may: volume",
	"group free space, pool and snapshot usage and drive health",
	"need root.",
}

func (a *app) updateMenu() {
	item := func(text, shortcut string, action func()) vtui.MenuItem {
		return vtui.MenuItem{Text: text, Shortcut: shortcut, OnClick: a.safe(action)}
	}
	a.menu.Items = []vtui.MenuBarItem{
		{Label: "&File", SubItems: []vtui.MenuItem{item("E&xit", "F10", a.requestQuit)}},
		{Label: "&View", SubItems: []vtui.MenuItem{
			item("&Reload", "F5", a.reload),
			item("&Next pane", "Tab", a.frame.switchPane),
		}},
		{Label: volumeMenu, SubItems: a.actionItems()},
		{Label: "&Help", SubItems: []vtui.MenuItem{
			item("&Keys", "F1", a.showHelp),
			item("&About", "", a.showAbout),
		}},
	}
}

func (a *app) showHelp() {
	push(vtui.NewHelpView(vtui.GlobalHelpEngine, "Contents"))
}

// showText opens a dialog with scrollable, wrapped text and returns its pane.
func (a *app) showText(title string, doc document) *textPane {
	width := min(a.frame.width-4, 74)
	height := min(a.frame.height-4, 18)
	dlg := vtui.NewCenteredDialog(width, height, " "+title+" ")
	dlg.ShowClose = true
	pane := newTextPane(dialogColor)
	pane.SetPosition(dlg.X1+2, dlg.Y1+1, dlg.X2-2, dlg.Y2-3)
	pane.setDocument(doc, false)
	closeButton := vtui.NewButton(dlg.X1+(width-9)/2, dlg.Y2-1, "&Close")
	closeButton.OnClick = a.safe(func() { dlg.SetExitCode(0) })
	dlg.AddItem(pane)
	dlg.AddItem(closeButton)
	push(dlg)
	return pane
}

func dialogColor(s lineStyle) uint64 {
	base := vtui.Palette[vtui.ColDialogText]
	on := func(rgb uint32) uint64 { return vtui.SetRGBBoth(0, rgb, vtui.GetRGBBack(base)) }
	switch s {
	case styleOK:
		return on(0x006000)
	case styleError:
		return on(0xAA0000)
	}
	return base
}

func (a *app) showAbout() {
	var d document
	d.add(styleText, 0, "lvm-explorer %s", a.opts.Version)
	mode, _ := a.mode()
	d.add(styleText, 0, "Mode: %s", mode)
	if a.opts.Demo {
		d.add(styleText, 0, "All data is made up.")
	}
	a.showText("About", d)
}

func (a *app) message(title, text string) {
	vtui.ShowMessage(" "+title+" ", escapeHotkey(text), []string{"&Ok"})
	vtui.FrameManager.Redraw()
}

// push opens a frame and asks for a redraw: vtui does not draw one that is
// opened from outside input handling or a task until something else happens.
func push(f vtui.Frame) {
	vtui.FrameManager.Push(f)
	vtui.FrameManager.Redraw()
}
