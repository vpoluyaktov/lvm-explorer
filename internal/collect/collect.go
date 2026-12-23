// Package collect reads the storage stack from the machine into a model.Snapshot.
package collect

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"sync"
	"time"

	"github.com/vpoluyaktov/lvm-explorer/internal/diagnose"
	"github.com/vpoluyaktov/lvm-explorer/internal/model"
	"github.com/vpoluyaktov/lvm-explorer/internal/system"
)

// smartEvery spares drives: health changes slowly.
const smartEvery = 5 * time.Minute

// Collector gathers snapshots. It is safe for use by one caller at a time.
type Collector struct {
	sys  system.System
	root bool

	mu      sync.Mutex
	smart   map[string]*model.SMART
	smartAt time.Time
}

// New reads through sys; root says whether privileged data can be expected.
func New(sys system.System, root bool) *Collector {
	return &Collector{sys: sys, root: root}
}

// Forget drops cached drive health, for an explicit reload.
func (c *Collector) Forget() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.smart = nil
}

// entry is one kernel block device with the devices directly below it.
type entry struct {
	blockDevice
	parents []string // kernel names
	uuid    dmUUID
	lv      string // device-mapper LV name, for LVM devices
	vg      string
}

type dmUUID struct {
	vg, lv, suffix string
}

func parseDMUUID(s string) dmUUID {
	rest, ok := strings.CutPrefix(strings.TrimSpace(s), "LVM-")
	if !ok || len(rest) < 64 {
		return dmUUID{}
	}
	return dmUUID{vg: rest[:32], lv: rest[32:64], suffix: strings.TrimPrefix(rest[64:], "-")}
}

// splitDM undoes device-mapper naming: "vg-lv[-layer]" with hyphens doubled.
func splitDM(name string) (vg, lv string) {
	const mark = "\x00"
	parts := strings.Split(strings.ReplaceAll(name, "--", mark), "-")
	for i := range parts {
		parts[i] = strings.ReplaceAll(parts[i], mark, "-")
	}
	if len(parts) < 2 {
		return "", name
	}
	return parts[0], parts[1]
}

type state struct {
	entries map[string]*entry // by kernel name
	order   []string
	mounts  map[string]mount
	swaps   map[string][2]uint64
	starts  map[string]uint64 // partition start sectors by kernel name
	ids     map[string]string // kernel name to node ID; absent: not shown
	snap    *model.Snapshot
}

// Collect reads everything once. Only lsblk is essential; anything else that
// fails becomes a note on the snapshot.
func (c *Collector) Collect(ctx context.Context) (*model.Snapshot, error) {
	out, err := c.sys.Run(ctx, "lsblk", "--json", "--bytes", "--output", lsblkColumns)
	if err != nil {
		return nil, fmt.Errorf("list block devices: %w", err)
	}
	devices, err := parseLsblk(out)
	if err != nil {
		return nil, err
	}
	s := &state{
		entries: map[string]*entry{},
		ids:     map[string]string{},
		starts:  map[string]uint64{},
		snap:    &model.Snapshot{Taken: time.Now(), Nodes: map[string]*model.Node{}},
	}
	s.flatten(devices, "")
	c.readMounts(ctx, s)
	c.identify(s)
	c.readStarts(s)
	c.addBlockNodes(s)
	c.addLVNodes(s)
	if c.root {
		c.addLVM(ctx, s)
	} else {
		s.note("LVM details and drive health need sudo to view")
		hideLVM(s)
	}
	c.addRAID(s)
	link(s)
	c.readFstab(s)
	c.addSMART(ctx, s)
	measure(s)
	diagnose.Run(s.snap)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return s.snap, nil
}

func (s *state) note(format string, args ...any) {
	s.snap.Notes = append(s.snap.Notes, fmt.Sprintf(format, args...))
}

// flatten turns lsblk's tree, which repeats devices with several parents, into
// one entry per kernel device.
func (s *state) flatten(devices []blockDevice, parent string) {
	for _, d := range devices {
		if d.KName == "" {
			d.KName = d.Name
		}
		e, seen := s.entries[d.KName]
		if !seen {
			e = &entry{blockDevice: d}
			s.entries[d.KName] = e
			s.order = append(s.order, d.KName)
		}
		if parent != "" && !contains(e.parents, parent) {
			e.parents = append(e.parents, parent)
		}
		s.flatten(d.Children, d.KName)
	}
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func (c *Collector) readMounts(ctx context.Context, s *state) {
	out, err := c.sys.Run(ctx, "findmnt", "--json", "--list", "--bytes", "--output", findmntColumns)
	if err == nil {
		s.mounts, err = parseFindmnt(out)
	}
	if err != nil {
		s.note("Filesystem usage is unknown: %v", err)
	}
	data, err := c.sys.ReadFile("/proc/swaps")
	if err != nil {
		s.note("Swap usage is unknown: %v", err)
		return
	}
	s.swaps = parseSwaps(data)
}

// readStarts finds where partitions begin, for the unpartitioned space.
func (c *Collector) readStarts(s *state) {
	for _, k := range s.order {
		if s.entries[k].Type != "part" {
			continue
		}
		data, err := c.sys.ReadFile("/sys/class/block/" + k + "/start")
		if err != nil {
			s.note("Unpartitioned space is unknown for %s: %v", k, err)
			continue
		}
		s.starts[k] = number(strings.TrimSpace(string(data))).uint()
	}
}

// hidden reports devices that are not part of the storage a user manages:
// optical drives, empty slots and loop-mounted application images.
func hidden(d blockDevice) bool {
	switch {
	case d.Type == "rom" || strings.HasPrefix(d.KName, "fd"):
		return true
	case d.Type == "loop":
		// Without udev (in a container) lsblk cannot name an image's type, so
		// a read-only loop device with nothing on or above it counts too.
		unused := d.RO == "1" && d.FSType == "" && len(d.Children) == 0 && strings.Join(d.Mountpoints, "") == ""
		return d.Size.uint() == 0 || d.FSType == "squashfs" || d.FSType == "erofs" || unused
	}
	return d.Size.uint() == 0 && !strings.HasPrefix(d.KName, "md")
}

// internalLV names the volumes LVM builds others from.
func internalLV(name string) bool {
	for _, mark := range []string{"_tdata", "_tmeta", "_cdata", "_cmeta", "_corig", "_rimage", "_rmeta", "_mimage", "_mlog", "_pmspare", "_cvol", "_wcorig", "_vorigin", "_vdata", "_imeta", "_iorig"} {
		if strings.Contains(name, mark) {
			return true
		}
	}
	return false
}

// identify decides which node, if any, each kernel device belongs to.
func (c *Collector) identify(s *state) {
	for _, k := range s.order {
		e := s.entries[k]
		if strings.HasPrefix(e.KName, "dm-") {
			data, err := c.sys.ReadFile("/sys/class/block/" + e.KName + "/dm/uuid")
			if err != nil {
				s.note("Cannot identify %s: %v", e.Name, err)
			}
			e.uuid = parseDMUUID(string(data))
		}
		switch {
		case e.uuid.lv != "":
			e.vg, e.lv = splitDM(e.Name)
			// "vg-pool-tpool" is the pool and "vg-pool" a stand-in for it.
			// "-real" and "-cow" are the insides of a snapshot.
			switch e.uuid.suffix {
			case "", "pool", "tpool":
				if !internalLV(e.lv) {
					s.ids[k] = lvID(e.vg, e.lv)
				}
			}
		case !hidden(e.blockDevice):
			s.ids[k] = "blk:" + e.Name
		}
	}
}

func lvID(vg, lv string) string { return "lv:" + vg + "/" + lv }
func vgID(vg string) string     { return "vg:" + vg }

func kindOf(d blockDevice) model.Kind {
	switch {
	case d.Type == "disk":
		return model.KindDisk
	case d.Type == "loop":
		return model.KindLoop
	case d.Type == "part":
		return model.KindPart
	case d.Type == "crypt":
		return model.KindCrypt
	case d.Type == "linear" && !strings.HasPrefix(d.KName, "dm-"), strings.HasPrefix(d.Type, "raid"), strings.HasPrefix(d.KName, "md") && !strings.Contains(d.KName, "p"):
		return model.KindRAID
	case strings.HasPrefix(d.KName, "dm-"):
		return model.KindMapper
	}
	return model.KindOther
}

// member is fstype when it marks another layer's data rather than a filesystem.
func member(fstype string) string {
	switch fstype {
	case "LVM2_member", "linux_raid_member", "crypto_LUKS":
		return fstype
	}
	return ""
}

// filesystem describes what e holds; nil for nothing and for members of
// another layer.
func (s *state) filesystem(e *entry) *model.Filesystem {
	mounted := strings.Join(e.Mountpoints, "") != ""
	// A mount counts even when the type of what is mounted is unknown.
	if member(e.FSType) != "" || e.FSType == "" && !mounted {
		return nil
	}
	fs := &model.Filesystem{Type: e.FSType, Label: e.Label, UUID: e.UUID}
	for _, target := range e.Mountpoints {
		if target == "" {
			continue
		}
		fs.Mounted = true
		if target == "[SWAP]" {
			continue
		}
		fs.Mounts = append(fs.Mounts, target)
		if m, ok := s.mounts[target]; ok && fs.Size == 0 {
			fs.Size, fs.Used, fs.Avail, fs.Options = m.Size.uint(), m.Used.uint(), m.Avail.uint(), m.Options
		}
	}
	return fs
}

func (c *Collector) addBlockNodes(s *state) {
	for _, k := range s.order {
		e := s.entries[k]
		id, ok := s.ids[k]
		if !ok || e.uuid.lv != "" {
			continue
		}
		n := &model.Node{
			ID: id, Kind: kindOf(e.blockDevice), Name: e.Name, Path: e.Path,
			Size: e.Size.uint(), ReadOnly: e.RO == "1", FS: s.filesystem(e),
			Member: member(e.FSType), Partitioned: e.PTType != "",
		}
		if n.Kind == model.KindDisk || n.Kind == model.KindLoop {
			n.Disk = &model.Disk{
				Model: e.Model, Serial: e.Serial, Transport: e.Tran,
				Rotational: e.Rota == "1", Removable: e.RM == "1",
				PartitionTable: e.PTType,
			}
		}
		s.snap.Nodes[id] = n
	}
}

// addLVNodes creates logical volumes from what device-mapper shows to everyone.
// Root replaces the guesses with what LVM reports.
func (c *Collector) addLVNodes(s *state) {
	// A snapshot sits on "<origin>-real" next to its own "-cow".
	origins := map[string]string{} // LV uuid to LV name, for LVs with -real
	for _, k := range s.order {
		if e := s.entries[k]; e.uuid.suffix == "real" {
			origins[e.uuid.lv] = e.lv
		}
	}
	for _, k := range s.order {
		e := s.entries[k]
		id, ok := s.ids[k]
		if !ok || e.uuid.lv == "" {
			continue
		}
		n := s.snap.Nodes[id]
		if n == nil {
			n = &model.Node{ID: id, Kind: model.KindLV, Name: e.lv, LV: &model.LV{VG: e.vg, Name: e.lv, Active: true}}
			s.snap.Nodes[id] = n
		}
		if e.uuid.suffix != "tpool" {
			n.Path, n.Size, n.ReadOnly = e.Path, e.Size.uint(), e.RO == "1"
			n.Member, n.Partitioned = member(e.FSType), e.PTType != ""
			if fs := s.filesystem(e); fs != nil {
				n.FS = fs
			}
		}
		if e.uuid.suffix == "tpool" || e.uuid.suffix == "pool" {
			n.Kind, n.ReadOnly = model.KindThinPool, false
			n.Size = e.Size.uint()
		}
		for _, p := range e.parents {
			parent := s.entries[p]
			if parent == nil || parent.uuid.vg != e.uuid.vg || parent.uuid.lv == e.uuid.lv && parent.uuid.suffix != "" {
				continue
			}
			switch {
			case parent.uuid.suffix == "tpool":
				n.Kind, n.LV.Pool = model.KindThinLV, parent.lv
			case parent.uuid.suffix == "real" && parent.uuid.lv != e.uuid.lv:
				n.Kind, n.LV.Origin = model.KindSnapshot, origins[parent.uuid.lv]
				// lsblk gives the origin's size; the space it has is the COW's.
				n.Size = s.cowSize(e.uuid.lv)
			}
		}
	}
}

func (s *state) cowSize(lvUUID string) uint64 {
	for _, e := range s.entries {
		if e.uuid.lv == lvUUID && e.uuid.suffix == "cow" {
			return e.Size.uint()
		}
	}
	return 0
}

// pvBelow finds the physical volumes an LVM device rests on, looking through
// other devices of the same volume group.
func (s *state) pvBelow(k, vg string, seen map[string]bool, out map[string]bool) {
	for _, p := range s.entries[k].parents {
		if seen[p] {
			continue
		}
		seen[p] = true
		if s.entries[p].uuid.vg == vg {
			s.pvBelow(p, vg, seen, out)
		} else if id, ok := s.ids[p]; ok {
			out[id] = true
		}
	}
}

func (s *state) vgNode(name string) *model.Node {
	n := s.snap.Nodes[vgID(name)]
	if n == nil {
		n = &model.Node{ID: vgID(name), Kind: model.KindVG, Name: name, VG: &model.VG{}}
		s.snap.Nodes[n.ID] = n
	}
	return n
}

// hideLVM records what a regular user cannot see, and joins volume groups to
// the devices their active volumes rest on.
func hideLVM(s *state) {
	for _, k := range s.order {
		e := s.entries[k]
		if e.uuid.lv == "" {
			continue
		}
		vg := s.vgNode(e.vg)
		below := map[string]bool{}
		s.pvBelow(k, e.uuid.vg, map[string]bool{}, below)
		for id := range below {
			if pv := s.snap.Nodes[id]; pv != nil && pv.PV == nil {
				pv.PV = &model.PV{VG: vg.Name}
			}
		}
	}
	for _, n := range s.snap.Nodes {
		switch {
		case n.Kind == model.KindVG:
			n.Hidden = []string{"size and free space", "inactive volumes"}
		case n.LV != nil:
			n.Hidden = []string{"LVM attributes"}
			if n.Kind == model.KindThinPool || n.Kind == model.KindSnapshot || n.Kind == model.KindThinLV {
				n.Hidden = []string{"how full it is", "LVM attributes"}
			}
		}
	}
	for _, k := range s.order {
		e := s.entries[k]
		n := s.snap.Nodes[s.ids[k]]
		if n != nil && e.FSType == "LVM2_member" {
			if n.PV == nil {
				n.PV = &model.PV{}
			}
			n.Hidden = append(n.Hidden, "physical volume usage")
		}
	}
}

const (
	vgColumns = "vg_uuid,vg_name,vg_size,vg_free,vg_extent_size,pv_count,lv_count,vg_missing_pv_count"
	lvColumns = "lv_uuid,lv_name,vg_name,lv_attr,lv_size,origin,pool_lv,data_percent,metadata_percent,segtype,lv_path,lv_active"
	pvColumns = "pv_name,vg_name,pv_size,pv_free,pv_missing"
)

func (c *Collector) report(ctx context.Context, s *state, tool, section, columns string) []map[string]number {
	out, err := c.sys.Run(ctx, tool, "--reportformat", "json", "--units", "b", "--nosuffix", "--options", columns)
	if errors.Is(err, system.ErrNotInstalled) {
		return nil
	}
	rows, parseErr := parseReport(out, section)
	// LVM still prints what it could read when a device is missing.
	switch {
	case err != nil:
		s.note("LVM report incomplete: %v", err)
	case parseErr != nil:
		s.note("LVM report unreadable: %v", parseErr)
	}
	return rows
}

func (c *Collector) addLVM(ctx context.Context, s *state) {
	for _, r := range c.report(ctx, s, "vgs", "vg", vgColumns) {
		n := s.vgNode(string(r["vg_name"]))
		n.Size = r["vg_size"].uint()
		n.VG = &model.VG{
			UUID: string(r["vg_uuid"]),
			Size: n.Size, Free: r["vg_free"].uint(), ExtentSize: r["vg_extent_size"].uint(),
			PVs: int(r["pv_count"].uint()), LVs: int(r["lv_count"].uint()),
			MissingPVs: int(r["vg_missing_pv_count"].uint()),
		}
	}
	for _, r := range c.report(ctx, s, "lvs", "lv", lvColumns) {
		s.addLV(r)
	}
	byPath := map[string]*model.Node{}
	for k, id := range s.ids {
		e := s.entries[k]
		if n := s.snap.Nodes[id]; n != nil {
			byPath[e.Path], byPath["/dev/"+e.KName] = n, n
		}
	}
	for _, r := range c.report(ctx, s, "pvs", "pv", pvColumns) {
		n := byPath[string(r["pv_name"])]
		if n == nil {
			if vg := string(r["vg_name"]); vg != "" {
				s.note("Physical volume %s of %s is not among the block devices", r["pv_name"], vg)
			}
			continue
		}
		n.PV = &model.PV{
			VG: string(r["vg_name"]), Size: r["pv_size"].uint(), Free: r["pv_free"].uint(),
			Missing: r["pv_missing"] != "",
		}
		if n.PV.VG != "" {
			s.vgNode(n.PV.VG)
		}
	}
}

func (s *state) addLV(r map[string]number) {
	vg, name := string(r["vg_name"]), strings.Trim(string(r["lv_name"]), "[]")
	if vg == "" || name == "" || strings.HasPrefix(string(r["lv_name"]), "[") {
		return
	}
	id := lvID(vg, name)
	n := s.snap.Nodes[id]
	if n == nil { // inactive: not in device-mapper
		n = &model.Node{ID: id, Name: name}
		s.snap.Nodes[id] = n
		s.vgNode(vg)
	}
	attr := string(r["lv_attr"])
	lv := &model.LV{
		VG: vg, Name: name, UUID: string(r["lv_uuid"]), Attr: attr, Segment: string(r["segtype"]),
		Origin: strings.Trim(string(r["origin"]), "[]"), Pool: strings.Trim(string(r["pool_lv"]), "[]"),
		Active: r["lv_active"] == "active",
	}
	lv.DataPercent, lv.HasData = r["data_percent"].float()
	lv.MetadataPercent, lv.HasMetadata = r["metadata_percent"].float()
	n.LV, n.Size, n.Kind = lv, r["lv_size"].uint(), model.KindLV
	if path := string(r["lv_path"]); path != "" {
		n.Path = path
	}
	switch {
	case lv.Segment == "thin-pool":
		n.Kind = model.KindThinPool
	case lv.Segment == "thin":
		n.Kind = model.KindThinLV
	case strings.HasPrefix(attr, "s") || strings.HasPrefix(attr, "S"):
		n.Kind = model.KindSnapshot
		// The fifth attribute is the state: I invalid, S suspended invalid.
		// A capital S first only means that it is being merged.
		lv.Invalid = len(attr) > 4 && (attr[4] == 'I' || attr[4] == 'S')
	}
}

// addRAID attaches /proc/mdstat to the arrays.
func (c *Collector) addRAID(s *state) {
	data, err := c.sys.ReadFile("/proc/mdstat")
	if err != nil {
		return // no md support in this kernel
	}
	for name, raid := range parseMdstat(data) {
		k := name
		id, ok := s.ids[k]
		if !ok {
			s.ids[k] = "blk:" + name
			id = s.ids[k]
			s.snap.Nodes[id] = &model.Node{ID: id, Kind: model.KindRAID, Name: name, Path: "/dev/" + name}
		}
		s.snap.Nodes[id].RAID = raid
	}
}

// readFstab notes which devices are meant to be mounted at boot.
func (c *Collector) readFstab(s *state) {
	data, err := c.sys.ReadFile("/etc/fstab")
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			s.note("/etc/fstab is unreadable: %v", err)
		}
		return
	}
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || strings.HasPrefix(f[0], "#") {
			continue
		}
		for _, n := range s.snap.Nodes {
			if names(n, f[0]) {
				n.Fstab = append(n.Fstab, f[1])
			}
		}
	}
}

// names reports whether an fstab source means this node.
func names(n *model.Node, source string) bool {
	source = strings.Trim(source, `"`)
	if key, value, ok := strings.Cut(source, "="); ok {
		value = strings.Trim(value, `"`)
		return n.FS != nil && (key == "UUID" && value == n.FS.UUID || key == "LABEL" && value == n.FS.Label)
	}
	if uuid, ok := strings.CutPrefix(source, "/dev/disk/by-uuid/"); ok {
		return n.FS != nil && uuid == n.FS.UUID
	}
	if n.LV != nil {
		mapper := strings.ReplaceAll(n.LV.VG, "-", "--") + "-" + strings.ReplaceAll(n.LV.Name, "-", "--")
		return source == "/dev/"+n.LV.VG+"/"+n.LV.Name || source == "/dev/mapper/"+mapper
	}
	return n.Path != "" && source == n.Path
}
