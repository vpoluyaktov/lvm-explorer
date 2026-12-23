package ui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/vpoluyaktov/lvm-explorer/internal/diagnose"
	"github.com/vpoluyaktov/lvm-explorer/internal/model"
)

type lineStyle int

const (
	styleText lineStyle = iota
	styleHeading
	styleError
	styleWarning
	styleOK
	styleUsed
	styleBarOK
	styleBarWarning
	styleBarCritical
	styleDormant
	styleMarked // the cursor of a list that does not have the focus
)

// line is one logical line of a text pane, wrapped at draw time.
type line struct {
	text   string
	indent int
	style  lineStyle
}

type document []line

func (d *document) add(style lineStyle, indent int, format string, args ...any) {
	text := format
	if len(args) > 0 {
		text = fmt.Sprintf(format, args...)
	}
	*d = append(*d, line{text: sanitizeKeepingIndent(text), indent: indent, style: style})
}

func (d *document) heading(title string) {
	*d = append(*d, line{})
	d.add(styleHeading, 0, "%s", title)
}

func (d *document) field(name, value string) {
	if value != "" {
		d.add(styleText, 1, "%s: %s", name, value)
	}
}

var kindNames = map[model.Kind]string{
	model.KindDisk: "Disk", model.KindLoop: "Loop device", model.KindPart: "Partition",
	model.KindRAID: "RAID array", model.KindCrypt: "LUKS mapping", model.KindVG: "Volume group",
	model.KindLV: "Logical volume", model.KindThinPool: "Thin pool", model.KindThinLV: "Thin volume",
	model.KindSnapshot: "Snapshot", model.KindMapper: "Device-mapper device", model.KindOther: "Block device",
}

var memberNames = map[string]string{
	"LVM2_member": "an LVM physical volume", "linux_raid_member": "a RAID member", "crypto_LUKS": "a LUKS container",
}

// describer builds the details of one node, width cells wide.
type describer struct {
	document
	snap  *model.Snapshot
	g     glyphs
	width int
}

func (d *describer) meter(title string, u model.Usage) {
	d.add(styleText, 1, "%s: %s of %s", title, diagnose.Size(u.Used), diagnose.Size(u.Total))
	d.add(usageStyle(u), 1, "%s %s", d.g.meter(u.Percent(), max(8, min(40, d.width-7))), percentText(u.Percent()))
}

func (d *describer) node(n *model.Node) {
	d.add(styleHeading, 0, "%s", n.Name)
	d.add(styleText, 0, "%s", kindNames[n.Kind])
	d.field("Path", n.Path)
	if n.Size > 0 {
		d.field("Size", diagnose.Size(n.Size))
	}
	if n.ReadOnly {
		d.add(styleWarning, 1, "Read-only")
	}
	for _, p := range d.snap.Problems {
		if p.NodeID == n.ID {
			style := styleText
			switch p.Severity {
			case model.Critical:
				style = styleError
			case model.Warning:
				style = styleWarning
			}
			d.add(style, 0, "%s", strings.TrimPrefix(p.Text, n.Name+": "))
		}
	}
	if len(n.Hidden) > 0 {
		d.add(styleWarning, 0, "Needs sudo to view: %s", strings.Join(n.Hidden, ", "))
	}
	if n.Usage != nil && n.FS == nil && n.Kind != model.KindThinPool {
		d.add(styleText, 0, "")
		d.meter(capital(n.Usage.Meaning), *n.Usage)
	}
	if held := memberNames[n.Member]; held != "" && len(n.Children) == 0 {
		d.add(styleText, 1, "Holds %s that is not in use", held)
	}
	if n.Partitioned && n.Disk == nil {
		d.add(styleText, 1, "Has a partition table")
	}
	d.filesystem(n)
	d.drive(n)
	d.raid(n)
	d.volume(n)
	d.group(n)
	d.related("On", n.Parents)
	d.related("Holds", n.Children)
}

func capital(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func (d *describer) filesystem(n *model.Node) {
	fs := n.FS
	if fs == nil {
		return
	}
	d.heading("Filesystem")
	d.field("Type", fs.Type)
	d.field("Label", fs.Label)
	d.field("UUID", fs.UUID)
	switch {
	case fs.Type == "swap":
		if n.Usage != nil {
			d.meter("Used", *n.Usage)
		} else {
			d.field("State", "not active")
		}
	case !fs.Mounted:
		d.field("State", "not mounted, so usage is unknown")
	default:
		d.field("Mounted on", strings.Join(fs.Mounts, ", "))
		if fs.Size > 0 {
			d.meter("Used", model.Usage{Used: fs.Used, Total: fs.Used + fs.Avail, Fill: true})
			d.field("Free", diagnose.Size(fs.Avail))
			d.field("Filesystem size", diagnose.Size(fs.Size))
		}
		d.field("Options", fs.Options)
	}
	// A snapshot has two ways to fill up.
	if n.Kind == model.KindSnapshot && n.Usage != nil {
		d.meter("Snapshot space used", *n.Usage)
	}
}

func (d *describer) drive(n *model.Node) {
	disk := n.Disk
	if disk == nil {
		return
	}
	if n.Kind == model.KindLoop {
		if disk.PartitionTable != "" {
			d.partitionMap(n)
		}
		return
	}
	d.heading("Drive")
	d.field("Model", disk.Model)
	d.field("Serial", disk.Serial)
	d.field("Connected by", disk.Transport)
	kind := "solid state"
	if disk.Rotational {
		kind = "rotational"
	}
	if disk.Removable {
		kind += ", removable"
	}
	d.field("Kind", kind)
	d.field("Partition table", disk.PartitionTable)
	if h := disk.SMART; h != nil {
		switch {
		case !h.HasVerdict:
			d.field("Health", h.Note)
		case h.Passed:
			d.add(styleOK, 1, "Health: SMART passed")
		default:
			d.add(styleError, 1, "Health: SMART FAILED, replace this drive")
		}
		if h.TemperatureC > 0 {
			d.field("Temperature", fmt.Sprintf("%d C", h.TemperatureC))
		}
		if h.PowerOnHours > 0 {
			d.field("Powered on", fmt.Sprintf("%d hours", h.PowerOnHours))
		}
	}
	if disk.PartitionTable != "" {
		d.partitionMap(n)
	}
}

func (d *describer) spaceMap(segments []model.Segment, total uint64) {
	bar, keys := d.g.spaceMap(segments, total, max(8, min(48, d.width-2)))
	d.add(styleUsed, 1, "%s", bar)
	for i, s := range segments {
		d.add(styleText, 1, "%s %-6s %s", keys[i], diagnose.Size(s.Size), s.Name)
	}
}

func (d *describer) partitionMap(n *model.Node) {
	var segments []model.Segment
	gaps := n.Disk.Gaps
	// Partitions are listed in disk order; put each gap before what follows it.
	var at uint64 = 1 << 20
	for _, id := range n.Children {
		c := d.snap.Nodes[id]
		if c.Kind != model.KindPart {
			continue
		}
		if len(gaps) > 0 && gaps[0].Start <= at+(1<<21) {
			segments = append(segments, model.Segment{Name: "not partitioned", Size: gaps[0].Size, Free: true})
			at, gaps = gaps[0].Start+gaps[0].Size, gaps[1:]
		}
		segments = append(segments, model.Segment{Name: c.Name, Size: c.Size})
		at += c.Size
	}
	for _, g := range gaps {
		segments = append(segments, model.Segment{Name: "not partitioned", Size: g.Size, Free: true})
	}
	d.heading("Space map")
	d.spaceMap(segments, n.Size)
}

func (d *describer) raid(n *model.Node) {
	r := n.RAID
	if r == nil {
		return
	}
	d.heading("RAID")
	d.field("Level", r.Level)
	d.field("State", r.State)
	if r.Want > 0 {
		style := styleOK
		if r.Have < r.Want {
			style = styleError
		}
		d.add(style, 1, "Members in sync: %d of %d [%s%s]", r.Have, r.Want,
			strings.Repeat("U", r.Have), strings.Repeat("_", max(0, r.Want-r.Have)))
	}
	d.field("Working", strings.Join(r.Members, " "))
	if len(r.Failed) > 0 {
		d.add(styleError, 1, "Failed: %s", strings.Join(r.Failed, " "))
	}
	d.field("Spares", strings.Join(r.Spares, " "))
	d.field("In progress", r.Sync)
}

func (d *describer) volume(n *model.Node) {
	lv := n.LV
	if lv == nil {
		return
	}
	d.heading("LVM")
	d.field("Volume group", lv.VG)
	d.field("Thin pool", lv.Pool)
	d.field("Snapshot of", lv.Origin)
	d.field("Layout", lv.Segment)
	d.field("Attributes", lv.Attr)
	if !lv.Active {
		d.add(styleDormant, 1, "Not active")
	}
	if n.Kind == model.KindThinPool && lv.HasData {
		d.meter("Data", model.Usage{Used: uint64(float64(n.Size) * lv.DataPercent / 100), Total: n.Size, Fill: true})
		if lv.HasMetadata {
			u := model.Usage{Used: uint64(lv.MetadataPercent * 100), Total: 100_00, Fill: true}
			d.add(styleText, 1, "Metadata:")
			d.add(usageStyle(u), 1, "%s %s", d.g.meter(u.Percent(), max(8, min(40, d.width-7))), percentText(u.Percent()))
		}
		var virtual uint64
		for _, other := range d.snap.Nodes {
			if other.Kind == model.KindThinLV && other.LV.VG == lv.VG && other.LV.Pool == lv.Name {
				virtual += other.Size
			}
		}
		if virtual > n.Size {
			d.add(styleText, 1, "Overcommitted: its volumes add up to %s", diagnose.Size(virtual))
		}
	}
}

func (d *describer) group(n *model.Node) {
	if n.PV != nil {
		d.heading("Physical volume")
		if n.PV.VG == "" && len(n.Hidden) == 0 {
			d.add(styleText, 1, "Not in a volume group")
		}
		d.field("Volume group", n.PV.VG)
		if n.PV.Size > 0 {
			d.field("Free", diagnose.Size(n.PV.Free))
		}
	}
	vg := n.VG
	if vg == nil || vg.Size == 0 {
		return
	}
	d.heading("Space")
	d.field("Free", diagnose.Size(vg.Free))
	d.field("Extent size", diagnose.Size(vg.ExtentSize))
	d.field("Volumes", fmt.Sprint(vg.LVs))
	// Thin volumes live inside their pool, so only the others take space here.
	var segments []model.Segment
	var used uint64
	for _, o := range d.sorted(n.Name) {
		if o.Kind == model.KindThinLV {
			continue
		}
		segments = append(segments, model.Segment{Name: o.Name, Size: o.Size})
		used += o.Size
	}
	if allocated := vg.Size - vg.Free; allocated > used {
		segments = append(segments, model.Segment{Name: "LVM metadata and layout", Size: allocated - used})
	}
	if vg.Free > 0 {
		segments = append(segments, model.Segment{Name: "free", Size: vg.Free, Free: true})
	}
	d.spaceMap(segments, vg.Size)
}

// related lists neighbouring layers with their size and how full they are.
func (d *describer) related(title string, ids []string) {
	if len(ids) == 0 {
		return
	}
	d.heading(title)
	for _, id := range ids {
		n := d.snap.Nodes[id]
		text := n.Name
		if n.Size > 0 {
			text += "  " + diagnose.Size(n.Size)
		}
		if u := n.Usage; u != nil {
			text += fmt.Sprintf("  %s %s", d.g.meter(u.Percent(), 8), strings.TrimSpace(percentText(u.Percent())))
		}
		d.add(styleText, 1, "%s", text)
	}
}

// sorted is the volumes of a group, by name.
func (d *describer) sorted(vg string) []*model.Node {
	var out []*model.Node
	for _, n := range d.snap.Nodes {
		if n.LV != nil && n.LV.VG == vg {
			out = append(out, n)
		}
	}
	slices.SortFunc(out, func(a, b *model.Node) int { return strings.Compare(a.Name, b.Name) })
	return out
}
