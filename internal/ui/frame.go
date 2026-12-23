package ui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/unxed/vtinput"
	"github.com/unxed/vtui"

	"github.com/vpoluyaktov/lvm-explorer/internal/manage"
	"github.com/vpoluyaktov/lvm-explorer/internal/model"
)

const (
	minWidth  = 60
	minHeight = 16
)

type focus int

const (
	focusTree focus = iota
	focusDetails
	focusNotices
	focusCount
)

func color(s lineStyle) uint64 {
	background := vtui.Palette[vtui.ColTableText]
	on := func(rgb uint32) uint64 { return vtui.SetRGBBoth(0, rgb, vtui.GetRGBBack(background)) }
	switch s {
	case styleHeading:
		return vtui.Palette[vtui.ColTableColumnTitle]
	case styleError:
		return vtui.SetRGBBoth(0, 0xFFFFFF, 0xAA0000)
	case styleWarning:
		return vtui.SetRGBBoth(0, 0x000000, 0xFFCC00)
	case styleOK, styleBarOK:
		return on(0x55FF55)
	case styleUsed:
		return on(0x55FFFF)
	case styleBarWarning:
		return on(0xFFFF55)
	case styleBarCritical:
		return on(0xFF7777)
	case styleDormant:
		return on(0x8899AA)
	case styleMarked:
		return vtui.SetRGBBoth(0, 0xFFFFFF, 0x555555)
	}
	return background
}

// mainFrame is the screen: storage tree and details on top, warnings below.
type mainFrame struct {
	vtui.BaseFrame
	app     *app
	tree    *stackView
	details *textPane
	notices *noticeList
	focus   focus
	width   int
	height  int
	split   int // first column of the right pane
	lower   int // first row of the warnings pane
	capture func(*vtinput.InputEvent) bool
}

func newMainFrame(a *app) *mainFrame {
	return &mainFrame{app: a, tree: newStackView(a.g), details: newTextPane(color), notices: newNoticeList(a.jump)}
}

func (f *mainFrame) tooSmall() bool { return f.width < minWidth || f.height < minHeight }

// ResizeConsole lays out the panes: row 0 menu, row 1 status, last row keys.
func (f *mainFrame) ResizeConsole(w, h int) {
	defer f.app.guard()
	f.width, f.height = w, h
	f.SetPosition(0, 0, w-1, h-1)
	f.layout()
	f.app.showDetails(true)
}

// layout sizes the warnings panel to its content, up to a third of the screen.
func (f *mainFrame) layout() {
	if f.tooSmall() {
		return
	}
	w, h := f.width, f.height
	rows := max(2, min(len(f.notices.items), h*3/10-2))
	f.lower = h - 1 - (rows + 2)
	// The tree needs about 48 columns for names, sizes and bars.
	f.split = max(min(w*60/100, 92), min(48, w-24))
	f.tree.SetPosition(1, 3, f.split-2, f.lower-2)
	f.details.SetPosition(f.split+2, 3, w-2, f.lower-2)
	f.notices.SetPosition(2, f.lower+1, w-2, h-3)
	f.notices.moveTo(f.notices.sel)
}

func (f *mainFrame) box(scr *vtui.ScreenBuf, x1, y1, x2, y2 int, title string, focused bool) {
	p := vtui.NewPainter(scr)
	border, boxType := vtui.Palette[vtui.ColTableBox], vtui.SingleBox
	titleColor := vtui.Palette[vtui.ColTableTitle]
	if focused {
		boxType, titleColor = vtui.DoubleBox, vtui.Palette[vtui.ColTableSelectedText]
	}
	p.Fill(x1, y1, x2, y2, ' ', vtui.Palette[vtui.ColTableText])
	p.DrawBox(x1, y1, x2, y2, border, boxType)
	p.DrawTitle(x1, y1, x2, vtui.TruncateString(" "+title+" ", max(1, x2-x1-3), "..."), titleColor)
}

func (f *mainFrame) Show(scr *vtui.ScreenBuf) {
	defer f.app.guard()
	f.ScreenObject.Show(scr)
	if f.tooSmall() {
		scr.FillRect(0, 0, f.width-1, f.height-1, ' ', color(styleText))
		message := fmt.Sprintf("Terminal too small. Enlarge it to %dx%d, or press F10 to quit.", minWidth, minHeight)
		for i, s := range vtui.WrapText(message, max(1, f.width)) {
			scr.Write(0, i, vtui.StringToCharInfo(s, color(styleWarning)))
		}
		return
	}
	f.statusBar(scr)

	bottom := f.lower - 1
	f.box(scr, 0, 2, f.split-1, bottom, "Storage", f.focus == focusTree)
	f.box(scr, f.split, 2, f.width-1, bottom, "Details", f.focus == focusDetails)
	f.box(scr, 0, f.lower, f.width-1, f.height-2, fmt.Sprintf("Warnings (%d)", len(f.notices.items)), f.focus == focusNotices)

	f.tree.focused = f.focus == focusTree
	f.notices.focused = f.focus == focusNotices
	f.tree.Show(scr)
	f.details.Show(scr)
	f.notices.Show(scr)
	f.app.menu.Show(scr)
}

// statusBar is row 1: the mode first, so that it is never cut off.
func (f *mainFrame) statusBar(scr *vtui.ScreenBuf) {
	mode, style := f.app.mode()
	rest, restStyle := f.app.status()
	scr.FillRect(0, 1, f.width-1, 1, ' ', color(restStyle))
	label := " " + mode + " "
	scr.Write(0, 1, vtui.StringToCharInfo(label, color(style)))
	room := f.width - len(label) - 2
	scr.Write(len(label)+1, 1, vtui.StringToCharInfo(vtui.TruncateString(rest, room, "..."), color(restStyle)))
}

func (a *app) mode() (string, lineStyle) {
	switch {
	case a.opts.Demo:
		return "DEMO: READ-WRITE", styleWarning
	case a.opts.Root && a.opts.Runner != nil:
		return "ROOT: READ-WRITE", styleError
	}
	return "READ-ONLY (run with sudo)", styleWarning
}

func (a *app) status() (string, lineStyle) {
	var parts []string
	style := styleText
	switch s := a.snap; {
	case a.collectErr != nil:
		parts, style = append(parts, "READ FAILED: "+a.collectErr.Error()), styleError
	case s == nil:
		parts = append(parts, "Reading storage...")
	default:
		count := map[model.Severity]int{}
		for _, p := range s.Problems {
			count[p.Severity]++
		}
		warnings := "warnings"
		if count[model.Warning] == 1 {
			warnings = "warning"
		}
		parts = append(parts, fmt.Sprintf("%d critical, %d %s", count[model.Critical], count[model.Warning], warnings))
		parts = append(parts, s.Notes...)
	}
	if a.busy != "" {
		parts, style = append([]string{"RUNNING: " + a.busy}, parts...), styleWarning
	}
	return sanitize(strings.Join(parts, " | ")), style
}

func (f *mainFrame) switchPane()   { f.focus = (f.focus + 1) % focusCount }
func (f *mainFrame) previousPane() { f.focus = (f.focus + focusCount - 1) % focusCount }

func ctrlPressed(e *vtinput.InputEvent) bool {
	return e.ControlKeyState&(vtinput.LeftCtrlPressed|vtinput.RightCtrlPressed) != 0
}

func altPressed(e *vtinput.InputEvent) bool {
	return e.ControlKeyState&(vtinput.LeftAltPressed|vtinput.RightAltPressed) != 0
}

// libraryShortcut reports vtui's built-in global shortcuts that make no sense
// here: close or clone workspace, window list, screen dump to the home directory.
func libraryShortcut(e *vtinput.InputEvent) bool {
	if e.Type == vtinput.MouseEventType {
		return e.ButtonState == vtinput.RightmostButtonPressed && ctrlPressed(e) && altPressed(e)
	}
	if e.Type != vtinput.KeyEventType {
		return false
	}
	if e.VirtualKeyCode == vtinput.VK_F12 {
		return true
	}
	if !ctrlPressed(e) {
		return false
	}
	switch e.VirtualKeyCode {
	case vtinput.VK_W, vtinput.VK_N, vtinput.VK_TAB:
		return true
	case vtinput.VK_P:
		return e.ControlKeyState&vtinput.ShiftPressed != 0
	}
	return false
}

func (f *mainFrame) ProcessKey(e *vtinput.InputEvent) (handled bool) {
	defer f.app.guard()
	if e.Type != vtinput.KeyEventType || !e.KeyDown {
		return false
	}
	if libraryShortcut(e) {
		return true
	}
	if ctrlPressed(e) && e.VirtualKeyCode == vtinput.VK_C {
		f.app.requestQuit()
		return true
	}
	// Leave F9 and Alt+letter to vtui, which opens the menu bar with them.
	if altPressed(e) {
		return false
	}
	switch e.VirtualKeyCode {
	case vtinput.VK_F1:
		f.app.showHelp()
	case vtinput.VK_F5:
		f.app.reload()
	case vtinput.VK_F7:
		f.app.openActions()
	case vtinput.VK_F9:
		return false
	case vtinput.VK_F10:
		f.app.requestQuit()
	case vtinput.VK_TAB:
		if e.ControlKeyState&vtinput.ShiftPressed != 0 {
			f.previousPane()
		} else {
			f.switchPane()
		}
	default:
		for op, key := range opKeys {
			if key.code == e.VirtualKeyCode {
				f.app.act(op)
				return true
			}
		}
		return f.paneKey(e)
	}
	return true
}

func (f *mainFrame) paneKey(e *vtinput.InputEvent) bool {
	if f.tooSmall() {
		return false
	}
	switch f.focus {
	case focusDetails:
		return f.details.ProcessKey(e)
	case focusNotices:
		handled := f.notices.ProcessKey(e)
		f.app.syncSelection()
		return handled
	}
	handled := f.tree.ProcessKey(e)
	f.app.syncSelection()
	return handled
}

func (f *mainFrame) ProcessMouse(e *vtinput.InputEvent) (handled bool) {
	defer f.app.guard()
	if f.tooSmall() {
		return false
	}
	if f.capture != nil {
		f.capture(e)
		if vtui.IsMouseRelease(e) {
			f.capture = nil
		}
		f.app.syncSelection()
		return true
	}
	x, y := int(e.MouseX), int(e.MouseY)
	if y < 2 || y > f.height-2 {
		return false
	}
	press := vtui.IsMousePress(e)
	area, target := focusTree, f.tree.ProcessMouse
	switch {
	case y >= f.lower:
		area, target = focusNotices, f.notices.ProcessMouse
	case x >= f.split:
		area, target = focusDetails, f.details.ProcessMouse
	}
	if press {
		f.focus = area
	}
	handled = target(e)
	if handled && press {
		f.capture = target
	}
	f.app.syncSelection()
	return handled || press
}

func (f *mainFrame) GetType() vtui.FrameType { return vtui.TypeUser }

func (f *mainFrame) HandleCommand(cmd int, _ any) bool {
	if cmd == vtui.CmQuit {
		f.app.requestQuit()
		return true
	}
	return false
}

func (f *mainFrame) HandleBroadcast(int, any) bool { return false }

func (f *mainFrame) Valid(int) bool { return true }

// GetKeyLabels names the keys, and dims the changes that the selected node
// does not allow. A slot is a twelfth of the width, so words are shortened on
// a narrow screen.
func (f *mainFrame) GetKeyLabels() *vtui.KeySet {
	labels := vtui.KeyBarLabels{0: "Help", 4: "Scan", 6: "Act", 8: "Menu", 9: "Quit"}
	words := map[manage.Op]string{
		manage.Extend: "Grow", manage.Reduce: "Shrk", manage.Create: "New",
		manage.Snapshot: "Snap", manage.Remove: "Del",
	}
	if f.width/12 >= 8 {
		words[manage.Extend], words[manage.Reduce] = "Extend", "Reduce"
		words[manage.Create], words[manage.Remove] = "Create", "Remove"
	}
	var disabled vtui.KeyBarDisabled
	for op, key := range opKeys {
		slot := int(key.code - vtinput.VK_F1)
		labels[slot], disabled[slot] = words[op], !f.app.available(op)
	}
	disabled[6] = !slices.ContainsFunc(allOps, f.app.available)
	return &vtui.KeySet{Normal: labels, NormalDisabled: disabled}
}

// mount builds the frames and global bars on an initialised FrameManager.
func (a *app) mount(width, height int) {
	fm := vtui.FrameManager
	a.frame = newMainFrame(a)

	a.menu = vtui.NewMenuBar(nil)
	a.menu.SetOwner(a.frame)
	a.menu.SetPosition(0, 0, width-1, 0)
	a.menu.SetVisible(true)
	fm.MenuBar = a.menu
	a.updateMenu()

	keys := vtui.NewKeyBar()
	keys.SetPosition(0, height-1, width-1, height-1)
	keys.SetVisible(true)
	fm.KeyBar = keys

	fm.OnRender = fixQuitLabel
	fm.EventFilter = libraryShortcut

	help := vtui.NewHelpEngine(nil)
	help.AddTopic(&vtui.HelpTopic{Name: "Contents", Lines: helpText})
	vtui.GlobalHelpEngine = help

	fm.Push(vtui.NewDesktop())
	a.frame.ResizeConsole(width, height)
	a.showDetails(false)
	fm.Push(a.frame)
}

// fixQuitLabel widens the F10 hint: at 72-83 columns vtui's equal-width key
// bar slots leave only three cells for it ("10Qui").
func fixQuitLabel(scr *vtui.ScreenBuf) {
	const slot = 6
	bar := vtui.FrameManager.KeyBar
	if bar == nil || scr.Width()/12 != slot || scr.Height() == 0 {
		return
	}
	scr.Write(9*slot+2, scr.Height()-1, vtui.StringToCharInfo("Quit", vtui.Palette[vtui.ColKeyBarText]))
}
