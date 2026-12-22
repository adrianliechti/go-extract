package docx

import (
	"encoding/xml"
	"io"
	"strings"

	"github.com/adrianliechti/go-extract/internal/ooxml/media"
)

// run is a w:r element: a span of text sharing formatting, plus anything the
// run anchors — images and text boxes.
//
// It is decoded by a token walk because the relevant elements are nested at
// varying depths inside DrawingML and VML. newDecoder selects compatibility
// branches before this walk.
type run struct {
	RPr *runProps

	// Text is the run's visible text, with tabs and breaks folded to spaces.
	Text  string
	Notes []noteRef

	// Images lists every image the run anchors, in document order.
	Images []runImage
	Charts []string

	// TxbxParas holds paragraphs from any text box the run anchors. Their
	// content belongs to the document flow, not to this run's text.
	TxbxParas []paragraph
}

// runImage is an image reference discovered inside a run.
type runImage struct {
	media.Blip
	Alt string
}

// UnmarshalXML walks a w:r element.
func (r *run) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	var text strings.Builder
	// pendingAlt carries alt text from a docPr/cNvPr seen before the blip that
	// it describes, which is the order DrawingML uses.
	var pendingAlt string

	err := walkChildren(d, start, func(t xml.StartElement) (handled bool, err error) {
		switch t.Name.Local {
		case "rPr":
			var pr runProps
			if err := d.DecodeElement(&pr, &t); err == nil {
				r.RPr = &pr
			}
			return true, nil

		case "t":
			var s string
			if err := d.DecodeElement(&s, &t); err == nil {
				text.WriteString(s)
			}
			return true, nil

		case "footnoteReference", "endnoteReference":
			if label := noteLabel(attr(t, "id"), t.Name.Local == "endnoteReference"); label != "" {
				r.Notes = append(r.Notes, noteRef{before: normalizeSpace(text.String()), label: label})
				text.Reset()
			}
			return true, d.Skip()

		case "delText", "instrText", "del", "moveFrom", "rt":
			// Keep the ruby base without repeating its phonetic annotation.
			return true, d.Skip()

		case "tab", "br", "cr":
			text.WriteString(" ")
			return false, nil

		case "noBreakHyphen":
			text.WriteString("-")
			return false, nil

		case "oMath", "oMathPara":
			if latex, _ := parseOMML(d, t); latex != "" {
				text.WriteString("$" + latex + "$")
			}
			return true, nil

		case "txbxContent":
			paras, err := parseTxbxContent(d, t)
			if err != nil {
				return true, err
			}
			r.TxbxParas = append(r.TxbxParas, paras...)
			return true, nil

		case "docPr", "cNvPr":
			pendingAlt = firstNonEmpty(attr(t, "descr"), attr(t, "title"), attr(t, "name"))
			return false, nil

		case "chart":
			if id := attr(t, "id"); id != "" {
				r.Charts = append(r.Charts, id)
			}
			return true, d.Skip()

		case "blip":
			var blip media.Blip
			if err := d.DecodeElement(&blip, &t); err != nil {
				return true, err
			}
			r.Images = append(r.Images, runImage{Blip: blip, Alt: pendingAlt})
			pendingAlt = ""
			return true, nil

		case "imagedata":
			// Legacy VML image reference.
			if id := firstNonEmpty(attr(t, "id"), attr(t, "relid")); id != "" {
				r.Images = append(r.Images, runImage{Blip: media.Blip{RelID: id}, Alt: firstNonEmpty(attr(t, "title"), pendingAlt)})
				pendingAlt = ""
			}
			return false, nil
		}
		return false, nil
	})

	r.Text = normalizeSpace(text.String())
	return err
}

// parseTxbxContent decodes the paragraphs inside a w:txbxContent element.
func parseTxbxContent(d *xml.Decoder, start xml.StartElement) ([]paragraph, error) {
	var out []paragraph
	err := walkChildren(d, start, func(t xml.StartElement) (bool, error) {
		switch t.Name.Local {
		case "p":
			var p paragraph
			if err := d.DecodeElement(&p, &t); err == nil {
				out = append(out, p)
			}
			return true, nil
		case "tbl":
			// A table inside a text box is flattened to its cell paragraphs,
			// since the text box already breaks the document's block flow.
			var tbl table
			if err := d.DecodeElement(&tbl, &t); err == nil {
				out = appendTableParagraphs(out, &tbl)
			}
			return true, nil
		}
		return false, nil
	})
	return out, err
}

func appendTableParagraphs(out []paragraph, tbl *table) []paragraph {
	for _, row := range tbl.Rows {
		for _, cell := range row.Cells {
			for _, b := range cell.Blocks {
				switch {
				case b.Para != nil:
					out = append(out, *b.Para)
				case b.Table != nil:
					out = appendTableParagraphs(out, b.Table)
				}
			}
		}
	}
	return out
}

// walkChildren iterates the direct and nested children of an element, calling
// fn for each start element. fn reports whether it consumed the element
// (including its end tag); unconsumed elements are descended into, so callers
// see constructs at any depth without tracking it themselves.
func walkChildren(d *xml.Decoder, start xml.StartElement, fn func(xml.StartElement) (bool, error)) error {
	depth := 0
	for {
		tok, err := d.Token()
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			handled, err := fn(t)
			if err != nil {
				return err
			}
			if !handled {
				depth++
			}
		case xml.EndElement:
			if depth == 0 {
				if t.Name.Local == start.Name.Local {
					return nil
				}
				// A stray end tag at depth zero closes our element in
				// malformed input; stop rather than run past it.
				return nil
			}
			depth--
		}
	}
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

// normalizeSpace folds the non-breaking and zero-width characters Word emits
// into ordinary spaces, so downstream Markdown stays clean.
func normalizeSpace(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch r {
		case '\u00A0', '\u2007', '\u202F':
			b.WriteRune(' ')
		case '\u200B', '\uFEFF':
			// Keep joiners and non-joiners, which affect scripts and emoji.
		case '\r', '\n', '\t', '\v':
			b.WriteRune(' ')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
