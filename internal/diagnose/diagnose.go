// Package diagnose turns a snapshot into the list of things worth looking at.
package diagnose

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/vpoluyaktov/lvm-explorer/internal/model"
)

// Fill levels, in percent.
const (
	WarnAt     = 80
	CriticalAt = 95
	// minUnused keeps leftovers too small to use out of the list.
	minUnused = 1 << 30
)

// Level rates how full something is.
func Level(percent float64) model.Severity {
	switch {
	case percent >= CriticalAt:
		return model.Critical
	case percent >= WarnAt:
		return model.Warning
	}
	return model.Info
}

// Run fills snap.Problems, most severe first.
func Run(snap *model.Snapshot) {
	var out []model.Problem
	for _, n := range snap.Nodes {
		add := func(sev model.Severity, format string, args ...any) {
			out = append(out, model.Problem{Severity: sev, NodeID: n.ID, Text: n.Name + ": " + fmt.Sprintf(format, args...)})
		}
		raid(n, add)
		volumes(n, add)
		filesystem(n, add)
		unused(n, add)
	}
	slices.SortFunc(out, func(a, b model.Problem) int {
		if c := cmp.Compare(b.Severity, a.Severity); c != 0 {
			return c
		}
		return strings.Compare(a.Text, b.Text)
	})
	snap.Problems = out
}

type adder func(model.Severity, string, ...any)

func raid(n *model.Node, add adder) {
	r := n.RAID
	if r == nil {
		return
	}
	sync := ""
	if r.Sync != "" {
		sync = ", " + r.Sync
	}
	switch {
	case r.State == "inactive":
		add(model.Critical, "RAID array is inactive")
	case r.Degraded():
		failed := ""
		if len(r.Failed) > 0 {
			failed = ", failed: " + strings.Join(r.Failed, " ")
		}
		add(model.Critical, "RAID degraded, %d of %d members in sync%s%s", r.Have, r.Want, failed, sync)
	case r.Sync != "":
		add(model.Info, "RAID %s", r.Sync)
	}
}

func volumes(n *model.Node, add adder) {
	if n.PV != nil && n.PV.Missing {
		add(model.Critical, "physical volume is missing")
	}
	if n.VG != nil && n.VG.MissingPVs > 0 {
		add(model.Critical, "%d physical volume(s) missing", n.VG.MissingPVs)
	}
	lv := n.LV
	if lv == nil {
		return
	}
	switch n.Kind {
	case model.KindSnapshot:
		if lv.Invalid || lv.HasData && lv.DataPercent >= 100 {
			add(model.Critical, "snapshot is invalid: it ran out of space")
		} else if lv.HasData && lv.DataPercent >= WarnAt {
			add(Level(lv.DataPercent), "snapshot %d%% full; it is lost when it fills", int(lv.DataPercent))
		}
	case model.KindThinPool:
		if lv.HasData && lv.DataPercent >= WarnAt {
			add(Level(lv.DataPercent), "thin pool data %d%% full", int(lv.DataPercent))
		}
		if lv.HasMetadata && lv.MetadataPercent >= WarnAt {
			add(Level(lv.MetadataPercent), "thin pool metadata %d%% full", int(lv.MetadataPercent))
		}
	}
}

// readOnlyImages are full by design.
var readOnlyImages = []string{"iso9660", "udf", "squashfs", "erofs"}

func filesystem(n *model.Node, add adder) {
	fs := n.FS
	if fs == nil || fs.Size == 0 || fs.Used+fs.Avail == 0 || slices.Contains(readOnlyImages, fs.Type) {
		return
	}
	percent := model.Usage{Used: fs.Used, Total: fs.Used + fs.Avail}.Percent()
	if percent >= WarnAt {
		add(Level(percent), "filesystem %d%% full (%s)", int(percent), strings.Join(fs.Mounts, " "))
	}
}

func unused(n *model.Node, add adder) {
	if n.VG != nil && n.VG.Free >= minUnused {
		add(model.Info, "%s not allocated to any volume", Size(n.VG.Free))
	}
	if n.Disk != nil {
		var gap uint64
		for _, g := range n.Disk.Gaps {
			gap += g.Size
		}
		if gap >= minUnused {
			add(model.Info, "%s not partitioned", Size(gap))
		}
	}
	if len(n.Children) > 0 || n.Size < minUnused {
		return
	}
	switch {
	case n.FS != nil && !n.FS.Mounted && n.FS.Type != "swap" && n.Kind != model.KindSnapshot:
		add(model.Info, "%s filesystem is not mounted (%s)", n.FS.Type, Size(n.Size))
	case n.FS == nil && n.PV == nil && n.RAID == nil && n.Disk != nil && n.Disk.PartitionTable == "":
		add(model.Info, "empty disk (%s)", Size(n.Size))
	case n.PV != nil && n.PV.VG == "" && len(n.Hidden) == 0:
		add(model.Info, "physical volume in no volume group (%s)", Size(n.Size))
	}
}

// Size is a byte count in binary units, "1.5G".
func Size(n uint64) string {
	if n < 1024 {
		return fmt.Sprintf("%dB", n)
	}
	v, exp := float64(n)/1024, 0
	for v >= 999.95 && exp < 4 {
		v /= 1024
		exp++
	}
	if v >= 99.95 {
		return fmt.Sprintf("%.0f%c", v, "KMGTP"[exp])
	}
	return fmt.Sprintf("%.1f%c", v, "KMGTP"[exp])
}
