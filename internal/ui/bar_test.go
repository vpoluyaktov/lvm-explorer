package ui

import (
	"testing"

	"github.com/vpoluyaktov/lvm-explorer/internal/model"
)

func TestMeter(t *testing.T) {
	for _, tt := range []struct {
		percent float64
		want    string
	}{
		{0, "----------"}, {0.1, "#---------"}, {50, "#####-----"},
		{99.9, "#########-"}, {100, "##########"}, {140, "##########"},
	} {
		if got := asciiGlyphs.meter(tt.percent, 10); got != tt.want {
			t.Errorf("meter(%v) = %q, want %q", tt.percent, got, tt.want)
		}
	}
	if got := asciiGlyphs.meter(50, 0); got != "" {
		t.Errorf("zero width: %q", got)
	}
}

func TestSpaceMap(t *testing.T) {
	segments := []model.Segment{{Size: 1}, {Size: 500}, {Size: 499, Free: true}}
	bar, keys := asciiGlyphs.spaceMap(segments, 1000, 20)
	if len(bar) != 20 || bar[0] != '#' || keys[2] != "-" {
		t.Fatalf("bar %q keys %v", bar, keys)
	}
	if bar, _ := asciiGlyphs.spaceMap(nil, 0, 20); bar != "" {
		t.Fatalf("empty map: %q", bar)
	}
}
