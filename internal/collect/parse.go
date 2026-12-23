package collect

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// number accepts both 1024 and "1024": lsblk and findmnt changed their JSON
// types between util-linux releases, and LVM prints every value as a string.
type number string

func (n *number) UnmarshalJSON(b []byte) error {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	switch t := v.(type) {
	case nil:
		*n = ""
	case string:
		*n = number(strings.TrimSpace(t))
	case bool:
		*n = "0"
		if t {
			*n = "1"
		}
	case float64:
		*n = number(strings.TrimSpace(string(b)))
	default:
		return fmt.Errorf("unexpected JSON value %s", b)
	}
	return nil
}

// uint is the value as an integer; empty or malformed reads as zero.
func (n number) uint() uint64 {
	v, err := strconv.ParseUint(string(n), 10, 64)
	if err != nil {
		return 0
	}
	return v
}

func (n number) float() (float64, bool) {
	v, err := strconv.ParseFloat(string(n), 64)
	return v, err == nil
}

type blockDevice struct {
	Name        string        `json:"name"`
	KName       string        `json:"kname"`
	Path        string        `json:"path"`
	Type        string        `json:"type"`
	Size        number        `json:"size"`
	FSType      string        `json:"fstype"`
	Label       string        `json:"label"`
	UUID        string        `json:"uuid"`
	Mountpoints []string      `json:"mountpoints"`
	Model       string        `json:"model"`
	Serial      string        `json:"serial"`
	Tran        string        `json:"tran"`
	Rota        number        `json:"rota"`
	RM          number        `json:"rm"`
	RO          number        `json:"ro"`
	PTType      string        `json:"pttype"`
	Children    []blockDevice `json:"children"`
}

const lsblkColumns = "NAME,KNAME,PATH,TYPE,SIZE,FSTYPE,LABEL,UUID,MOUNTPOINTS,MODEL,SERIAL,TRAN,ROTA,RM,RO,PTTYPE"

func parseLsblk(data []byte) ([]blockDevice, error) {
	var out struct {
		Devices []blockDevice `json:"blockdevices"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("lsblk output: %w", err)
	}
	return out.Devices, nil
}

type mount struct {
	Source  string `json:"source"`
	Target  string `json:"target"`
	Size    number `json:"size"`
	Used    number `json:"used"`
	Avail   number `json:"avail"`
	Options string `json:"options"`
}

const findmntColumns = "SOURCE,TARGET,SIZE,USED,AVAIL,OPTIONS"

// parseFindmnt maps mount points to their mounts; the last mount on a point wins.
func parseFindmnt(data []byte) (map[string]mount, error) {
	var out struct {
		Filesystems []mount `json:"filesystems"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("findmnt output: %w", err)
	}
	mounts := make(map[string]mount, len(out.Filesystems))
	for _, m := range out.Filesystems {
		mounts[m.Target] = m
	}
	return mounts, nil
}

// parseReport decodes "pvs|vgs|lvs --reportformat json".
func parseReport(data []byte, section string) ([]map[string]number, error) {
	var out struct {
		Report []map[string][]map[string]number `json:"report"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("%s output: %w", section, err)
	}
	var rows []map[string]number
	for _, r := range out.Report {
		rows = append(rows, r[section]...)
	}
	return rows, nil
}

// parseSwaps maps swap devices to their used and total bytes (/proc/swaps).
func parseSwaps(data []byte) map[string][2]uint64 {
	swaps := map[string][2]uint64{}
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) < 4 || !strings.HasPrefix(f[0], "/") {
			continue
		}
		swaps[f[0]] = [2]uint64{number(f[3]).uint() * 1024, number(f[2]).uint() * 1024}
	}
	return swaps
}
