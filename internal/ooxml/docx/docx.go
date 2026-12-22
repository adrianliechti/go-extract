// Package docx converts WordprocessingML (.docx) documents to Markdown.
package docx

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/adrianliechti/go-extract/internal/mdw"
	"github.com/adrianliechti/go-extract/internal/ooxml/chart"
	"github.com/adrianliechti/go-extract/internal/ooxml/media"
	"github.com/adrianliechti/go-extract/internal/ooxml/model"
	"github.com/adrianliechti/go-extract/internal/ooxml/opc"
	"github.com/adrianliechti/go-extract/internal/ooxml/props"
)

// Convert renders a WordprocessingML package as Markdown.
func Convert(pkg *opc.Package, mainPart string, opts model.Options) (*model.Document, error) {
	doc := &model.Document{Format: model.FormatDocx}
	doc.Title = props.Title(pkg)

	body, err := parseBody(pkg, mainPart)
	if err != nil {
		return nil, err
	}

	c := &converter{
		pkg:    pkg,
		part:   mainPart,
		opts:   opts,
		rels:   pkg.Rels(mainPart),
		styles: loadStyles(pkg, mainPart),
		num:    loadNumbering(pkg, mainPart),
		images: media.NewCollector(pkg, opts),
		charts: make(chart.Cache),
		w:      mdw.New(),
	}
	c.num.styles = c.styles
	if err := c.loadNotes(); err != nil {
		return nil, err
	}
	c.renderBlocks(body.Blocks)
	if err := c.renderNotes(); err != nil {
		return nil, err
	}
	if err := c.w.Err(); err != nil {
		return nil, err
	}

	doc.Markdown = c.w.String()
	doc.Images = c.images.Images()
	return doc, nil
}

type converter struct {
	pkg       *opc.Package
	part      string
	opts      model.Options
	rels      opc.Relationships
	styles    *styleTable
	num       *numbering
	images    *media.Collector
	charts    chart.Cache
	w         *mdw.Writer
	notes     map[string]*note
	noteOrder []*note

	// Instances sharing an abstract definition share its counters. A start
	// override applies once per instance and level, resetting that shared count.
	listCounters map[listKey]int
	startedLists map[listKey]bool

	// textboxDepth bounds recursion through nested text boxes.
	textboxDepth int
}

// maxTextboxDepth caps how deeply nested text boxes are followed. Word allows
// a shape inside a shape; a malformed document could otherwise cycle.
const maxTextboxDepth = 8

// ── document body ────────────────────────────────────────────────────

// body is the ordered sequence of block-level elements. Paragraphs and tables
// interleave, so they are decoded through a single any-slice to preserve order.
type body struct {
	Blocks []block
}

type block struct {
	Para  *paragraph
	Table *table
}

func parseBody(pkg *opc.Package, part string) (*body, error) {
	data, err := pkg.ReadPart(part)
	if err != nil {
		return nil, err
	}
	dec := newDecoder(data)

	var b body
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return &b, nil
		}
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrBadDocument, err)
		}
		if se, ok := tok.(xml.StartElement); ok {
			if _, err := decodeBlock(dec, se, &b.Blocks); err != nil {
				return nil, fmt.Errorf("%w: %w", ErrBadDocument, err)
			}
		}
	}
}

// decodeBlock preserves the order of paragraphs and tables across the main
// document, table cells and notes. Deleted or moved-away blocks stay hidden.
func decodeBlock(dec *xml.Decoder, se xml.StartElement, blocks *[]block) (bool, error) {
	switch se.Name.Local {
	case "p":
		var p paragraph
		if err := dec.DecodeElement(&p, &se); err != nil {
			return true, err
		}
		*blocks = append(*blocks, block{Para: &p})
	case "tbl":
		var t table
		if err := dec.DecodeElement(&t, &se); err != nil {
			return true, err
		}
		*blocks = append(*blocks, block{Table: &t})
	case "del", "moveFrom":
		return true, dec.Skip()
	default:
		return false, nil
	}
	return true, nil
}

func newDecoder(data []byte) *xml.Decoder {
	dec := xml.NewDecoder(bytes.NewReader(data))
	// Producers vary in how strictly they conform; be permissive so a stray
	// entity or encoding declaration does not discard the whole document.
	dec.Strict = false
	dec.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	selected := xml.NewTokenDecoder(&compatibilityReader{decoder: dec})
	selected.Strict = false
	return selected
}

// ── rendering ────────────────────────────────────────────────────────

func (c *converter) renderBlocks(blocks []block) {
	if c.listCounters == nil {
		c.listCounters = map[listKey]int{}
		c.startedLists = map[listKey]bool{}
	}
	for _, b := range blocks {
		if c.w.Err() != nil {
			return
		}
		switch {
		case b.Para != nil:
			c.renderParagraph(b.Para)
		case b.Table != nil:
			c.renderTable(b.Table)
		}
	}
	c.w.EndList()
}

func (c *converter) renderParagraph(p *paragraph) {
	text := c.inlineText(p)

	defer c.renderAnchors(p)
	if strings.TrimSpace(text) == "" {
		return
	}

	styleID := c.styles.paragraphStyle(p.styleID())
	numID, level, numbered := c.listInfo(p, styleID)

	// Headings come from the paragraph style, either a numeric outline level
	// or a named Heading style.
	if heading, ok := c.styles.paragraphHeading(p, styleID); ok {
		if numbered {
			if marker := c.headingNumber(numID, level); marker != "" {
				text = mdw.EscapeText(marker, mdw.Heading) + " " + text
			}
		}
		c.w.EndList()
		c.w.Heading(heading, text)
		return
	}

	// List membership comes from numbering properties, either directly on the
	// paragraph or inherited from its style.
	if numbered {
		ordered, start := c.num.format(numID, level)
		number := c.nextCounter(numID, level, start)
		if definition, ok := c.num.lookup(numID, level); ok && (definition.Format == "none" || (definition.Hidden && !c.opts.IncludeHidden)) {
			c.w.EndList()
			c.w.Block(text)
		} else if ordered {
			c.w.OrderedListItem(level, number, text)
		} else {
			c.w.ListItem(level, 0, text)
		}
		return
	}

	c.w.EndList()
	if c.styles.isQuote(styleID) {
		c.w.Block("> " + text)
	} else {
		c.w.Block(text)
	}
}

// renderAnchors emits drawings and text boxes next to the paragraph they
// belong to, including those inside hyperlinks and image-only paragraphs.
func (c *converter) renderAnchors(p *paragraph) {
	style := c.styles.paragraphStyle(p.styleID())
	emit := func(r *run) {
		if len(r.Images) == 0 && len(r.TxbxParas) == 0 && len(r.Charts) == 0 {
			return
		}
		if !c.opts.IncludeHidden && c.styles.runFormatting(style, r.RPr).Vanish.on() {
			return
		}
		for _, id := range r.Charts {
			c.charts.Render(c.w, c.pkg, c.rels[id], true)
		}
		if !c.opts.SkipImages {
			for _, img := range r.Images {
				if ref, ok := c.resolveImage(img.Blip, img.Alt); ok {
					c.w.EndList()
					c.w.Image(ref.alt, ref.src)
				}
			}
		}
		if c.textboxDepth < maxTextboxDepth {
			c.textboxDepth++
			for i := range r.TxbxParas {
				c.w.EndList()
				c.renderParagraph(&r.TxbxParas[i])
			}
			c.textboxDepth--
		}
	}
	for _, item := range p.Content {
		if item.Run != nil {
			emit(item.Run)
		} else if item.Link != nil {
			for i := range item.Link.Runs {
				emit(&item.Link.Runs[i])
			}
		}
	}
}

// listInfo resolves a paragraph's numbering id and indent level, falling back
// to the numbering declared by its style.
func (c *converter) listInfo(p *paragraph, styleID string) (numID string, level int, ok bool) {
	np := c.styles.numbering(styleID)
	if p.PPr != nil && p.PPr.NumPr != nil {
		direct := p.PPr.NumPr
		if direct.NumID != nil {
			np.NumID = direct.NumID
		}
		if direct.ILvl != nil {
			np.ILvl = direct.ILvl
		}
	}
	if np.NumID != nil {
		numID = np.NumID.Val
	}
	if np.ILvl != nil {
		level, _ = strconv.Atoi(np.ILvl.Val)
	} else if styleID != "" && numID != "" && numID != "0" {
		// Some producers associate styles with levels in numbering.xml
		// and put only the list id in styles.xml.
		for i := range 9 {
			if lv, ok := c.num.lookup(numID, i); ok && lv.Style == styleID {
				level = i
				break
			}
		}
	}
	return numID, mdw.ClampListDepth(level), numID != "" && numID != "0"
}

// ── tables ───────────────────────────────────────────────────────────

func (c *converter) renderTable(t *table) {
	c.w.EndList()

	rows := make([][]string, 0, len(t.Rows))
	for i := range t.Rows {
		row := &t.Rows[i]
		cells := make([]string, 0, len(row.Cells))
		for j := range row.Cells {
			cell := &row.Cells[j]
			text := c.cellText(cell)
			cells = append(cells, text)

			// A horizontally merged cell repeats its content across the span,
			// matching the reference corpora's rendering of merged cells.
			if span := cell.gridSpan(); span > 1 {
				for k := 1; k < span; k++ {
					cells = append(cells, text)
				}
			}
		}
		rows = append(rows, cells)
	}

	// Vertically merged cells continue the value from the row above.
	propagateVerticalMerges(t, rows)
	c.w.Table(rows)
}

// propagateVerticalMerges copies a cell's text downward through the rows it
// spans, so a vertical merge reads the same as a horizontal one.
func propagateVerticalMerges(t *table, rows [][]string) {
	for i := range t.Rows {
		if i == 0 || i >= len(rows) {
			continue
		}
		col := 0
		for j := range t.Rows[i].Cells {
			cell := &t.Rows[i].Cells[j]
			span := cell.gridSpan()
			if cell.isVerticalContinuation() && col < len(rows[i]) && col < len(rows[i-1]) {
				for k := 0; k < span && col+k < len(rows[i]) && col+k < len(rows[i-1]); k++ {
					rows[i][col+k] = rows[i-1][col+k]
				}
			}
			col += span
		}
	}
}

func (c *converter) cellText(cell *tableCell) string {
	var parts []string
	for _, b := range cell.Blocks {
		switch {
		case b.Para != nil:
			if s := strings.TrimSpace(c.inlineTextContext(b.Para, mdw.TableCell)); s != "" {
				parts = append(parts, s)
			}
		case b.Table != nil:
			// GFM cells cannot contain tables. Flatten each nested table at
			// its authored position between the surrounding paragraphs.
			for _, r := range b.Table.Rows {
				for j := range r.Cells {
					if s := strings.TrimSpace(c.cellText(&r.Cells[j])); s != "" {
						parts = append(parts, s)
					}
				}
			}
		}
	}
	return strings.Join(parts, "<br>")
}

// ── errors ───────────────────────────────────────────────────────────

// ErrBadDocument reports a structurally unusable document part.
var ErrBadDocument = fmt.Errorf("docx: unreadable document part")
