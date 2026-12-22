// Package drawing handles text shared by SpreadsheetML and PresentationML drawings.
package drawing

import (
	"encoding/xml"
	"strings"

	"github.com/adrianliechti/go-extract/internal/mdw"
	"github.com/adrianliechti/go-extract/internal/ooxml/opc"
)

type Link struct {
	ID     string `xml:"id,attr"`
	Action string `xml:"action,attr"`
}
type run struct {
	text string
	link *Link
}

func (l *Link) target(rels opc.Relationships) string {
	if l == nil {
		return ""
	}
	// Slide jumps, macros and other ppaction commands are not URL hyperlinks.
	if l.Action != "" && l.Action != "ppaction://hlinkfile" {
		return ""
	}
	if rel, ok := rels[l.ID]; ok && rel.Type == opc.RelHyperlink {
		return rel.Resolve()
	}
	return ""
}

// Text preserves run order, fields, breaks and inline hyperlink targets.
type Text []run

func (text *Text) ReadRun(dec *xml.Decoder, start xml.StartElement) (bool, error) {
	var r run
	switch start.Name.Local {
	case "r", "fld":
		var part struct {
			Text string `xml:"t"`
			Link *Link  `xml:"rPr>hlinkClick"`
		}
		if err := dec.DecodeElement(&part, &start); err != nil {
			return true, err
		}
		r = run{text: part.Text, link: part.Link}
	case "t":
		if err := dec.DecodeElement(&r.text, &start); err != nil {
			return true, err
		}
	case "br":
		r.text = " "
		if err := dec.Skip(); err != nil {
			return true, err
		}
	default:
		return false, nil
	}
	*text = append(*text, r)
	return true, nil
}

func normalize(raw string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '\u00a0', '\u2007', '\u202f', '\r', '\n', '\t', '\v':
			return ' '
		case '\u200b', '\ufeff':
			return -1
		}
		return r
	}, raw)
}

func (runs Text) Plain() string {
	var b strings.Builder
	for _, r := range runs {
		b.WriteString(r.text)
	}
	return strings.TrimSpace(normalize(b.String()))
}

func (runs Text) Markdown(rels opc.Relationships, fallback *Link, context mdw.TextContext) string {
	var out strings.Builder
	lineStart := true
	for i := 0; i < len(runs); {
		link := runs[i].link
		if link == nil {
			link = fallback
		}
		target := link.target(rels)
		var text strings.Builder
		for i < len(runs) {
			next := runs[i].link
			if next == nil {
				next = fallback
			}
			if next.target(rels) != target {
				break
			}
			text.WriteString(runs[i].text)
			i++
		}
		// Normalize spaces on the assembled text, without trimming the spaces
		// that separate adjacent runs with different hyperlink destinations.
		raw := normalize(text.String())
		out.WriteString(mdw.Link(mdw.EscapeFragment(raw, context, &lineStart), target))
	}
	return strings.TrimSpace(out.String())
}
