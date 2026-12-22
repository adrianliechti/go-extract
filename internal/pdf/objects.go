package pdf

import (
	"github.com/adrianliechti/go-extract/internal/pdf/content"
	"github.com/adrianliechti/go-extract/internal/pdf/reader"
)

// Each dictionary entry can be stored inline or behind an indirect reference.
func nameOf(xref *reader.File, o content.Object) string {
	n, _ := xref.Resolve(o).(content.Name)
	return string(n)
}

func intOf(xref *reader.File, o content.Object) (int64, bool) {
	return content.Int(xref.Resolve(o))
}

func floatOf(xref *reader.File, o content.Object) (float32, bool) {
	v, ok := content.Float(xref.Resolve(o))
	return float32(v), ok
}

func boolOf(xref *reader.File, o content.Object) (bool, bool) {
	b, ok := xref.Resolve(o).(content.Bool)
	return bool(b), ok
}

// Optional fonts and form resources require an intact stream.
func streamBytesOf(xref *reader.File, o content.Object) []byte {
	if o == nil {
		return nil
	}
	data, err := xref.Stream(o)
	if err != nil {
		return nil
	}
	return data
}
