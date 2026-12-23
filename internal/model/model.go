// Package model holds the storage stack as the collector sees it and the UI draws it.
package model

import "time"

// Kind is the layer a node belongs to.
type Kind string

// Node kinds.
const (
	KindDisk     Kind = "disk"
	KindLoop     Kind = "loop"
	KindPart     Kind = "part"
	KindRAID     Kind = "raid"
	KindCrypt    Kind = "crypt"
	KindVG       Kind = "vg"
	KindLV       Kind = "lv"
	KindThinPool Kind = "thinpool"
	KindThinLV   Kind = "thin"
	KindSnapshot Kind = "snapshot"
	KindMapper   Kind = "dm" // any other device-mapper target
	KindOther    Kind = "other"
)

// Severity ranks a warning.
type Severity int

// Severities, least urgent first.
const (
	Info Severity = iota
	Warning
	Critical
)

// Usage is how full something is. Meaning names what "used" counts.
type Usage struct {
	Used, Total uint64
	Meaning     string
	// Fill marks space that is a problem when it runs out, unlike space that
	// is merely allocated.
	Fill bool
}

// Percent is Used of Total, 0..100.
func (u Usage) Percent() float64 {
	if u.Total == 0 {
		return 0
	}
	return min(100, 100*float64(u.Used)/float64(u.Total))
}

// Filesystem is what a block device is formatted with.
type Filesystem struct {
	Type, Label, UUID string
	Mounts            []string
	Options           string
	Mounted           bool
	// Size, Used and Avail are known only when mounted. Used+Avail is less than
	// Size where the filesystem reserves blocks.
	Size, Used, Avail uint64
}

// Disk describes a whole drive.
type Disk struct {
	Model, Serial, Transport string
	Rotational, Removable    bool
	PartitionTable           string
	Gaps                     []Segment // space no partition covers
	SMART                    *SMART
}

// SMART is the health a drive reports about itself.
type SMART struct {
	Passed       bool
	HasVerdict   bool
	TemperatureC int
	PowerOnHours uint64
	Note         string // why there is no verdict
}

// Segment is a stretch of a device or volume group, for the space map.
type Segment struct {
	Name        string
	Start, Size uint64
	Free        bool
}

// RAID is the md state from /proc/mdstat.
type RAID struct {
	Level           string
	State           string // active, inactive, ...
	Want, Have      int    // member slots, and how many are in sync
	Members, Failed []string
	Spares          []string
	Sync            string // "recovery = 12.0%" while one runs
}

// Degraded reports missing or failed members.
func (r RAID) Degraded() bool { return len(r.Failed) > 0 || r.Have < r.Want }

// PV is the LVM physical volume on a block device.
type PV struct {
	VG         string
	Size, Free uint64
	Missing    bool
}

// VG is a volume group.
type VG struct {
	Size, Free, ExtentSize uint64
	PVs, LVs, MissingPVs   int
	UUID                   string
}

// LV is a logical volume of any sort.
type LV struct {
	VG, Name, Origin, Pool, Attr, Segment string
	UUID                                  string
	Active                                bool
	HasData, HasMetadata                  bool
	DataPercent, MetadataPercent          float64
	Invalid                               bool // snapshot that ran out of space
}

// Node is one layer of the stack. A node with several parents (a RAID array,
// a volume group) appears once in Snapshot.Nodes.
type Node struct {
	ID         string // stable across refreshes
	Kind       Kind
	Name, Path string
	Size       uint64
	ReadOnly   bool

	FS   *Filesystem
	Disk *Disk
	RAID *RAID
	PV   *PV
	VG   *VG
	LV   *LV

	// Usage drives the bar; nil when there is nothing to measure.
	Usage *Usage
	// Member is the signature that says another layer's data is on this
	// device: LVM2_member, linux_raid_member or crypto_LUKS. It is kept even
	// when nothing is using the device at the moment.
	Member string
	// Partitioned reports a partition table, as on a virtual machine's disk.
	Partitioned bool
	// Fstab lists where /etc/fstab would mount this.
	Fstab []string
	// Hidden lists what could not be read without root.
	Hidden []string

	Parents, Children []string
}

// Problem is something worth the user's attention.
type Problem struct {
	Severity Severity
	NodeID   string
	Text     string
}

// Snapshot is the whole stack at one moment.
type Snapshot struct {
	Taken    time.Time
	Nodes    map[string]*Node
	Roots    []string
	Problems []Problem // most severe first
	Notes    []string  // what could not be collected, and why
}
