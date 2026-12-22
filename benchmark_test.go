package extract_test

import (
	"os"
	"strings"
	"testing"

	"github.com/adrianliechti/go-extract"
)

func BenchmarkExtract(b *testing.B) {
	const section = `<section><h2>Quarterly report</h2><p>Some <strong>important</strong> results for <a href="/summary">review</a>.</p>
	<table><tr><th>Item</th><th>Amount</th></tr><tr><td>Income</td><td>3200</td></tr><tr><td>Expense</td><td>1670</td></tr></table></section>`
	b.Run("HTML", func(b *testing.B) {
		input := extract.Input{Name: "report.html", Data: []byte("<main>" + strings.Repeat(section, 50) + "</main>")}
		benchmarkInput(b, input)
	})
	for _, c := range []struct{ name, path string }{
		{"PDFTable", "internal/pdf/testdata/external/synthetic-table-bench/edge_sparse_20x8_50pct.pdf"},
		{"PDFReport", "internal/pdf/testdata/fixtures/firecrawl_docs_tagged.pdf"},
	} {
		b.Run(c.name, func(b *testing.B) {
			data, err := os.ReadFile(c.path)
			if err != nil {
				b.Fatal(err)
			}
			benchmarkInput(b, extract.Input{Name: c.path, Data: data})
		})
	}
}

func benchmarkInput(b *testing.B, input extract.Input) {
	d := extract.New(extract.Options{})
	b.ReportAllocs()
	b.SetBytes(int64(len(input.Data)))
	for b.Loop() {
		doc, err := d.Extract(b.Context(), input)
		if err != nil || doc.Markdown == "" {
			b.Fatalf("extraction failed: %v", err)
		}
	}
}

// Short documents make package detection and ZIP setup costs visible.
func BenchmarkZIPDocuments(b *testing.B) {
	b.Run("DOCX", func(b *testing.B) {
		benchmarkInput(b, extract.Input{Data: buildDOCX(b, "Report")})
	})
	b.Run("ODT", func(b *testing.B) {
		benchmarkInput(b, extract.Input{Data: buildODF(b, "text", "<text:p>Report</text:p>")})
	})
	b.Run("EPUB", func(b *testing.B) {
		data := buildBook(b, `<item id="c" href="c.xhtml" media-type="application/xhtml+xml"/>`, `<itemref idref="c"/>`,
			mailAttachment{name: "OPS/c.xhtml", data: []byte("<h1>Report</h1>")})
		benchmarkInput(b, extract.Input{Data: data})
	})
}

func BenchmarkText(b *testing.B) {
	const paragraph = "One paragraph, several lines.\r\nTwo more sentences.\n"
	s := strings.Repeat(paragraph, 10000)
	b.Run("UTF8", func(b *testing.B) {
		benchmarkInput(b, extract.Input{Name: "article.md", Data: []byte(s)})
	})
	b.Run("UTF16", func(b *testing.B) {
		data := make([]byte, 2+len(s)*2)
		data[0], data[1] = 0xff, 0xfe
		for i := range len(s) {
			data[2+2*i] = s[i]
		}
		benchmarkInput(b, extract.Input{Name: "notes.txt", Data: data})
	})
}
