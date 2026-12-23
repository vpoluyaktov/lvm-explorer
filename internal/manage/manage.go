// Package manage decides whether a change is safe and which commands make it.
// It runs nothing: Plan works only on a snapshot, so every refusal is testable.
package manage

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/vpoluyaktov/lvm-explorer/internal/diagnose"
	"github.com/vpoluyaktov/lvm-explorer/internal/model"
)

// Op is a kind of change.
type Op string

// The changes on offer.
const (
	Extend   Op = "extend"
	Create   Op = "create"
	Snapshot Op = "snapshot"
	Reduce   Op = "reduce"
	Remove   Op = "remove"
)

// Request is what the user asked for.
type Request struct {
	Op   Op
	Node string // the volume, or the group or pool to create in
	Name string // of the new volume or snapshot
	// Size is "2G", "512M" or "50%FREE": the amount to add for Extend, the new
	// total for Reduce, the size of the new volume otherwise.
	Size   string
	FSType string // for Create: "", "ext4" or "xfs"
}

// Plan is a change that passed every check, ready to be shown and confirmed.
type Plan struct {
	Title    string
	Commands [][]string
	Effects  []string // what will be different afterwards
	Warnings []string
	// Confirm, when set, is what the user must type: the change destroys data.
	Confirm string
	// subject identifies the volume or group as it was, so that another one
	// under the same name is not taken for it.
	subject string
}

// Equal reports whether two plans would do the same thing.
func (p Plan) Equal(q Plan) bool {
	return p.subject == q.subject && p.Confirm == q.Confirm &&
		slices.EqualFunc(p.Commands, q.Commands, slices.Equal[[]string]) &&
		slices.Equal(p.Effects, q.Effects) && slices.Equal(p.Warnings, q.Warnings)
}

// subject is what must not have changed between confirming and running.
func subject(n *model.Node) string {
	s := fmt.Sprintf("%s size=%d member=%s partitioned=%t", n.ID, n.Size, n.Member, n.Partitioned)
	if n.LV != nil {
		s += " lv=" + n.LV.UUID
	}
	if n.VG != nil {
		s += " vg=" + n.VG.UUID
	}
	if n.FS != nil {
		s += " fs=" + n.FS.Type + " " + n.FS.UUID
	}
	return s
}

// minXFS is the smallest filesystem mkfs.xfs will make.
const minXFS = 300 << 20

// Ops lists the changes that make sense for a kind of node. Whether one is
// safe for this particular node is Plan's decision.
func Ops(n *model.Node) []Op {
	if n == nil {
		return nil
	}
	switch n.Kind {
	case model.KindVG:
		return []Op{Create}
	case model.KindLV, model.KindThinLV:
		return []Op{Extend, Snapshot, Reduce, Remove}
	case model.KindThinPool:
		return []Op{Extend, Create, Remove}
	case model.KindSnapshot:
		return []Op{Extend, Remove}
	}
	return nil
}

type planner struct {
	snap *model.Snapshot
	req  Request
	n    *model.Node
	vg   *model.Node
	plan Plan
}

// ErrNeedInput means the volume passed every check that does not depend on a
// name or size the user has yet to give.
var ErrNeedInput = errors.New("a name or size is needed")

func refuse(format string, args ...any) error { return fmt.Errorf(format, args...) }

// Make checks a request against a snapshot and returns the commands for it,
// or the reason it is refused.
func Make(snap *model.Snapshot, req Request) (Plan, error) {
	if snap == nil {
		return Plan{}, refuse("the storage has not been read yet")
	}
	n := snap.Nodes[req.Node]
	if n == nil {
		return Plan{}, refuse("the volume is no longer there")
	}
	if !slices.Contains(Ops(n), req.Op) {
		return Plan{}, refuse("cannot %s %s", req.Op, n.Name)
	}
	p := &planner{snap: snap, req: req, n: n}
	name := n.Name
	if n.LV != nil {
		name = n.LV.VG
		if n.LV.Attr == "" {
			return Plan{}, refuse("LVM did not report this volume, so it cannot be changed safely")
		}
	}
	p.vg = snap.Nodes["vg:"+name]
	if p.vg == nil || p.vg.VG == nil || p.vg.VG.Size == 0 || p.vg.VG.ExtentSize == 0 {
		return Plan{}, refuse("LVM did not report volume group %s", name)
	}
	if !validName(p.vg.Name) || n.LV != nil && !validName(n.LV.Name) {
		return Plan{}, refuse("unexpected characters in a volume name")
	}
	if p.vg.VG.MissingPVs > 0 {
		return Plan{}, refuse("volume group %s is missing a physical volume: repair it first", p.vg.Name)
	}
	// While a snapshot is merged back LVM hides it, so nothing about the
	// origin can be trusted.
	if n.LV != nil && (strings.HasPrefix(n.LV.Attr, "O") || strings.HasPrefix(n.LV.Attr, "S")) {
		return Plan{}, refuse("a snapshot is being merged: activate the volume to finish the merge first")
	}
	p.plan.subject = subject(n)
	var err error
	switch req.Op {
	case Extend:
		err = p.extend()
	case Create:
		err = p.create()
	case Snapshot:
		err = p.snapshot()
	case Reduce:
		err = p.reduce()
	case Remove:
		err = p.remove()
	}
	if err != nil {
		return Plan{}, err
	}
	p.degraded()
	return p.plan, nil
}

var nameRe = regexp.MustCompile(`^[A-Za-z0-9+_.][A-Za-z0-9+_.-]*$`)

// validName keeps names that cannot be read as an option or a path.
func validName(s string) bool {
	return len(s) <= 127 && s != "." && s != ".." && nameRe.MatchString(s)
}

func (p *planner) newName() (string, error) {
	name := p.req.Name
	if !validName(name) {
		return "", refuse("a name uses letters, digits and + _ . - and does not start with -")
	}
	for _, reserved := range []string{"_cdata", "_cmeta", "_corig", "_cvol", "_iorig", "_imeta", "_mimage", "_mlog", "_pmspare", "_rimage", "_rmeta", "_tdata", "_tmeta", "_vdata", "_vorigin", "_wcorig"} {
		if strings.Contains(name, reserved) {
			return "", refuse("LVM reserves %q in names", reserved)
		}
	}
	if strings.HasPrefix(name, "snapshot") || strings.HasPrefix(name, "pvmove") {
		return "", refuse("LVM reserves names starting with snapshot and pvmove")
	}
	if p.snap.Nodes["lv:"+p.vg.Name+"/"+name] != nil {
		return "", refuse("%s already has a volume called %s", p.vg.Name, name)
	}
	return name, nil
}

var sizeRe = regexp.MustCompile(`^\+?([0-9]+(?:\.[0-9]+)?)\s*([KMGT])(?:I?B)?$`)

// ParseSize reads "512M", "1.5G" or "50%FREE" (of free) as bytes, rounded up
// to whole extents.
func ParseSize(text string, free, extent uint64) (uint64, error) {
	text = strings.ToUpper(strings.TrimSpace(text))
	var bytes uint64
	if percent, ok := strings.CutSuffix(text, "%FREE"); ok {
		v, err := strconv.ParseUint(percent, 10, 64)
		if err != nil || v == 0 || v > 100 {
			return 0, errors.New("a share of the free space is 1%FREE to 100%FREE")
		}
		// Rounded down, so that 100% is exactly what there is.
		bytes = free/100*v + free%100*v/100
		bytes -= bytes % extent
	} else {
		m := sizeRe.FindStringSubmatch(text)
		if m == nil {
			return 0, errors.New("give a size such as 500M, 2G or 50%FREE")
		}
		v, err := strconv.ParseFloat(m[1], 64)
		if err != nil || v > 1<<20 {
			return 0, errors.New("that size is out of range")
		}
		bytes = uint64(v * float64(uint64(1)<<(10*(1+strings.Index("KMGT", m[2])))))
		bytes = (bytes + extent - 1) / extent * extent
	}
	if bytes == 0 {
		return 0, errors.New("the size is zero")
	}
	return bytes, nil
}

// lvSize writes bytes the way LVM reads them.
func lvSize(n uint64) string {
	if n%(1<<20) == 0 {
		return strconv.FormatUint(n>>20, 10) + "m"
	}
	return strconv.FormatUint(n, 10) + "b"
}

func (p *planner) size(free uint64) (uint64, error) {
	return ParseSize(p.req.Size, free, p.vg.VG.ExtentSize)
}

func (p *planner) command(argv ...string) { p.plan.Commands = append(p.plan.Commands, argv) }

func (p *planner) effect(format string, args ...any) {
	p.plan.Effects = append(p.plan.Effects, fmt.Sprintf(format, args...))
}

func (p *planner) warn(format string, args ...any) {
	p.plan.Warnings = append(p.plan.Warnings, fmt.Sprintf(format, args...))
}

func (p *planner) target() string { return p.vg.Name + "/" + p.n.LV.Name }

func (p *planner) device(name string) string { return "/dev/" + p.vg.Name + "/" + name }

// need refuses when the group cannot give n more bytes.
func (p *planner) need(n uint64) error {
	if n > p.vg.VG.Free {
		return refuse("%s has %s free, %s is needed", p.vg.Name, diagnose.Size(p.vg.VG.Free), diagnose.Size(n))
	}
	return nil
}

// holders are the other layers built on this volume: LUKS, RAID, LVM, partitions.
func (p *planner) holders() []string {
	var out []string
	for _, id := range p.n.Children {
		if c := p.snap.Nodes[id]; c != nil && (c.LV == nil || c.LV.VG != p.vg.Name) {
			out = append(out, c.Name)
		}
	}
	return out
}

// dependants are the volumes that exist only because this one does.
func (p *planner) dependants() (snapshots, thin []string) {
	for _, o := range p.snap.Nodes {
		if o.LV == nil || o.LV.VG != p.vg.Name || o == p.n {
			continue
		}
		if o.LV.Origin == p.n.LV.Name {
			snapshots = append(snapshots, o.LV.Name)
		}
		// Thin pools and VDO pools alike: lvremove takes their volumes with them.
		if o.LV.Pool == p.n.LV.Name {
			thin = append(thin, o.LV.Name)
		}
	}
	slices.Sort(snapshots)
	slices.Sort(thin)
	return snapshots, thin
}

func (p *planner) mounted() bool { return p.n.FS != nil && p.n.FS.Mounted }

// open reports LVM's "device open" flag, which also sees users that mounts do
// not show, such as a virtual machine or a mount in a container.
func (p *planner) open() bool { a := p.n.LV.Attr; return len(a) > 5 && a[5] == 'o' }

func (p *planner) where() string {
	if len(p.n.FS.Mounts) == 0 {
		return "in use as swap"
	}
	return "mounted on " + strings.Join(p.n.FS.Mounts, ", ")
}

func (p *planner) extend() error {
	free := p.vg.VG.Free
	virtual := p.n.Kind == model.KindThinLV
	var resize []string
	grows := ""
	switch {
	case p.n.Kind == model.KindThinPool, p.n.Kind == model.KindSnapshot:
		// Only the space behind it grows.
		if p.n.LV.Invalid {
			return refuse("this snapshot already ran out of space and cannot be recovered: remove it")
		}
	case len(p.holders()) > 0:
		return refuse("%s is built on this volume; resizing through it is not supported", strings.Join(p.holders(), ", "))
	case p.n.Member == "crypto_LUKS":
		return refuse("this volume holds a LUKS container; resizing through LUKS is not supported")
	case p.n.Member != "" || p.n.PV != nil:
		return refuse("this volume holds an LVM physical volume or RAID member; resizing through it is not supported")
	case p.n.FS == nil:
		if p.n.Partitioned {
			p.warn("The volume has a partition table. Only the volume grows, not the partitions.")
		} else {
			p.warn("No filesystem was found on the volume, so only the volume grows.")
		}
	default:
		switch p.n.FS.Type {
		case "ext2", "ext3", "ext4":
		case "xfs":
			if !p.mounted() {
				return refuse("XFS can only grow while it is mounted: mount it first")
			}
		case "swap":
			return refuse("growing swap means recreating it: turn it off and do that by hand")
		default:
			return refuse("growing a %q volume is not supported", p.n.FS.Type)
		}
		if p.n.ReadOnly || p.mounted() && slices.Contains(strings.Split(p.n.FS.Options, ","), "ro") {
			return refuse("the filesystem is read-only")
		}
		resize = []string{"--resizefs"}
		grows = " and its " + p.n.FS.Type + " filesystem"
	}
	if p.req.Size == "" {
		return ErrNeedInput
	}
	add, err := p.size(free)
	if err != nil {
		return err
	}
	if !virtual {
		if err := p.need(add); err != nil {
			return err
		}
	}
	argv := append([]string{"lvextend", "--size", "+" + lvSize(add)}, resize...)
	p.command(append(argv, p.target())...)
	p.plan.Title = "Extend " + p.target()
	p.effect("%s%s grows by %s, from %s to %s.", p.target(), grows, diagnose.Size(add), diagnose.Size(p.n.Size), diagnose.Size(p.n.Size+add))
	if virtual {
		p.warn("A thin volume takes pool space only as data is written; the pool can run out.")
	} else {
		p.effect("%s keeps %s free.", p.vg.Name, diagnose.Size(free-add))
	}
	return nil
}

func (p *planner) create() error {
	if p.req.Name == "" || p.req.Size == "" {
		return ErrNeedInput
	}
	name, err := p.newName()
	if err != nil {
		return err
	}
	switch p.req.FSType {
	case "", "ext4", "xfs":
	default:
		return refuse("unknown filesystem %q", p.req.FSType)
	}
	thin := p.n.Kind == model.KindThinPool
	free := p.vg.VG.Free
	if thin && strings.Contains(p.req.Size, "%") {
		return refuse("give the size of a thin volume in M, G or T")
	}
	size, err := p.size(free)
	if err != nil {
		return err
	}
	if p.req.FSType == "xfs" && size < minXFS {
		return refuse("XFS needs at least %s", diagnose.Size(minXFS))
	}
	argv := []string{"lvcreate", "--yes", "--name", name}
	if thin {
		argv = append(argv, "--virtualsize", lvSize(size), "--thinpool", p.n.LV.Name, p.vg.Name)
		p.warn("A thin volume takes pool space only as data is written; the pool can run out.")
	} else {
		if err := p.need(size); err != nil {
			return err
		}
		argv = append(argv, "--wipesignatures", "y", "--size", lvSize(size), p.vg.Name)
		p.effect("%s keeps %s free.", p.vg.Name, diagnose.Size(free-size))
	}
	p.command(argv...)
	p.plan.Title = "Create " + p.vg.Name + "/" + name
	p.effect("New %s volume %s.", diagnose.Size(size), p.device(name))
	if p.req.FSType != "" {
		p.command("mkfs."+p.req.FSType, "-q", p.device(name))
		p.effect("Formatted as %s. It is not mounted and not added to /etc/fstab.", p.req.FSType)
	}
	return nil
}

func (p *planner) snapshot() error {
	if p.n.FS != nil && p.n.FS.Type == "swap" {
		return refuse("a snapshot of swap space is of no use")
	}
	if p.req.Name == "" || p.req.Size == "" && p.n.Kind != model.KindThinLV {
		return ErrNeedInput
	}
	name, err := p.newName()
	if err != nil {
		return err
	}
	p.plan.Title = "Snapshot " + p.target()
	if p.n.Kind == model.KindThinLV {
		p.command("lvcreate", "--snapshot", "--name", name, p.target())
		p.effect("New thin snapshot %s. It shares the pool and is not activated.", p.device(name))
		p.warn("Writes to %s now take extra pool space; watch the pool.", p.n.Name)
		return nil
	}
	size, err := p.size(p.vg.VG.Free)
	if err != nil {
		return err
	}
	if err := p.need(size); err != nil {
		return err
	}
	p.command("lvcreate", "--snapshot", "--name", name, "--size", lvSize(size), p.target())
	p.effect("New snapshot %s with %s for changed blocks.", p.device(name), diagnose.Size(size))
	p.effect("%s keeps %s free.", p.vg.Name, diagnose.Size(p.vg.VG.Free-size))
	if size < p.n.Size {
		p.warn("The snapshot is lost once more than %s of %s has changed.", diagnose.Size(size), diagnose.Size(p.n.Size))
	}
	return nil
}

func (p *planner) reduce() error {
	switch {
	case p.n.FS == nil:
		return refuse("no filesystem was found, so there is no telling what shrinking would destroy")
	case p.n.FS.Type == "xfs":
		return refuse("XFS cannot be shrunk")
	case p.n.FS.Type != "ext2" && p.n.FS.Type != "ext3" && p.n.FS.Type != "ext4":
		return refuse("shrinking a %s volume is not supported", p.n.FS.Type)
	case p.mounted():
		return refuse("the filesystem is %s: unmount it first", p.where())
	case p.open():
		return refuse("the volume is open by another program")
	case len(p.holders()) > 0:
		return refuse("%s is built on this volume", strings.Join(p.holders(), ", "))
	case !p.n.LV.Active:
		return refuse("the volume is not active: activate it first")
	}
	if snapshots, _ := p.dependants(); len(snapshots) > 0 {
		return refuse("remove its snapshots first: %s", strings.Join(snapshots, ", "))
	}
	if p.req.Size == "" {
		return ErrNeedInput
	}
	if strings.Contains(p.req.Size, "%") || strings.HasPrefix(strings.TrimSpace(p.req.Size), "+") {
		return refuse("give the new total size, such as 2G")
	}
	size, err := p.size(0)
	if err != nil {
		return err
	}
	if size >= p.n.Size {
		return refuse("the new size must be smaller than %s", diagnose.Size(p.n.Size))
	}
	p.command("lvreduce", "--yes", "--resizefs", "--size", lvSize(size), p.target())
	p.plan.Title, p.plan.Confirm = "Reduce "+p.target(), p.n.LV.Name
	p.effect("The filesystem is checked and shrunk, then the volume, from %s to %s.", diagnose.Size(p.n.Size), diagnose.Size(size))
	p.warn("Have a backup: a failure part way can lose data. It stops if the files do not fit.")
	return nil
}

func (p *planner) remove() error {
	snapshots, thin := p.dependants()
	switch {
	case len(thin) > 0:
		return refuse("the pool still holds volumes: %s", strings.Join(thin, ", "))
	case len(snapshots) > 0:
		return refuse("remove its snapshots first: %s", strings.Join(snapshots, ", "))
	case p.mounted():
		return refuse("the volume is %s", p.where())
	case len(p.holders()) > 0:
		return refuse("%s is built on this volume", strings.Join(p.holders(), ", "))
	case p.n.FS != nil && p.n.FS.Type == "swap" && p.n.Usage != nil:
		return refuse("the volume is in use as swap")
	// An empty pool is "open" through its own internal device.
	case p.open() && p.n.Kind != model.KindThinPool:
		return refuse("the volume is open by another program")
	case p.n.PV != nil || p.n.Member == "LVM2_member":
		return refuse("the volume is an LVM physical volume")
	case p.n.Member == "linux_raid_member":
		return refuse("the volume is a member of a RAID array")
	}
	p.command("lvremove", "--yes", p.target())
	p.plan.Title, p.plan.Confirm = "Remove "+p.target(), p.n.LV.Name
	p.effect("%s (%s) is deleted and cannot be recovered.", p.target(), diagnose.Size(p.n.Size))
	switch {
	case p.n.Kind == model.KindThinPool || p.n.Kind == model.KindSnapshot:
	case !p.n.LV.Active:
		p.warn("The volume is not active, so what is on it is unknown.")
	case p.n.Member == "crypto_LUKS":
		p.warn("It holds an encrypted LUKS container, and whatever is inside it.")
	case p.n.Partitioned:
		p.warn("It has a partition table: it may be the disk of a virtual machine.")
	case p.n.FS != nil:
		p.warn("It holds %s data.", p.n.FS.Type)
	default:
		p.warn("No filesystem was recognised on it, but it may still hold data.")
	}
	if len(p.n.Fstab) > 0 {
		p.warn("/etc/fstab still mounts it on %s: remove that line, or the next boot may stop there.", strings.Join(p.n.Fstab, ", "))
	}
	return nil
}

// degraded warns when the group rests on an array that has lost a member.
func (p *planner) degraded() {
	seen := map[string]bool{}
	var walk func(n *model.Node)
	walk = func(n *model.Node) {
		for _, id := range n.Parents {
			parent := p.snap.Nodes[id]
			if parent == nil || seen[id] {
				continue
			}
			seen[id] = true
			if parent.RAID != nil && parent.RAID.Degraded() {
				p.warn("%s under this volume group is degraded: repair it before relying on the change.", parent.Name)
			}
			walk(parent)
		}
	}
	walk(p.vg)
}
