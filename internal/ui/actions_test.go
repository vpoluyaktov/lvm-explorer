package ui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/unxed/vtinput"
	"github.com/unxed/vtui"

	"github.com/vpoluyaktov/lvm-explorer/internal/manage"
	"github.com/vpoluyaktov/lvm-explorer/internal/model"
)

// recorder notes what would have run; it is only read once the work is done.
type recorder struct {
	ran  []string
	fail bool
}

func (r *recorder) Change(argv []string) (string, error) {
	r.ran = append(r.ran, strings.Join(argv, " "))
	if r.fail {
		return "  Insufficient free space", errors.New("exit status 5")
	}
	return "  done", nil
}

func managed() (Options, *recorder) {
	r := &recorder{}
	opts := demoOptions()
	opts.Runner = r
	return opts, r
}

func (h *harness) typeText(s string) {
	for _, c := range s {
		h.press(0, c)
	}
}

// button clicks the text of a dialog button.
func (h *harness) button(label string) {
	h.t.Helper()
	for y, line := range strings.Split(h.screen(), "\n") {
		if x := strings.Index(line, label); x >= 0 && strings.Contains(line, "[") {
			h.click(len([]rune(line[:x]))+1, y)
			return
		}
	}
	h.t.Fatalf("no button %q:\n%s", label, h.screen())
}

func TestRegularUserCannotChange(t *testing.T) {
	h := start(t, 120, 36, userOptions())
	h.see("READ-ONLY")
	h.selected("lv:data/db")
	h.key(vtinput.VK_F7)
	h.see("Run with sudo to change volumes")
}

func TestExtendShowsCommandsAndRunsOnce(t *testing.T) {
	opts, r := managed()
	h := start(t, 120, 36, opts)
	h.see("Warnings (8)")
	h.selected("lv:system/root")
	h.a.act(manage.Extend)
	vtui.FrameManager.Redraw()
	h.see("Extend root", "Add (500M, 2G, 50%FREE):", "free in the group")
	h.typeText("1G")
	h.button("Next")
	h.see("These commands will run:", "lvextend --size +1024m --resizefs system/root", "Run")

	// Enter alone must not run anything: Cancel has the focus.
	h.key(vtinput.VK_RETURN)
	h.step()
	if len(r.ran) != 0 || strings.Contains(h.screen(), "These commands") {
		t.Fatalf("after Enter: ran %v\n%s", r.ran, h.screen())
	}

	h.a.propose(manage.Request{Op: manage.Extend, Node: "lv:system/root", Size: "1G"})
	vtui.FrameManager.Redraw()
	h.see("These commands will run:")
	h.button("Run")
	h.see("Done: Extend system/root", "Finished without errors")
	if !slices.Equal(r.ran, []string{"lvextend --size +1024m --resizefs system/root"}) {
		t.Fatalf("ran %v", r.ran)
	}
}

func TestDestroyingAsksForTheName(t *testing.T) {
	opts, r := managed()
	h := start(t, 120, 36, opts)
	h.see("Warnings (8)")
	h.selected("lv:data/spare")
	for _, typed := range []string{"", "spar", "spare"} {
		h.a.act(manage.Remove)
		vtui.FrameManager.Redraw()
		h.see("lvremove --yes data/spare", "Type spare to confirm:")
		if typed != "" {
			// Tab from Cancel and Run round to the name field.
			h.click(h.a.frame.width/2, h.editRow())
			h.typeText(typed)
		}
		h.button("Run")
		if typed != "spare" {
			h.see("The name did not match")
			h.key(vtinput.VK_ESCAPE)
		}
	}
	h.see("Finished without errors")
	if !slices.Equal(r.ran, []string{"lvremove --yes data/spare"}) {
		t.Fatalf("ran %v", r.ran)
	}
}

// editRow is the row below the confirmation prompt.
func (h *harness) editRow() int {
	h.t.Helper()
	for y, line := range strings.Split(h.screen(), "\n") {
		if strings.Contains(line, "to confirm:") {
			return y + 1
		}
	}
	h.t.Fatal("no confirmation prompt")
	return 0
}

func TestRefusalIsImmediate(t *testing.T) {
	opts, r := managed()
	h := start(t, 120, 36, opts)
	h.see("Warnings (8)")
	h.selected("lv:data/media")
	h.a.act(manage.Reduce)
	vtui.FrameManager.Redraw()
	h.see("Refused", "XFS cannot be shrunk.")
	if len(r.ran) != 0 {
		t.Fatalf("ran %v", r.ran)
	}
}

func TestStopsAtFirstFailure(t *testing.T) {
	opts, r := managed()
	r.fail = true
	h := start(t, 120, 36, opts)
	h.see("Warnings (8)")
	h.a.propose(manage.Request{Op: manage.Create, Node: "vg:system", Name: "web", Size: "1G", FSType: "ext4"})
	vtui.FrameManager.Redraw()
	h.see("mkfs.ext4 -q /dev/system/web")
	h.button("Run")
	h.see("Failed: Create system/web", "Insufficient free space", "Not run: mkfs.ext4 -q /dev/system/web")
	if len(r.ran) != 1 {
		t.Fatalf("ran %v", r.ran)
	}
}

// changed is a source whose storage differs from what was confirmed.
type changed struct {
	Source
	edit *bool
}

func (c changed) Collect(ctx context.Context) (*model.Snapshot, error) {
	s, err := c.Source.Collect(ctx)
	if err == nil && *c.edit {
		s.Nodes["lv:data/spare"].LV.Attr = "-wi-ao----"
	}
	return s, err
}

func TestNothingRunsIfTheSystemChanged(t *testing.T) {
	opts, r := managed()
	edit := false
	opts.Source = changed{opts.Source, &edit}
	h := start(t, 120, 36, opts)
	h.see("Warnings (8)")
	req := manage.Request{Op: manage.Remove, Node: "lv:data/spare"}
	plan, err := manage.Make(h.a.snap, req)
	if err != nil {
		t.Fatal(err)
	}
	edit = true // opened by someone between the confirmation and the run
	h.a.execute(req, plan)
	vtui.FrameManager.Redraw()
	h.see("Nothing was run", "open by another program")
	if len(r.ran) != 0 {
		t.Fatalf("ran %v", r.ran)
	}
}

// slow is a change that takes until it is released.
type slow struct{ release chan struct{} }

func (s slow) Change([]string) (string, error) {
	<-s.release
	return "", nil
}

func TestCannotQuitDuringAChange(t *testing.T) {
	opts := demoOptions()
	release := make(chan struct{})
	opts.Runner = slow{release}
	h := start(t, 120, 36, opts)
	h.see("Warnings (8)")
	req := manage.Request{Op: manage.Extend, Node: "lv:system/root", Size: "1G"}
	plan, err := manage.Make(h.a.snap, req)
	if err != nil {
		t.Fatal(err)
	}
	h.a.execute(req, plan)
	vtui.FrameManager.Redraw()
	h.see("RUNNING: extend system/root")
	h.key(vtinput.VK_F10)
	h.see("Quit when it has finished")
	h.key(vtinput.VK_ESCAPE)
	close(release)
	h.see("Finished without errors")
}

func TestKeyBarActions(t *testing.T) {
	opts, r := managed()
	h := start(t, 120, 36, opts)
	h.see("Warnings (8)", "Extend", "Reduce", "Create", "Snap", "Remove")

	h.selected("lv:system/root")
	h.key(vtinput.VK_F2)
	h.see("Add (500M, 2G, 50%FREE):")
	h.key(vtinput.VK_ESCAPE)

	h.selected("lv:data/spare")
	h.key(vtinput.VK_F8)
	h.see("lvremove --yes data/spare", "Type spare to confirm")
	h.key(vtinput.VK_ESCAPE)

	// A key that does not apply to the selection says so and does nothing.
	h.selected("vg:data")
	labels := h.a.frame.GetKeyLabels()
	if !labels.NormalDisabled[7] || labels.NormalDisabled[3] {
		t.Errorf("a volume group allows Create and not Remove: %v", labels.NormalDisabled)
	}
	h.key(vtinput.VK_F8)
	h.see("Refused", "Cannot remove data")
	if len(r.ran) != 0 {
		t.Fatalf("ran %v", r.ran)
	}
}

func TestKeyBarFitsNarrowScreens(t *testing.T) {
	h := start(t, 80, 24, userOptions())
	h.see("2Grow", "3Shrk", "4New", "6Snap", "8Del", "10Quit")
	h.selected("lv:data/db")
	h.key(vtinput.VK_F2)
	h.see("Run with sudo to change volumes")
}
