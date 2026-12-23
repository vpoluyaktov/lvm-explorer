package collect

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/vpoluyaktov/lvm-explorer/internal/model"
)

var (
	mdSlots  = regexp.MustCompile(`\[(\d+)/(\d+)\]`)
	mdMember = regexp.MustCompile(`^([^\[]+)\[\d+\]((?:\([A-Z]\))*)$`)
	mdSync   = regexp.MustCompile(`(resync|recovery|reshape|check)\s*=\s*([0-9.]+%|DELAYED|PENDING)`)
)

// parseMdstat reads /proc/mdstat into arrays keyed by kernel name (md0).
func parseMdstat(data []byte) map[string]*model.RAID {
	arrays := map[string]*model.RAID{}
	var current *model.RAID
	for _, line := range strings.Split(string(data), "\n") {
		if name, rest, ok := strings.Cut(line, " : "); ok && strings.HasPrefix(name, "md") {
			current = &model.RAID{}
			arrays[strings.TrimSpace(name)] = current
			for _, field := range strings.Fields(rest) {
				m := mdMember.FindStringSubmatch(field)
				switch {
				case m != nil && strings.Contains(m[2], "(F)"):
					current.Failed = append(current.Failed, m[1])
				case m != nil && strings.Contains(m[2], "(S)"):
					current.Spares = append(current.Spares, m[1])
				case m != nil:
					current.Members = append(current.Members, m[1])
				case strings.HasPrefix(field, "raid") || field == "linear" || field == "multipath":
					current.Level = field
				case current.State == "":
					current.State = field
				}
			}
			continue
		}
		if current == nil {
			continue
		}
		if m := mdSlots.FindStringSubmatch(line); m != nil {
			current.Want, _ = strconv.Atoi(m[1])
			current.Have, _ = strconv.Atoi(m[2])
		}
		if m := mdSync.FindStringSubmatch(line); m != nil {
			current.Sync = m[1] + " " + m[2]
		}
		if strings.TrimSpace(line) == "" {
			current = nil
		}
	}
	return arrays
}
