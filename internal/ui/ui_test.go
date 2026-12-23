package ui

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/unxed/vtinput"
	"github.com/unxed/vtui"

	"github.com/vpoluyaktov/lvm-explorer/internal/collect"
	"github.com/vpoluyaktov/lvm-explorer/internal/demo"
	"github.com/vpoluyaktov/lvm-explorer/internal/model"
)

func demoOptions() Options {
	return Options{Source: collect.New(demo.System(true), true), Demo: true, Version: "test"}
}

func userOptions() Options {
	return Options{Source: collect.New(demo.System(false), false), Version: "test"}
}

type failing struct{}

func (failing) Collect(context.Context) (*model.Snapshot, error) { return nil, errors.New("no lsblk") }
func (failing) Forget()                                          {}

type harness struct {
	t *testing.T
	a *app
}

// start drives the app on a silent screen. vtui's FrameManager is a process
// global, so tests must not run in parallel.
func start(t *testing.T, w, h int, opts Options) *harness {
	t.Helper()
	vtui.AppName = appName
	vtui.ConfigDiskLogging(false)
	vtui.CrashDirFull = t.TempDir()
	scr := vtui.NewSilentScreenBuf()
	scr.AllocBuf(w, h)
	vtui.FrameManager.Init(scr)
	ctx, cancel := context.WithCancel(context.Background())
	a := newApp(ctx, opts)
	a.mount(w, h)
	hs := &harness{t: t, a: a}
	t.Cleanup(func() {
		cancel()
		vtui.FrameManager.Shutdown()
		a.wg.Wait()
	})
	a.start()
	return hs
}

func (h *harness) step() {
	for range 20 {
		vtui.FrameManager.Step(time.Millisecond)
	}
}

func (h *harness) screen() string {
	scr := vtui.FrameManager.Screen()
	var b strings.Builder
	for y := range scr.Height() {
		for x := range scr.Width() {
			b.WriteString(vtui.CellString(scr.GetCell(x, y).Char))
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// see waits until every text is on screen.
func (h *harness) see(texts ...string) {
	h.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		h.step()
		screen, missing := h.screen(), ""
		for _, s := range texts {
			if !strings.Contains(screen, s) {
				missing = s
			}
		}
		if missing == "" {
			return
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("%q not on screen:\n%s", missing, screen)
		}
	}
}

func (h *harness) key(code uint16) { h.press(code, 0) }

func (h *harness) press(code uint16, char rune) {
	vtui.FrameManager.InjectEvents([]*vtinput.InputEvent{
		{Type: vtinput.KeyEventType, KeyDown: true, VirtualKeyCode: code, Char: char},
	})
	h.step()
}

func (h *harness) click(x, y int) {
	for _, down := range []bool{true, false} {
		e := &vtinput.InputEvent{Type: vtinput.MouseEventType, KeyDown: down, MouseX: int16(x), MouseY: int16(y)}
		if down {
			e.ButtonState = vtinput.FromLeft1stButtonPressed
		}
		vtui.FrameManager.InjectEvents([]*vtinput.InputEvent{e})
		h.step()
	}
}

// selected puts the cursor on a node.
func (h *harness) selected(id string) {
	h.t.Helper()
	h.a.jump(id)
	vtui.FrameManager.Redraw()
	h.step()
	if got := h.a.frame.tree.selected().id; got != id {
		h.t.Fatalf("selected %q, want %q", got, id)
	}
}

// TestShow prints screens for a human: LVM_EXPLORER_SHOW=1 go test -v -run Show
func TestShow(t *testing.T) {
	if os.Getenv("LVM_EXPLORER_SHOW") == "" {
		t.Skip("set LVM_EXPLORER_SHOW to print screens")
	}
	for _, size := range [][2]int{{120, 36}, {80, 24}} {
		h := start(t, size[0], size[1], demoOptions())
		h.see("DEMO")
		t.Log("\n" + h.screen())
		h.selected("vg:data")
		h.see("Extent size")
		t.Log("\n" + h.screen())
		h.selected("blk:sdb")
		t.Log("\n" + h.screen())
	}
	h := start(t, 100, 30, userOptions())
	h.see("READ-ONLY")
	h.selected("vg:data")
	t.Log("\n" + h.screen())
}

func TestStackDetailsAndWarnings(t *testing.T) {
	h := start(t, 120, 36, demoOptions())
	// The most urgent problem is selected from the start.
	h.see("DEMO: READ-WRITE", "1 critical, 2 warnings", "Members in sync: 2 of 3 [UU_]", "Failed: sdg", "Warnings (8)")
	h.see("└─^ md0", "data VG", "db-snap snapshot", "pool thin pool", "█")
	h.selected("lv:data/vm1-before-upgrade")
	h.see("Snapshot of: vm1", "Not active")

	h.selected("lv:data/pool")
	h.see("Thin pool", "Data: 1.5G of 2.0G", "Metadata:", "Overcommitted")
	h.selected("vg:data")
	h.see("Extent size: 4.0M", "5.7G free", "8.0G media")
	h.selected("blk:sdb")
	h.see("Health: SMART passed", "Partition table: gpt", "14.5G not partitioned")
	h.selected("blk:sdi")
	h.see("SMART FAILED", "not mounted")
}

func TestScrollBarLeavesThePercentSign(t *testing.T) {
	for _, width := range []int{80, 110, 160} {
		h := start(t, width, 31, demoOptions())
		h.see("63%▲")
	}
}

func TestKeysMoveAndFold(t *testing.T) {
	h := start(t, 120, 36, demoOptions())
	h.see("Warnings (8)")
	h.key(vtinput.VK_HOME)
	if got := h.a.frame.tree.selected().id; got != "blk:sdb" {
		t.Fatalf("home selects %q", got)
	}
	h.key(vtinput.VK_LEFT)
	h.see("[+] sdb disk")
	h.key(vtinput.VK_RIGHT)
	h.see("├─sdb1 vfat")

	// Left on a leaf goes to its parent.
	h.selected("blk:sdb1")
	h.key(vtinput.VK_LEFT)
	if got := h.a.frame.tree.selected().id; got != "blk:sdb" {
		t.Fatalf("parent is %q", got)
	}

	// A reference jumps to the full entry.
	v := h.a.frame.tree
	v.moveTo(v.find(func(r stackRow) bool { return r.ref }))
	h.key(vtinput.VK_RETURN)
	if r := v.selected(); r.ref || r.id != "blk:md0" {
		t.Fatalf("after Enter on a reference: %+v", r)
	}
}

func TestWarningLeadsToDevice(t *testing.T) {
	h := start(t, 120, 36, demoOptions())
	h.see("Warnings (8)")
	h.key(vtinput.VK_TAB)
	h.key(vtinput.VK_TAB)
	h.key(vtinput.VK_DOWN)
	h.key(vtinput.VK_DOWN)
	h.key(vtinput.VK_RETURN)
	if got := h.a.frame.tree.selected().id; got != "lv:data/media" || h.a.frame.focus != focusTree {
		t.Fatalf("selected %q, focus %d", got, h.a.frame.focus)
	}
	h.see("Mounted on: /srv/media")
}

func TestRegularUser(t *testing.T) {
	h := start(t, 120, 36, userOptions())
	h.see("READ-ONLY (run with sudo)", "need sudo to view", "data VG", "sudo")
	h.selected("vg:data")
	h.see("Needs sudo to view: size and free space")
	h.selected("lv:data/db-snap")
	h.see("Snapshot of: db", "Needs sudo to view: how full it is")
	h.selected("blk:sdb")
	h.see("Needs sudo to view: SMART health")
	if strings.Contains(h.screen(), "vm1-before-upgrade") {
		t.Fatal("an inactive volume cannot be seen without root")
	}
}

func TestMouse(t *testing.T) {
	h := start(t, 120, 36, demoOptions())
	h.see("Warnings (8)")
	h.a.frame.tree.moveTo(0)
	h.a.frame.tree.top = 0
	h.click(5, 4) // second row of the tree
	if got := h.a.frame.tree.selected().id; got != "blk:sdb1" {
		t.Fatalf("clicked %q", got)
	}
	h.click(5, h.a.frame.lower+2)
	if h.a.frame.focus != focusNotices {
		t.Fatalf("focus = %d", h.a.frame.focus)
	}
	h.click(h.a.frame.split+4, 5)
	if h.a.frame.focus != focusDetails {
		t.Fatalf("focus = %d", h.a.frame.focus)
	}
}

func TestSizesASCIIAndFailure(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {60, 16}, {200, 60}, {40, 10}} {
		h := start(t, size[0], size[1], demoOptions())
		if size[0] < minWidth {
			h.see("Terminal too small")
			continue
		}
		h.see("READ-WRITE", "Storage", "Warnings (8)")
	}

	h := start(t, 80, 24, demoOptions())
	h.see("█")

	opts := demoOptions()
	opts.ASCII = true
	h = start(t, 120, 36, opts)
	h.see("#####", "`-^ md0")
	if s := h.screen(); strings.Contains(s, "█") {
		t.Fatalf("block characters with --ascii:\n%s", s)
	}

	h = start(t, 100, 30, Options{Source: failing{}})
	h.see("READ FAILED: no lsblk", "Cannot read the storage")
}

func TestPeriodicRefreshKeepsSelection(t *testing.T) {
	opts := demoOptions()
	opts.refreshEvery = 20 * time.Millisecond
	h := start(t, 120, 36, opts)
	h.see("Warnings (8)")
	h.selected("lv:data/media")
	before := h.a.snap
	deadline := time.Now().Add(3 * time.Second)
	for h.a.snap == before {
		if time.Now().After(deadline) {
			t.Fatal("no refresh")
		}
		h.step()
	}
	if got := h.a.frame.tree.selected().id; got != "lv:data/media" {
		t.Fatalf("selection moved to %q", got)
	}
}
