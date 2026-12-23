package collect

import (
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/vpoluyaktov/lvm-explorer/internal/demo"
	"github.com/vpoluyaktov/lvm-explorer/internal/model"
	"github.com/vpoluyaktov/lvm-explorer/internal/system"
)

func collectDemo(t *testing.T, root bool) *model.Snapshot {
	t.Helper()
	snap, err := New(demo.System(root), root).Collect(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func node(t *testing.T, s *model.Snapshot, id string) *model.Node {
	t.Helper()
	n := s.Nodes[id]
	if n == nil {
		t.Fatalf("no node %s", id)
	}
	return n
}

func TestStackAsRoot(t *testing.T) {
	s := collectDemo(t, true)
	for id, want := range map[string]struct {
		kind    model.Kind
		parents string
	}{
		"blk:sdb":                    {model.KindDisk, ""},
		"blk:sdb3":                   {model.KindPart, "blk:sdb"},
		"vg:system":                  {model.KindVG, "blk:sdb3"},
		"lv:system/root":             {model.KindLV, "vg:system"},
		"blk:md0":                    {model.KindRAID, "blk:sdc blk:sdd"},
		"blk:secure":                 {model.KindCrypt, "blk:md0"},
		"blk:md1":                    {model.KindRAID, "blk:sde blk:sdf blk:sdg"},
		"vg:data":                    {model.KindVG, "blk:md1"},
		"lv:data/pool":               {model.KindThinPool, "vg:data"},
		"lv:data/vm1":                {model.KindThinLV, "lv:data/pool"},
		"lv:data/vm1-before-upgrade": {model.KindThinLV, "lv:data/vm1"},
		"lv:data/db-snap":            {model.KindSnapshot, "lv:data/db"},
	} {
		n := node(t, s, id)
		if n.Kind != want.kind || strings.Join(n.Parents, " ") != want.parents {
			t.Errorf("%s: %s on %v, want %s on %q", id, n.Kind, n.Parents, want.kind, want.parents)
		}
	}
	for id := range s.Nodes {
		if strings.Contains(id, "tdata") || strings.Contains(id, "cow") || strings.Contains(id, "real") || strings.Contains(id, "pmspare") {
			t.Errorf("internal volume shown: %s", id)
		}
	}
	if r := node(t, s, "blk:md1").RAID; !r.Degraded() || r.Want != 3 || r.Have != 2 || !slices.Equal(r.Failed, []string{"sdg"}) {
		t.Errorf("md1 = %+v", r)
	}
	vg := node(t, s, "vg:data").VG
	if vg.Size == 0 || vg.Free == 0 || vg.LVs != 8 {
		t.Errorf("vg = %+v", vg)
	}
	if pv := node(t, s, "blk:md1").PV; pv == nil || pv.VG != "data" || pv.Free != vg.Free {
		t.Errorf("pv = %+v", pv)
	}
	if u := node(t, s, "lv:data/media").Usage; u == nil || !u.Fill || u.Percent() < 90 {
		t.Errorf("media usage = %+v", u)
	}
	if u := node(t, s, "lv:system/swap").Usage; u == nil || u.Meaning != "swap used" {
		t.Errorf("swap usage = %+v", u)
	}
	if g := node(t, s, "blk:sdb").Disk.Gaps; len(g) != 1 || g[0].Size < 14<<30 {
		t.Errorf("gaps = %+v", g)
	}
	want := []string{"md1: RAID degraded", "db-snap: snapshot", "media: filesystem", "not allocated", "not partitioned", "empty disk", "not mounted"}
	for _, text := range want {
		if !slices.ContainsFunc(s.Problems, func(p model.Problem) bool { return strings.Contains(p.Text, text) }) {
			t.Errorf("no warning about %q in %v", text, s.Problems)
		}
	}
	if s.Problems[0].Severity != model.Critical || len(s.Notes) != 0 {
		t.Errorf("problems %v, notes %v", s.Problems[0], s.Notes)
	}
}

func TestStackAsUser(t *testing.T) {
	s := collectDemo(t, false)
	if n := node(t, s, "lv:data/db-snap"); n.Kind != model.KindSnapshot || n.LV.Origin != "db" || n.Size != 256<<20 || n.Usage != nil {
		t.Errorf("snapshot = %+v %+v", n, n.LV)
	}
	if n := node(t, s, "lv:data/pool"); n.Kind != model.KindThinPool || !slices.Contains(n.Children, "lv:data/vm1") {
		t.Errorf("pool = %+v", n)
	}
	for _, id := range []string{"vg:data", "vg:system"} {
		if n := node(t, s, id); n.Size != 0 || len(n.Hidden) == 0 || len(n.Parents) != 1 {
			t.Errorf("%s = %+v", id, n)
		}
	}
	if s.Nodes["lv:data/vm1-before-upgrade"] != nil {
		t.Error("an inactive volume is not visible to a user")
	}
	if len(s.Notes) != 1 || !strings.Contains(s.Notes[0], "sudo") {
		t.Errorf("notes = %q", s.Notes)
	}
}

func TestSplitDM(t *testing.T) {
	for name, want := range map[string][2]string{
		"data-media":                {"data", "media"},
		"ubuntu--vg-ubuntu--lv":     {"ubuntu-vg", "ubuntu-lv"},
		"data-pool-tpool":           {"data", "pool"},
		"my--vg-a--b--c":            {"my-vg", "a-b-c"},
		"data-vm1--before--up-real": {"data", "vm1-before-up"},
		"nohyphen":                  {"", "nohyphen"},
	} {
		if vg, lv := splitDM(name); vg != want[0] || lv != want[1] {
			t.Errorf("splitDM(%q) = %q %q", name, vg, lv)
		}
	}
}

func TestParseMdstat(t *testing.T) {
	arrays := parseMdstat([]byte(`Personalities : [raid1] [raid6]
md0 : active (auto-read-only) raid1 sdb1[1] sda1[0]
      8379392 blocks super 1.2 [2/2] [UU]
        resync=PENDING

md2 : inactive sdd[0](S)
      10476544 blocks super 1.2

md3 : active raid5 sdh[3] sdg[1] sde[0] sdf[4](S)
      20953088 blocks super 1.2 level 5, 512k chunk [3/2] [UU_]
      [==>..................]  recovery = 12.6% (1/2) finish=1min speed=1K/sec

unused devices: <none>
`))
	if a := arrays["md0"]; a == nil || a.Level != "raid1" || a.Degraded() || a.Sync != "resync PENDING" {
		t.Errorf("md0 = %+v", a)
	}
	if a := arrays["md2"]; a == nil || a.State != "inactive" || len(a.Spares) != 1 {
		t.Errorf("md2 = %+v", a)
	}
	if a := arrays["md3"]; a == nil || !a.Degraded() || a.Sync != "recovery 12.6%" || len(a.Members) != 3 || len(a.Spares) != 1 {
		t.Errorf("md3 = %+v", a)
	}
}

// Older util-linux prints every number as a string.
func TestOldLsblkTypes(t *testing.T) {
	devices, err := parseLsblk([]byte(`{"blockdevices":[{"name":"sda","type":"disk","size":"1073741824","rota":"1","rm":"0","mountpoints":[null]}]}`))
	if err != nil || devices[0].Size.uint() != 1<<30 || devices[0].Rota != "1" {
		t.Fatalf("%+v, %v", devices, err)
	}
}

func files(overrides map[string]string) system.Files {
	m := fstest.MapFS{}
	sub := demo.System(true).FS
	_ = fs.WalkDir(sub, ".", func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			data, readErr := fs.ReadFile(sub, path)
			m[path] = &fstest.MapFile{Data: data}
			return readErr
		}
		return err
	})
	for k, v := range overrides {
		if v == "" {
			delete(m, k)
			continue
		}
		m[k] = &fstest.MapFile{Data: []byte(v)}
	}
	return system.Files{FS: m}
}

func TestMissingToolsBecomeNotes(t *testing.T) {
	sys := files(map[string]string{"cmd/findmnt.out": "", "cmd/smartctl-sda.out": "", "cmd/vgs.out": "junk"})
	s, err := New(sys, true).Collect(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	notes := strings.Join(s.Notes, "\n")
	for _, want := range []string{"Filesystem usage is unknown", "smartctl is not installed", "LVM report unreadable"} {
		if !strings.Contains(notes, want) {
			t.Errorf("notes lack %q: %s", want, notes)
		}
	}
	if _, err := New(files(map[string]string{"cmd/lsblk.out": ""}), true).Collect(t.Context()); err == nil {
		t.Error("without lsblk there is nothing to show")
	}
}
