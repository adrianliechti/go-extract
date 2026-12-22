// Package xlsx converts SpreadsheetML (.xlsx) workbooks to Markdown, one
// table per worksheet.
package xlsx

import (
	"sort"
	"strconv"
	"strings"

	"github.com/adrianliechti/go-extract/internal/mdw"
	"github.com/adrianliechti/go-extract/internal/ooxml/chart"
	"github.com/adrianliechti/go-extract/internal/ooxml/media"
	"github.com/adrianliechti/go-extract/internal/ooxml/model"
	"github.com/adrianliechti/go-extract/internal/ooxml/opc"
	"github.com/adrianliechti/go-extract/internal/ooxml/props"
)

// XFD is the last legal column. Bounds are applied to actual cell
// references, never to an untrusted worksheet dimension or span.
const maxColumns = 16384

// Convert renders a workbook as Markdown.
func Convert(pkg *opc.Package, mainPart string, opts model.Options) (*model.Document, error) {
	doc := &model.Document{Format: model.FormatXlsx}
	doc.Title = props.Title(pkg)

	var wb xmlWorkbook
	if err := pkg.UnmarshalPart(mainPart, &wb); err != nil {
		return nil, err
	}
	shared := loadSharedStrings(pkg, mainPart)
	styles := loadStyles(pkg, mainPart)
	styles.date1904 = wb.Pr.Date1904 == "1" || strings.EqualFold(wb.Pr.Date1904, "true")
	sheets := wb.sheets(pkg, mainPart, opts.IncludeHidden)
	charts := make(chart.Cache)
	images := media.NewCollector(pkg, opts)
	w := mdw.New()

	for _, sh := range sheets {
		doc.SheetNames = append(doc.SheetNames, sh.Name)

		var sheet xmlSheet
		if err := pkg.UnmarshalPart(sh.Part, &sheet); err != nil {
			return nil, err
		}
		w.Heading(2, mdw.EscapeText(sh.Name, mdw.Heading))
		rels := pkg.Rels(sh.Part)
		sheet.writeTable(w, rels, shared, styles, opts.IncludeHidden)
		if err := w.Err(); err != nil {
			return nil, err
		}
		chartOnly := len(sheet.Drawings) > 0 && !sheet.hasValues()
		for _, drawing := range sheet.Drawings {
			renderDrawing(w, pkg, rels[drawing.ID], images, opts, charts, chartOnly)
		}
		if err := w.Err(); err != nil {
			return nil, err
		}
	}

	doc.Markdown = w.String()
	doc.Images = images.Images()
	return doc, nil
}

// ── workbook ─────────────────────────────────────────────────────────

type sheetRef struct {
	Name string
	Part string
}

type xmlWorkbook struct {
	Pr struct {
		Date1904 string `xml:"date1904,attr"`
	} `xml:"workbookPr"`
	Sheets []struct {
		Name    string `xml:"name,attr"`
		SheetID string `xml:"sheetId,attr"`
		ID      string `xml:"id,attr"`
		State   string `xml:"state,attr"`
	} `xml:"sheets>sheet"`
}

// sheets returns the selected worksheets and chart sheets in workbook order.
func (wb *xmlWorkbook) sheets(pkg *opc.Package, mainPart string, includeHidden bool) []sheetRef {
	rels := pkg.Rels(mainPart)

	var out []sheetRef
	for _, s := range wb.Sheets {
		// Hidden and very-hidden sheets are not part of the visible document.
		if !includeHidden && (s.State == "hidden" || s.State == "veryHidden") {
			continue
		}
		rel, ok := rels[s.ID]
		if !ok || (rel.Type != opc.RelWorksheet && rel.Type != opc.RelChartsheet) {
			continue
		}
		part := rel.ResolvePart()
		if !pkg.Has(part) {
			continue
		}
		out = append(out, sheetRef{Name: s.Name, Part: part})
	}
	return out
}

// ── shared strings ───────────────────────────────────────────────────

type xmlSST struct {
	Items []struct {
		// A shared string is either a single t, or rich-text runs each with
		// their own t. Both are concatenated.
		T    string   `xml:"t"`
		Runs []string `xml:"r>t"`
	} `xml:"si"`
}

func loadSharedStrings(pkg *opc.Package, mainPart string) []string {
	part := pkg.RelatedPart(mainPart, opc.RelSharedStrings, "xl/sharedStrings.xml")
	if part == "" {
		return nil
	}

	var sst xmlSST
	if err := pkg.UnmarshalPart(part, &sst); err != nil {
		return nil
	}

	out := make([]string, len(sst.Items))
	for i, si := range sst.Items {
		if len(si.Runs) > 0 {
			out[i] = strings.Join(si.Runs, "")
		} else {
			out[i] = si.T
		}
	}
	return out
}

// ── worksheet ────────────────────────────────────────────────────────

type xmlSheet struct {
	Drawings []struct {
		ID string `xml:"id,attr"`
	} `xml:"drawing"`
	Columns []struct {
		Min    int    `xml:"min,attr"`
		Max    int    `xml:"max,attr"`
		Hidden string `xml:"hidden,attr"`
	} `xml:"cols>col"`
	Rows []struct {
		R      string `xml:"r,attr"`
		Hidden string `xml:"hidden,attr"`
		Cells  []struct {
			R string `xml:"r,attr"`
			T string `xml:"t,attr"`
			S string `xml:"s,attr"`
			V string `xml:"v"`
			// IS is an inline string, used when shared strings are disabled.
			IS struct {
				T    string   `xml:"t"`
				Runs []string `xml:"r>t"`
			} `xml:"is"`
			F string `xml:"f"`
		} `xml:"c"`
	} `xml:"sheetData>row"`
	Merges []struct {
		Ref string `xml:"ref,attr"`
	} `xml:"mergeCells>mergeCell"`
	Hyperlinks []xmlHyperlink `xml:"hyperlinks>hyperlink"`
}

type xmlHyperlink struct {
	Ref      string `xml:"ref,attr"`
	ID       string `xml:"id,attr"`
	Location string `xml:"location,attr"`
	Display  string `xml:"display,attr"`
}

type sheetHyperlink struct {
	target  string
	display string
}

func hidden(s string) bool { return s == "1" || strings.EqualFold(s, "true") }

// hiddenColumns folds overlapping ranges in linear time, bounded by the
// worksheet format even if a producer declares a much larger range.
func (sh *xmlSheet) hiddenColumns(includeHidden bool) []int {
	if includeHidden {
		return nil
	}
	var cols []int
	for _, c := range sh.Columns {
		if !hidden(c.Hidden) || c.Min < 1 || c.Min > maxColumns || c.Max < c.Min {
			continue
		}
		if cols == nil {
			cols = make([]int, maxColumns+1)
		}
		cols[c.Min-1]++
		cols[min(maxColumns, c.Max)]--
	}
	for i := 1; i < len(cols); i++ {
		cols[i] += cols[i-1]
	}
	return cols
}

// Some chart sheets contain empty rows and styled cells. Count hidden
// values too, to avoid reintroducing them through the chart cache.
func (sh *xmlSheet) hasValues() bool {
	for _, row := range sh.Rows {
		for _, c := range row.Cells {
			if c.V != "" || c.F != "" || c.IS.T != "" || len(c.IS.Runs) > 0 {
				return true
			}
		}
	}
	return false
}

// writeTable keeps the grid sparse through merge resolution and expands
// just one visible row at a time when writing Markdown.
func (sh *xmlSheet) writeTable(w *mdw.Writer, rels opc.Relationships, shared []string, styles *cellStyles, includeHidden bool) {
	hiddenCols := sh.hiddenColumns(includeHidden)
	type placed struct {
		col int
		val string
	}
	type placedRow struct {
		row   int
		cells []placed
	}
	var grid []placedRow
	var contentBytes uint64
	minCol, maxCol := maxColumns, 0
	links := resolveHyperlinks(rels, sh.Hyperlinks)
	nextRow := 1

	for _, row := range sh.Rows {
		rowNum := nextRow
		if n, err := strconv.Atoi(row.R); err == nil && n > 0 {
			rowNum = n
		}
		nextRow = rowNum + 1
		if !includeHidden && hidden(row.Hidden) {
			continue
		}

		var cells []placed
		next := 0
		for _, c := range row.Cells {
			col := next
			if c.R != "" {
				n, ok := columnIndex(c.R)
				if !ok {
					continue
				}
				col = n
			}
			next = col + 1
			if col >= maxColumns || (hiddenCols != nil && hiddenCols[col] > 0) {
				continue
			}

			var v string
			switch c.T {
			case "s":
				if i, err := strconv.Atoi(strings.TrimSpace(c.V)); err == nil && i >= 0 && i < len(shared) {
					v = shared[i]
				}
			case "inlineStr":
				if len(c.IS.Runs) > 0 {
					v = strings.Join(c.IS.Runs, "")
				} else {
					v = c.IS.T
				}
			case "b":
				// Booleans are stored as 0/1.
				if strings.TrimSpace(c.V) == "1" {
					v = "TRUE"
				} else if strings.TrimSpace(c.V) == "0" {
					v = "FALSE"
				}
			case "e", "str", "d":
				v = c.V // errors, text and ISO 8601 dates are already formatted.
			default:
				// Numbers and cached formula results arrive as plain text.
				// The number format decides whether that text is a quantity,
				// a date or a percentage.
				v = styles.renderValue(c.S, strings.TrimSpace(c.V))
			}

			link, linked := links[cellCoord{row: rowNum, col: col + 1}]
			if v == "" && linked {
				v = link.display
			}
			if v == "" && c.V == "" && c.F != "" && c.T != "str" {
				// Preserve a formula when there is no cached result. Never
				// evaluate it or open a referenced workbook.
				v = "=" + strings.TrimPrefix(c.F, "=")
			}
			if strings.TrimSpace(v) == "" {
				continue
			}
			if !w.Admit(contentBytes + uint64(len(v))) {
				return
			}
			v = styles.format(c.S, mdw.EscapeCell(v))
			if linked && link.target != "" {
				v = mdw.Link(v, link.target)
			}
			contentBytes += uint64(len(v))
			if !w.Admit(contentBytes) {
				return
			}
			cells = append(cells, placed{col: col, val: v})
			minCol = min(minCol, col)
			maxCol = max(maxCol, col+1)
		}
		if len(cells) > 0 {
			grid = append(grid, placedRow{row: rowNum, cells: cells})
		}
	}

	if len(grid) == 0 {
		return
	}
	width := maxCol - minCol
	visible := func(col int) int { return col - minCol }
	if hiddenCols != nil {
		// Reuse the completed range scan as a source-to-visible index map.
		width = 0
		for col := minCol; col < maxCol; col++ {
			if hiddenCols[col] == 0 {
				hiddenCols[col] = width
				width++
			}
		}
		visible = func(col int) int { return hiddenCols[col] }
	}
	if !w.AdmitTable(len(grid)+1, width) {
		return
	}

	if len(sh.Merges) > 0 {
		// Sweep in source coordinate order. Apply hidden-column compaction
		// afterwards so that merge continuations stay in their real cells.
		continuation := newMergeCoverage(sh.Merges, minCol, maxCol)
		order := make([]int, len(grid))
		for i := range order {
			order[i] = i
		}
		sort.SliceStable(order, func(i, j int) bool { return grid[order[i]].row < grid[order[j]].row })
		for _, index := range order {
			r := &grid[index]
			continuation.advance(r.row)
			kept := r.cells[:0]
			for _, c := range r.cells {
				if continuation.counts[c.col-minCol] == 0 {
					kept = append(kept, c)
				}
			}
			r.cells = kept
		}
	}

	w.TableRows(len(grid), width, func(yield func([]string) bool) {
		row := make([]string, width)
		for _, r := range grid {
			if len(r.cells) == 0 {
				continue
			}
			clear(row)
			for _, c := range r.cells {
				row[visible(c.col)] = c.val
			}
			if !yield(row) {
				return
			}
		}
	})
}

// resolveHyperlinks maps the first cell of each worksheet hyperlink to a
// Markdown target. ECMA-376 §18.3.1.47 stores external targets in sheet
// relationships and internal workbook locations directly on the element.
func resolveHyperlinks(rels opc.Relationships, links []xmlHyperlink) map[cellCoord]sheetHyperlink {
	if len(links) == 0 {
		return nil
	}
	out := make(map[cellCoord]sheetHyperlink, len(links))
	for _, link := range links {
		ref := strings.SplitN(link.Ref, ":", 2)[0]
		col, row, ok := parseCellRef(ref)
		if !ok {
			continue
		}

		target := ""
		if rel, ok := rels[link.ID]; ok && rel.Type == opc.RelHyperlink {
			target = rel.Resolve()
		}
		if link.Location != "" {
			if target == "" {
				target = "#" + link.Location
			} else {
				target += "#" + link.Location
			}
		}
		if target == "" {
			continue
		}
		out[cellCoord{row: row, col: col}] = sheetHyperlink{
			target:  target,
			display: strings.TrimSpace(link.Display),
		}
	}
	return out
}

// cellCoord is a 1-based worksheet coordinate.
type cellCoord struct{ row, col int }

// parseRange decodes a range reference such as "B2:D5" into 1-based bounds.
func parseRange(ref string) (left, top, right, bottom int, ok bool) {
	parts := strings.SplitN(ref, ":", 2)
	if len(parts) != 2 {
		return 0, 0, 0, 0, false
	}
	c1, r1, ok1 := parseCellRef(parts[0])
	c2, r2, ok2 := parseCellRef(parts[1])
	if !ok1 || !ok2 {
		return 0, 0, 0, 0, false
	}
	if c1 > c2 {
		c1, c2 = c2, c1
	}
	if r1 > r2 {
		r1, r2 = r2, r1
	}
	return c1, r1, c2, r2, true
}

// parseCellRef decodes "B12" into 1-based column and row numbers.
func parseCellRef(ref string) (col, row int, ok bool) {
	i := 0
	for i < len(ref) {
		c := ref[i]
		if c == '$' {
			ref = ref[:i] + ref[i+1:]
			continue
		}
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') {
			i++
			continue
		}
		break
	}
	if i == 0 || i >= len(ref) {
		return 0, 0, false
	}
	n, ok2 := columnIndex(ref[:i])
	if !ok2 {
		return 0, 0, false
	}
	r, err := strconv.Atoi(ref[i:])
	if err != nil || r < 1 {
		return 0, 0, false
	}
	return n + 1, r, true
}

// columnIndex converts a cell reference such as "BC12" to a zero-based column
// index.
func columnIndex(ref string) (int, bool) {
	n := 0
	seen := false
	for i := 0; i < len(ref); i++ {
		ch := ref[i]
		switch {
		case ch >= 'A' && ch <= 'Z':
			n = n*26 + int(ch-'A') + 1
			seen = true
		case ch >= 'a' && ch <= 'z':
			n = n*26 + int(ch-'a') + 1
			seen = true
		default:
			// Digits begin the row part; the column is complete.
			if !seen {
				return 0, false
			}
			return n - 1, true
		}
		if n > 1<<20 {
			return 0, false
		}
	}
	if !seen {
		return 0, false
	}
	return n - 1, true
}
