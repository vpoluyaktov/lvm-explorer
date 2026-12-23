package ui

import (
	"fmt"
	"strings"

	"github.com/vpoluyaktov/lvm-explorer/internal/diagnose"
	"github.com/vpoluyaktov/lvm-explorer/internal/model"
)

// glyphs are the characters of bars, maps and tree lines.
type glyphs struct {
	full, empty     string
	segments        []string // used stretches of a space map, taken in turn
	tee, elbow, bar string
}

var (
	blockGlyphs = glyphs{full: "█", empty: "░", segments: []string{"█", "▓", "▒"}, tee: "├─", elbow: "└─", bar: "│ "}
	asciiGlyphs = glyphs{full: "#", empty: "-", segments: []string{"#", "=", "+"}, tee: "|-", elbow: "`-", bar: "| "}
)

// meter draws percent as width cells. Anything above zero shows at least one
// cell, and only a truly full one fills them all.
func (g glyphs) meter(percent float64, width int) string {
	if width <= 0 {
		return ""
	}
	n := int(percent/100*float64(width) + 0.5)
	if percent > 0 {
		n = max(n, 1)
	}
	if percent < 100 {
		n = min(n, width-1)
	}
	n = max(0, min(n, width))
	return strings.Repeat(g.full, n) + strings.Repeat(g.empty, width-n)
}

// percentText never rounds up to a level that has not been reached.
func percentText(p float64) string { return fmt.Sprintf("%3d%%", int(p)) }

func usageStyle(u model.Usage) lineStyle {
	if !u.Fill {
		return styleUsed
	}
	switch diagnose.Level(u.Percent()) {
	case model.Critical:
		return styleBarCritical
	case model.Warning:
		return styleBarWarning
	}
	return styleBarOK
}

// spaceMap draws segments in order, each at least one cell wide where the
// width allows, and returns the glyph used for each.
func (g glyphs) spaceMap(segments []model.Segment, total uint64, width int) (string, []string) {
	keys := make([]string, len(segments))
	cells := make([]int, len(segments))
	used, sum, turn := 0, uint64(0), 0
	for i, s := range segments {
		if s.Free {
			keys[i] = g.empty
		} else {
			keys[i] = g.segments[turn%len(g.segments)]
			turn++
		}
		// Cumulative rounding keeps the whole map at the requested width.
		sum += s.Size
		end := 0
		if total > 0 {
			end = int(float64(min(sum, total))/float64(total)*float64(width) + 0.5)
		}
		cells[i] = max(end-used, 0)
		used += cells[i]
	}
	// Give slivers one cell, taken from the widest stretch.
	for i := range cells {
		if cells[i] > 0 || segments[i].Size == 0 {
			continue
		}
		widest := 0
		for j := range cells {
			if cells[j] > cells[widest] {
				widest = j
			}
		}
		if cells[widest] > 1 {
			cells[widest]--
			cells[i] = 1
		}
	}
	var b strings.Builder
	for i, n := range cells {
		b.WriteString(strings.Repeat(keys[i], n))
	}
	return b.String(), keys
}
