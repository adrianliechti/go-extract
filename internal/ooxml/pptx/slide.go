package pptx

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/adrianliechti/go-extract/internal/mdw"
	"github.com/adrianliechti/go-extract/internal/ooxml/drawing"
	"github.com/adrianliechti/go-extract/internal/ooxml/media"
	"github.com/adrianliechti/go-extract/internal/ooxml/opc"
)

// slide is the extracted content of one slide part.
type slide struct {
	Shapes []shape
	Tables [][][]string
	Charts []opc.Relationship
	Pics   []slidePic
	hidden bool
}

// slidePic is a picture placed on a slide, with the alt text authored for it.
type slidePic struct {
	blip   media.Blip
	alt    string
	x, y   float64
	cx, cy float64
}

// shape is a text-bearing shape with its position, used to recover reading
// order.
type shape struct {
	paras          []slidePara
	pic            slidePic
	x, y           float64
	cx, cy         float64
	link           *drawing.Link
	isTitle        bool
	isTextBox      bool
	inheritsBullet bool
	hidden         bool
}

type bulletKind uint8

const (
	bulletInherit bulletKind = iota
	bulletNone
	bulletUnordered
	bulletOrdered
)

// slidePara is one paragraph inside a shape.
type slidePara struct {
	drawing.Text
	text    string
	level   int
	bullet  bulletKind
	startAt int
}

// parseSlide walks a slide part, collecting text bodies, their positions, and
// any tables. DrawingML nests deeply and varies by producer, so the part is
// read token-wise rather than through struct tags.
func parseSlide(pkg *opc.Package, part string, includeHidden bool) (*slide, error) {
	data, err := pkg.ReadPart(part)
	if err != nil {
		return nil, err
	}
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = false
	dec.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }

	s := &slide{}
	type group struct {
		transform affine
		hidden    bool
	}
	groups := []group{{transform: identity()}}
	rels := pkg.Rels(part)
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		if end, ok := tok.(xml.EndElement); ok && end.Name.Local == "grpSp" && len(groups) > 1 {
			groups = groups[:len(groups)-1]
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		current := &groups[len(groups)-1]
		switch se.Name.Local {
		case "sld":
			s.hidden = attr(se, "show") == "0" || attr(se, "show") == "false"
		case "grpSp":
			if len(groups) >= 128 {
				return nil, fmt.Errorf("%w: PowerPoint group depth exceeds 128", opc.ErrResourceLimit)
			}
			groups = append(groups, *current)
		case "cNvPr":
			if !includeHidden && len(groups) > 1 {
				current.hidden = current.hidden || on(attr(se, "hidden"))
			}
		case "grpSpPr":
			var props struct {
				Transform groupTransform `xml:"xfrm"`
			}
			if err := dec.DecodeElement(&props, &se); err != nil {
				return nil, err
			}
			current.transform = current.transform.compose(props.Transform.matrix())
			if !current.transform.finite() {
				return nil, fmt.Errorf("%w: non-finite PowerPoint group transform", opc.ErrResourceLimit)
			}
		case "sp":
			if sh, ok := parseShape(dec, se, includeHidden); ok && !current.hidden {
				sh.x, sh.y = current.transform.topLeft(sh.x, sh.y, sh.cx, sh.cy)
				if len(sh.paras) > 0 {
					s.Shapes = append(s.Shapes, sh)
				}
				if sh.pic.blip.RelID != "" || sh.pic.blip.SVGRelID != "" {
					sh.pic.x, sh.pic.y = sh.x, sh.y
					s.Pics = append(s.Pics, sh.pic)
				}
			}
		case "graphicFrame":
			tbl, chart := parseGraphicFrame(dec, rels, includeHidden)
			if !current.hidden {
				if len(tbl) > 0 {
					s.Tables = append(s.Tables, tbl)
				}
				if chart.Type == opc.RelChart || chart.Type == opc.RelChartEx {
					s.Charts = append(s.Charts, chart)
				}
			}
		case "pic":
			if pic, ok := parsePic(dec, se, includeHidden); ok && !current.hidden {
				pic.x, pic.y = current.transform.topLeft(pic.x, pic.y, pic.cx, pic.cy)
				s.Pics = append(s.Pics, pic)
			}
		}
	}

	return s, nil
}

// parseShape decodes a p:sp element into a shape.
func parseShape(dec *xml.Decoder, start xml.StartElement, includeHidden bool) (shape, bool) {
	var sh shape
	depth := 1

	for depth > 0 {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			switch t.Name.Local {
			case "cNvPr":
				sh.hidden = on(attr(t, "hidden"))
				sh.pic.alt = firstNonEmpty(attr(t, "descr"), attr(t, "title"), attr(t, "name"))
				var props struct {
					Link *drawing.Link `xml:"hlinkClick"`
				}
				if err := dec.DecodeElement(&props, &t); err != nil {
					return sh, false
				}
				sh.link = props.Link
				depth--
			case "blip":
				if err := dec.DecodeElement(&sh.pic.blip, &t); err != nil {
					return sh, false
				}
				depth--
			case "cNvSpPr":
				sh.isTextBox = on(attr(t, "txBox"))
			case "ph":
				// A placeholder of type title or ctrTitle marks the slide title.
				phType := ""
				for _, a := range t.Attr {
					if a.Name.Local == "type" {
						phType = a.Value
					}
				}
				sh.isTitle = phType == "title" || phType == "ctrTitle"
				// Only body/object placeholders inherit list markers by default.
				sh.inheritsBullet = phType == "" || phType == "body" || phType == "obj"
			case "xfrm":
				var transform struct {
					Off groupPoint  `xml:"off"`
					Ext groupExtent `xml:"ext"`
				}
				if err := dec.DecodeElement(&transform, &t); err != nil {
					return sh, false
				}
				sh.x, sh.y = transform.Off.X, transform.Off.Y
				sh.cx, sh.cy = transform.Ext.X, transform.Ext.Y
				depth--
			case "p":
				if p, ok := parseTextParagraph(dec, t); ok {
					sh.paras = append(sh.paras, p)
				}
				depth-- // parseTextParagraph consumed the matching end element
			}
		case xml.EndElement:
			depth--
		}
	}
	return sh, (includeHidden || !sh.hidden) && (len(sh.paras) > 0 || sh.pic.blip.RelID != "" || sh.pic.blip.SVGRelID != "")
}

// parseTextParagraph decodes an a:p element, concatenating its runs.
func parseTextParagraph(dec *xml.Decoder, start xml.StartElement) (slidePara, bool) {
	var p slidePara

	depth := 1

	for depth > 0 {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			switch t.Name.Local {
			case "pPr":
				for _, a := range t.Attr {
					if a.Name.Local == "lvl" {
						p.level, _ = strconv.Atoi(a.Value)
					}
				}
			case "buNone":
				p.bullet = bulletNone
			case "buChar", "buBlip":
				p.bullet = bulletUnordered
			case "buAutoNum":
				p.bullet = bulletOrdered
				p.startAt, _ = strconv.Atoi(attr(t, "startAt"))
			default:
				handled, err := p.ReadRun(dec, t)
				if err != nil {
					return p, false
				}
				if handled {
					depth--
				}
			}
		case xml.EndElement:
			depth--
		}
	}

	p.text = p.Plain()
	p.level = mdw.ClampListDepth(p.level)
	if strings.TrimSpace(p.text) == "" {
		return p, false
	}
	return p, true
}

// A graphic frame can hold either a table or a reference to chart data.
func parseGraphicFrame(dec *xml.Decoder, rels opc.Relationships, includeHidden bool) ([][]string, opc.Relationship) {
	var rows [][]string
	var chart opc.Relationship
	hidden := false
	depth := 1

	for depth > 0 {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			if t.Name.Local == "cNvPr" {
				hidden = on(attr(t, "hidden"))
			}
			if t.Name.Local == "chart" {
				chart = rels[attr(t, "id")]
			}
			if t.Name.Local == "tr" {
				if row, ok := parseTableRow(dec, t, rels); ok {
					rows = append(rows, row)
				}
				depth--
			}
		case xml.EndElement:
			depth--
		}
	}
	if hidden && !includeHidden {
		return nil, opc.Relationship{}
	}
	return rows, chart
}

func parseTableRow(dec *xml.Decoder, start xml.StartElement, rels opc.Relationships) ([]string, bool) {
	var cells []string
	depth := 1

	for depth > 0 {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			if t.Name.Local == "tc" {
				cells = append(cells, parseTableCell(dec, t, rels))
				depth--
			}
		case xml.EndElement:
			depth--
		}
	}
	return cells, len(cells) > 0
}

func parseTableCell(dec *xml.Decoder, start xml.StartElement, rels opc.Relationships) string {
	var parts []string
	depth := 1

	for depth > 0 {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			if t.Name.Local == "p" {
				if p, ok := parseTextParagraph(dec, t); ok {
					parts = append(parts, p.Markdown(rels, nil, mdw.TableCell))
				}
				depth--
			}
		case xml.EndElement:
			depth--
		}
	}
	return strings.Join(parts, " ")
}

// parsePic decodes a p:pic element, recovering the relationship id, the alt
// text authored on it, and its position.
//
// Alt text matters more here than elsewhere: a slide is often a single image
// whose description is the only text content the deck carries.
func parsePic(dec *xml.Decoder, start xml.StartElement, includeHidden bool) (slidePic, bool) {
	var p slidePic
	hidden := false
	depth := 1

	for depth > 0 {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			switch t.Name.Local {
			case "cNvPr":
				hidden = on(attr(t, "hidden"))
				p.alt = firstNonEmpty(attr(t, "descr"), attr(t, "title"), attr(t, "name"))
			case "blip":
				if err := dec.DecodeElement(&p.blip, &t); err != nil {
					return p, false
				}
				depth--
			case "xfrm":
				var transform struct {
					Off groupPoint  `xml:"off"`
					Ext groupExtent `xml:"ext"`
				}
				if err := dec.DecodeElement(&transform, &t); err != nil {
					return p, false
				}
				p.x, p.y = transform.Off.X, transform.Off.Y
				p.cx, p.cy = transform.Ext.X, transform.Ext.Y
				depth--
			}
		case xml.EndElement:
			depth--
		}
	}
	return p, (includeHidden || !hidden) && (p.blip.RelID != "" || p.blip.SVGRelID != "")
}

// attr returns an attribute by local name, ignoring its namespace.
func attr(e xml.StartElement, name string) string {
	for _, a := range e.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func on(value string) bool {
	switch strings.ToLower(value) {
	case "1", "true", "on":
		return true
	}
	return false
}
