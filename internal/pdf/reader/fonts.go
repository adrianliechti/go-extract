package reader

import (
	"iter"

	"github.com/adrianliechti/go-extract/internal/pdf/content"
)

// FontDescriptor follows Type 0 fonts through to the descendant CIDFont.
func (f *File) FontDescriptor(font content.Dict) content.Dict {
	if d := f.Dict(font["FontDescriptor"]); d != nil {
		return d
	}
	for _, child := range f.Array(font["DescendantFonts"]) {
		if d := f.Dict(f.Dict(child)["FontDescriptor"]); d != nil {
			return d
		}
	}
	return nil
}

// FontPrograms yields the embedded programs associated with a font.
func (f *File) FontPrograms(font content.Dict) iter.Seq2[string, []byte] {
	return func(yield func(string, []byte) bool) {
		desc := f.FontDescriptor(font)
		for _, key := range []content.Name{"FontFile2", "FontFile3", "FontFile"} {
			if o := desc[key]; o != nil {
				if b, err := f.Stream(o); err == nil && len(b) > 0 && !yield(string(key), b) {
					return
				}
			}
		}
	}
}
