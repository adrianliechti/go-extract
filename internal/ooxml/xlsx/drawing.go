package xlsx

import (
	"bytes"
	"encoding/xml"
	"errors"

	"github.com/adrianliechti/go-extract/internal/mdw"
	"github.com/adrianliechti/go-extract/internal/ooxml/chart"
	"github.com/adrianliechti/go-extract/internal/ooxml/drawing"
	"github.com/adrianliechti/go-extract/internal/ooxml/media"
	"github.com/adrianliechti/go-extract/internal/ooxml/model"
	"github.com/adrianliechti/go-extract/internal/ooxml/opc"
)

// Drawings can contain text even when images are disabled. Follow the
// authored references so that unused media never appears in the output.
func renderDrawing(w *mdw.Writer, pkg *opc.Package, rel opc.Relationship, images *media.Collector, opts model.Options, charts chart.Cache, chartOnly bool) {
	if rel.External || rel.Type != opc.RelDrawing || w.Err() != nil {
		return
	}
	part := rel.ResolvePart()
	data, err := pkg.ReadPart(part)
	if err != nil {
		if errors.Is(err, opc.ErrResourceLimit) {
			w.Fail(err)
		}
		return
	}
	rels := pkg.Rels(part)
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = false
	groups := []bool{false}
	for w.Err() == nil {
		tok, err := dec.Token()
		if err != nil {
			return
		}
		if end, ok := tok.(xml.EndElement); ok && end.Name.Local == "grpSp" && len(groups) > 1 {
			groups = groups[:len(groups)-1]
		}
		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch start.Name.Local {
		case "grpSp":
			groups = append(groups, groups[len(groups)-1])
		case "cNvPr":
			if !opts.IncludeHidden && len(groups) > 1 {
				for _, attr := range start.Attr {
					if attr.Name.Local == "hidden" && hidden(attr.Value) {
						groups[len(groups)-1] = true
					}
				}
			}
		case "pic", "sp", "graphicFrame":
			if groups[len(groups)-1] {
				if err := dec.Skip(); err != nil {
					return
				}
				continue
			}
			var sh sheetShape
			if err := dec.DecodeElement(&sh, &start); err != nil {
				return
			}
			if sh.hidden && !opts.IncludeHidden {
				continue
			}
			for _, p := range sh.paras {
				if s := p.Markdown(rels, sh.link, mdw.Inline); s != "" {
					w.Block(s)
				}
			}
			// A worksheet normally contains the cells behind its charts.
			// A chart sheet has no grid, so the cache is its only data.
			if sh.chart != "" {
				charts.Render(w, pkg, rels[sh.chart], chartOnly)
			}
			if !opts.SkipImages {
				for _, blip := range sh.blips {
					if name, ok := images.AddBlip(blip, rels); ok {
						w.Image(sh.alt, images.Link(name))
					}
				}
			}
		}
	}
}

type sheetShape struct {
	alt, chart string
	hidden     bool
	link       *drawing.Link
	blips      []media.Blip
	paras      []drawing.Text
}

func (s *sheetShape) UnmarshalXML(dec *xml.Decoder, start xml.StartElement) error {
	s.alt = "image"
	for depth := 1; depth > 0; {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "cNvPr":
				var props struct {
					Descr  string        `xml:"descr,attr"`
					Title  string        `xml:"title,attr"`
					Name   string        `xml:"name,attr"`
					Hidden string        `xml:"hidden,attr"`
					Link   *drawing.Link `xml:"hlinkClick"`
				}
				if err := dec.DecodeElement(&props, &t); err != nil {
					return err
				}
				s.hidden = hidden(props.Hidden)
				s.link = props.Link
				for _, v := range []string{props.Descr, props.Title, props.Name} {
					if v != "" {
						s.alt = v
						break
					}
				}
			case "blip":
				var b media.Blip
				if err := dec.DecodeElement(&b, &t); err != nil {
					return err
				}
				s.blips = append(s.blips, b)
			case "chart":
				var ref struct {
					ID string `xml:"id,attr"`
				}
				if err := dec.DecodeElement(&ref, &t); err != nil {
					return err
				}
				s.chart = ref.ID
			case "p":
				s.paras = append(s.paras, nil)
				depth++
			default:
				if n := len(s.paras); n > 0 {
					handled, err := s.paras[n-1].ReadRun(dec, t)
					if err != nil {
						return err
					}
					if handled {
						continue
					}
				}
				depth++
			}
		case xml.EndElement:
			depth--
		}
	}
	return nil
}
