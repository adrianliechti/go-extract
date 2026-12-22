package pdf

import (
	"strings"
	"testing"
)

func TestMergeKeepsFirstBaselineWithinTolerance(t *testing.T) {
	// Two candidate baselines with overlapping ranges. The first one in
	// stream order wins even when the other one is closer to the glyph.
	for _, padding := range []int{0, 200} {
		var in []TextItem
		for i := range padding {
			in = append(in, TextItem{Page: 1, Y: float32(100 + i*10), Text: "padding"})
		}
		in = append(in,
			TextItem{Page: 1, Y: 4, Text: "first"},
			TextItem{Page: 2, Y: 0, Text: "other page"},
			TextItem{Page: 1, Y: -2, Text: "second"},
			TextItem{Page: 1, Y: 0, Text: "overlap"},
			TextItem{Page: 1, Y: 9, Text: "exactly at tolerance"},
		)
		groups := groupItemsByBaseline(in)
		if len(groups) != padding+4 || len(groups[padding].items) != 2 || groups[padding].items[1].Text != "overlap" {
			t.Fatalf("padding %d: unexpected grouping into %d lines", padding, len(groups))
		}
	}
}

func TestMergeLongGlyphRuns(t *testing.T) {
	items := glyphGrid(1, 4096)
	items[2048].IsBold = true
	lines := mergeTextItems(items)
	if len(lines) != 3 || lines[0].Text != strings.Repeat("A", 2048) || lines[1].Text != "A" || !lines[1].IsBold || lines[2].Text != strings.Repeat("A", 2047) {
		t.Fatal("incorrect text or lost style boundary")
	}
}

func glyphGrid(rows, cols int) []TextItem {
	items := make([]TextItem, rows*cols)
	for i := range items {
		items[i] = TextItem{Page: 1, X: float32(i%cols) * 5, Y: float32(i/cols) * 12, FontSize: 10, Width: 5, Text: "A"}
	}
	return items
}

func BenchmarkMergeText(b *testing.B) {
	for _, tc := range []struct {
		name       string
		rows, cols int
	}{
		{"Glyphs", 1, 4096}, {"TallPage", 4096, 1}, {"Paragraphs", 48, 75}, {"Table", 40, 10},
	} {
		b.Run(tc.name, func(b *testing.B) {
			items := glyphGrid(tc.rows, tc.cols)
			if tc.name == "Table" {
				for i := range items {
					items[i].X *= 10
					items[i].Text = "123.45"
					items[i].Width = 30
				}
			}
			b.ReportAllocs()
			for b.Loop() {
				mergeTextItems(items)
			}
		})
	}
}
