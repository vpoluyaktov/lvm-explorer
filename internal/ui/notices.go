package ui

import (
	"github.com/unxed/vtinput"
	"github.com/unxed/vtui"

	"github.com/vpoluyaktov/lvm-explorer/internal/model"
)

// noticeList is the warnings panel: one problem per line, each leading to its node.
type noticeList struct {
	vtui.ScreenObject
	items    []model.Problem
	sel, top int
	focused  bool
	bar      *vtui.ScrollBar
	choose   func(id string)
}

func newNoticeList(choose func(string)) *noticeList {
	l := &noticeList{choose: choose, bar: vtui.NewScrollBar(0, 0, 1)}
	l.SetCanFocus(true)
	l.bar.OnScroll = func(top int) { l.top = max(0, min(top, l.maxTop())) }
	return l
}

func (l *noticeList) set(items []model.Problem) {
	l.items = items
	l.moveTo(l.sel)
}

func (l *noticeList) height() int { return l.Y2 - l.Y1 + 1 }
func (l *noticeList) maxTop() int { return max(0, len(l.items)-l.height()) }

func (l *noticeList) moveTo(pos int) {
	l.sel = max(0, min(pos, len(l.items)-1))
	l.top = max(l.sel-l.height()+1, min(l.top, l.sel))
	l.top = max(0, min(l.top, l.maxTop()))
}

var severityNames = map[model.Severity]string{model.Info: "note    ", model.Warning: "WARNING ", model.Critical: "CRITICAL"}

func (l *noticeList) Show(scr *vtui.ScreenBuf) {
	l.ScreenObject.Show(scr)
	l.DisplayObject(scr)
}

func (l *noticeList) DisplayObject(scr *vtui.ScreenBuf) {
	scr.FillRect(l.X1, l.Y1, l.X2, l.Y2, ' ', color(styleText))
	if len(l.items) == 0 {
		scr.Write(l.X1, l.Y1, vtui.StringToCharInfo("Nothing needs attention.", color(styleOK)))
		return
	}
	for i := 0; i < l.height() && l.top+i < len(l.items); i++ {
		p := l.items[l.top+i]
		style := styleText
		switch p.Severity {
		case model.Critical:
			style = styleBarCritical
		case model.Warning:
			style = styleBarWarning
		}
		attr := color(style)
		if l.top+i == l.sel && l.focused {
			attr = vtui.Palette[vtui.ColTableSelectedText]
		}
		text := vtui.TruncateString(severityNames[p.Severity]+" "+sanitize(p.Text), l.X2-l.X1, "…")
		scr.Write(l.X1, l.Y1+i, vtui.StringToCharInfo(text, attr))
	}
	if l.maxTop() > 0 && l.height() > 1 {
		l.bar.SetPosition(l.X2, l.Y1, l.X2, l.Y2)
		l.bar.PgStep = l.height()
		l.bar.SetParams(l.top, 0, l.maxTop())
		l.bar.Show(scr)
	}
}

func (l *noticeList) activate() {
	if l.sel >= 0 && l.sel < len(l.items) {
		l.choose(l.items[l.sel].NodeID)
	}
}

func (l *noticeList) ProcessKey(e *vtinput.InputEvent) bool {
	if !e.KeyDown {
		return false
	}
	switch e.VirtualKeyCode {
	case vtinput.VK_UP:
		l.moveTo(l.sel - 1)
	case vtinput.VK_DOWN:
		l.moveTo(l.sel + 1)
	case vtinput.VK_PRIOR:
		l.moveTo(l.sel - l.height())
	case vtinput.VK_NEXT:
		l.moveTo(l.sel + l.height())
	case vtinput.VK_HOME:
		l.moveTo(0)
	case vtinput.VK_END:
		l.moveTo(len(l.items) - 1)
	case vtinput.VK_RETURN:
		l.activate()
	default:
		return false
	}
	return true
}

func (l *noticeList) ProcessMouse(e *vtinput.InputEvent) bool {
	if e.WheelDirection != 0 {
		step := 2
		if e.WheelDirection > 0 {
			step = -step
		}
		l.top = max(0, min(l.top+step, l.maxTop()))
		return true
	}
	if l.maxTop() > 0 && l.bar.ProcessMouse(e) {
		return true
	}
	if !vtui.IsMousePress(e) {
		return false
	}
	if pos := l.top + int(e.MouseY) - l.Y1; int(e.MouseY) >= l.Y1 && int(e.MouseY) <= l.Y2 && pos < len(l.items) {
		again := pos == l.sel && l.focused
		l.moveTo(pos)
		if again {
			l.activate()
		}
	}
	return true
}
