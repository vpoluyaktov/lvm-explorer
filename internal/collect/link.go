package collect

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/vpoluyaktov/lvm-explorer/internal/model"
	"github.com/vpoluyaktov/lvm-explorer/internal/system"
)

// link connects the nodes. Block devices hang under what lsblk puts them on;
// volumes hang under their volume group, pool or origin.
func link(s *state) {
	nodes := s.snap.Nodes
	rank := map[string]int{}
	for i, k := range s.order {
		if id, ok := s.ids[k]; ok {
			if _, seen := rank[id]; !seen {
				rank[id] = i
			}
		}
	}
	join := func(parent, child string) {
		p, c := nodes[parent], nodes[child]
		if p == nil || c == nil || parent == child || slices.Contains(p.Children, child) {
			return
		}
		p.Children = append(p.Children, child)
		c.Parents = append(c.Parents, parent)
	}
	for _, k := range s.order {
		e := s.entries[k]
		if id, ok := s.ids[k]; ok && e.uuid.lv == "" {
			for _, p := range e.parents {
				if parent, ok := s.ids[p]; ok {
					join(parent, id)
				}
			}
		}
	}
	for id, n := range nodes {
		switch {
		case n.PV != nil && n.PV.VG != "":
			join(id, vgID(n.PV.VG))
		case n.LV != nil:
			parent := vgID(n.LV.VG)
			if n.Kind == model.KindThinLV && nodes[lvID(n.LV.VG, n.LV.Pool)] != nil {
				parent = lvID(n.LV.VG, n.LV.Pool)
			}
			if (n.Kind == model.KindSnapshot || n.Kind == model.KindThinLV) && nodes[lvID(n.LV.VG, n.LV.Origin)] != nil {
				parent = lvID(n.LV.VG, n.LV.Origin)
			}
			join(parent, id)
		}
	}
	order := func(a, b string) int {
		ra, oka := rank[a]
		rb, okb := rank[b]
		switch {
		case oka && okb && ra != rb:
			return cmp.Compare(ra, rb)
		case oka != okb:
			if oka {
				return -1
			}
			return 1
		}
		return strings.Compare(a, b)
	}
	// Volumes read best by name; devices in the kernel's order.
	for _, n := range nodes {
		slices.SortFunc(n.Parents, order)
		if n.Kind == model.KindVG || n.LV != nil {
			slices.SortFunc(n.Children, strings.Compare)
		} else {
			slices.SortFunc(n.Children, order)
		}
		if len(n.Parents) == 0 {
			s.snap.Roots = append(s.snap.Roots, n.ID)
		}
	}
	slices.SortFunc(s.snap.Roots, order)
}

type smartctlOutput struct {
	Status *struct {
		Passed bool `json:"passed"`
	} `json:"smart_status"`
	Temperature struct {
		Current int `json:"current"`
	} `json:"temperature"`
	PowerOn struct {
		Hours uint64 `json:"hours"`
	} `json:"power_on_time"`
	Smartctl struct {
		Messages []struct {
			String string `json:"string"`
		} `json:"messages"`
	} `json:"smartctl"`
}

func parseSMART(data []byte) (*model.SMART, error) {
	var out smartctlOutput
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	h := &model.SMART{TemperatureC: out.Temperature.Current, PowerOnHours: out.PowerOn.Hours}
	if out.Status != nil {
		h.Passed, h.HasVerdict = out.Status.Passed, true
		return h, nil
	}
	h.Note = "the drive reports no health status"
	if len(out.Smartctl.Messages) > 0 {
		h.Note = out.Smartctl.Messages[0].String
	}
	return h, nil
}

func (c *Collector) addSMART(ctx context.Context, s *state) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.smart == nil || time.Since(c.smartAt) > smartEvery {
		c.smart, c.smartAt = map[string]*model.SMART{}, time.Now()
	}
	missing := false
	for _, id := range s.snap.Roots {
		n := s.snap.Nodes[id]
		if n.Kind != model.KindDisk {
			continue
		}
		if !c.root {
			n.Hidden = append(n.Hidden, "SMART health")
			continue
		}
		h, ok := c.smart[n.Path]
		if !ok && !missing {
			// "standby" leaves a sleeping disk asleep. The exit status is a
			// bit mask that is non-zero for many healthy drives.
			out, err := c.sys.Run(ctx, "smartctl", "--json", "--health", "--attributes", "--info", "--nocheck", "standby", n.Path)
			if errors.Is(err, system.ErrNotInstalled) {
				missing = true
				s.note("Drive health is not shown: smartctl is not installed")
				continue
			}
			parsed, parseErr := parseSMART(out)
			if parseErr != nil {
				parsed = &model.SMART{Note: "smartctl gave no usable answer"}
			}
			h = parsed
			c.smart[n.Path] = h
		}
		n.Disk.SMART = h
	}
}

// measure works out how full each node is and where disks have no partition.
func measure(s *state) {
	sectors := map[string]uint64{}
	for k, id := range s.ids {
		e := s.entries[k]
		if e != nil && e.Type == "part" {
			sectors[id] = s.startOf(k)
		}
	}
	for _, n := range s.snap.Nodes {
		if n.Disk != nil && n.Disk.PartitionTable != "" {
			n.Disk.Gaps = gaps(s.snap, n, sectors)
		}
		n.Usage = usage(s, n)
	}
}

func usage(s *state, n *model.Node) *model.Usage {
	of := func(total uint64, percent float64, meaning string) *model.Usage {
		return &model.Usage{Total: total, Used: uint64(float64(total) * percent / 100), Meaning: meaning}
	}
	full := func(u *model.Usage) *model.Usage {
		u.Fill = true
		return u
	}
	switch {
	case n.Kind == model.KindSnapshot && n.LV.HasData:
		return full(of(n.Size, n.LV.DataPercent, "snapshot space used"))
	case n.Kind == model.KindThinPool && n.LV.HasData:
		return full(of(n.Size, n.LV.DataPercent, "pool data used"))
	case n.FS != nil && n.FS.Type == "swap":
		for _, path := range []string{n.Path, s.devPath(n.ID)} {
			if v, ok := s.swaps[path]; ok {
				return full(&model.Usage{Used: v[0], Total: v[1], Meaning: "swap used"})
			}
		}
	case n.FS != nil && n.FS.Size > 0:
		return full(&model.Usage{Used: n.FS.Used, Total: n.FS.Used + n.FS.Avail, Meaning: "filesystem used"})
	case n.VG != nil && n.VG.Size > 0:
		return &model.Usage{Used: n.VG.Size - n.VG.Free, Total: n.VG.Size, Meaning: "allocated to volumes"}
	case n.PV != nil && n.PV.Size > 0:
		return &model.Usage{Used: n.PV.Size - n.PV.Free, Total: n.PV.Size, Meaning: "allocated to volumes"}
	case n.Disk != nil && n.Disk.PartitionTable != "" && n.Size > 0:
		var used uint64
		for _, id := range n.Children {
			if c := s.snap.Nodes[id]; c.Kind == model.KindPart {
				used += c.Size
			}
		}
		return &model.Usage{Used: min(used, n.Size), Total: n.Size, Meaning: "partitioned"}
	case n.Kind == model.KindThinLV && n.LV.HasData:
		return of(n.Size, n.LV.DataPercent, "mapped in the pool")
	}
	return nil
}

// devPath is the /dev/<kernel name> of a node, as /proc/swaps may list it.
func (s *state) devPath(id string) string {
	for k, other := range s.ids {
		if other == id {
			return "/dev/" + k
		}
	}
	return ""
}

// startOf is the first 512-byte sector of a partition.
func (s *state) startOf(kname string) uint64 { return s.starts[kname] }

// minGap ignores the padding partitioning tools leave for alignment.
const minGap = 2 << 20

func gaps(snap *model.Snapshot, disk *model.Node, starts map[string]uint64) []model.Segment {
	type span struct{ start, end uint64 }
	var used []span
	for _, id := range disk.Children {
		c := snap.Nodes[id]
		if c.Kind != model.KindPart {
			continue
		}
		start, ok := starts[id]
		if !ok || start == 0 {
			return nil // without positions there is nothing safe to say
		}
		used = append(used, span{start * 512, start*512 + c.Size})
	}
	slices.SortFunc(used, func(a, b span) int { return cmp.Compare(a.start, b.start) })
	var out []model.Segment
	at := uint64(1 << 20)
	for _, u := range append(used, span{disk.Size, disk.Size}) {
		if u.start >= at+minGap {
			out = append(out, model.Segment{Start: at, Size: u.start - at, Free: true})
		}
		at = max(at, u.end)
	}
	return out
}
