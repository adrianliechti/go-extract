package extract_test

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/adrianliechti/go-extract"
)

func TestDetectOverlappingTextFormats(t *testing.T) {
	const message = "Subject: Plans\r\nFrom: info@example.org\r\nContent-Type: text/html\r\n\r\n<p>Tomorrow</p>"
	d := extract.New(extract.Options{})
	for _, tc := range []struct {
		name, mediaType, content string
		format                   extract.Format
	}{
		{"guide.html", "", "<p>A PDF starts with %PDF-1.7</p>", extract.FormatHTML},
		{"readme.md", "text/plain", "Subject: plans\n\n<details><p>Examples</p></details>", extract.FormatMarkdown},
		{"", "text/markdown", "# Title\n\n<strong>Text</strong>", extract.FormatMarkdown},
		{"example.txt", "", message, extract.FormatText},
		{"", "text/plain", "<table><tr><td>literal text</td></tr></table>", extract.FormatText},
		{"example.txt", "text/html", "<p>Text</p>", extract.FormatHTML},
		{"example.htm", "text/plain", "Subject: plans\n\n<p>Body</p>", extract.FormatHTML},
		{"", "", "Title: plans\n\n<p>Body</p>", extract.FormatHTML},
		{"", "", message, extract.FormatEML},
		{"mail.eml", "text/plain", message, extract.FormatEML},
		{"", "message/rfc822", message, extract.FormatEML},
	} {
		t.Run(tc.name+"-"+tc.mediaType, func(t *testing.T) {
			t.Parallel()
			doc, err := d.Extract(t.Context(), extract.Input{
				Name: tc.name, MediaType: tc.mediaType, Data: []byte(tc.content),
			})
			if err != nil {
				t.Fatal(err)
			}
			if doc.Format != tc.format {
				t.Fatalf("got %q, want %q", doc.Format, tc.format)
			}
			switch tc.format {
			case extract.FormatMarkdown, extract.FormatText:
				if doc.Markdown != tc.content {
					t.Errorf("pass-through changed text to %q", doc.Markdown)
				}
			case extract.FormatEML:
				if doc.Metadata["subject"] != "Plans" || !strings.Contains(doc.Markdown, "Tomorrow") {
					t.Errorf("lost message metadata or body: %#v", doc)
				}
			}
		})
	}
}

func TestPDFLayoutMetadata(t *testing.T) {
	const path = "internal/pdf/testdata/external/pdfplumber/issue-1181.pdf"
	doc, err := extract.File(t.Context(), path, extract.Options{})
	if err != nil || doc.Metadata["pages_with_tables"] != "1,2" || !strings.Contains(doc.Markdown, "|") {
		t.Fatalf("full extraction = %#v, %v", doc, err)
	}
	doc, err = extract.File(t.Context(), path, extract.Options{PDF: extract.PDFOptions{
		Mode: extract.PDFModeAnalyze, Pages: []uint32{2},
	}})
	if err != nil || doc.Metadata["pages_with_tables"] != "2" || doc.Metadata["page_count"] != "2" || doc.Markdown != "" {
		t.Fatalf("analysis of page 2 = %#v, %v", doc, err)
	}
	doc, err = extract.File(t.Context(), "internal/pdf/testdata/fixtures/nexo-price-en.pdf", extract.Options{})
	if err != nil || doc.Metadata["pages_with_columns"] != "1" || doc.Metadata["pages_needing_ocr"] != "1" || doc.Metadata["has_encoding_issues"] != "true" {
		t.Fatalf("analysis of damaged text = %#v, %v", doc, err)
	}
}

type countingExtractor struct {
	calls map[string]int
}

func (e countingExtractor) Supports(input extract.Input) bool {
	e.calls[input.Name]++
	return true
}

func (e countingExtractor) Extract(_ context.Context, input extract.Input) (*extract.Document, error) {
	switch input.Name {
	case "root":
		return &extract.Document{Attachments: []extract.Attachment{
			{Name: "child", Data: []byte("ok")},
			{Name: "bad", Data: []byte("nil")},
		}}, nil
	case "bad":
		return nil, nil
	default:
		return &extract.Document{Markdown: string(input.Data)}, nil
	}
}

func TestDispatcherChecksEachInputOnce(t *testing.T) {
	e := countingExtractor{calls: make(map[string]int)}
	d := extract.New(extract.Options{Extractors: []extract.Extractor{e}})
	doc, err := d.Extract(t.Context(), extract.Input{Name: "root"})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"root", "child", "bad"} {
		if e.calls[name] != 1 {
			t.Errorf("Supports(%q) called %d times", name, e.calls[name])
		}
	}
	if child := doc.Attachments[0].Document; child == nil || child.Markdown != "ok" || doc.Attachments[1].Error == "" {
		t.Fatalf("unexpected children: %#v", doc.Attachments)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = d.File(ctx, "does-not-exist"); !errors.Is(err, context.Canceled) {
		t.Errorf("File error = %v, want cancellation before I/O", err)
	}
}

func TestStoredPDFRemainsInsideZIP(t *testing.T) {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	w, err := z.CreateHeader(&zip.FileHeader{Name: "nested.pdf", Method: zip.Store})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(buildPDF("Inside")); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	doc, err := extract.Bytes(t.Context(), buf.Bytes(), extract.Options{})
	if err != nil || doc.Format != extract.FormatZIP || len(doc.Attachments) != 1 {
		t.Fatalf("outer ZIP: %#v, %v", doc, err)
	}
	if child := doc.Attachments[0].Document; child == nil || child.Format != extract.FormatPDF || !strings.Contains(child.Markdown, "Inside") {
		t.Errorf("inner PDF: %#v", doc.Attachments[0])
	}
}

func TestProtectedPDFError(t *testing.T) {
	const file = "internal/pdf/reader/testdata/protected-r6.pdf"
	if _, err := extract.File(t.Context(), file, extract.Options{}); !errors.Is(err, extract.ErrEncrypted) {
		t.Errorf("missing password: %v", err)
	}
	doc, err := extract.File(t.Context(), file, extract.Options{PDF: extract.PDFOptions{Password: "reader"}})
	if err != nil || !strings.Contains(doc.Markdown, "Readable content") {
		t.Fatalf("unlocked PDF: %#v, %v", doc, err)
	}
}

func TestZIPDispatchUsesSelectedFormatsLimits(t *testing.T) {
	office := buildDOCX(t, "Report")
	open := buildODF(t, "text", "<text:p>Report</text:p>")
	book := buildBook(t, `<item id="c" href="c.xhtml" media-type="application/xhtml+xml"/>`, `<itemref idref="c"/>`,
		mailAttachment{name: "OPS/c.xhtml", data: []byte("<p>Report</p>")})
	plain := buildZIP(t, []mailAttachment{{name: "a.txt", data: []byte("a")}, {name: "b.txt", data: []byte("b")}})
	for _, tc := range []struct {
		format extract.Format
		data   []byte
	}{
		{extract.FormatDOCX, office}, {extract.FormatODT, open},
		{extract.FormatEPUB, book}, {extract.FormatZIP, plain},
	} {
		t.Run(string(tc.format), func(t *testing.T) {
			general := extract.Options{Archive: extract.ArchiveOptions{MaxEntries: 1}}
			officeOnly := extract.Options{OOXML: extract.OOXMLOptions{MaxArchiveEntries: 1}}
			strict, allowed := general, officeOnly
			if tc.format == extract.FormatDOCX {
				strict, allowed = officeOnly, general
			}
			if _, err := extract.Bytes(t.Context(), tc.data, strict); !errors.Is(err, extract.ErrResourceLimit) {
				t.Errorf("restricted package error = %v", err)
			}
			doc, err := extract.Bytes(t.Context(), tc.data, allowed)
			if err != nil || doc.Format != tc.format {
				t.Fatalf("document = %#v, err = %v", doc, err)
			}
		})
	}
}

func TestZIPDispatchDoesNotClaimUnrelatedPackage(t *testing.T) {
	data := buildZIP(t, []mailAttachment{
		{name: "[Content_Types].xml", data: []byte("<Types/>")},
		{name: "mimetype", data: []byte("application/example")},
		{name: "report.txt", data: []byte("One")},
		{name: "report.txt", data: []byte("Two")},
	})
	doc, err := extract.Bytes(t.Context(), data, extract.Options{})
	if err != nil || doc.Format != extract.FormatZIP || len(doc.Attachments) != 4 {
		t.Fatalf("doc = %#v, err = %v", doc, err)
	}
}

func TestPDFEmbeddedOCRMetadata(t *testing.T) {
	const scan = "internal/pdf/testdata/external/pymupdf4llm/test_sce_150_2.pdf"
	d := extract.New(extract.Options{PDF: extract.PDFOptions{UseEmbeddedOCR: true}})
	doc, err := d.File(t.Context(), scan)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(doc.Markdown, "HOLIDAY MOVIES") || doc.Metadata["pages_using_embedded_ocr"] != "1" || doc.Metadata["pages_with_tables"] != "1" || doc.Metadata["pages_needing_ocr"] != "" {
		t.Fatalf("got %v, %q", doc.Metadata, doc.Markdown)
	}
}
