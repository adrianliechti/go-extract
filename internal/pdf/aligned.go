package pdf

import (
	"sort"
	"strings"
	"unicode"
)

// alignedNumericTables finds runs of numeric rows with uninterrupted gutters.
// A financial report often draws rules only under the column headings and
// above totals. Treating those rules as outer borders loses both rows. First
// look for a consistent alignment across the entire run, including those rows.
func alignedNumericTables(items []TextItem, rows []borderlessVisualRow, page uint32) []*detectedTable {
	var tables []*detectedTable
	for start := 0; start < len(rows); {
		if len(rows[start].gaps) == 0 {
			start++
			continue
		}
		end, last := start+1, start
		for ; end < len(rows); end++ {
			scale := max(rows[end-1].font, rows[end].font)
			gap := rows[end-1].y - rows[end].y
			// A standalone line with extra leading separates two tables.
			// A header and the first data row often have a wider gap.
			limit := scale * 2.5
			if len(rows[end].gaps) == 0 || len(rows[end-1].gaps) == 0 {
				limit = 2 * scale
			} else if end == start+1 {
				limit = 3 * scale
			}
			if gap > maxF32(12, limit) {
				break
			}
			if len(rows[end].gaps) > 0 {
				last = end
			}
		}
		if last-start >= 2 {
			// A left-aligned heading immediately above the first data row
			// can occupy just the first column.
			for start > 0 && len(rows[start-1].gaps) == 0 && len(rows[start-1].indices) == 1 {
				a, b := items[rows[start-1].indices[0]], items[rows[start].indices[0]]
				if absF32(a.X-b.X) > 3 || a.Y-b.Y > 1.8*b.FontSize || len(strings.Fields(a.Text)) > 6 {
					break
				}
				start--
			}
			if table := numericTable(items, rows[start:last+1], page); table != nil {
				tables = append(tables, table)
			}
		}
		start = end
	}
	return tables
}

// Project the ink onto the x axis. Clustering left edges alone invents extra
// columns when a right-aligned amount varies from one digit to ten. Require
// repeated, independent cells on either side of each gutter, and leave less
// regular or wrapped tables to the general alignment detector.
func numericTable(items []TextItem, rows []borderlessVisualRow, page uint32) *detectedTable {
	var indices []int
	numericRows := 0
	for _, row := range rows {
		indices = append(indices, row.indices...)
		for _, index := range row.indices {
			if numericCell(items[index].Text) {
				numericRows++
				break
			}
		}
	}
	if numericRows < 3 || numericRows*2 < len(rows) {
		return nil
	}
	sort.Slice(indices, func(i, j int) bool { return items[indices[i]].X < items[indices[j]].X })
	minX := items[indices[0]].X
	right := minX
	var edges []float32
	edges = append(edges, minX-2)
	for _, index := range indices {
		item := &items[index]
		if item.X-right > maxF32(4, item.FontSize*.75) {
			edges = append(edges, (right+item.X)/2)
		}
		right = maxF32(right, item.X+item.Width)
	}
	edges = append(edges, right+2)
	if len(edges) < 3 || len(edges) > 26 || right-minX < 40 {
		return nil
	}
	// A gutter must actually separate cells on the same baseline. This
	// rejects gaps between an offset header and the values below it.
	support := make([]int, len(edges)-1)
	together := make([]bool, len(edges)-1)
	for _, row := range rows {
		col := 0
		for i, index := range row.indices {
			item := &items[index]
			previous := col
			for col+1 < len(support) && item.X >= edges[col+1] {
				col++
			}
			if i > 0 && previous == col {
				left := &items[row.indices[i-1]]
				if item.X-left.X-left.Width > maxF32(6, item.FontSize) {
					return nil
				}
				continue
			}
			support[col]++
			if i > 0 && col == previous+1 {
				together[col] = true
			}
		}
	}
	// A left-aligned header can be entirely to the left of every
	// right-aligned value in its column. The gap is not a separator if
	// those two bands never appear together on a row.
	merged := edges[:1]
	for col := 0; col < len(support); col++ {
		if support[col] == 1 && col+1 < len(support) && !together[col+1] && support[col+1] >= 2 {
			col++
		}
		if support[col] < max(2, len(rows)/10) {
			return nil
		}
		merged = append(merged, edges[col+1])
	}
	edges = merged
	if len(edges) < 3 {
		return nil
	}

	ys := visualRowEdges(rows, max(rows[0].font, rows[len(rows)-1].font))
	table := buildTableFromEdges(items, edges, ys, page, false)
	if table == nil {
		return nil
	}
	// Each baseline is a record even if its leading cells are empty.
	table.confidence = .88
	return table
}

func numericCell(s string) bool {
	digit := false
	for _, r := range strings.TrimSpace(s) {
		switch {
		case unicode.IsDigit(r):
			digit = true
		case unicode.Is(unicode.Sc, r), strings.ContainsRune(".,+-−()%/' ", r):
		default:
			return false
		}
	}
	return digit
}
