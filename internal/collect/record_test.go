package collect

import (
	"os"
	"testing"

	"github.com/vpoluyaktov/lvm-explorer/internal/system"
)

// TestRecord captures this machine's answers as a fixture. It only reads.
func TestRecord(t *testing.T) {
	dir := os.Getenv("LVM_EXPLORER_RECORD")
	if dir == "" {
		t.Skip("set LVM_EXPLORER_RECORD to a directory to capture a fixture")
	}
	sys := system.Recorder{System: system.Host{}, Dir: dir}
	snap, err := New(sys, os.Geteuid() == 0).Collect(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d nodes, notes: %q", len(snap.Nodes), snap.Notes)
}
