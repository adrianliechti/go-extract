package odf

import (
	"encoding/xml"
	"fmt"
	"strings"

	"github.com/adrianliechti/go-extract/internal/mdw"
	"github.com/adrianliechti/go-extract/internal/model"
)

// Keep repeated cells and rows compact until the output size is known.
// Spreadsheets commonly end with millions of repeated empty cells.
type cell struct {
	column, count uint64
	value         string
}

type row struct {
	count      uint64
	cells      []cell
	coveredEnd uint64
}

type grid struct {
	rows      []row
	columns   uint64
	hidden    []interval
	total     uint64
	left, end uint64
}

type interval struct{ start, end uint64 }

func (p *parser) readTable(e xml.StartElement) {
	if p.inCell {
		// A nested table has no pipe-table representation inside a cell.
		// Retain its paragraphs in document order.
		p.blocks(flow{})
		return
	}
	if p.doc.Format == model.FormatODS {
		if !p.opts.IncludeHidden && (attr(e, table, "display") == "false" || p.styles[attr(e, table, "style-name")].hidden) {
			p.skip()
			return
		}
		if name := attr(e, table, "name"); name != "" {
			p.sheets = append(p.sheets, name)
			p.w.Heading(2, mdw.EscapeText(name, mdw.Heading))
		}
	}
	g := &grid{}
	p.rows(g)
	g.flush(p)
}

func (p *parser) rows(g *grid) {
	p.walk(func(e xml.StartElement) {
		visibility := attr(e, table, "visibility")
		hidden := !p.opts.IncludeHidden && (visibility == "collapse" || visibility == "filter")
		switch e.Name {
		case xml.Name{Space: table, Local: "table-column"}:
			n := p.repeat(e, table, "number-columns-repeated")
			if hidden {
				g.hidden = append(g.hidden, interval{g.columns, g.columns + n})
			}
			g.columns += n
			p.skip()
		case xml.Name{Space: table, Local: "table-row"}:
			if hidden {
				p.skip()
				return
			}
			r := row{count: p.repeat(e, table, "number-rows-repeated")}
			p.cells(g, &r)
			if len(r.cells) == 0 {
				if r.coveredEnd > 0 && len(g.rows) > 0 {
					// A merged cell from an earlier row still occupies this row.
					g.total += r.count
					g.rows = append(g.rows, r)
					return
				}
				// A blank row separates independent spreadsheet regions.
				if p.doc.Format == model.FormatODS {
					g.flush(p)
				}
				return
			}
			first, last := r.cells[0], r.cells[len(r.cells)-1]
			if len(g.rows) == 0 || first.column < g.left {
				g.left = first.column
			}
			g.end = max(g.end, last.column+last.count, r.coveredEnd)
			g.total += r.count
			g.rows = append(g.rows, r)
		case xml.Name{Space: table, Local: "table-header-rows"}, xml.Name{Space: table, Local: "table-rows"},
			xml.Name{Space: table, Local: "table-row-group"}, xml.Name{Space: table, Local: "table-column-group"},
			xml.Name{Space: table, Local: "table-header-columns"}, xml.Name{Space: table, Local: "table-columns"}:
			p.rows(g)
		case xml.Name{Space: table, Local: "shapes"}:
			p.blocks(flow{})
		default:
			p.skip()
		}
	}, nil)
}

func (p *parser) cells(g *grid, r *row) {
	var col, visible uint64
	hidden := g.hidden
	p.walk(func(e xml.StartElement) {
		if e.Name.Space != table || (e.Name.Local != "table-cell" && e.Name.Local != "covered-table-cell") {
			p.skip()
			return
		}
		n := p.repeat(e, table, "number-columns-repeated")
		end := col + n
		for len(hidden) > 0 && hidden[0].start < end {
			h := hidden[0]
			n -= min(end, h.end) - max(col, h.start)
			if h.end > end {
				break
			}
			hidden = hidden[1:]
		}
		col = end
		if e.Name.Local == "covered-table-cell" || n == 0 {
			if n != 0 {
				r.coveredEnd = visible + n
			}
			p.skip()
		} else if value := p.cellValue(e); value != "" {
			r.cells = append(r.cells, cell{visible, n, value})
		}
		visible += n
	}, nil)
}

func (p *parser) cellValue(e xml.StartElement) string {
	parent := p.w
	p.inCell, p.w = true, mdw.New()
	p.blocks(flow{})
	if p.err == nil {
		p.err = p.w.Err()
	}
	value := strings.TrimSpace(p.w.String())
	p.inCell, p.w = false, parent
	if value != "" {
		return strings.ReplaceAll(strings.ReplaceAll(value, "\n\n", "<br>"), "\n", "<br>")
	}
	// Prefer the formatted display text, then cached typed values. Never
	// execute formulas or load linked data.
	for _, key := range []string{"string-value", "date-value", "time-value", "boolean-value", "value"} {
		if v := attr(e, office, key); v != "" {
			return mdw.EscapeCell(v)
		}
	}
	return ""
}

func (g *grid) flush(p *parser) {
	if p.err != nil || len(g.rows) == 0 {
		return
	}
	width := g.end - g.left
	if width > 16_384 || g.total > 1<<31-1 {
		p.err = fmt.Errorf("%w: oversized OpenDocument table", model.ErrResourceLimit)
		return
	}
	if !p.w.AdmitTable(int(g.total)+1, int(width)) {
		return
	}
	// Include row delimiters, the separator line and all repeated values
	// before generating any expanded rows. AdmitTable bounds the dimensions.
	size := (g.total+1)*(width*3+2) + width*3
	for _, r := range g.rows {
		for _, c := range r.cells {
			size += uint64(len(c.value)) * r.count * c.count
			if !p.w.Admit(size) {
				return
			}
		}
	}
	p.w.TableRows(int(g.total), int(width), func(yield func([]string) bool) {
		line := make([]string, width)
		for _, r := range g.rows {
			clear(line)
			for _, c := range r.cells {
				start := c.column - g.left
				for i := range c.count {
					line[start+i] = c.value
				}
			}
			for range r.count {
				if p.err = p.ctx.Err(); p.err != nil || !yield(line) {
					return
				}
			}
		}
	})
	g.rows, g.total, g.end = nil, 0, 0
}
