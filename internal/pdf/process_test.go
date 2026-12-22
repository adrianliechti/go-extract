package pdf

import (
	"bytes"
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/adrianliechti/go-extract/internal/model"
)

func TestMissingPageKeepsSubsequentPageNumber(t *testing.T) {
	// The page tree has nine children, but the eighth object is missing.
	const file = "testdata/fixtures/2013-app2.pdf"
	missing, err := ProcessFile(t.Context(), file, Options{Pages: []uint32{8}})
	if err != nil {
		t.Fatal(err)
	}
	if missing.PageCount != 9 || missing.Markdown != "" || !slices.Equal(missing.PagesNeedingOCR, []uint32{8}) {
		t.Fatalf("page 8: count %d, OCR %v, text %.80q", missing.PageCount, missing.PagesNeedingOCR, missing.Markdown)
	}
	last, err := ProcessFile(t.Context(), file, Options{Pages: []uint32{9}})
	if err != nil {
		t.Fatal(err)
	}
	if last.PageCount != 9 || !strings.Contains(last.Markdown, "Quayle Dental") {
		t.Fatalf("page 9: count %d, text %.80q", last.PageCount, last.Markdown)
	}
}

func TestProcessingContextErrors(t *testing.T) {
	const path = "testdata/fixtures/encrypted-secret123.pdf"
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	opts := Options{Password: "secret123"}
	doc, err := load(t.Context(), data, opts.Password)
	if err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	expired, cancel := context.WithDeadline(t.Context(), time.Time{})
	defer cancel()

	for _, ctx := range []context.Context{canceled, expired} {
		t.Run(ctx.Err().Error(), func(t *testing.T) {
			for name, process := range map[string]func() error{
				"extractor": func() error {
					_, err := NewExtractor(opts).Extract(ctx, model.Input{Data: data})
					return err
				},
				"bytes": func() error {
					_, err := Process(ctx, data, opts)
					return err
				},
				"file": func() error {
					_, err := ProcessFile(ctx, path, opts)
					return err
				},
				"reader": func() error {
					r := bytes.NewReader(data)
					_, err := ProcessReader(ctx, r, opts)
					if r.Len() != len(data) {
						t.Error("canceled processing consumed input")
					}
					return err
				},
				"pages": func() error {
					pages, err := doc.extract(ctx, nil, false)
					if len(pages) != 0 {
						t.Error("canceled extraction returned pages for OCR")
					}
					return err
				},
				"page lookup": func() error {
					_, err := doc.extractPage(ctx, 1, false)
					return err
				},
			} {
				t.Run(name, func(t *testing.T) {
					if err := process(); !errors.Is(err, ctx.Err()) {
						t.Fatalf("error = %v, want %v", err, ctx.Err())
					}
				})
			}
		})
	}
}

func TestProcessReaderCancellationDuringRead(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r := &cancelingReader{Reader: bytes.NewReader([]byte("%PDF-1.7\n")), cancel: cancel}
	result, err := ProcessReader(ctx, r, Options{})
	if result != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("ProcessReader = (%v, %v), want (nil, context.Canceled)", result, err)
	}
}

type cancelingReader struct {
	*bytes.Reader
	cancel context.CancelFunc
}

func (r *cancelingReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	r.cancel()
	return n, err
}

func TestEmbeddedOCRIsLimitedToLikelyScans(t *testing.T) {
	const scan = "q 200 0 0 200 0 0 cm /Im Do Q\n"
	const logo = "q 20 0 0 20 10 10 cm /Im Do Q\n"
	const strips = "q 180 0 0 8 10 30 cm /Im Do Q\nq 180 0 0 8 10 80 cm /Im Do Q\n" +
		"q 180 0 0 8 10 130 cm /Im Do Q\nq 180 0 0 8 10 180 cm /Im Do Q\n"
	const visible = "BT /F1 10 Tf 20 180 Td (Ordinary page) Tj 0 -20 Td (Second) Tj 0 -20 Td (Third) Tj ET\n"
	const layer = "BT /F1 10 Tf 3 Tr 20 130 Td (Embedded text) Tj 0 -30 Td (More words) Tj 0 -30 Td (Final line) Tj ET\n"
	for _, tc := range []struct {
		name, body string
		use        bool
	}{
		{"page image", scan + layer, true},
		{"image strips", strips + layer, true},
		{"real scan", scan, false},
		{"logo", strings.Repeat(logo, 100) + layer, false},
		{"no image", layer, false},
		{"already readable", scan + visible + layer, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := pdfWithObjects(
				`<< /Type /Catalog /Pages 2 0 R >>`,
				`<< /Type /Pages /Kids [3 0 R] /Count 1 >>`,
				`<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R
				/Resources << /Font << /F1 << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> >>
				/XObject << /Im << /Subtype /Image >> >> >> >>`,
				"<< >>\nstream\n"+tc.body+"endstream",
			)
			for _, enabled := range []bool{false, true} {
				result, err := Process(t.Context(), data, Options{UseEmbeddedOCR: enabled})
				if err != nil {
					t.Fatal(err)
				}
				want := tc.use && enabled
				if strings.Contains(result.Markdown, "Embedded text") != want || (len(result.PagesUsingEmbeddedOCR) > 0) != want {
					t.Fatalf("enabled=%t, pages=%v, Markdown=%q", enabled, result.PagesUsingEmbeddedOCR, result.Markdown)
				}
				if strings.Contains(tc.body, visible) && !strings.Contains(result.Markdown, "Ordinary page") {
					t.Error("visible text lost")
				}
			}
		})
	}
}
