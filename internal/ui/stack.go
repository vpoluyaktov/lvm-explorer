package ui

import (
	"strings"

	"github.com/unxed/vtinput"
	"github.com/unxed/vtui"

	"github.com/vpoluyaktov/lvm-explorer/internal/diagnose"
	"github.com/vpoluyaktov/lvm-explorer/internal/model"
)

// stackRow is one visible line of the storage tree.
type stackRow struct {
	key      string // path of node ids: a shared node has one row per parent
	id       string
	prefix   string
	ref      bool // the node is shown in full elsewhere
	children bool
	open     bool
}

// stackView is a tree with size and usage columns. vtui's TreeView draws one
// colour per tree and cannot say which node is selected, so this is our own.
type stackView struct {
	vtui.ScreenObject
	g         glyphs
	snap      *model.Snapshot
	worst     map[string]model.Severity
	collapsed map[string]bool // by node id
	rows      []stackRow
	sel, top  int
	bar       *vtui.ScrollBar
	focused   bool
}

func newStackView(g glyphs) *stackView {
	v := &stackView{g: g, collapsed: map[string]bool{}, bar: vtui.NewScrollBar(0, 0, 1)}
	v.SetCanFocus(true)
	v.bar.OnScroll = func(top int) { v.top = max(0, min(top, v.maxTop())) }
	return v
}

// setSnapshot shows a new snapshot, keeping the cursor on the same place.
func (v *stackView) setSnapshot(snap *model.Snapshot) {
	v.snap = snap
	v.worst = map[string]model.Severity{}
	for _, p := range snap.Problems {
		if p.Severity > v.worst[p.NodeID] {
			v.worst[p.NodeID] = p.Severity
		}
	}
	v.rebuild()
}

// rebuild flattens the graph. Each node is expanded once, at its first parent.
func (v *stackView) rebuild() {
	key := v.selected().key
	id := v.selected().id
	v.rows = v.rows[:0]
	if v.snap == nil {
		return
	}
	full := map[string]bool{}
	var walk func(id, path, indent, branch string)
	walk = func(id, path, indent, branch string) {
		n := v.snap.Nodes[id]
		if n == nil {
			return
		}
		r := stackRow{key: path + "/" + id, id: id, prefix: indent + branch, ref: full[id], children: len(n.Children) > 0}
		r.open = r.children && !r.ref && !v.collapsed[id]
		full[id] = true
		v.rows = append(v.rows, r)
		if !r.open {
			return
		}
		switch branch {
		case v.g.tee:
			indent += v.g.bar
		case v.g.elbow:
			indent += "  "
		}
		for i, c := range n.Children {
			next := v.g.tee
			if i == len(n.Children)-1 {
				next = v.g.elbow
			}
			walk(c, r.key, indent, next)
		}
	}
	for _, root := range v.snap.Roots {
		walk(root, "", "", "")
	}
	pos := v.find(func(r stackRow) bool { return r.key == key })
	if pos < 0 {
		pos = v.find(func(r stackRow) bool { return r.id == id && !r.ref })
	}
	if pos < 0 {
		pos = v.sel
	}
	v.moveTo(pos)
}

func (v *stackView) find(match func(stackRow) bool) int {
	for i, r := range v.rows {
		if match(r) {
			return i
		}
	}
	return -1
}

func (v *stackView) selected() stackRow {
	if v.sel >= 0 && v.sel < len(v.rows) {
		return v.rows[v.sel]
	}
	return stackRow{}
}

// reveal selects a node's full row, opening whatever hides it.
func (v *stackView) reveal(id string) {
	seen := map[string]bool{}
	var open func(string)
	open = func(id string) {
		n := v.snap.Nodes[id]
		if n == nil || len(n.Parents) == 0 || seen[id] {
			return
		}
		seen[id] = true
		for _, p := range n.Parents {
			delete(v.collapsed, p)
			open(p)
		}
	}
	if v.snap == nil {
		return
	}
	open(id)
	v.rebuild()
	if pos := v.find(func(r stackRow) bool { return r.id == id && !r.ref }); pos >= 0 {
		v.moveTo(pos)
	}
}

func (v *stackView) height() int { return v.Y2 - v.Y1 + 1 }
func (v *stackView) maxTop() int { return max(0, len(v.rows)-v.height()) }

func (v *stackView) moveTo(pos int) {
	v.sel = max(0, min(pos, len(v.rows)-1))
	if v.sel < v.top {
		v.top = v.sel
	}
	if v.sel >= v.top+v.height() {
		v.top = v.sel - v.height() + 1
	}
	v.top = max(0, min(v.top, v.maxTop()))
}

// SetPosition moves the view and keeps the cursor visible.
func (v *stackView) SetPosition(x1, y1, x2, y2 int) {
	v.ScreenObject.SetPosition(x1, y1, x2, y2)
	v.moveTo(v.sel)
}

func (v *stackView) setOpen(open bool) {
	r := v.selected()
	if !r.children || r.ref {
		return
	}
	if open {
		delete(v.collapsed, r.id)
	} else {
		v.collapsed[r.id] = true
	}
	v.rebuild()
}

// label is the name column: what the node is and where it is mounted.
func label(n *model.Node) string {
	parts := []string{n.Name}
	switch n.Kind {
	case model.KindVG:
		parts = append(parts, "VG")
	case model.KindThinPool:
		parts = append(parts, "thin pool")
	case model.KindSnapshot:
		parts = append(parts, "snapshot")
	case model.KindRAID:
		if n.RAID != nil && n.RAID.Level != "" {
			parts = append(parts, n.RAID.Level)
		}
	case model.KindCrypt:
		parts = append(parts, "LUKS")
	case model.KindDisk, model.KindLoop:
		parts = append(parts, string(n.Kind))
	}
	switch {
	case n.PV != nil:
		parts = append(parts, "PV")
	case n.FS != nil:
		parts = append(parts, n.FS.Type)
		parts = append(parts, n.FS.Mounts...)
	}
	return sanitize(strings.Join(parts, " "))
}

// columns picks the meter width and whether there is room for percentages.
func columns(width int) (meter int) {
	switch {
	case width >= 60:
		return 10
	case width >= 40:
		return 6
	}
	return 0
}

const sizeWidth = 6

func (v *stackView) Show(scr *vtui.ScreenBuf) {
	v.ScreenObject.Show(scr)
	v.DisplayObject(scr)
}

func (v *stackView) DisplayObject(scr *vtui.ScreenBuf) {
	base := color(styleText)
	scr.FillRect(v.X1, v.Y1, v.X2, v.Y2, ' ', base)
	right := v.X2 // the scrollbar column
	meter := columns(right - v.X1)
	usageWidth := 4
	if meter > 0 {
		usageWidth += meter + 1
	}
	nameWidth := right - v.X1 - sizeWidth - usageWidth - 3
	if nameWidth < 8 {
		nameWidth, usageWidth = right-v.X1-sizeWidth-2, 0
	}
	for i := 0; i < v.height() && v.top+i < len(v.rows); i++ {
		v.drawRow(scr, v.Y1+i, v.rows[v.top+i], v.top+i == v.sel, nameWidth, usageWidth, meter)
	}
	if v.maxTop() > 0 && v.height() > 1 {
		v.bar.SetPosition(v.X2, v.Y1, v.X2, v.Y2)
		v.bar.PgStep = v.height()
		v.bar.SetParams(v.top, 0, v.maxTop())
		v.bar.Show(scr)
	}
}

func (v *stackView) drawRow(scr *vtui.ScreenBuf, y int, r stackRow, selected bool, nameWidth, usageWidth, meter int) {
	n := v.snap.Nodes[r.id]
	cursor := selected && v.focused
	attr := func(s lineStyle) uint64 {
		switch {
		case cursor:
			return vtui.Palette[vtui.ColTableSelectedText]
		case selected:
			return color(styleMarked)
		}
		return color(s)
	}
	write := func(x int, text string, a uint64) { scr.Write(x, y, vtui.StringToCharInfo(text, a)) }
	scr.FillRect(v.X1, y, v.X2-1, y, ' ', attr(styleText))

	mark, style := " ", styleText
	switch v.worst[r.id] {
	case model.Critical:
		mark, style = "!", styleBarCritical
	case model.Warning:
		mark, style = "!", styleBarWarning
	}
	if n.LV != nil && !n.LV.Active {
		style = styleDormant
	}
	name := label(n)
	switch {
	case r.ref:
		name, style = "^ "+n.Name, styleDormant
	case r.children && !r.open:
		name = "[+] " + name
	}
	write(v.X1, mark, attr(style))
	text := r.prefix + name
	write(v.X1+1, vtui.TruncateString(text, nameWidth, "…"), attr(style))
	if r.ref {
		return
	}

	x := v.X1 + 1 + nameWidth + 1
	size := "?"
	if n.Size > 0 {
		size = diagnose.Size(n.Size)
	}
	write(x+max(0, sizeWidth-len(size)), size, attr(styleText))
	if usageWidth == 0 {
		return
	}
	x += sizeWidth + 1
	switch u := n.Usage; {
	case u != nil:
		if meter > 0 {
			write(x, v.g.meter(u.Percent(), meter), attr(usageStyle(*u)))
			x += meter + 1
		}
		write(x, percentText(u.Percent()), attr(usageStyle(*u)))
	case len(n.Hidden) > 0 && hidesUsage(n):
		write(x, "sudo", attr(styleDormant))
	}
}

// hidesUsage reports a node whose bar is missing only for lack of privilege.
func hidesUsage(n *model.Node) bool {
	return n.Kind == model.KindVG || n.Kind == model.KindThinPool || n.Kind == model.KindSnapshot || n.PV != nil
}

func (v *stackView) ProcessKey(e *vtinput.InputEvent) bool {
	if !e.KeyDown {
		return false
	}
	r := v.selected()
	switch e.VirtualKeyCode {
	case vtinput.VK_UP:
		v.moveTo(v.sel - 1)
	case vtinput.VK_DOWN:
		v.moveTo(v.sel + 1)
	case vtinput.VK_PRIOR:
		v.moveTo(v.sel - v.height())
	case vtinput.VK_NEXT:
		v.moveTo(v.sel + v.height())
	case vtinput.VK_HOME:
		v.moveTo(0)
	case vtinput.VK_END:
		v.moveTo(len(v.rows) - 1)
	case vtinput.VK_LEFT:
		if r.open {
			v.setOpen(false)
		} else if i := strings.LastIndex(r.key, "/"); i > 0 {
			if pos := v.find(func(o stackRow) bool { return o.key == r.key[:i] }); pos >= 0 {
				v.moveTo(pos)
			}
		}
	case vtinput.VK_RIGHT:
		if r.open {
			v.moveTo(v.sel + 1)
		} else {
			v.setOpen(true)
		}
	case vtinput.VK_RETURN:
		if r.ref {
			v.reveal(r.id)
		} else {
			v.setOpen(!r.open)
		}
	default:
		return false
	}
	return true
}

func (v *stackView) ProcessMouse(e *vtinput.InputEvent) bool {
	if e.WheelDirection != 0 {
		step := 3
		if e.WheelDirection > 0 {
			step = -step
		}
		v.top = max(0, min(v.top+step, v.maxTop()))
		return true
	}
	if v.maxTop() > 0 && v.bar.ProcessMouse(e) {
		return true
	}
	if !vtui.IsMousePress(e) {
		return false
	}
	pos := v.top + int(e.MouseY) - v.Y1
	if pos >= v.top && pos < len(v.rows) && int(e.MouseY) <= v.Y2 {
		again := pos == v.sel
		v.moveTo(pos)
		// A second click opens or closes, as Enter does.
		if r := v.selected(); again && r.ref {
			v.reveal(r.id)
		} else if again {
			v.setOpen(!r.open)
		}
	}
	return true
}
