package extract_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/adrianliechti/go-extract"
)

const odfStart = `<office:document-content
 xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0"
 xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0"
 xmlns:style="urn:oasis:names:tc:opendocument:xmlns:style:1.0"
 xmlns:fo="urn:oasis:names:tc:opendocument:xmlns:xsl-fo-compatible:1.0"
 xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0"
 xmlns:draw="urn:oasis:names:tc:opendocument:xmlns:drawing:1.0"
 xmlns:presentation="urn:oasis:names:tc:opendocument:xmlns:presentation:1.0"
 xmlns:xlink="http://www.w3.org/1999/xlink">
 <office:automatic-styles>
 <style:style style:name="Bold"><style:text-properties fo:font-weight="bold"/></style:style>
 <text:list-style style:name="Ordered"><text:list-level-style-number text:level="1"/></text:list-style>
 </office:automatic-styles><office:body>`

const odfEnd = `</office:body></office:document-content>`

func buildODF(t testing.TB, kind, xml string, extra ...mailAttachment) []byte {
	t.Helper()
	return buildZIP(t, append([]mailAttachment{
		{name: "mimetype", data: []byte("application/vnd.oasis.opendocument." + kind)},
		{name: "meta.xml", data: []byte(`<office:document-meta xmlns:dc="http://purl.org/dc/elements/1.1/"><office:meta><dc:title> Test Report </dc:title></office:meta></office:document-meta>`)},
		{name: "content.xml", data: []byte(odfStart + "<office:" + kind + ">" + xml + "</office:" + kind + ">" + odfEnd)},
	}, extra...))
}

func TestOpenDocumentNotes(t *testing.T) {
	data := buildODF(t, "text", `
		<text:p>First<text:note text:note-class="footnote"><text:note-citation>1</text:note-citation>
		<text:note-body><text:p>Line one</text:p><text:p>Line two</text:p></text:note-body></text:note> and last<text:note text:note-class="endnote">
		<text:note-citation>i</text:note-citation><text:note-body><text:p>See <text:span text:style-name="Bold">appendix</text:span></text:p></text:note-body></text:note>.</text:p>
		<text:p>Another<text:note><text:note-citation>1</text:note-citation>
		<text:note-body><text:p>New page</text:p></text:note-body></text:note>.</text:p>`)
	doc, err := extract.Bytes(t.Context(), data, extract.Options{})
	if err != nil {
		t.Fatal(err)
	}
	want := "First[^1] and last[^endnote-1]\\.\n\nAnother[^2]\\.\n\n[^1]: Line one\n    \n    Line two\n\n[^endnote-1]: See **appendix**\n\n[^2]: New page\n"
	if doc.Markdown != want {
		t.Fatalf("got %q, want %q", doc.Markdown, want)
	}
}

func TestOpenDocumentText(t *testing.T) {
	data := buildODF(t, "text", `
		<text:h text:outline-level="2">Review</text:h>
		<text:p>A <text:span text:style-name="Bold">bold</text:span> note<text:s text:c="2"/>here<text:line-break/>
		<text:a xlink:href="https://example.com/a b">Details</text:a></text:p>
		<text:list text:style-name="Ordered"><text:list-item><text:p>First</text:p>
		<text:list><text:list-item><text:p>Nested</text:p></text:list-item></text:list></text:list-item>
		<text:list-item><text:p>Second</text:p></text:list-item></text:list>
		<text:tracked-changes><text:p>Removed</text:p></text:tracked-changes>
		<text:p><text:a xlink:href="javascript:bad">safe label</text:a></text:p>
		<text:p><draw:frame><draw:image xlink:href="./Pictures/my%20file.png"/></draw:frame></text:p>
		<text:p><draw:image xlink:href="https://example.com/remote.png"/><draw:image xlink:href="Pictures/my%20file.png"/></text:p>`,
		mailAttachment{name: "Pictures/my file.png", data: []byte("pixels")})
	doc, err := extract.Bytes(t.Context(), data, extract.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if doc.Format != extract.FormatODT || doc.Metadata["title"] != "Test Report" || len(doc.Attachments) != 1 ||
		!doc.Attachments[0].Inline || string(doc.Attachments[0].Data) != "pixels" {
		t.Fatalf("document = %#v", doc)
	}
	for _, want := range []string{"## Review", "A **bold** note  here", "[Details](https://example.com/a%20b)",
		"1. First\n    - Nested\n2. Second", "safe label", "![my file.png](Pictures/my%20file.png)"} {
		if !strings.Contains(doc.Markdown, want) {
			t.Errorf("missing %q in %q", want, doc.Markdown)
		}
	}
	for _, bad := range []string{"javascript", "Removed", "remote.png"} {
		if strings.Contains(doc.Markdown, bad) {
			t.Errorf("unexpected %q in %q", bad, doc.Markdown)
		}
	}
	doc, err = extract.Bytes(t.Context(), data, extract.Options{ODF: extract.ODFOptions{SkipImages: true}})
	if err != nil || len(doc.Attachments) > 0 || strings.Contains(doc.Markdown, "![") {
		t.Fatalf("skip images = %#v, %v", doc, err)
	}
}

func TestOpenDocumentSpreadsheet(t *testing.T) {
	data := buildODF(t, "spreadsheet", `<table:table table:name="Orders">
		<table:table-column/><table:table-column table:visibility="collapse"/>
		<table:table-row><table:table-cell><text:p>Item</text:p></table:table-cell>
		<table:table-cell office:string-value="hidden"/><table:table-cell office:string-value="Amount"/>
		<table:table-cell office:string-value="Copy"/></table:table-row>
		<table:table-row table:number-rows-repeated="2"><table:table-cell><text:p>A | B</text:p></table:table-cell>
		<table:covered-table-cell/><table:table-cell table:number-columns-repeated="2" office:value="12.5"/>
		<table:table-cell table:number-columns-repeated="16380"/></table:table-row>
		<table:table-row table:visibility="filter"><table:table-cell office:string-value="filtered"/></table:table-row>
		<table:table-row table:number-rows-repeated="1048570"><table:table-cell table:number-columns-repeated="16384"/></table:table-row>
		</table:table><table:table table:name="Private" table:display="false"/>`)
	doc, err := extract.Bytes(t.Context(), data, extract.Options{})
	if err != nil {
		t.Fatal(err)
	}
	const want = "## Orders\n\n| Item | Amount | Copy |\n| --- | --- | --- |\n" +
		"| A \\| B | 12.5 | 12.5 |\n| A \\| B | 12.5 | 12.5 |\n"
	if doc.Format != extract.FormatODS || doc.Metadata["sheet_names"] != "Orders" || doc.Markdown != want {
		t.Fatalf("document = %#v, want %q", doc, want)
	}
	doc, err = extract.Bytes(t.Context(), data, extract.Options{ODF: extract.ODFOptions{IncludeHidden: true}})
	if err != nil || doc.Metadata["sheet_names"] != "Orders,Private" || !strings.Contains(doc.Markdown, "hidden") || !strings.Contains(doc.Markdown, "filtered") {
		t.Errorf("include hidden = %#v, %v", doc, err)
	}
}

func TestOpenDocumentPresentationInsideZIP(t *testing.T) {
	chart := odfStart + `<office:chart><table:table><table:table-row>
		<table:table-cell office:string-value="Total"/><table:table-cell office:value="85"/>
		</table:table-row></table:table></office:chart>` + odfEnd
	data := buildODF(t, "presentation", `
		<draw:page><draw:frame presentation:class="title"><draw:text-box><text:p>Sales</text:p></draw:text-box></draw:frame>
		<draw:frame><draw:object xlink:href="./Object 1"/></draw:frame>
		<presentation:notes><text:p>Remind team</text:p></presentation:notes></draw:page>
		<draw:page presentation:visibility="hidden"><text:p>Draft</text:p></draw:page>`,
		mailAttachment{name: "Object 1/content.xml", data: []byte(chart)})
	outer := buildZIP(t, []mailAttachment{{name: "slides.odp", data: data}})
	doc, err := extract.Bytes(t.Context(), outer, extract.Options{})
	if err != nil {
		t.Fatal(err)
	}
	child := doc.Attachments[0].Document
	if child == nil || child.Format != extract.FormatODP || child.Metadata["slide_count"] != "1" ||
		!strings.Contains(child.Markdown, "## Sales\n\n| Total | 85 |") || strings.Contains(child.Markdown, "Draft") || strings.Contains(child.Markdown, "Remind") {
		t.Fatalf("child = %#v", child)
	}
	doc, err = extract.Bytes(t.Context(), data, extract.Options{ODF: extract.ODFOptions{SlideNotes: true, IncludeHidden: true}})
	if err != nil || doc.Metadata["slide_count"] != "2" || !strings.Contains(doc.Markdown, "Remind team") || !strings.Contains(doc.Markdown, "Draft") {
		t.Fatalf("include notes and hidden = %#v, %v", doc, err)
	}
}

func TestOpenDocumentLimitsAndMalformedInput(t *testing.T) {
	for _, body := range []string{
		`<text:p>A<text:s text:c="4294967295"/>B</text:p>`,
		`<table:table><table:table-row table:number-rows-repeated="100000000"><table:table-cell office:value="1"/></table:table-row></table:table>`,
		`<table:table><table:table-row><table:table-cell table:number-columns-repeated="4294967295" office:value="1"/></table:table-row></table:table>`,
		strings.Repeat("<text:section>", 150) + strings.Repeat("</text:section>", 150),
	} {
		doc, err := extract.Bytes(t.Context(), buildODF(t, "text", body), extract.Options{})
		if doc != nil || !errors.Is(err, extract.ErrResourceLimit) {
			t.Fatalf("excessive repetition or depth: %#v, %v", doc, err)
		}
	}
	if _, err := extract.Bytes(t.Context(), buildODF(t, "text", "<text:p>broken"), extract.Options{}); err == nil {
		t.Error("malformed content accepted")
	}
	if _, err := extract.Bytes(t.Context(), buildODF(t, "text", ""), extract.Options{Archive: extract.ArchiveOptions{MaxEntries: 1}}); !errors.Is(err, extract.ErrResourceLimit) {
		t.Errorf("archive resource limit: %v", err)
	}
}

func TestOpenDocumentFormulas(t *testing.T) {
	const formula = `<m:math xmlns:m="http://www.w3.org/1998/Math/MathML"><m:semantics>
		<m:msup><m:mi>x</m:mi><m:mn>2</m:mn></m:msup>
		<m:annotation encoding="StarMath 5.0">duplicate</m:annotation>
	</m:semantics></m:math>`
	const object = `<draw:frame><draw:object xlink:href="./Object%201"/></draw:frame>`
	data := buildODF(t, "text", "<text:p>Area is "+object+".</text:p><text:p>"+object+"</text:p>",
		mailAttachment{name: "Object 1/content.xml", data: []byte(formula)})
	doc, err := extract.Bytes(t.Context(), data, extract.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if want := "Area is $x^{2}$\\.\n\n$x^{2}$\n"; doc.Markdown != want {
		t.Errorf("formula = %q, want %q", doc.Markdown, want)
	}
}
