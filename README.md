# go-extract

Extract Markdown, metadata and attachments locally in Go. The same API handles
a file, a byte slice, or a tree of documents such as an email containing a ZIP
of spreadsheets. Extraction runs in memory by default, including in WebAssembly.

Requires Go 1.26 or later. The library and its tests import only the standard
library, [golang.org/x/net](https://pkg.go.dev/golang.org/x/net/html) for HTML
and charset detection, and [golang.org/x/text](https://pkg.go.dev/golang.org/x/text)
for encodings and Unicode normalization.

## Quick start

```sh
go get github.com/adrianliechti/go-extract
```

```go
package main

import (
	"context"
	"fmt"
	"log"

	"github.com/adrianliechti/go-extract"
)

func main() {
	doc, err := extract.File(context.Background(), "message.eml", extract.Options{})
	if err != nil {
		log.Fatal(err)
	}

	fmt.Print(doc.Markdown)
	for _, a := range doc.Attachments {
		if a.Error != "" {
			log.Printf("%s failed to extract (%s)", a.Name, a.Error)
		} else if a.Document != nil {
			fmt.Printf("%s -> %s\n", a.Name, a.Document.Format)
		}
	}
}
```

Use `extract.Bytes(ctx, data, opts)` for self-identifying data. For plain
text, Markdown, CSV, TSV or ambiguous fragments, pass a filename or media type.
A dispatcher can be reused across calls.

```go
dispatcher := extract.New(extract.Options{MaxDepth: 4})
doc, err := dispatcher.Extract(ctx, extract.Input{
	Name:      "sales.csv",
	MediaType: "text/csv; charset=utf-8",
	Data:      []byte("City;Sales\nZürich;120\nBasel;95\n"),
})
```

## Formats

| Input | What the extractor returns |
| --- | --- |
| PDF | Text in reading order, headings, lists, code, visible form values, ruled and aligned tables, and page diagnostics |
| Word (`.docx`, `.docm`, `.dotx`, `.dotm`) | Styled text, numbering, footnotes and endnotes, equations, links, tables, charts and images |
| Excel (`.xlsx`, `.xlsm`, `.xltx`, `.xltm`) | Named sheets, formatted values, dates, times, durations, charts and drawings |
| PowerPoint (`.pptx`, `.pptm`, `.ppsx`, `.ppsm`, `.potx`, `.potm`) | Slide titles, text, grouped shapes, tables, charts, images and optional speaker notes |
| OpenDocument (`.odt`, `.ods`, `.odp`) | Paragraphs, lists, notes, tables, sheets, slides, local images, charts and formulas |
| HTML and XHTML | Visible text, links, images, code, lists, block quotes, tables, MathML and title metadata |
| EPUB | Local chapters in reading order, book metadata and referenced images |
| CSV and TSV | A Markdown table with `row_count` and `column_count` metadata |
| Rich Text Format (`.rtf`) | Text, Unicode escapes and tables |
| Email (`.eml`, `.msg`) | Message headers, body, inline media, ordinary attachments and nested messages |
| ZIP, TAR and GZIP | An entry listing and one attachment per regular file, including nested archives |
| Text and Markdown | UTF-8 text with original line endings. UTF-16 byte order marks and declared charsets are supported. |

### PDF

```go
doc, err := extract.File(ctx, "report.pdf", extract.Options{
	PDF: extract.PDFOptions{Pages: []uint32{1, 3}, UseEmbeddedOCR: true},
})
if err == nil {
	fmt.Println(doc.Metadata["pages_with_tables"])
	fmt.Println(doc.Metadata["pages_using_embedded_ocr"])
	fmt.Println(doc.Metadata["pages_needing_ocr"])
}
```

Pages are one-based. An empty selection processes all pages. `page_count`
always describes the document. `pdf_type` and `confidence` describe the
selection. When applicable, `pages_with_tables`, `pages_with_columns` and
`pages_needing_ocr` contain comma-separated page numbers. Poorly decoded text
can also set `has_encoding_issues` to `true`.

`PDFModeFull` is the default. `PDFModeAnalyze` and `PDFModeDetectOnly` return
metadata with empty Markdown. Supply a known password through `PDFOptions.Password`
for password-protected PDFs. Use `errors.Is(err, extract.ErrEncrypted)` to
identify a rejected password or unsupported document protection.

Layout is inferred from positioned text and drawing operations. Simple tables
use Markdown. Merged and nested cells use HTML. An unreadable page can yield
partial text and an OCR flag while other pages remain usable.

By default the reader skips invisible text. Set `PDF.UseEmbeddedOCR` to try
an existing invisible text layer on likely scans with little or no visible
text. `pages_using_embedded_ocr` lists the pages where that layer added text.
The stored text can contain recognition errors or differ from the image.
Scans without a text layer still need an external OCR tool.

### HTML and email

```go
doc, err := extract.Extract(ctx, extract.Input{
	MediaType: "text/html; charset=utf-8",
	Data:      []byte(`<main><h1>Report</h1><p><a href="details">Details</a></p></main>`),
}, extract.Options{
	HTML: extract.HTMLOptions{
		BaseURL:         "https://example.org/reports/",
		MainContentOnly: true,
	},
})
```

The default includes the visible body. `MainContentOnly` prefers a main
landmark, a single article, or a unique `articleBody`. It removes navigation,
footers and sidebars from the selected section. Without a suitable section the
full body is retained. The title is available as `Metadata["title"]` and
becomes an H1 unless the output already starts with one.

`BaseURL` overrides the document's `<base>` for relative links and images.
HTML extraction reads the supplied markup locally. It skips scripts, styles,
templates and explicitly hidden content. It does not execute JavaScript, load
stylesheets or fetch linked resources. Email prefers an HTML body by default.
Set `Message.PreferPlainText` to select a plain-text alternative.

### Office and tabular data

Office Open XML supports Strict and Transitional packages. By default hidden
content and speaker notes are omitted. Set `OOXML.IncludeHidden` or
`ODF.IncludeHidden` to include hidden content, and `SlideNotes` in the
corresponding options to include speaker notes. `SkipImages` omits image
attachments and references. Office macros are never run. Charts and
spreadsheets use saved values. The library does not recalculate formulas or
support legacy binary `.doc`, `.xls` and `.ppt` files.

CSV recognizes commas, semicolons, tabs, pipes, quoted multiline fields
and an Excel `sep=` directive. TSV always uses tabs. The first row is treated
as the header unless the media type specifies `header=absent`.

### Attachments and limits

Recursive extraction is on by default. `Attachment.Document` holds an extracted
child. Unsupported attachments retain their raw `Data`. A child conversion
failure is recorded in `Attachment.Error` without losing the rest of the
document. `DisableRecursion` leaves attachments unprocessed.
`DiscardAttachmentData` drops their raw bytes after processing.

| Limit | Default |
| --- | ---: |
| `MaxDepth` | 8 |
| `MaxDocuments`, including the root | 1,000 |
| `MaxAttachmentBytes` for recursive extraction | 128 MiB |
| Archive entries | 4,096 |
| Inflated bytes per entry | 128 MiB |
| Total inflated bytes per archive | 256 MiB |

`ArchiveOptions` applies to general archives, EPUB and OpenDocument.
`OOXMLOptions` has independent archive limits. The shared Markdown writer
bounds generated output at 64 MiB, including expanded spreadsheet grids.
Check failures with `errors.Is(err, extract.ErrResourceLimit)`. EPUB skips
remote chapters and rejects protected chapters. Treat output from untrusted
documents as untrusted Markdown and sanitize any HTML before rendering it.

For custom formats, supply `extract.Extractor` implementations in
`Options.Extractors`. They run before the built-ins.

## Testing and examples

```sh
go test ./...
go test -race ./...
go test -run '^$' -bench 'Benchmark(Extract|ZIPDocuments|Text)$' -benchmem .
go test -run '^$' -bench '^Benchmark(MergeText|PDFTextArray)$' -benchmem ./internal/pdf
```

`task check` also checks formatting, runs `go vet` and verifies the committed
PDF fixtures. The normal suite works offline once the Go modules are cached.
Use `task --dir examples/wasm serve` to try the [browser example](examples/wasm)
at <http://localhost:8080>.

The optional source-repository checks exercise tracked Office documents and
selected content, formatting and image assertions.

```sh
GO_EXTRACT_DOCLING=/path/to/docling \
GO_EXTRACT_OOXML_VIEWER=/path/to/office-open-xml-viewer \
go test ./internal/ooxml -run TestSourceRepository -count=1
```

Use `task corpus-xberg` followed by `task test-corpus -- -v` for the
cross-format sweep. For full table scoring, run `task corpus-synthetic-tables`
and `go test ./internal/pdf -run TestSyntheticTableCorpus -count=1 -v`.
See the [corpus guide](internal/pdf/testdata/external/README.md) for pins,
tooling, optional downloads and comparison rules.
