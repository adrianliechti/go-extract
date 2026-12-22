// Package odf extracts OpenDocument text, spreadsheet and presentation files.
package odf

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/adrianliechti/go-extract/internal/archive"
	"github.com/adrianliechti/go-extract/internal/mdw"
	"github.com/adrianliechti/go-extract/internal/model"
)

// Options controls the parts included in an OpenDocument conversion.
type Options struct {
	SkipImages    bool // Omit embedded images and their references.
	SlideNotes    bool // Include speaker notes from presentations.
	IncludeHidden bool // Include hidden text, sheets, rows and slides.
}

const (
	office       = "urn:oasis:names:tc:opendocument:xmlns:office:1.0"
	text         = "urn:oasis:names:tc:opendocument:xmlns:text:1.0"
	table        = "urn:oasis:names:tc:opendocument:xmlns:table:1.0"
	drawing      = "urn:oasis:names:tc:opendocument:xmlns:drawing:1.0"
	presentation = "urn:oasis:names:tc:opendocument:xmlns:presentation:1.0"
	style        = "urn:oasis:names:tc:opendocument:xmlns:style:1.0"
	xlink        = "http://www.w3.org/1999/xlink"
)

func kind(mime string) (model.Format, string) {
	switch mime {
	case "application/vnd.oasis.opendocument.text":
		return model.FormatODT, "text"
	case "application/vnd.oasis.opendocument.spreadsheet":
		return model.FormatODS, "spreadsheet"
	case "application/vnd.oasis.opendocument.presentation":
		return model.FormatODP, "presentation"
	default:
		return model.FormatUnknown, ""
	}
}

// Extract reads an OpenDocument identified by its package media type and content part.
func Extract(ctx context.Context, input model.Input, pkg *archive.Package, mime string, opts Options) (*model.Document, error) {
	format, body := kind(mime)
	if format == model.FormatUnknown || !pkg.Has("content.xml") {
		return nil, model.ErrUnsupportedFormat
	}
	doc := &model.Document{Name: input.Name, Format: format, MediaType: mime, Metadata: map[string]string{}}
	p := &parser{
		ctx: ctx, pkg: pkg, opts: opts, doc: doc, w: mdw.New(),
		styles: make(map[string]formatting), numbered: make(map[string]map[int]bool),
		images: make(map[string]bool), objects: make(map[string]string),
	}
	if pkg.Has("meta.xml") {
		if part, err := pkg.Read("meta.xml"); err == nil {
			var meta struct {
				Title string `xml:"meta>title"`
			}
			if xml.Unmarshal(part.Data, &meta) == nil && strings.TrimSpace(meta.Title) != "" {
				doc.Metadata["title"] = mdw.FlattenSpace(meta.Title)
			}
		}
	}
	for _, name := range []string{"styles.xml", "content.xml"} {
		if name == "styles.xml" && !pkg.Has(name) {
			continue
		}
		part, err := pkg.Read(name)
		if err != nil {
			return nil, err
		}
		p.dec = xml.NewDecoder(bytes.NewReader(part.Data))
		p.readDocument(body, name == "content.xml")
		if p.err != nil {
			return nil, fmt.Errorf("odf: %s: %w", name, p.err)
		}
	}
	if p.notes != nil {
		p.w.Block(strings.TrimRight(p.notes.String(), "\n"))
	}
	if err := p.w.Err(); err != nil {
		return nil, err
	}
	if len(p.sheets) > 0 {
		doc.Metadata["sheet_names"] = strings.Join(p.sheets, ",")
	}
	if p.slides > 0 {
		doc.Metadata["slide_count"] = strconv.Itoa(p.slides)
	}
	doc.Markdown = p.w.String()
	return doc, nil
}

type parser struct {
	ctx                 context.Context
	pkg                 *archive.Package
	opts                Options
	doc                 *model.Document
	w                   *mdw.Writer
	dec                 *xml.Decoder
	err                 error
	depth               int
	styles              map[string]formatting
	numbered            map[string]map[int]bool
	images              map[string]bool
	objects             map[string]string
	formula             string
	sheets              []string
	slides              int
	inCell              bool
	expanded            uint64
	notes               *mdw.Writer
	footnotes, endnotes int
}

func attr(e xml.StartElement, space, key string) string {
	for _, a := range e.Attr {
		if a.Name.Space == space && a.Name.Local == key {
			return a.Value
		}
	}
	return ""
}

// Each element handler consumes its own subtree. Process paragraphs and
// table records incrementally instead of materializing a complete XML tree.
func (p *parser) walk(element func(xml.StartElement), chars func([]byte)) {
	if p.depth >= 128 {
		p.err = fmt.Errorf("%w: XML nesting exceeds 128 levels", model.ErrResourceLimit)
		return
	}
	p.depth++
	defer func() { p.depth-- }()
	for p.err == nil {
		if p.err = p.ctx.Err(); p.err != nil {
			return
		}
		if p.err = p.w.Err(); p.err != nil {
			return
		}
		token, err := p.dec.Token()
		if err == io.EOF && p.depth == 1 {
			return
		}
		if err != nil {
			p.err = err
			return
		}
		switch t := token.(type) {
		case xml.StartElement:
			element(t)
		case xml.CharData:
			if chars != nil {
				chars(t)
			}
		case xml.EndElement:
			return
		}
	}
}

func (p *parser) skip() {
	if p.err == nil {
		p.err = p.dec.Skip()
	}
}

func (p *parser) readDocument(body string, content bool) {
	found := false
	p.walk(func(root xml.StartElement) {
		if body == "chart" && root.Name == (xml.Name{Space: mathNS, Local: "math"}) {
			p.formula = mdw.FlattenSpace(p.mathElement(root))
			found = true
			return
		}
		if content && root.Name != (xml.Name{Space: office, Local: "document-content"}) {
			p.err = fmt.Errorf("unexpected root element %q", root.Name.Local)
			return
		}
		p.walk(func(e xml.StartElement) {
			switch e.Name {
			case xml.Name{Space: office, Local: "automatic-styles"}, xml.Name{Space: office, Local: "styles"}:
				p.walk(p.readStyle, nil)
			case xml.Name{Space: office, Local: "body"}:
				if !content {
					p.skip()
					return
				}
				p.walk(func(child xml.StartElement) {
					if child.Name.Space != office || child.Name.Local != body || found {
						p.err = fmt.Errorf("unexpected document body %q", child.Name.Local)
						return
					}
					found = true
					p.blocks(flow{})
				}, nil)
			default:
				p.skip()
			}
		}, nil)
	}, nil)
	if p.err == nil && content && !found {
		p.err = fmt.Errorf("missing office:%s body", body)
	}
}

type formatting struct {
	parent, weight, italic string
	hidden                 bool
}

func (p *parser) readStyle(e xml.StartElement) {
	name := attr(e, style, "name")
	switch e.Name {
	case xml.Name{Space: style, Local: "style"}:
		s := formatting{parent: attr(e, style, "parent-style-name")}
		p.walk(func(child xml.StartElement) {
			const fo = "urn:oasis:names:tc:opendocument:xmlns:xsl-fo-compatible:1.0"
			switch child.Name.Local {
			case "text-properties":
				s.weight, s.italic = attr(child, fo, "font-weight"), attr(child, fo, "font-style")
				s.hidden = attr(child, text, "display") == "none"
			case "table-properties":
				s.hidden = attr(child, table, "display") == "false"
			}
			p.skip()
		}, nil)
		p.styles[name] = s
	case xml.Name{Space: text, Local: "list-style"}:
		levels := make(map[int]bool)
		p.walk(func(child xml.StartElement) {
			if child.Name.Local == "list-level-style-number" {
				level, _ := strconv.Atoi(attr(child, text, "level"))
				levels[level] = true
			}
			p.skip()
		}, nil)
		p.numbered[name] = levels
	default:
		p.skip()
	}
}
