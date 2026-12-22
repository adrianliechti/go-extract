package pdf

import (
	"context"
	"strings"

	"github.com/adrianliechti/go-extract/internal/mdw"
	"github.com/adrianliechti/go-extract/internal/model"
	"github.com/adrianliechti/go-extract/internal/pdf/content"
)

// Widget annotations can carry the only copy of a filled form value.
// Only inspect data. Actions and appearance streams are never executed.
func (e *extractor) addFields(ctx context.Context, page content.Dict) error {
	xref := e.xref
	annotations := xref.Array(page["Annots"])
	if len(annotations) > 1<<16 {
		return model.ErrResourceLimit
	}
	// Multiple widgets and choice options can reference the same strings.
	// Bound both repeated decoding and the search for nearby labels.
	budget := 16 << 20
	for _, ref := range annotations {
		if err := ctx.Err(); err != nil {
			return err
		}
		w := xref.Dict(ref)
		if nameOf(xref, w["Subtype"]) != "Widget" {
			continue
		}
		flags, _ := intOf(xref, w["F"])
		if flags&(1|2|32) != 0 { // Invisible, Hidden, NoView
			continue
		}
		box := xref.Rectangle(w["Rect"])
		if box == nil || box[0] == box[2] || box[1] == box[3] {
			continue
		}
		label, value := e.fieldValue(w, &budget)
		if value != "" {
			budget -= len(e.out.items)
		}
		if budget < 0 {
			return model.ErrResourceLimit
		}
		if value == "" {
			continue
		}
		e.placeField(*box, label, value)
	}
	return xref.Err()
}

// ISO 32000-2 §12.7. A widget may share its field dictionary or refer
// to a parent with inherited type, flags and value.
func (e *extractor) fieldValue(w content.Dict, budget *int) (string, string) {
	xref := e.xref
	var kind, flags, label, value content.Object
	for depth, d := 0, w; d != nil; depth, d = depth+1, xref.Dict(d["Parent"]) {
		if depth >= 32 {
			return "", ""
		}
		if kind == nil {
			kind = d["FT"]
		}
		if flags == nil {
			flags = d["Ff"]
		}
		if value == nil {
			value = d["V"]
		}
		if label == nil {
			label = d["TU"]
			if label == nil {
				label = d["T"]
			}
		}
	}
	text := func(o content.Object) string {
		s, _ := xref.Resolve(o).(content.String)
		*budget -= len(s) + 1
		if *budget < 0 {
			return ""
		}
		return mdw.FlattenSpace(decodeTextString(s))
	}
	ff, _ := intOf(xref, flags)
	switch nameOf(xref, kind) {
	case "Tx":
		if ff&(1<<13) == 0 { // Password
			return text(label), text(value)
		}
	case "Ch":
		if selected := xref.Array(value); selected != nil {
			var choices []string
			for _, v := range selected {
				if *budget < 0 {
					break
				}
				if s := text(v); s != "" {
					choices = append(choices, s)
				}
			}
			return text(label), strings.Join(choices, ", ")
		}
		return text(label), text(value)
	case "Btn":
		state := nameOf(xref, w["AS"])
		if state == "" {
			state = nameOf(xref, value)
		}
		if ff&(1<<16) == 0 && state != "Off" { // Exclude push buttons.
			*budget -= len(state)
			return text(label), mdw.FlattenSpace(state)
		}
	}
	return "", ""
}

func (e *extractor) placeField(box [4]float32, label, value string) {
	x1, x2 := min(box[0], box[2]), max(box[0], box[2])
	y1, y2 := min(box[1], box[3]), max(box[1], box[3])
	size := min(float32(12), y2-y1)
	y := y1 + (y2-y1-size)/2
	// Use the nearby label's baseline. A flattened form may still
	// contain the old widget, so check for already printed values.
	for i := range e.out.items {
		item := &e.out.items[i]
		if item.Y < y1-2 || item.Y > y2+2 || item.X > x2 || item.X+item.Width < x1-8*size {
			continue
		}
		s := trimSpace(item.Text)
		if s == value || strings.HasSuffix(s, ": "+value) {
			return
		}
		if item.X < x1 && (strings.HasSuffix(s, ":") || strings.EqualFold(s, label)) {
			y, size, label = item.Y, item.FontSize, ""
		}
	}
	if label != "" {
		value = strings.TrimSuffix(label, ":") + ": " + value
	}
	e.out.items = append(e.out.items, TextItem{
		X: x1, Y: y, Width: x2 - x1, Height: size, FontSize: size, Page: e.page,
		Text: value, Type: ItemType{Kind: KindFormField},
	})
}
