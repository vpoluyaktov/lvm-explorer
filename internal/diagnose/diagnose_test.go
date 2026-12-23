package diagnose

import (
	"strings"
	"testing"

	"github.com/vpoluyaktov/lvm-explorer/internal/model"
)

func TestLevels(t *testing.T) {
	for percent, want := range map[float64]model.Severity{
		79.9: model.Info, 80: model.Warning, 94.9: model.Warning, 95: model.Critical,
	} {
		if got := Level(percent); got != want {
			t.Errorf("Level(%v) = %v", percent, got)
		}
	}
}

func TestProblems(t *testing.T) {
	node := func(n *model.Node) []model.Problem {
		s := &model.Snapshot{Nodes: map[string]*model.Node{n.ID: n}}
		Run(s)
		return s.Problems
	}
	thin := func(data, meta float64) *model.Node {
		return &model.Node{ID: "p", Name: "pool", Kind: model.KindThinPool,
			LV: &model.LV{HasData: true, DataPercent: data, HasMetadata: true, MetadataPercent: meta}}
	}
	for name, tt := range map[string]struct {
		node *model.Node
		want string
		sev  model.Severity
	}{
		"pool data":     {thin(96, 1), "data 96% full", model.Critical},
		"pool metadata": {thin(1, 82), "metadata 82% full", model.Warning},
		"healthy pool":  {thin(10, 10), "", 0},
		"invalid snapshot": {&model.Node{ID: "s", Name: "s", Kind: model.KindSnapshot, LV: &model.LV{Invalid: true}},
			"invalid", model.Critical},
		"inactive raid": {&model.Node{ID: "m", Name: "md9", RAID: &model.RAID{State: "inactive"}}, "inactive", model.Critical},
		"full cd image": {&model.Node{ID: "c", Name: "c", Children: []string{"x"},
			FS: &model.Filesystem{Type: "iso9660", Mounted: true, Size: 10, Used: 10}}, "", 0},
		"missing pv": {&model.Node{ID: "v", Name: "vg", VG: &model.VG{MissingPVs: 1}, Children: []string{"x"}},
			"missing", model.Critical},
	} {
		got := node(tt.node)
		if tt.want == "" {
			if len(got) != 0 {
				t.Errorf("%s: unexpected %v", name, got)
			}
			continue
		}
		if len(got) != 1 || !strings.Contains(got[0].Text, tt.want) || got[0].Severity != tt.sev {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestSize(t *testing.T) {
	for n, want := range map[uint64]string{0: "0B", 1023: "1023B", 1536: "1.5K", 1<<30 - 1: "1.0G", 500 << 30: "500G", 3 << 40: "3.0T"} {
		if got := Size(n); got != want {
			t.Errorf("Size(%d) = %q, want %q", n, got, want)
		}
	}
}
