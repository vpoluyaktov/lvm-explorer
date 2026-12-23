package manage

import (
	"errors"
	"strings"
	"testing"

	"github.com/vpoluyaktov/lvm-explorer/internal/collect"
	"github.com/vpoluyaktov/lvm-explorer/internal/demo"
	"github.com/vpoluyaktov/lvm-explorer/internal/model"
)

func snapshot(t *testing.T) *model.Snapshot {
	t.Helper()
	s, err := collect.New(demo.System(true), true).Collect(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// unmounted pretends a volume was unmounted and closed.
func unmounted(s *model.Snapshot, id string) {
	n := s.Nodes[id]
	n.FS.Mounted, n.FS.Mounts = false, nil
	n.LV.Attr = n.LV.Attr[:5] + "-" + n.LV.Attr[6:]
}

func commands(p Plan) string {
	var lines []string
	for _, c := range p.Commands {
		lines = append(lines, strings.Join(c, " "))
	}
	return strings.Join(lines, "; ")
}

func TestPlans(t *testing.T) {
	for name, tt := range map[string]struct {
		req     Request
		setup   func(*model.Snapshot)
		want    string
		confirm string
		warning string
	}{
		"extend xfs": {req: Request{Op: Extend, Node: "lv:data/media", Size: "1G"},
			want: "lvextend --size +1024m --resizefs data/media", warning: "degraded"},
		"extend ext4 by share": {req: Request{Op: Extend, Node: "lv:system/root", Size: "100%FREE"},
			want: "lvextend --size +6140m --resizefs system/root"},
		"extend raw volume": {req: Request{Op: Extend, Node: "lv:data/spare", Size: "1m"},
			want: "lvextend --size +4m data/spare", warning: "No filesystem"},
		"extend pool": {req: Request{Op: Extend, Node: "lv:data/pool", Size: "1G"},
			want: "lvextend --size +1024m data/pool"},
		"extend snapshot": {req: Request{Op: Extend, Node: "lv:data/db-snap", Size: "256M"},
			want: "lvextend --size +256m data/db-snap"},
		"extend thin beyond free": {req: Request{Op: Extend, Node: "lv:data/vm2", Size: "100G"},
			want: "lvextend --size +102400m data/vm2", warning: "pool can run out"},
		"create with xfs": {req: Request{Op: Create, Node: "vg:system", Name: "web", Size: "1G", FSType: "xfs"},
			want: "lvcreate --yes --name web --wipesignatures y --size 1024m system; mkfs.xfs -q /dev/system/web"},
		"create raw": {req: Request{Op: Create, Node: "vg:system", Name: "raw", Size: "10M"},
			want: "lvcreate --yes --name raw --wipesignatures y --size 12m system"},
		"create thin": {req: Request{Op: Create, Node: "lv:data/pool", Name: "vm3", Size: "50G", FSType: "ext4"},
			want: "lvcreate --yes --name vm3 --virtualsize 51200m --thinpool pool data; mkfs.ext4 -q /dev/data/vm3"},
		"snapshot": {req: Request{Op: Snapshot, Node: "lv:system/root", Name: "root-snap", Size: "2G"},
			want: "lvcreate --snapshot --name root-snap --size 2048m system/root", warning: "snapshot is lost"},
		"thin snapshot": {req: Request{Op: Snapshot, Node: "lv:data/vm2", Name: "vm2-snap"},
			want: "lvcreate --snapshot --name vm2-snap data/vm2"},
		"reduce unmounted ext4": {req: Request{Op: Reduce, Node: "lv:system/root", Size: "8G"},
			setup: func(s *model.Snapshot) { unmounted(s, "lv:system/root") },
			want:  "lvreduce --yes --resizefs --size 8192m system/root", confirm: "root", warning: "backup"},
		"remove snapshot": {req: Request{Op: Remove, Node: "lv:data/db-snap"},
			want: "lvremove --yes data/db-snap", confirm: "db-snap"},
		"remove unused": {req: Request{Op: Remove, Node: "lv:data/spare"},
			want: "lvremove --yes data/spare", confirm: "spare"},
		"remove warns about fstab": {req: Request{Op: Remove, Node: "lv:data/spare"},
			setup:   func(s *model.Snapshot) { s.Nodes["lv:data/spare"].Fstab = []string{"/mnt/spare"} },
			want:    "lvremove --yes data/spare",
			confirm: "spare", warning: "fstab"},
	} {
		s := snapshot(t)
		if tt.setup != nil {
			tt.setup(s)
		}
		p, err := Make(s, tt.req)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got := commands(p); got != tt.want || p.Confirm != tt.confirm {
			t.Errorf("%s: %q confirm %q, want %q confirm %q", name, got, p.Confirm, tt.want, tt.confirm)
		}
		if !strings.Contains(strings.Join(p.Warnings, "\n"), tt.warning) {
			t.Errorf("%s: warnings %q lack %q", name, p.Warnings, tt.warning)
		}
	}
}

func TestRefusals(t *testing.T) {
	root := "lv:system/root"
	for name, tt := range map[string]struct {
		req   Request
		setup func(*model.Snapshot)
		want  string
	}{
		"shrink xfs":       {req: Request{Op: Reduce, Node: "lv:data/media", Size: "1G"}, want: "XFS cannot be shrunk"},
		"shrink mounted":   {req: Request{Op: Reduce, Node: root, Size: "1G"}, want: "unmount it first"},
		"shrink unknown":   {req: Request{Op: Reduce, Node: "lv:data/spare", Size: "1G"}, want: "no filesystem"},
		"shrink to bigger": {req: Request{Op: Reduce, Node: root, Size: "20G"}, setup: func(s *model.Snapshot) { unmounted(s, root) }, want: "smaller than"},
		"shrink by share":  {req: Request{Op: Reduce, Node: root, Size: "50%FREE"}, setup: func(s *model.Snapshot) { unmounted(s, root) }, want: "new total size"},
		"shrink with snapshot": {req: Request{Op: Reduce, Node: "lv:data/db", Size: "1G"},
			setup: func(s *model.Snapshot) { unmounted(s, "lv:data/db") }, want: "db-snap"},
		"remove mounted":   {req: Request{Op: Remove, Node: "lv:data/media"}, want: "mounted on /srv/media"},
		"remove swap":      {req: Request{Op: Remove, Node: "lv:system/swap"}, want: "in use as swap"},
		"remove with snap": {req: Request{Op: Remove, Node: "lv:data/db"}, want: "remove its snapshots first"},
		"remove origin":    {req: Request{Op: Remove, Node: "lv:data/vm1"}, want: "vm1-before-upgrade"},
		"remove full pool": {req: Request{Op: Remove, Node: "lv:data/pool"}, want: "still holds volumes"},
		"remove open": {req: Request{Op: Remove, Node: "lv:data/spare"},
			setup: func(s *model.Snapshot) { s.Nodes["lv:data/spare"].LV.Attr = "-wi-ao----" }, want: "open by another program"},
		"remove under luks": {req: Request{Op: Remove, Node: "lv:data/spare"}, setup: func(s *model.Snapshot) {
			s.Nodes["lv:data/spare"].Children = []string{"blk:secure"}
		}, want: "built on this volume"},
		"extend under luks": {req: Request{Op: Extend, Node: "lv:data/spare", Size: "1G"}, setup: func(s *model.Snapshot) {
			s.Nodes["lv:data/spare"].Children = []string{"blk:secure"}
		}, want: "resizing through it"},
		"extend closed luks": {req: Request{Op: Extend, Node: "lv:data/spare", Size: "1G"}, setup: func(s *model.Snapshot) {
			s.Nodes["lv:data/spare"].FS = &model.Filesystem{Type: "crypto_LUKS"}
		}, want: "LUKS"},
		"extend swap": {req: Request{Op: Extend, Node: "lv:system/swap", Size: "1G"}, want: "swap"},
		"extend unmounted xfs": {req: Request{Op: Extend, Node: "lv:data/media", Size: "1G"},
			setup: func(s *model.Snapshot) { unmounted(s, "lv:data/media") }, want: "mount it first"},
		"extend past free": {req: Request{Op: Extend, Node: root, Size: "1T"}, want: "free"},
		"create past free": {req: Request{Op: Create, Node: "vg:data", Name: "x", Size: "1T"}, want: "free"},
		"create tiny xfs":  {req: Request{Op: Create, Node: "vg:data", Name: "x", Size: "100M", FSType: "xfs"}, want: "at least"},
		"create duplicate": {req: Request{Op: Create, Node: "vg:data", Name: "media", Size: "1G"}, want: "already has"},
		"create option":    {req: Request{Op: Create, Node: "vg:data", Name: "-rf", Size: "1G"}, want: "does not start with -"},
		"create path":      {req: Request{Op: Create, Node: "vg:data", Name: "a/b", Size: "1G"}, want: "letters"},
		"create reserved":  {req: Request{Op: Create, Node: "vg:data", Name: "x_tdata", Size: "1G"}, want: "reserves"},
		"bad size":         {req: Request{Op: Create, Node: "vg:data", Name: "x", Size: "lots"}, want: "give a size"},
		"bad filesystem":   {req: Request{Op: Create, Node: "vg:data", Name: "x", Size: "1G", FSType: "vfat"}, want: "unknown filesystem"},
		"snapshot swap":    {req: Request{Op: Snapshot, Node: "lv:system/swap", Name: "s", Size: "1G"}, want: "swap"},
		"snapshot a snap":  {req: Request{Op: Snapshot, Node: "lv:data/db-snap", Name: "s", Size: "1G"}, want: "cannot snapshot"},
		"missing disk": {req: Request{Op: Remove, Node: "lv:data/spare"},
			setup: func(s *model.Snapshot) { s.Nodes["vg:data"].VG.MissingPVs = 1 }, want: "missing a physical volume"},
		"gone":         {req: Request{Op: Remove, Node: "lv:data/nothing"}, want: "no longer there"},
		"not a volume": {req: Request{Op: Remove, Node: "blk:sdb"}, want: "cannot remove"},
		"without details": {req: Request{Op: Remove, Node: "lv:data/spare"},
			setup: func(s *model.Snapshot) { s.Nodes["lv:data/spare"].LV.Attr = "" }, want: "did not report"},
	} {
		s := snapshot(t)
		if tt.setup != nil {
			tt.setup(s)
		}
		p, err := Make(s, tt.req)
		if err == nil || !strings.Contains(err.Error(), tt.want) || len(p.Commands) != 0 {
			t.Errorf("%s: plan %q, error %v, want %q", name, commands(p), err, tt.want)
		}
	}
}

func TestNeedInput(t *testing.T) {
	s := snapshot(t)
	for _, req := range []Request{
		{Op: Extend, Node: "lv:system/root"},
		{Op: Create, Node: "vg:system"},
		{Op: Snapshot, Node: "lv:system/root"},
	} {
		if _, err := Make(s, req); !errors.Is(err, ErrNeedInput) {
			t.Errorf("%+v: %v", req, err)
		}
	}
}

func TestParseSize(t *testing.T) {
	const extent = 4 << 20
	for text, want := range map[string]uint64{
		"1G": 1 << 30, "+2g": 2 << 30, "1.5GiB": 3 << 29, "1M": extent, "100%FREE": 10 * extent, "50%free": 5 * extent,
	} {
		if got, err := ParseSize(text, 10*extent, extent); err != nil || got != want {
			t.Errorf("ParseSize(%q) = %d, %v", text, got, err)
		}
	}
	for _, text := range []string{"", "0G", "-1G", "5", "101%FREE", "0%FREE", "1e9G", "99999999T", "1G; reboot"} {
		if got, err := ParseSize(text, 10*extent, extent); err == nil {
			t.Errorf("ParseSize(%q) = %d, want an error", text, got)
		}
	}
}

// What another layer left on a volume protects it even while nothing uses it.
func TestSignaturesAndMerges(t *testing.T) {
	const spare = "lv:data/spare"
	set := func(member string) func(*model.Snapshot) {
		return func(s *model.Snapshot) { s.Nodes[spare].Member = member }
	}
	attr := func(a string) func(*model.Snapshot) {
		return func(s *model.Snapshot) { s.Nodes["lv:data/db"].LV.Attr = a }
	}
	remove := Request{Op: Remove, Node: spare}
	for name, tt := range map[string]struct {
		req          Request
		setup        func(*model.Snapshot)
		refuse, warn string
	}{
		"remove pv":        {req: remove, setup: set("LVM2_member"), refuse: "physical volume"},
		"remove member":    {req: remove, setup: set("linux_raid_member"), refuse: "RAID"},
		"remove luks":      {req: remove, setup: set("crypto_LUKS"), warn: "encrypted LUKS"},
		"remove unknown":   {req: remove, warn: "may still hold data"},
		"remove vm disk":   {req: remove, setup: func(s *model.Snapshot) { s.Nodes[spare].Partitioned = true }, warn: "virtual machine"},
		"remove inactive":  {req: remove, setup: func(s *model.Snapshot) { s.Nodes[spare].LV.Active = false }, warn: "unknown"},
		"extend luks":      {req: Request{Op: Extend, Node: spare, Size: "1G"}, setup: set("crypto_LUKS"), refuse: "LUKS"},
		"extend pv":        {req: Request{Op: Extend, Node: spare, Size: "1G"}, setup: set("LVM2_member"), refuse: "physical volume"},
		"merging remove":   {req: Request{Op: Remove, Node: "lv:data/db"}, setup: attr("Owi-aos---"), refuse: "being merged"},
		"merging extend":   {req: Request{Op: Extend, Node: "lv:data/db", Size: "1G"}, setup: attr("Owi-aos---"), refuse: "being merged"},
		"pool of any kind": {req: remove, setup: func(s *model.Snapshot) { s.Nodes["lv:data/media"].LV.Pool = "spare" }, refuse: "still holds volumes"},
	} {
		s := snapshot(t)
		if tt.setup != nil {
			tt.setup(s)
		}
		p, err := Make(s, tt.req)
		switch {
		case tt.refuse != "":
			if err == nil || !strings.Contains(err.Error(), tt.refuse) {
				t.Errorf("%s: plan %q, error %v", name, commands(p), err)
			}
		case err != nil || !strings.Contains(strings.Join(p.Warnings, "\n"), tt.warn):
			t.Errorf("%s: warnings %q, error %v", name, p.Warnings, err)
		}
	}
}

// The same names and commands are not enough to call two plans the same.
func TestPlanNoticesAnotherVolume(t *testing.T) {
	req := Request{Op: Remove, Node: "lv:data/spare"}
	confirmed, err := Make(snapshot(t), req)
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*model.Node){
		"recreated":  func(n *model.Node) { n.LV.UUID = "another" },
		"resized":    func(n *model.Node) { n.Size += 4 << 20 },
		"formatted":  func(n *model.Node) { n.FS = &model.Filesystem{Type: "xfs", UUID: "new"} },
		"in a crypt": func(n *model.Node) { n.Member = "crypto_LUKS" },
	} {
		s := snapshot(t)
		change(s.Nodes["lv:data/spare"])
		now, err := Make(s, req)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if confirmed.Equal(now) {
			t.Errorf("%s: taken for the same plan", name)
		}
	}
	again, err := Make(snapshot(t), req)
	if err != nil || !confirmed.Equal(again) {
		t.Errorf("an unchanged system must give an equal plan: %v", err)
	}
}
