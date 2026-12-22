package pdf

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/adrianliechti/go-extract/internal/model"
	"github.com/adrianliechti/go-extract/internal/pdf/content"
	"github.com/adrianliechti/go-extract/internal/pdf/reader"
)

func pdfWithObjects(objects ...string) []byte {
	var b strings.Builder
	b.WriteString("%PDF-1.4\n")
	var offsets []int
	for i, obj := range objects {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, obj)
	}
	start := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, start)
	return []byte(b.String())
}

func TestPDFWidgetValues(t *testing.T) {
	data := pdfWithObjects(
		`<< /Type /Catalog /Pages 2 0 R >>`,
		`<< /Type /Pages /Kids [3 0 R] /Count 1 >>`,
		`<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R
/Resources << /Font << /Helvetica 30 0 R >> >>
/Annots [5 0 R 6 0 R 7 0 R 9 0 R 10 0 R 11 0 R 12 0 R 13 0 R] >>`,
		`<< >>
stream
BT /Helvetica 12 Tf 72 700 Td (Name:) Tj 0 -30 Td (City: Basel) Tj ET
endstream`,
		`<< /Subtype /Widget /Rect [140 680 400 700] /Parent 8 0 R >>`,
		`<< /Subtype /Widget /Rect [140 650 400 670] /FT /Tx /T (city) /V (Basel) >>`,
		`<< /Subtype /Widget /Rect [140 620 400 640] /FT /Ch /T (a1) /TU (Languages) /V [(DE) (FR)] >>`,
		`<< /FT /Tx /T (name) /V <FEFF0041006E006E0061> /Kids [5 0 R] >>`,
		`<< /Subtype /Widget /Rect [140 590 400 610] /FT /Btn /T (Checked) /AS /Yes >>`,
		`<< /Subtype /Widget /Rect [140 560 400 580] /F 2 /FT /Tx /T (hidden) /V (ignore) >>`,
		`<< /Subtype /Widget /Rect [140 530 400 550] /Parent 14 0 R /V (secret) >>`,
		`<< /Subtype /Widget /Rect [140 500 400 520] /FT /Tx /T (cycle) /V (loop) /Parent 12 0 R >>`,
		`<< /Subtype /Widget /Rect [140 470 400 490] /FT /Btn /T (Off) /AS /Off /V /Yes >>`,
		`<< /FT /Tx /T (password) /Ff 8192 >>`,
	)
	res, err := Process(t.Context(), data, Options{})
	if err != nil {
		t.Fatal(err)
	}
	want := "Name: Anna\n\nCity: Basel\n\nLanguages: DE, FR\n\nChecked: Yes\n"
	if res.Markdown != want || len(res.PagesNeedingOCR) > 0 {
		t.Fatalf("got %q, OCR %v, want %q", res.Markdown, res.PagesNeedingOCR, want)
	}
}

func TestPDFWidgetExpansionLimit(t *testing.T) {
	e := extractor{xref: &reader.File{}}
	choices := make(content.Array, 1000)
	value := content.String(strings.Repeat("A", 20<<10))
	for i := range choices {
		choices[i] = value
	}
	widget := content.Dict{
		"Subtype": content.Name("Widget"), "FT": content.Name("Ch"), "V": choices,
		"Rect": content.Array{content.Integer(10), content.Integer(10), content.Integer(70), content.Integer(50)},
	}
	if err := e.addFields(t.Context(), content.Dict{"Annots": content.Array{widget}}); !errors.Is(err, model.ErrResourceLimit) {
		t.Fatalf("got %v", err)
	}
}
