package pdf

import (
	"sort"
	"strings"
	"unicode"
)

// lineYTolerance is the baseline spread within which items belong to one line.
const lineYTolerance float32 = 3.0

// layoutPageLines groups one page in logical reading order. A sparse vertical
// gutter creates newspaper-style column flow; items spanning that gutter split
// the page into vertical zones and remain in their visual position between the
// column runs above and below them.
func layoutPageLines(items []TextItem, tables []*detectedTable, threshold float32) []TextLine {
	for _, table := range tables {
		items = append(items, TextItem{
			Text: "[Table]", X: table.x1, Y: table.yTop,
			Width: table.x2 - table.x1, Height: table.yTop - table.yBot,
			FontSize: 10, Page: table.page, Type: ItemType{Kind: KindImage},
			layoutTable: table,
		})
	}
	if len(items) == 0 {
		return nil
	}
	ordered := orderItemsByColumns(items, 0)
	return groupPageLinesInOrder(ordered, threshold)
}

func groupPageLinesInOrder(items []TextItem, threshold float32) []TextLine {
	// The page buffer is private to layout. Each line can refer to a
	// contiguous run without copying all positioned text a second time.
	var lines []TextLine
	for start := 0; start < len(items); {
		item := &items[start]
		end := start + 1
		line := TextLine{Items: items[start:end:end], Y: item.Y, Page: item.Page, AdaptiveThreshold: threshold}
		for end < len(items) && item.layoutTable == nil && items[end].layoutTable == nil && continuesLine(&line, &items[end]) {
			end++
			line.Items = items[start:end:end]
		}
		lines = append(lines, line)
		start = end
	}
	for i := range lines {
		sortLineItems(lines[i].Items)
	}
	return lines
}

func orderItemsByColumns(items []TextItem, depth int) []TextItem {
	if len(items) < 4 || depth >= 3 {
		sortItemsTopDown(items)
		return items
	}
	split, ok := sparseVerticalGutter(items)
	if !ok {
		sortItemsTopDown(items)
		return items
	}

	var left, right, spanning []TextItem
	for _, item := range items {
		x1, x2 := itemHorizontalBounds(item)
		if x1 < split-4 && x2 > split+4 {
			spanning = append(spanning, item)
			continue
		}
		if (x1+x2)/2 < split {
			left = append(left, item)
		} else {
			right = append(right, item)
		}
	}
	if len(left) < 2 || len(right) < 2 {
		sortItemsTopDown(items)
		return items
	}

	// Walk both columns once from the top. A heading can be split
	// into multiple runs, including fragments wholly to one side of the
	// gutter. Keep all the runs at its baseline together.
	if len(spanning) > 0 {
		sortItemsTopDown(spanning)
		sortItemsTopDown(left)
		sortItemsTopDown(right)
	}
	out := items[:0]
	for len(spanning) > 0 {
		y := spanning[0].Y
		level := []TextItem{spanning[0]}
		spanning = spanning[1:]
		for len(spanning) > 0 && spanning[0].Y >= y-lineYTolerance {
			level = append(level, spanning[0])
			spanning = spanning[1:]
		}
		takeZone := func(side []TextItem) []TextItem {
			n := 0
			for n < len(side) && side[n].Y > y+lineYTolerance {
				n++
			}
			out = append(out, orderItemsByColumns(side[:n:n], depth+1)...)
			side = side[n:]
			for len(side) > 0 && side[0].Y >= y-lineYTolerance {
				level = append(level, side[0])
				side = side[1:]
			}
			return side
		}
		left, right = takeZone(left), takeZone(right)
		sort.SliceStable(level, func(i, j int) bool { return level[i].X < level[j].X })
		out = append(out, level...)
	}
	out = append(out, orderItemsByColumns(left, depth+1)...)
	out = append(out, orderItemsByColumns(right, depth+1)...)
	return out
}

func sparseVerticalGutter(items []TextItem) (float32, bool) {
	minX, maxX := float32(0), float32(0)
	set := false
	for _, item := range items {
		x1, x2 := itemHorizontalBounds(item)
		if !set {
			minX, maxX, set = x1, x2, true
		} else {
			minX, maxX = minF32(minX, x1), maxF32(maxX, x2)
		}
	}
	width := maxX - minX
	if !set || width < 80 {
		return 0, false
	}

	// Accumulate interval endpoints, then take a prefix sum. A column
	// line and a full-width heading both take constant work to record.
	const bins = 320
	var occupancy [bins + 1]int
	for _, item := range items {
		x1, x2 := itemHorizontalBounds(item)
		lo := max(0, min(bins-1, int((x1-minX)/width*bins)))
		hi := max(0, min(bins-1, int((x2-minX)/width*bins)))
		occupancy[lo]++
		occupancy[hi+1]--
	}
	for i := 1; i < bins; i++ {
		occupancy[i] += occupancy[i-1]
	}
	// Full-width headings, captions, and separators legitimately cross a
	// column gutter. Treat a small number of crossings as sparse occupancy.
	maxOccupancy := max(2, len(items)/20)
	font := medianItemFontSize(items)
	minGap := maxF32(15, font*1.5)
	// In dense newspapers the gutter can be narrower than a single
	// character. Many lines of evidence make a smaller threshold viable.
	if len(items) >= 24 {
		minGap = maxF32(6, font*.65)
	}
	minRun := max(2, int(minGap/width*bins))
	bestStart, bestEnd := -1, -1
	for i := 1; i < bins-1; {
		if occupancy[i] > maxOccupancy {
			i++
			continue
		}
		start := i
		for i < bins-1 && occupancy[i] <= maxOccupancy {
			i++
		}
		end := i
		if end-start >= minRun && start > bins/10 && end < bins*9/10 && end-start > bestEnd-bestStart {
			bestStart, bestEnd = start, end
		}
	}
	if bestStart < 0 {
		return 0, false
	}
	split := minX + (float32(bestStart+bestEnd)/2)/bins*width

	left, right, crossing := 0, 0, 0
	leftMinY, leftMaxY, rightMinY, rightMaxY := float32(0), float32(0), float32(0), float32(0)
	for _, item := range items {
		x1, x2 := itemHorizontalBounds(item)
		switch {
		case x1 < split-4 && x2 > split+4:
			crossing++
		case (x1+x2)/2 < split:
			left++
			if left == 1 {
				leftMinY, leftMaxY = item.Y, item.Y
			} else {
				leftMinY, leftMaxY = minF32(leftMinY, item.Y), maxF32(leftMaxY, item.Y)
			}
		default:
			right++
			if right == 1 {
				rightMinY, rightMaxY = item.Y, item.Y
			} else {
				rightMinY, rightMaxY = minF32(rightMinY, item.Y), maxF32(rightMaxY, item.Y)
			}
		}
	}
	verticalOverlap := minF32(leftMaxY, rightMaxY) - maxF32(leftMinY, rightMinY)
	if left < 2 || right < 2 || verticalOverlap < font*2 || crossing > (left+right)/2 {
		return 0, false
	}
	return split, true
}

func itemHorizontalBounds(item TextItem) (float32, float32) {
	w := item.Width
	if w <= 0 {
		w = float32(len([]rune(item.Text))) * maxF32(item.FontSize, 8) * .45
	}
	return item.X, item.X + w
}

func medianItemFontSize(items []TextItem) float32 {
	values := make([]float32, 0, len(items))
	for _, item := range items {
		if item.FontSize > 0 {
			values = append(values, item.FontSize)
		}
	}
	if len(values) == 0 {
		return 10
	}
	sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	return values[len(values)/2]
}

func sortItemsTopDown(items []TextItem) {
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Y != items[j].Y {
			return items[i].Y > items[j].Y
		}
		return items[i].X < items[j].X
	})
}

// continuesLine reports whether item belongs to the line under construction.
// Only the most recent line is considered, since items arrive in reading order.
func continuesLine(line *TextLine, item *TextItem) bool {
	if line.Page != item.Page {
		return false
	}
	yDiff := absF32(line.Y - item.Y)
	if yDiff >= lineYTolerance {
		return false
	}

	// A small baseline shift combined with a return to the left margin marks
	// vertically stacked lines rather than one line with out-of-order items.
	if yDiff > 0.5 && len(line.Items) > 0 {
		first := &line.Items[0]
		if absF32(item.X-first.X) < 5.0 {
			return false
		}
		last := &line.Items[len(line.Items)-1]
		if item.X < last.X-10.0 {
			return false
		}
	}

	if len(line.Items) > 0 && splitAcrossGutter(line, item) {
		return false
	}
	return true
}

// splitAcrossGutter reports a same-baseline item separated by a void wide
// enough to be a column gutter that column detection did not resolve.
//
// Both sides must read as prose: table-of-contents page numbers, dot leaders,
// and outline-numbered table cells start with digits and stay joined.
func splitAcrossGutter(line *TextLine, item *TextItem) bool {
	last := &line.Items[len(line.Items)-1]

	gap := item.X - (last.X + last.Width)
	if gap <= maxF32(maxF32(item.FontSize, last.FontSize)*3.0, 30.0) {
		return false
	}
	firstRuneOf, ok := firstRune(strings.TrimSpace(item.Text))
	if !ok || !unicode.IsLetter(firstRuneOf) {
		return false
	}

	// The incoming run must be substantial prose; the line side may be short,
	// as a wrapped heading's last words would be.
	incoming := strings.TrimSpace(item.Text)
	if len(strings.Fields(incoming)) < 3 || countLetters(incoming) < 10 {
		return false
	}

	var sb strings.Builder
	for i := range line.Items {
		if i > 0 {
			sb.WriteByte(' ')
		}
		sb.WriteString(strings.TrimSpace(line.Items[i].Text))
	}
	lineText := sb.String()
	if len(strings.Fields(lineText)) < 2 || countLetters(lineText) < 8 {
		return false
	}

	// A lowercase start is a mid-sentence continuation and splits on the prose
	// signals alone. An uppercase start additionally needs a style mismatch —
	// a wholly bold heading beside regular body text — or same-style label rows
	// such as feature tiles and legends would shatter.
	startsLower := unicode.IsLower(firstRuneOf)
	allBold := true
	for i := range line.Items {
		if !line.Items[i].IsBold {
			allBold = false
			break
		}
	}
	styleMismatch := allBold && !item.IsBold

	return startsLower || styleMismatch
}

// sortLineItems orders a line's items along its reading direction.
func sortLineItems(items []TextItem) {
	if len(items) < 2 {
		return
	}
	refs := make([]*TextItem, len(items))
	for i := range items {
		refs[i] = &items[i]
	}
	if isRTLText(refs) {
		sort.SliceStable(items, func(i, j int) bool { return items[i].X > items[j].X })
		return
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].X < items[j].X })
}

func countLetters(s string) int {
	n := 0
	for _, r := range s {
		if unicode.IsLetter(r) {
			n++
		}
	}
	return n
}

// fontStats summarises the font sizes in a document, used to tell body text
// from headings.
type fontStats struct {
	// bodySize is the most common size at or above 9pt, the presumed body text.
	bodySize float32
	// sizeCounts maps a size in tenths of a point to how often it appears.
	sizeCounts map[int]int
}

// Count only body and heading text. Table cells, images and small
// footnotes should not determine the document's predominant font.
func calculateFontStats(lines []TextLine) fontStats {
	counts := map[int]int{}
	for _, line := range lines {
		for _, it := range line.Items {
			if it.FontSize >= 9 && (it.Type.Kind == KindText || it.Type.Kind == KindFormField) {
				counts[int(it.FontSize*10)]++
			}
		}
	}

	body := float32(12.0)
	best := -1
	for size, n := range counts {
		// Ties resolve to the smaller size, so output stays deterministic.
		if n > best || (n == best && float32(size)/10 < body) {
			best, body = n, float32(size)/10
		}
	}
	return fontStats{bodySize: body, sizeCounts: counts}
}
