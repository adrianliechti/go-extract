package docx

import (
	"encoding/xml"
	"io"
	"path"
	"strconv"

	"github.com/adrianliechti/go-extract/internal/mdw"
	"github.com/adrianliechti/go-extract/internal/ooxml/opc"
)

// Word can place multiple references between text fragments of the same run.
type noteRef struct {
	before, label string
}

type note struct {
	part, label string
	blocks      []block
	referenced  bool
}

// Footnote and endnote IDs come from independent number spaces. Use numeric
// source IDs as stable Markdown labels, even when printed numbering restarts.
func noteLabel(id string, end bool) string {
	n, err := strconv.ParseUint(id, 10, 32)
	if err != nil {
		return ""
	}
	label := strconv.FormatUint(n, 10)
	if end {
		return "endnote-" + label
	}
	return label
}

func (c *converter) loadNotes() error {
	for _, spec := range []struct{ kind, rel string }{
		{"footnote", opc.RelFootnotes}, {"endnote", opc.RelEndnotes},
	} {
		part := c.pkg.RelatedPart(c.part, spec.rel, path.Join(path.Dir(c.part), spec.kind+"s.xml"))
		if part == "" {
			continue
		}
		data, err := c.pkg.ReadPart(part)
		if err != nil {
			return err
		}
		dec := newDecoder(data)
		for {
			tok, err := dec.Token()
			if err == io.EOF {
				break
			}
			if err != nil {
				return err
			}
			start, ok := tok.(xml.StartElement)
			if !ok || start.Name.Local != spec.kind {
				continue
			}
			label := noteLabel(attr(start, "id"), spec.rel == opc.RelEndnotes)
			kind := attr(start, "type")
			if label == "" || (kind != "" && kind != "normal") {
				if err := dec.Skip(); err != nil {
					return err
				}
				continue
			}
			n := &note{part: part, label: label}
			err = walkChildren(dec, start, func(t xml.StartElement) (bool, error) {
				return decodeBlock(dec, t, &n.blocks)
			})
			if err != nil {
				return err
			}
			if c.notes == nil {
				c.notes = make(map[string]*note)
			}
			c.notes[label] = n
		}
	}
	return nil
}

func (c *converter) renderNotes() error {
	for _, n := range c.noteOrder {
		if err := c.w.Err(); err != nil {
			return err
		}
		// A note has its own relationship scope and list counters. Reuse
		// styles and media but never follow a cycle of note references.
		sub := converter{
			pkg: c.pkg, part: n.part, rels: c.pkg.Rels(n.part), opts: c.opts,
			styles: c.styles, num: c.num, images: c.images, charts: c.charts, w: mdw.New(),
		}
		sub.renderBlocks(n.blocks)
		if err := sub.w.Err(); err != nil {
			return err
		}
		c.w.Footnote(n.label, sub.w.String())
	}
	return c.w.Err()
}
