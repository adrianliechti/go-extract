package ooxml_test

import (
	"strings"
	"testing"

	"github.com/adrianliechti/go-extract/internal/ooxml"
)

func TestWordNotesUseStoryRelationshipsAndKeepInlineOrder(t *testing.T) {
	body := `<w:p><w:r><w:t>One</w:t><w:footnoteReference w:id="1"/><w:t> two</w:t><w:endnoteReference w:id="1"/><w:t> three</w:t></w:r></w:p>
	<w:p><w:r><w:t>Again</w:t><w:footnoteReference w:id="1"/><w:footnoteReference w:id="99"/></w:r></w:p>`
	doc := convertDocxBody(t, body,
		testPackagePart{name: "word/_rels/document.xml.rels", text: `<Relationships><Relationship Id="n" Type="http://purl.oclc.org/ooxml/officeDocument/relationships/footnotes" Target="notes/page.xml"/></Relationships>`},
		testPackagePart{name: "word/notes/page.xml", text: `<w:footnotes xmlns:w="urn:w" xmlns:r="urn:r">
		<w:footnote w:id="0" w:type="separator"><w:p><w:r><w:t>separator</w:t></w:r></w:p></w:footnote>
		<w:footnote w:id="1"><w:p><w:hyperlink r:id="url"><w:r><w:t>source</w:t></w:r></w:hyperlink></w:p>
		<w:p><w:r><w:t>second paragraph</w:t><w:footnoteReference w:id="1"/></w:r></w:p></w:footnote>
		<w:footnote w:id="2"><w:p><w:r><w:t>unused</w:t></w:r></w:p></w:footnote></w:footnotes>`},
		testPackagePart{name: "word/notes/_rels/page.xml.rels", text: `<Relationships><Relationship Id="url" Type="` + officeRelsNS + `/hyperlink" Target="https://example.org/page" TargetMode="External"/></Relationships>`},
		testPackagePart{name: "word/endnotes.xml", text: `<w:endnotes xmlns:w="urn:w"><w:endnote w:id="1"><w:p><w:r><w:t> End note</w:t></w:r></w:p></w:endnote></w:endnotes>`},
	)
	const want = "One[^1] two[^endnote-1] three\n\nAgain[^1]\n\n[^1]: [source](https://example.org/page)\n    \n    second paragraph\n\n[^endnote-1]: End note\n"
	if doc.Markdown != want {
		t.Fatalf("Markdown = %q, want %q", doc.Markdown, want)
	}
}

func TestWordVisibleRunsAndNumbering(t *testing.T) {
	data := buildOOXML(t, []testPackagePart{
		{name: "[Content_Types].xml", text: basicContentTypes()},
		{name: "_rels/.rels", text: rootDocumentRels("word/document.xml")},
		{name: "word/document.xml", text: `<w:document xmlns:w="urn:w"><w:body>
		<w:del><w:p><w:r><w:t>removed</w:t></w:r></w:p></w:del>
		<w:p><w:r><w:t>10</w:t></w:r><w:r><w:rPr><w:vertAlign w:val="superscript"/></w:rPr><w:t>3</w:t></w:r>
		<w:r><w:rPr><w:rStyle w:val="hidden"/></w:rPr><w:t>concealed</w:t><w:txbxContent><w:p><w:r><w:t>box</w:t></w:r></w:p></w:txbxContent></w:r>
		<w:r><w:rPr><w:rStyle w:val="hidden"/><w:vanish w:val="off"/></w:rPr><w:t> 👩‍💻 H</w:t></w:r>
		<w:r><w:rPr><w:vertAlign w:val="subscript"/></w:rPr><w:t>2</w:t></w:r><w:r><w:t>O</w:t></w:r></w:p>
		<w:p><w:pPr><w:numPr><w:numId w:val="1"/></w:numPr></w:pPr><w:r><w:t>Item</w:t></w:r></w:p>
		</w:body></w:document>`},
		{name: "word/styles.xml", text: `<w:styles xmlns:w="urn:w"><w:style w:type="character" w:styleId="hidden"><w:rPr><w:vanish/></w:rPr></w:style></w:styles>`},
		{name: "word/numbering.xml", text: `<w:numbering xmlns:w="urn:w"><w:abstractNum w:abstractNumId="2"><w:lvl w:ilvl="0"><w:numFmt w:val="decimal"/><w:rPr><w:vanish/></w:rPr></w:lvl></w:abstractNum><w:num w:numId="1"><w:abstractNumId w:val="2"/></w:num></w:numbering>`},
	})
	doc, err := ooxml.Convert(data, ooxml.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if want := "10<sup>3</sup> 👩‍💻 H<sub>2</sub>O\n\nItem\n"; doc.Markdown != want {
		t.Fatalf("visible = %q, want %q", doc.Markdown, want)
	}
	doc, err = ooxml.Convert(data, ooxml.Options{IncludeHidden: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(doc.Markdown, "concealed") || !strings.Contains(doc.Markdown, "box") || !strings.Contains(doc.Markdown, "1. Item") || strings.Contains(doc.Markdown, "removed") {
		t.Fatalf("all = %q", doc.Markdown)
	}
}

func TestCachedChartSeriesPreserveSparseIndices(t *testing.T) {
	const data = `<c:chartSpace xmlns:c="urn:c" xmlns:a="urn:a"><c:chart>
	<c:title><c:tx><c:rich><a:p><a:r><a:t>Net </a:t></a:r><a:r><a:t>results</a:t></a:r></a:p></c:rich></c:tx></c:title>
	<c:plotArea><c:barChart><c:ser><c:tx><c:strRef><c:f>Sheet1!A1</c:f><c:strCache><c:pt idx="0"><c:v>North</c:v></c:pt></c:strCache></c:strRef></c:tx>
	<c:cat><c:strLit><c:ptCount val="4000000000"/><c:pt idx="4000000000"><c:v>Q2</c:v></c:pt><c:pt idx="0"><c:v>Q1|west</c:v></c:pt></c:strLit></c:cat>
	<c:val><c:numRef><c:numCache><c:pt idx="0"><c:v>9</c:v></c:pt></c:numCache></c:numRef></c:val></c:ser>
	<c:ser><c:tx><c:v>South</c:v></c:tx><c:val><c:numLit><c:pt idx="4000000000"><c:v>12</c:v></c:pt></c:numLit></c:val></c:ser>
	</c:barChart></c:plotArea></c:chart></c:chartSpace>`
	const rels = `<Relationships><Relationship Id="a" Type="` + officeRelsNS + `/chart" Target="/data/chart.xml"/><Relationship Id="b" Type="` + officeRelsNS + `/chart" TargetMode="External" Target="/data/chart.xml"/><Relationship Id="c" Type="` + officeRelsNS + `/image" Target="/data/chart.xml"/></Relationships>`
	const refs = `<c:chart xmlns:c="urn:c" r:id="a"/><c:chart xmlns:c="urn:c" r:id="b"/><c:chart xmlns:c="urn:c" r:id="c"/><c:chart xmlns:c="urn:c" r:id="d"/>`
	const want = "**Net results**\n\n| Category | North | South |\n| --- | --- | --- |\n| Q1\\|west | 9 |  |\n| Q2 |  | 12 |\n"
	file := testPackagePart{name: "data/chart.xml", text: data}
	word := convertDocxBody(t, `<w:p><w:r><w:drawing xmlns:r="urn:r">`+refs+`</w:drawing></w:r></w:p>`, file, testPackagePart{name: "word/_rels/document.xml.rels", text: rels})
	if word.Markdown != want {
		t.Fatalf("word chart: %q", word.Markdown)
	}
	slides := upstreamSlide(t, `<p:graphicFrame><c:chart xmlns:c="urn:c" r:id="a"/></p:graphicFrame><p:graphicFrame><p:cNvPr hidden="1"/><c:chart xmlns:c="urn:c" r:id="a"/></p:graphicFrame>`, file, testPackagePart{name: "ppt/slides/_rels/slide1.xml.rels", text: rels})
	if slides.Markdown != "## Slide 1\n\n"+want {
		t.Fatalf("slide chart: %q", slides.Markdown)
	}
}

func TestWordChartExtensionUsesAuthoredLevels(t *testing.T) {
	doc := convertDocxBody(t, `<w:p><w:r><w:drawing><cx:chart xmlns:cx="urn:cx" xmlns:r="urn:r" r:id="ext"/></w:drawing></w:r></w:p>`,
		testPackagePart{name: "word/_rels/document.xml.rels", text: `<Relationships><Relationship Id="ext" Type="http://schemas.microsoft.com/office/2014/relationships/chartEx" Target="chart.xml"/></Relationships>`},
		testPackagePart{name: "word/chart.xml", text: `<chartSpace><chartData><data id="15"><strDim><lvl><pt idx="0">April</pt></lvl><lvl><pt idx="0">Q2</pt></lvl></strDim><numDim><lvl><pt idx="0">811</pt></lvl></numDim></data></chartData><chart><plotArea><plotAreaRegion><series><tx><txData><v>Area</v></txData></tx><dataId val="15"/></series></plotAreaRegion></plotArea></chart></chartSpace>`})
	if !strings.Contains(doc.Markdown, "| Category | Area |") || !strings.Contains(doc.Markdown, "| Q2 / April | 811 |") {
		t.Fatal(doc.Markdown)
	}
}

func TestWorksheetVisibilityFormulaAndFarRightCells(t *testing.T) {
	parts := upstreamWorkbook(`<worksheet><cols><col min="16382" max="16382" hidden="1"/></cols><sheetData>
	<row r="2"><c r="XFA2" t="inlineStr"><is><t>Amount</t></is></c><c r="XFB2" t="str"><v>Private</v></c><c r="XFC2" t="str"><v>Tax</v></c><c r="XFD2" t="str"><v>Total</v></c></row>
	<row r="3" hidden="true"><c r="XFA3" t="str"><v>Hidden row</v></c></row>
	<row r="4"><c r="XFA4"><f>2+2</f><v>4</v></c><c r="XFB4"><v>331</v></c><c r="XFC4"><v>2</v></c><c r="XFD4"><f>SUM(XFA4,XFC4)</f></c></row>
	<row r="5"><c r="XFA5" t="str"><v>Notes</v></c><c r="XFC5" t="str"><v>Stale</v></c></row>
	</sheetData><mergeCells><mergeCell ref="XFA5:XFC5"/></mergeCells></worksheet>`)
	data := buildOOXML(t, parts)
	doc, err := ooxml.Convert(data, ooxml.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"| Amount | Tax | Total |", "| 4 | 2 | =SUM(XFA4,XFC4) |", "| Notes |  |  |"} {
		if !strings.Contains(doc.Markdown, want) {
			t.Fatalf("missing %q in %s", want, doc.Markdown)
		}
	}
	if strings.Contains(doc.Markdown, "Hidden row") || strings.Contains(doc.Markdown, "Stale") || strings.Contains(doc.Markdown, "331") {
		t.Fatal(doc.Markdown)
	}
	doc, err = ooxml.Convert(data, ooxml.Options{IncludeHidden: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Private", "Hidden row", "331"} {
		if !strings.Contains(doc.Markdown, want) {
			t.Fatalf("missing %q in %s", want, doc.Markdown)
		}
	}
}

func TestWorksheetTextShapesAndFieldsWithoutImages(t *testing.T) {
	parts := upstreamWorkbook(`<worksheet xmlns:r="urn:r"><drawing r:id="d"/></worksheet>`,
		testPackagePart{name: "xl/worksheets/_rels/sheet1.xml.rels", text: `<Relationships><Relationship Id="d" Type="` + officeRelsNS + `/drawing" Target="../drawings/d.xml"/></Relationships>`},
		testPackagePart{name: "xl/drawings/d.xml", text: `<wsDr xmlns:r="urn:r"><sp><cNvPr name="label"/><txBody><p><r><t>A </t></r><fld><t>field</t></fld><br/><r><rPr><hlinkClick r:id="url"/></rPr><t>Web</t></r></p><p><r><t>**literal**</t></r></p></txBody></sp><sp><cNvPr hidden="true"/><txBody><p><r><t>hidden</t></r></p></txBody></sp><grpSp><nvGrpSpPr><cNvPr hidden="1"/></nvGrpSpPr><grpSp><sp><txBody><p><r><t>hidden group</t></r></p></txBody></sp></grpSp></grpSp></wsDr>`},
		testPackagePart{name: "xl/drawings/_rels/d.xml.rels", text: `<Relationships><Relationship Id="url" Type="` + officeRelsNS + `/hyperlink" TargetMode="External" Target="https://example.org/"/></Relationships>`})
	doc, err := ooxml.Convert(buildOOXML(t, parts), ooxml.Options{SkipImages: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(doc.Markdown, "A field [Web](https://example.org/)\n\n\\*\\*literal\\*\\*") || strings.Contains(doc.Markdown, "hidden") {
		t.Fatal(doc.Markdown)
	}
	doc, err = ooxml.Convert(buildOOXML(t, parts), ooxml.Options{IncludeHidden: true, SkipImages: true})
	if err != nil || !strings.Contains(doc.Markdown, "hidden group") {
		t.Fatalf("hidden group: %#v, %v", doc, err)
	}
}

func TestWorksheetChartLabelsAndData(t *testing.T) {
	const chart = `<chartSpace><chart><title><tx><v>Annual sales</v></tx></title><plotArea>
	<barChart><ser><tx><v>North</v></tx><cat><strLit><pt idx="0"><v>2025</v></pt></strLit></cat>
	<val><numLit><pt idx="0"><v>73</v></pt></numLit></val></ser></barChart>
	<catAx><title><tx><rich><p><r><t>Year</t></r></p></rich></tx></title></catAx>
	<valAx><title><tx><v>Units</v></tx></title></valAx>
	</plotArea></chart></chartSpace>`
	for _, tc := range []struct {
		name, rows string
		cache      bool
	}{
		{"empty", "", true},
		{"styled", `<row><c s="1"/></row>`, true},
		{"populated", `<row><c><v>73</v></c></row>`, false},
		{"hidden", `<row hidden="1"><c><v>73</v></c></row>`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parts := upstreamWorkbook(`<worksheet xmlns:r="`+officeRelsNS+`"><sheetData>`+tc.rows+`</sheetData><drawing r:id="d"/></worksheet>`,
				testPackagePart{name: "xl/worksheets/_rels/sheet1.xml.rels", text: `<Relationships><Relationship Id="d" Type="` + officeRelsNS + `/drawing" Target="../drawings/d.xml"/></Relationships>`},
				testPackagePart{name: "xl/drawings/d.xml", text: `<wsDr xmlns:r="` + officeRelsNS + `"><graphicFrame><chart r:id="c"/></graphicFrame></wsDr>`},
				testPackagePart{name: "xl/drawings/_rels/d.xml.rels", text: `<Relationships><Relationship Id="c" Type="` + officeRelsNS + `/chart" Target="../charts/c.xml"/></Relationships>`},
				testPackagePart{name: "xl/charts/c.xml", text: chart})
			doc, err := ooxml.Convert(buildOOXML(t, parts), ooxml.Options{})
			if err != nil {
				t.Fatal(err)
			}
			md := doc.Markdown
			if !strings.Contains(md, "**Annual sales**\n\nYear\n\nUnits") || strings.Contains(md, "| 2025 | 73 |") != tc.cache || (tc.name == "hidden" && strings.Contains(md, "73")) {
				t.Fatal(md)
			}
		})
	}
}
