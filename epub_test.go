package extract_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/adrianliechti/go-extract"
)

func buildBook(t testing.TB, manifest, spine string, files ...mailAttachment) []byte {
	t.Helper()
	const container = `<container xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
		<rootfiles><rootfile full-path="OPS/book.opf"/></rootfiles></container>`
	const start = `<package xmlns="http://www.idpf.org/2007/opf" xmlns:dc="http://purl.org/dc/elements/1.1/" version="3.0">
		<metadata><dc:title>A Book</dc:title><dc:creator>Writer</dc:creator><dc:language>en</dc:language></metadata>`
	return buildZIP(t, append([]mailAttachment{
		{name: "mimetype", data: []byte("application/epub+zip")},
		{name: "META-INF/container.xml", data: []byte(container)},
		{name: "OPS/book.opf", data: []byte(start + "<manifest>" + manifest + "</manifest><spine>" + spine + "</spine></package>")},
	}, files...))
}

func TestEPUBSpineAndImages(t *testing.T) {
	book := buildBook(t, `<item id="b" href="second.svg" media-type="image/svg+xml"/>
		<item id="remote" href="https://example.org/book" media-type="text/html"/>
		<item id="bad" href="%2e%2e/%2e%2e/extra.html" media-type="text/html"/>
		<item id="a" href="text/one%20page.xhtml" media-type="application/xhtml+xml"/>
		<item id="fig" href="image%201.png" media-type="image/png"/>
		<item id="extra" href="../extra.html" media-type="text/html"/>`,
		`<itemref idref="a"/><itemref idref="b"/><itemref idref="remote"/><itemref idref="bad"/><itemref idref="extra" linear="no"/>`,
		mailAttachment{name: "OPS/second.svg", data: []byte(`<svg xmlns="http://www.w3.org/2000/svg"><text>Second</text><script>hidden</script></svg>`)},
		mailAttachment{name: "OPS/text/one page.xhtml", data: []byte(`<?xml version="1.0" encoding="windows-1252"?><html><head><title>Repeated</title></head>
			<body><p>First, Caf` + "\xe9" + ` <a href="#foot">note</a> <a href="../second.svg">next</a></p>
			<img alt="fig" src="../image%201.png"><img src="../image%201.png"><img src="../second.svg"></body></html>`)},
		mailAttachment{name: "OPS/image 1.png", data: []byte("image")},
		mailAttachment{name: "extra.html", data: []byte("hidden")})
	doc, err := extract.Bytes(t.Context(), book, extract.Options{DisableRecursion: true})
	if err != nil {
		t.Fatal(err)
	}
	if doc.Format != extract.FormatEPUB || doc.Metadata["chapter_count"] != "2" || doc.Metadata["skipped_chapters"] != "2" ||
		doc.Metadata["title"] != "A Book" || doc.Metadata["author"] != "Writer" || doc.Metadata["language"] != "en" {
		t.Fatalf("format = %s, metadata = %v", doc.Format, doc.Metadata)
	}
	if !strings.HasPrefix(doc.Markdown, "# A Book\n\nFirst, Café [note](#foot) [next](OPS/second.svg)") ||
		!strings.Contains(doc.Markdown, "![fig](OPS/image%201.png)") || !strings.HasSuffix(doc.Markdown, "Second\n") ||
		strings.Contains(doc.Markdown, "hidden") || strings.Contains(doc.Markdown, "Repeated") {
		t.Fatalf("reading order or content: %q", doc.Markdown)
	}
	if len(doc.Attachments) != 2 || doc.Attachments[0].Name != "OPS/image 1.png" || !doc.Attachments[0].Inline || string(doc.Attachments[0].Data) != "image" {
		t.Fatalf("images = %#v", doc.Attachments)
	}
	if _, err := extract.Bytes(t.Context(), book, extract.Options{Archive: extract.ArchiveOptions{MaxEntries: 1}}); !errors.Is(err, extract.ErrResourceLimit) {
		t.Errorf("entry limit: %v", err)
	}
}

func TestEPUBProtectedPartsAndDepth(t *testing.T) {
	book := func(protected, chapter string) []byte {
		t.Helper()
		return buildBook(t, `<item id="x" href="page.xhtml" media-type="application/xhtml+xml"/>`, `<itemref idref="x"/>`,
			mailAttachment{name: "OPS/page.xhtml", data: []byte(chapter)},
			mailAttachment{name: "META-INF/encryption.xml", data: []byte(`<encryption><EncryptedData><CipherData><CipherReference URI="` + protected + `"/></CipherData></EncryptedData></encryption>`)})
	}
	if _, err := extract.Bytes(t.Context(), book("OPS/%70age.xhtml", "test"), extract.Options{}); !errors.Is(err, extract.ErrEncrypted) {
		t.Errorf("protected chapter: %v", err)
	}
	doc, err := extract.Bytes(t.Context(), book("OPS/font.ttf", "<p>Yes</p>"), extract.Options{})
	if err != nil || !strings.Contains(doc.Markdown, "Yes") {
		t.Errorf("protected font blocked unprotected chapter: %#v, %v", doc, err)
	}
	if _, err := extract.Bytes(t.Context(), book("OPS/font.ttf", strings.Repeat("<div>", 1000)), extract.Options{}); !errors.Is(err, extract.ErrResourceLimit) {
		t.Errorf("excessive depth: %v", err)
	}
}
