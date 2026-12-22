// Package chart extracts cached DrawingML chart data. It never evaluates
// formulas, opens linked workbooks or fetches external data.
package chart

import (
	"encoding/xml"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/adrianliechti/go-extract/internal/mdw"
	"github.com/adrianliechti/go-extract/internal/ooxml/opc"
)

// Cache avoids inflating and parsing a shared chart more than once.
type Cache map[string]*chart

type chart struct {
	XMLName xml.Name `xml:"chartSpace"`
	Title   label    `xml:"chart>title>tx"`
	Plot    struct {
		Groups []struct {
			Title    label    `xml:"title>tx"`
			Classic  []series `xml:"ser"`
			Extended []series `xml:"series"`
		} `xml:",any"`
	} `xml:"chart>plotArea"`
	Data []struct {
		ID         string `xml:"id,attr"`
		Categories points `xml:"strDim"`
		Values     points `xml:"numDim"`
	} `xml:"chartData>data"`
}

type series struct {
	Name       label  `xml:"tx"`
	Categories points `xml:"cat"`
	Values     points `xml:"val"`
	X          points `xml:"xVal"`
	Y          points `xml:"yVal"`
	DataID     struct {
		ID string `xml:"val,attr"`
	} `xml:"dataId"`
}

// Titles and legends can be plain values, rich text or string references.
// Only the cached result of a reference belongs in the label.
type label string

func (l *label) UnmarshalXML(dec *xml.Decoder, start xml.StartElement) error {
	var text strings.Builder
	for depth := 1; depth > 0; {
		t, err := dec.Token()
		if err != nil {
			return err
		}
		switch t := t.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "v", "t":
				var fragment string
				if err := dec.DecodeElement(&fragment, &t); err != nil {
					return err
				}
				text.WriteString(fragment)
			default:
				if t.Name.Local == "p" && text.Len() > 0 {
					text.WriteByte(' ')
				}
				depth++
			}
		case xml.EndElement:
			depth--
		}
	}
	*l = label(strings.TrimSpace(text.String()))
	return nil
}

// A point index can be sparse. The advertised ptCount and the highest idx
// are never used as allocation sizes. Repeated indices in hierarchical
// categories represent successive levels from leaf to root.
type points map[uint32]string

func (p *points) UnmarshalXML(dec *xml.Decoder, start xml.StartElement) error {
	out := make(points)
	var levels map[uint32][]string
	for depth := 1; depth > 0; {
		t, err := dec.Token()
		if err != nil {
			return err
		}
		switch t := t.(type) {
		case xml.StartElement:
			if t.Name.Local != "pt" {
				depth++
				continue
			}
			var point struct {
				Index uint32 `xml:"idx,attr"`
				Value string `xml:"v"`
				Text  string `xml:",chardata"`
			}
			if err := dec.DecodeElement(&point, &t); err != nil {
				return err
			}
			value := point.Value
			if value == "" {
				value = strings.TrimSpace(point.Text)
			}
			if value == "" {
				continue
			}
			if v := out[point.Index]; v != "" && v != value {
				if levels == nil {
					levels = make(map[uint32][]string)
				}
				levels[point.Index] = append(levels[point.Index], v)
			}
			out[point.Index] = value
		case xml.EndElement:
			depth--
		}
	}
	for idx, parts := range levels {
		parts = append(parts, out[idx])
		slices.Reverse(parts)
		out[idx] = strings.Join(parts, " / ")
	}
	*p = out
	return nil
}

// Render keeps chart and axis titles even when the worksheet already
// supplies the series values.
func (cache Cache) Render(w *mdw.Writer, pkg *opc.Package, rel opc.Relationship, includeData bool) {
	if w.Err() != nil || rel.External || (rel.Type != opc.RelChart && rel.Type != opc.RelChartEx) {
		return
	}
	path := pkg.PartName(rel.ResolvePart())
	if path == "" {
		return
	}
	c, seen := cache[path]
	if !seen {
		c = &chart{}
		if err := pkg.UnmarshalPart(path, c); err != nil {
			if errors.Is(err, opc.ErrResourceLimit) {
				w.Fail(err)
			}
			c = nil
		}
		cache[path] = c
	}
	if c == nil {
		return
	}
	w.EndList()
	if c.Title != "" {
		w.Block("**" + mdw.EscapeInline(string(c.Title)) + "**")
	}
	for _, group := range c.Plot.Groups {
		if group.Title != "" {
			w.Block(mdw.EscapeInline(string(group.Title)))
		}
	}
	if !includeData {
		return
	}
	byID := make(map[string]int, len(c.Data))
	for i, data := range c.Data {
		byID[data.ID] = i
	}
	var all []series
	for _, group := range c.Plot.Groups {
		for _, s := range group.Classic {
			if len(s.Y) > 0 {
				s.Categories, s.Values = s.X, s.Y
			}
			all = append(all, s)
		}
		for _, s := range group.Extended {
			if i, ok := byID[s.DataID.ID]; ok {
				s.Categories, s.Values = c.Data[i].Categories, c.Data[i].Values
				all = append(all, s)
			}
		}
	}
	writeSeries(w, all)
}

func writeSeries(w *mdw.Writer, all []series) {
	categories := make(points)
	indices := make(map[uint32]bool)
	for _, s := range all {
		for idx, value := range s.Categories {
			if previous := categories[idx]; previous != "" && value != "" && previous != value {
				// A scatter chart may have a different X axis for each series.
				// Keep the original pairs instead of assigning a wrong label.
				for _, s := range all {
					writeSeries(w, []series{s})
				}
				return
			}
			if value != "" {
				categories[idx] = value
			}
			indices[idx] = true
		}
		for idx := range s.Values {
			indices[idx] = true
		}
	}
	if len(indices) == 0 {
		return
	}
	order := slices.Sorted(maps.Keys(indices))
	w.TableRows(len(order)+1, len(all)+1, func(yield func([]string) bool) {
		row := make([]string, len(all)+1)
		row[0] = "Category"
		for i, s := range all {
			row[i+1] = mdw.EscapeCell(string(s.Name))
			if row[i+1] == "" {
				row[i+1] = "Series " + strconv.Itoa(i+1)
			}
		}
		if !yield(row) {
			return
		}
		for _, idx := range order {
			row[0] = mdw.EscapeCell(categories[idx])
			if len(categories) == 0 {
				row[0] = strconv.FormatUint(uint64(idx)+1, 10)
			}
			for i, s := range all {
				row[i+1] = mdw.EscapeCell(s.Values[idx])
			}
			if !yield(row) {
				return
			}
		}
	})
}
