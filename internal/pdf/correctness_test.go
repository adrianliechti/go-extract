package pdf

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/adrianliechti/go-extract/internal/pdf/content"
	"github.com/adrianliechti/go-extract/internal/pdf/reader"
)

const shiftedCipherText = `8VceZWZTReVW9VdZXReZdhZeYcVdaVTeeHVcZVd8EcVWVccVUHeT:iYZSZe-(,e2'WZ]V
;VScfRcj2&,*,*$ .'R CZdecfVehYZTYUVWZVdeYVcZXYedWY]UVcdW]X'eVcUVSeYVcVXZdecReRUR]]ed
TCBGC@ZUReVUdfSdZUZRcZVdZdWZ]VUYVcVhZeYafcdfReeVXf]ReZV0*S$.$ZZZ$6$&ViTVae
WceYVZdecfVedcVWVccVUe.'S&.'T&.'U&.'V&.'WSV]h(EfcdfReeYZdcVXf]ReZYV
cVXZdecReYVcVSjRXcVVdeWfcZdYRTajWRjdfTYZdecfVeWZ]VUYVcVhZeYeYVH:8
cVbfVde( .'S fRcRejWTVceRZZXReZTZWZT7V]]IV]VaYV8(RUHfeYhVdeVc7V]]IV]VaYV8
:iYZSZe.'TeYVaVcZUVUZX9VTVSVc-&,*$`

func qualityItem(page uint32, text string) TextItem {
	return TextItem{Page: page, Text: text, Type: ItemType{Kind: KindText}}
}

func TestAnalyzeTextQualityDetectsShiftedCipher(t *testing.T) {
	var items []TextItem
	for _, chunk := range strings.Fields(shiftedCipherText) {
		items = append(items, qualityItem(1, chunk))
	}
	_, _, pages, why := classify([]pageExtraction{
		{page: 1, items: items},
		{page: 2, items: []TextItem{qualityItem(2, "A clean second page should not be routed to OCR.")}},
	})
	if len(pages) != 1 || pages[0] != 1 || len(why) != 1 || why[0].Page != 1 {
		t.Fatalf("quality report = %#v, want only page 1", why)
	}
	if reasons := why[0].Reasons; len(reasons) != 1 || reasons[0] != OCRReasonSuspectedGarbledText {
		t.Fatalf("page 1 reasons = %v", reasons)
	}
}

func TestAnalyzeTextQualityDoesNotFlagCleanProse(t *testing.T) {
	prose := strings.Repeat("Certificate of Designations with respect to Series C Preferred Stock. ", 8)
	if hasEncodingIssues([]TextItem{qualityItem(1, prose)}) {
		t.Fatal("clean prose flagged")
	}
}

func TestGarbledFixturesAreRoutedToOCR(t *testing.T) {
	for _, name := range []string{"shifted_cipher_tounicode", "shinagawa_identity_h"} {
		t.Run(name, func(t *testing.T) {
			result, err := ProcessFile(
				t.Context(),
				filepath.Join("testdata", "fixtures", name+".pdf"),
				Options{Mode: ModeAnalyze},
			)
			if err != nil {
				t.Fatal(err)
			}
			if !result.HasEncodingIssues {
				t.Fatal("HasEncodingIssues is false")
			}
			if len(result.PagesNeedingOCR) != 1 || result.PagesNeedingOCR[0] != 1 {
				t.Fatalf("OCR pages = %v, want [1]", result.PagesNeedingOCR)
			}
			if len(result.OCRReasonsByPage) != 1 ||
				len(result.OCRReasonsByPage[0].Reasons) != 1 ||
				result.OCRReasonsByPage[0].Reasons[0] != OCRReasonSuspectedGarbledText {
				t.Fatalf("OCR reasons = %#v", result.OCRReasonsByPage)
			}
		})
	}
}

func TestClassifyKeepsFailedTextPageVisible(t *testing.T) {
	textPage := func(page uint32) pageExtraction {
		return pageExtraction{page: page, items: []TextItem{
			qualityItem(page, "one"), qualityItem(page, "two"), qualityItem(page, "three"),
		}}
	}
	pages := []pageExtraction{textPage(1), {page: 2, failed: true}, textPage(3)}

	typ, _, ocrPages, reasons := classify(pages)
	if typ != TypeTextBased {
		t.Fatalf("type = %v, want TextBased", typ)
	}
	if len(ocrPages) != 1 || ocrPages[0] != 2 {
		t.Fatalf("OCR pages = %v, want [2]", ocrPages)
	}
	if len(reasons) != 1 || len(reasons[0].Reasons) != 1 || reasons[0].Reasons[0] != OCRReasonNoText {
		t.Fatalf("OCR reasons = %#v", reasons)
	}
}

func TestInlineImageOperationMarksAndPositionsImage(t *testing.T) {
	e := extractor{page: 2, gs: graphicsState{ctm: matrix{20, 0, 0, 30, 5, 7}}}
	e.run(t.Context(), content.Operation{Operator: "INLINE_IMAGE"})
	if !e.out.hasImages || len(e.out.items) != 1 {
		t.Fatalf("inline image output = %#v", e.out)
	}
	item := e.out.items[0]
	if item.Type.Kind != KindImage || item.Page != 2 || item.X != 5 || item.Y != 7 || item.Width != 20 || item.Height != 30 {
		t.Fatalf("inline image item = %#v", item)
	}
}

func TestBeginTextPreservesRenderingMode(t *testing.T) {
	e := extractor{gs: graphicsState{text: textState{renderMode: 3}}}
	e.run(t.Context(), content.Operation{Operator: "BT"})
	if e.gs.text.renderMode != 3 {
		t.Fatalf("BT reset rendering mode to %d", e.gs.text.renderMode)
	}
}

func TestHorizontalScalingAffectsTextAdvance(t *testing.T) {
	f := &pageFont{widths: &fontWidths{
		widths: map[uint16]uint16{'A': 500}, unitsScale: 0.001,
	}}
	e := extractor{
		page:       1,
		fonts:      map[string]*pageFont{"F1": f},
		gs:         graphicsState{ctm: identity, text: textState{font: "F1", fontSize: 10, horizontalScale: 0.5}},
		textMatrix: identity,
		lineMatrix: identity,
		inText:     true,
	}
	e.showText([]byte("AA"))
	if got := e.textMatrix[4]; absF32(got-5) > 0.001 {
		t.Fatalf("advance = %v, want 5", got)
	}
	if got := e.out.items[0].Width; absF32(got-5) > 0.001 {
		t.Fatalf("item width = %v, want 5", got)
	}
}

func TestTJAdjustmentAdvancesWithoutResolvedFont(t *testing.T) {
	e := extractor{
		gs:         graphicsState{ctm: identity, text: textState{fontSize: 10, horizontalScale: 0.5}},
		textMatrix: identity,
		lineMatrix: identity,
		inText:     true,
	}
	e.showTextArray(content.Array{content.Integer(-200)})
	if got := e.textMatrix[4]; absF32(got-1) > 0.001 {
		t.Fatalf("advance = %v, want 1", got)
	}
}

func TestCoreFontMetricsFallback(t *testing.T) {
	fw := coreFontWidths("Courier")
	if fw == nil {
		t.Fatal("Courier core metrics unavailable")
	}
	if got := fw.stringWidth([]byte("AB"), 12, 0, 0); absF32(got-14.4) > 0.001 {
		t.Fatalf("Courier width = %v, want 14.4", got)
	}
}

func TestSimpleFontMetricsRejectInvalidValues(t *testing.T) {
	xref := &reader.File{}
	invalidRange := content.Dict{
		"FirstChar": content.Integer(-1), "LastChar": content.Integer(1),
		"Widths": content.Array{content.Integer(500), content.Integer(500), content.Integer(500)},
	}
	if got := parseSimpleWidths(xref, invalidRange); got != nil {
		t.Fatalf("invalid character range produced metrics: %#v", got)
	}

	invalidWidth := content.Dict{
		"FirstChar": content.Integer(65), "LastChar": content.Integer(65),
		"Widths": content.Array{content.Integer(-1)},
	}
	got := parseSimpleWidths(xref, invalidWidth)
	if got == nil || got.widthFor(65) != 0 {
		t.Fatalf("invalid width wrapped: %#v", got)
	}
}

func TestCIDDecodeRejectsMostlyUnmappedPartialCMap(t *testing.T) {
	f := &pageFont{
		cid: true,
		toUnicode: &cmap{
			spaces: []codespace{{low: 0, high: 0xFFFF, nbytes: 2}},
			text:   map[uint32]string{1: "A"},
		},
	}
	got := f.decode([]byte{0, 1, 0x81, 2, 0x81, 3})
	if got != "���" {
		t.Fatalf("decode = %q, want one replacement per CID", got)
	}
}

func TestFormXObjectExtractsTextWithMatrix(t *testing.T) {
	xref := &reader.File{}
	fontDict := content.Dict{
		"Type": content.Name("Font"), "Subtype": content.Name("Type1"), "BaseFont": content.Name("Helvetica"),
	}
	formResources := content.Dict{"Font": content.Dict{"F1": fontDict}}
	form := &content.Stream{
		Dict: content.Dict{
			"Type": content.Name("XObject"), "Subtype": content.Name("Form"),
			"Resources": formResources,
			"Matrix":    content.Array{content.Integer(1), content.Integer(0), content.Integer(0), content.Integer(1), content.Integer(100), content.Integer(200)},
		},
		Raw: []byte("BT /F1 12 Tf 1 0 0 1 10 20 Tm (Hello) Tj ET"),
	}
	resources := content.Dict{"XObject": content.Dict{"Fm1": form}}
	e := extractor{
		xref: xref, page: 1, resources: resources,
		xobjects: buildXObjects(xref, resources), fonts: map[string]*pageFont{},
		gs:         graphicsState{ctm: identity, lineWidth: 1, text: textState{fontSize: 12, horizontalScale: 1}},
		textMatrix: identity, lineMatrix: identity,
	}
	e.doXObject(t.Context(), "Fm1")

	if len(e.out.items) != 1 || e.out.items[0].Text != "Hello" {
		t.Fatalf("form items = %#v", e.out.items)
	}
	item := e.out.items[0]
	if absF32(item.X-110) > 0.001 || absF32(item.Y-220) > 0.001 {
		t.Fatalf("form text position = (%v,%v), want (110,220)", item.X, item.Y)
	}
}

func TestActualTextUsesSequenceStartAndOwnMCID(t *testing.T) {
	f := &pageFont{widths: &fontWidths{widths: map[uint16]uint16{'A': 500}, unitsScale: 0.001}}
	e := extractor{
		page: 1, fonts: map[string]*pageFont{"F1": f},
		gs:         graphicsState{ctm: identity, text: textState{font: "F1", fontSize: 10, horizontalScale: 1}},
		textMatrix: matrix{1, 0, 0, 1, 10, 20}, lineMatrix: identity, inText: true,
	}
	e.beginMarkedContent(content.Operation{Operator: "BDC", Operands: []content.Object{
		content.Name("Span"), content.Dict{"MCID": content.Integer(7), "ActualText": content.String("replacement")},
	}})
	e.showText([]byte("AA"))
	e.endMarkedContent()

	if len(e.out.items) != 1 {
		t.Fatalf("ActualText items = %#v", e.out.items)
	}
	item := e.out.items[0]
	if item.X != 10 || item.Y != 20 || item.Width != 10 || item.MCID == nil || *item.MCID != 7 {
		t.Fatalf("ActualText item = %#v", item)
	}
}

func TestMarkTextDecorations(t *testing.T) {
	items := []TextItem{{
		Text: "underlined", X: 100, Y: 500, Width: 60, FontSize: 10, Page: 1,
		Type: ItemType{Kind: KindText},
	}}
	lines := []Line{{X1: 100, Y1: 498, X2: 160, Y2: 498, StrokeWidth: 1, Page: 1}}
	markTextDecorations(items, nil, lines, 1)
	if !items[0].IsUnderline || items[0].IsStrikeout {
		t.Fatalf("decoration flags = underline:%v strike:%v", items[0].IsUnderline, items[0].IsStrikeout)
	}
}

func TestMarkdownGroupsCodeLinesIntoFence(t *testing.T) {
	lines := []TextLine{
		{Page: 1, Y: 30, Items: []TextItem{{Text: "Heading", FontSize: 20, IsBold: true, Type: ItemType{Kind: KindText}}}},
		{Page: 1, Y: 20, Items: []TextItem{{Text: "print('hello')", FontSize: 10, Type: ItemType{Kind: KindText}}}},
		{Page: 1, Y: 10, Items: []TextItem{{Text: "print('world')", FontSize: 10, Type: ItemType{Kind: KindText}}}},
	}
	stats := calculateFontStats(lines)
	want := "# Heading\n\n```\nprint('hello')\nprint('world')\n```\n"
	if got := toMarkdown(lines, stats, DefaultMarkdownOptions()); got != want {
		t.Fatalf("markdown:\n%q\nwant:\n%q", got, want)
	}
}

func TestImageOnlyPageAmidTextStillNeedsOCR(t *testing.T) {
	text := []TextItem{qualityItem(1, "one"), qualityItem(1, "two"), qualityItem(1, "three")}
	typ, _, pages, reasons := classify([]pageExtraction{
		{page: 1, items: text}, {page: 2, hasImages: true}, {page: 3, items: text},
	})
	if typ != TypeTextBased || len(pages) != 1 || pages[0] != 2 || len(reasons) != 1 || reasons[0].Reasons[0] != OCRReasonScanned {
		t.Fatalf("type %v, OCR pages %v, reasons %v", typ, pages, reasons)
	}
}

func TestActualTextEncodingAndJoiners(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"\xfe\xff\xd8\x3d\xde\x00", "😀"},
		{"\xef\xbb\xbfZürich", "Zürich"},
		{"\x80 item", "• item"},
		{`a\b`, `a\b`},
	} {
		if got := decodeTextString([]byte(tc.in)); got != tc.want {
			t.Errorf("decodeTextString(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	text := "👩‍💻 می\u200cروم"
	if got := expandLigatures(text); got != text {
		t.Errorf("joiners removed from %q: %q", text, got)
	}
}

func TestMarkdownPreservesLiteralCodeAndHeading(t *testing.T) {
	lines := []TextLine{
		{Items: []TextItem{{Text: "2.5 * Price", FontSize: 20, IsBold: true}}},
		{Items: []TextItem{{Text: "n := price * 2", FontSize: 10, IsItalic: true}}},
		{Items: []TextItem{{Text: "```", FontSize: 10, baseFont: "Courier"}}},
		{Items: []TextItem{{Text: "See", FontSize: 10, Width: 15}, {Text: "n", FontSize: 10, X: 20, baseFont: "Courier"}, {Text: "above.", X: 35, FontSize: 10}}},
		{Items: []TextItem{{Text: "● Label", FontSize: 10, IsBold: true}}},
	}
	want := "# 2.5 * Price\n\n````\nn := price * 2\n```\n````\n\nSee n above.\n\n- **Label**\n"
	if got := toMarkdown(lines, fontStats{bodySize: 10}, DefaultMarkdownOptions()); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestTextArrayPositionsIncludeLeadingAdjustments(t *testing.T) {
	e := extractor{
		fonts:      map[string]*pageFont{"F": {widths: coreFontWidths("Courier")}},
		gs:         graphicsState{ctm: identity, text: textState{font: "F", fontSize: 10, horizontalScale: 1}},
		textMatrix: identity,
	}
	e.showTextArray(content.Array{
		content.Integer(-800), content.String("A"), content.Integer(-300), content.String("B"),
		content.Integer(-1200), content.Integer(-500), content.String("C"),
	})
	got := e.out.items
	if len(got) != 2 || got[0].Text != "A B" || got[1].Text != "C" || absF32(got[0].X-8) > 0.001 || absF32(got[0].Width-15) > 0.001 || absF32(got[1].X-40) > 0.001 || absF32(e.textMatrix[4]-46) > 0.001 {
		t.Fatalf("TJ items: %+v; final x: %v", got, e.textMatrix[4])
	}
}

func BenchmarkPDFTextArray(b *testing.B) {
	e := extractor{
		fonts: map[string]*pageFont{"F": {widths: coreFontWidths("Courier")}},
		gs:    graphicsState{ctm: identity, text: textState{font: "F", fontSize: 10, horizontalScale: 1}},
	}
	arr := make(content.Array, 0, 8192)
	for range 4096 {
		arr = append(arr, content.String("A"), content.Integer(-10))
	}
	b.ReportAllocs()
	for b.Loop() {
		e.out.items = e.out.items[:0]
		e.textMatrix = identity
		e.showTextArray(arr)
	}
}

func TestTextArrayRetainsUnmappedGlyphAdvance(t *testing.T) {
	f := &pageFont{
		cid:       true,
		widths:    &fontWidths{isCID: true, defaultWidth: 500, unitsScale: 0.001},
		toUnicode: &cmap{spaces: []codespace{{low: 0, high: 0xffff, nbytes: 2}}, text: map[uint32]string{2: "B"}},
	}
	e := extractor{
		fonts:      map[string]*pageFont{"F": f},
		gs:         graphicsState{ctm: identity, text: textState{font: "F", fontSize: 10, horizontalScale: 1}},
		textMatrix: identity,
	}
	e.showTextArray(content.Array{content.Integer(-200), content.String{0, 1}, content.Integer(-20), content.String{0, 2}})
	got := e.out.items
	if len(got) != 1 || got[0].Text != "B" || absF32(got[0].X-2) > 0.001 || absF32(got[0].Width-10.2) > 0.001 {
		t.Fatalf("missing glyph shifted text: %+v", got)
	}
}
