package manage

// These tests change real volumes. They run only as root inside the throwaway
// test VM, on the loop-device stack that test/vm/lab.sh builds:
//
//	sh lab.sh up && LVM_EXPLORER_VM=1 ./manage.test -test.run VM -test.v

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/vpoluyaktov/lvm-explorer/internal/collect"
	"github.com/vpoluyaktov/lvm-explorer/internal/model"
	"github.com/vpoluyaktov/lvm-explorer/internal/system"
)

func requireVM(t *testing.T) {
	t.Helper()
	if os.Getenv("LVM_EXPLORER_VM") == "" {
		t.Skip("changes real volumes: only for the test VM")
	}
	host, err := os.Hostname()
	if err != nil || host != "lvmx-vm" || os.Geteuid() != 0 || exec.Command("systemd-detect-virt", "--quiet", "--vm").Run() != nil {
		t.Fatal("refusing: this is not the lvmx-vm test VM")
	}
}

func live(t *testing.T) *model.Snapshot {
	t.Helper()
	sh(t, "udevadm", "settle")
	s, err := collect.New(system.Host{}, true).Collect(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func sh(t *testing.T, argv ...string) string {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), argv[0], argv[1:]...).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %v\n%s", argv, err, out)
	}
	return strings.TrimSpace(string(out))
}

// apply plans a request and runs it as the UI does.
func apply(t *testing.T, req Request) error {
	t.Helper()
	p, err := Make(live(t), req)
	if err != nil {
		t.Fatalf("%+v refused: %v", req, err)
	}
	for _, argv := range p.Commands {
		out, err := system.Host{}.Change(argv)
		t.Logf("$ %s\n%s", strings.Join(argv, " "), out)
		if err != nil {
			return err
		}
	}
	return nil
}

func must(t *testing.T, req Request) {
	t.Helper()
	if err := apply(t, req); err != nil {
		t.Fatal(err)
	}
}

func refused(t *testing.T, req Request, want string) {
	t.Helper()
	p, err := Make(live(t), req)
	if err == nil || errors.Is(err, ErrNeedInput) || !strings.Contains(err.Error(), want) {
		t.Errorf("%+v: plan %v, error %v, want %q", req, p.Commands, err, want)
	}
}

func lvBytes(t *testing.T, lv string) string {
	t.Helper()
	return sh(t, "lvs", "--noheadings", "--units", "m", "--nosuffix", "--options", "lv_size", lv)
}

func exists(lv string) bool { return exec.Command("lvs", lv).Run() == nil }

func fsMiB(t *testing.T, mount string) int {
	t.Helper()
	var n int
	out := sh(t, "df", "--block-size=1M", "--output=size", mount)
	if _, err := fmt.Sscan(strings.Fields(out)[1], &n); err != nil {
		t.Fatal(err)
	}
	return n
}

func checksum(t *testing.T, path string) [32]byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return sha256.Sum256(data)
}

func TestVMExtend(t *testing.T) {
	requireVM(t)
	for _, c := range []struct{ node, lv, mount string }{
		{"lv:system/root", "system/root", "/mnt/lab/root"},
		{"lv:system/logs", "system/logs", "/mnt/lab/logs"}, // XFS
	} {
		before := fsMiB(t, c.mount)
		must(t, Request{Op: Extend, Node: c.node, Size: "512M"})
		if grown := fsMiB(t, c.mount) - before; grown < 400 {
			t.Errorf("%s: filesystem grew by %dM", c.lv, grown)
		}
	}
	must(t, Request{Op: Extend, Node: "lv:data/spare", Size: "8M"})
	must(t, Request{Op: Extend, Node: "lv:data/pool", Size: "256M"})
	must(t, Request{Op: Extend, Node: "lv:data/db-snap", Size: "64M"})
	must(t, Request{Op: Extend, Node: "lv:data/vm2", Size: "1G"})
	for lv, want := range map[string]string{"data/spare": "1032.00", "data/db-snap": "320.00", "data/vm2": "7168.00"} {
		if got := lvBytes(t, lv); got != want {
			t.Errorf("%s is %s, want %s", lv, got, want)
		}
	}
}

func TestVMCreateSnapshotRemove(t *testing.T) {
	requireVM(t)
	must(t, Request{Op: Create, Node: "vg:system", Name: "web", Size: "320M", FSType: "xfs"})
	must(t, Request{Op: Create, Node: "vg:system", Name: "raw", Size: "8M"})
	must(t, Request{Op: Create, Node: "lv:data/pool", Name: "vm3", Size: "1G", FSType: "ext4"})
	// A second create of a name that exists is refused.
	refused(t, Request{Op: Create, Node: "vg:system", Name: "web", Size: "8M"}, "already has")
	s := live(t)
	for node, want := range map[string]string{"lv:system/web": "xfs", "lv:data/vm3": "ext4"} {
		if n := s.Nodes[node]; n == nil || n.FS == nil || n.FS.Type != want {
			t.Errorf("%s was not formatted %s: %+v", node, want, n)
		}
	}

	must(t, Request{Op: Snapshot, Node: "lv:system/web", Name: "web-snap", Size: "32M"})
	must(t, Request{Op: Snapshot, Node: "lv:data/vm3", Name: "vm3-snap"})
	refused(t, Request{Op: Remove, Node: "lv:system/web"}, "remove its snapshots first")
	refused(t, Request{Op: Remove, Node: "lv:data/vm3"}, "remove its snapshots first")
	refused(t, Request{Op: Remove, Node: "lv:data/pool"}, "still holds volumes")

	// Held open without being mounted, as a virtual machine would.
	held, err := os.Open("/dev/system/raw")
	if err != nil {
		t.Fatal(err)
	}
	refused(t, Request{Op: Remove, Node: "lv:system/raw"}, "open by another program")
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}

	for _, node := range []string{"lv:system/web-snap", "lv:system/web", "lv:system/raw", "lv:data/vm3-snap", "lv:data/vm3"} {
		must(t, Request{Op: Remove, Node: node})
	}
	for _, lv := range []string{"system/web-snap", "system/web", "system/raw", "data/vm3-snap", "data/vm3"} {
		if exists(lv) {
			t.Errorf("%s is still there", lv)
		}
	}
}

func TestVMRefusalsChangeNothing(t *testing.T) {
	requireVM(t)
	before := sh(t, "lvs", "--noheadings", "--options", "lv_name,lv_size")
	refused(t, Request{Op: Remove, Node: "lv:data/media"}, "mounted on")
	refused(t, Request{Op: Remove, Node: "lv:system/swap"}, "swap")
	refused(t, Request{Op: Reduce, Node: "lv:data/media", Size: "1G"}, "XFS cannot be shrunk")
	refused(t, Request{Op: Reduce, Node: "lv:system/root", Size: "8G"}, "unmount it first")
	if after := sh(t, "lvs", "--noheadings", "--options", "lv_name,lv_size"); after != before {
		t.Errorf("volumes changed:\n%s\n%s", before, after)
	}
}

func TestVMReduceAndOfflineExtend(t *testing.T) {
	requireVM(t)
	const file = "/mnt/lab/root/keep.bin"
	sh(t, "dd", "if=/dev/urandom", "of="+file, "bs=1M", "count=64", "status=none")
	sum := checksum(t, file)
	sh(t, "umount", "/mnt/lab/root")
	t.Cleanup(func() { _ = exec.Command("mount", "/dev/system/root", "/mnt/lab/root").Run() })
	intact := func(step string) {
		t.Helper()
		sh(t, "mount", "/dev/system/root", "/mnt/lab/root")
		if checksum(t, file) != sum {
			t.Fatalf("%s: data changed", step)
		}
		sh(t, "umount", "/mnt/lab/root")
	}

	// The files do not fit: the command must fail and leave everything alone.
	size := lvBytes(t, "system/root")
	if err := apply(t, Request{Op: Reduce, Node: "lv:system/root", Size: "1G"}); err == nil {
		t.Fatal("shrinking below the data succeeded")
	}
	if got := lvBytes(t, "system/root"); got != size {
		t.Fatalf("failed shrink changed the volume: %s to %s", size, got)
	}
	intact("failed shrink")

	must(t, Request{Op: Reduce, Node: "lv:system/root", Size: "8G"})
	if got := lvBytes(t, "system/root"); got != "8192.00" {
		t.Errorf("size after shrink: %s", got)
	}
	intact("shrink")

	must(t, Request{Op: Extend, Node: "lv:system/root", Size: "1G"})
	intact("offline extend")
	sh(t, "mount", "/dev/system/root", "/mnt/lab/root")
	if got := fsMiB(t, "/mnt/lab/root"); got < 8900 {
		t.Errorf("filesystem is %dM after offline extend", got)
	}
}

func TestVMSignaturesProtectIdleVolumes(t *testing.T) {
	requireVM(t)
	key := "/var/lab/key"
	for name, prepare := range map[string][]string{
		"locked": {"cryptsetup", "luksFormat", "--batch-mode", "--pbkdf", "pbkdf2", "--pbkdf-force-iterations", "1000", "/dev/system/locked", key},
		"inner":  {"pvcreate", "-q", "-y", "--config", "devices/scan_lvs=1", "/dev/system/inner"},
		"member": {"mdadm", "--create", "/dev/md9", "--run", "--quiet", "--level=1", "--force", "--raid-devices=1", "/dev/system/member"},
	} {
		must(t, Request{Op: Create, Node: "vg:system", Name: name, Size: "64M"})
		sh(t, prepare...)
	}
	sh(t, "mdadm", "--stop", "/dev/md9")

	refused(t, Request{Op: Remove, Node: "lv:system/inner"}, "physical volume")
	refused(t, Request{Op: Remove, Node: "lv:system/member"}, "RAID")
	refused(t, Request{Op: Extend, Node: "lv:system/locked", Size: "8M"}, "LUKS")
	p, err := Make(live(t), Request{Op: Remove, Node: "lv:system/locked"})
	if err != nil || !strings.Contains(strings.Join(p.Warnings, " "), "encrypted LUKS") {
		t.Errorf("closed LUKS container: %v %v", p.Warnings, err)
	}
}

func TestVMPendingMergeIsRefused(t *testing.T) {
	requireVM(t)
	sh(t, "lvconvert", "--merge", "data/db-snap") // stays pending: db is mounted
	refused(t, Request{Op: Remove, Node: "lv:data/db"}, "being merged")
	refused(t, Request{Op: Extend, Node: "lv:data/db", Size: "8M"}, "being merged")
}
