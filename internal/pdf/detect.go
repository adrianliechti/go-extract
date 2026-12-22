package pdf

import (
	"context"
	"sort"
)

// Detection thresholds, matching the reference implementation's defaults.
const (
	// minTextItemsPerPage is the item count above which a page counts as
	// carrying real text rather than a stray label on a scan.
	minTextItemsPerPage = 3
	// textPageRatioThreshold is the fraction of pages that must carry text for
	// a document to classify as text-based.
	textPageRatioThreshold = 0.6
)

// classify determines the document type, its confidence, and which pages
// should be routed to OCR.
func classify(pages []pageExtraction) (Type, float32, []uint32, []PageOCRReasons) {
	if len(pages) == 0 {
		return TypeScanned, 0.9, nil, nil
	}

	var pagesWithText, pagesWithImages, totalTextItems int
	for _, p := range pages {
		n := countTextItems(p)
		if n >= minTextItemsPerPage {
			pagesWithText++
		}
		if p.hasImages {
			pagesWithImages++
		}
		totalTextItems += n
	}

	textRatio := float32(pagesWithText) / float32(len(pages))

	var (
		pdfType    Type
		confidence float32
		needsOCR   bool
	)
	switch {
	case textRatio >= textPageRatioThreshold:
		pdfType, confidence, needsOCR = TypeTextBased, textRatio, false
	case pagesWithText == 0 && pagesWithImages > 0:
		needsOCR = true
		if totalTextItems == 0 {
			pdfType, confidence = TypeScanned, 0.95
		} else {
			pdfType, confidence = TypeImageBased, 0.8
		}
	case pagesWithText > 0 && pagesWithImages > 0:
		pdfType, confidence, needsOCR = TypeMixed, 0.7, true
	case totalTextItems == 0:
		pdfType, confidence, needsOCR = TypeScanned, 0.9, true
	default:
		pdfType, confidence, needsOCR = TypeTextBased, maxF32(textRatio, 0.5), false
	}

	var ocrPages []uint32
	var reasons []PageOCRReasons
	for _, p := range pages {
		page := p.page
		if page == 0 {
			continue
		}
		// Preserve individual image-only, corrupt or garbled pages even
		// when most of the document has an extractable text layer.
		var why []string
		if needsOCR || p.failed || p.hasImages && countTextItems(p) == 0 {
			why = ocrReasons(p)
		}
		if hasEncodingIssues(p.items) {
			why = append(why, OCRReasonSuspectedGarbledText)
		}
		if len(why) == 0 {
			continue
		}
		ocrPages = append(ocrPages, page)
		reasons = append(reasons, PageOCRReasons{Page: page, Reasons: why})
	}
	return pdfType, confidence, ocrPages, reasons
}

// ocrReasons lists why a page should be routed to OCR, or nothing if it need
// not be.
func ocrReasons(p pageExtraction) []string {
	var out []string
	text := countTextItems(p)
	if p.failed && text > 0 {
		out = append(out, OCRReasonCorruptPage)
	}

	switch {
	case text == 0:
		if p.hasImages {
			out = append(out, OCRReasonScanned)
		} else {
			out = append(out, OCRReasonNoText)
		}
	case text < minTextItemsPerPage && p.hasImages:
		out = append(out, OCRReasonScanned)
	}
	return out
}

// countTextItems counts the genuine text items on a page, excluding image
// placeholders.
func countTextItems(p pageExtraction) int {
	n := 0
	for _, it := range p.items {
		if it.Type.Kind == KindText || it.Type.Kind == KindFormField {
			n++
		}
	}
	return n
}

// analyseLayout reports pages carrying reconstructed tables or multiple text
// columns. Table-owned text is removed before looking for a page gutter so a
// wide table is not itself mistaken for a multi-column prose layout.
// In full mode, reuse those same tables to build the Markdown reading order.
func analyseLayout(ctx context.Context, pages []pageExtraction, mode Mode) (LayoutComplexity, []TextLine, error) {
	var lc LayoutComplexity
	var lines []TextLine
	for _, p := range pages {
		if err := ctx.Err(); err != nil {
			return LayoutComplexity{}, nil, err
		}
		page := p.page
		if page == 0 {
			continue
		}
		tables := detectPageTables(p.items, p.rects, p.lines, page)
		var claimed []bool
		if len(tables) > 0 {
			lc.PagesWithTables = append(lc.PagesWithTables, page)
			claimed = make([]bool, len(p.items))
			for _, table := range tables {
				for _, index := range table.itemIndices {
					claimed[index] = true
				}
			}
		}
		// Classification has finished using the original page order.
		// Compact in place so lines can share the existing page storage.
		remaining := p.items[:0]
		var other []TextItem
		for index, item := range p.items {
			if claimed != nil && claimed[index] {
				continue
			}
			if item.Type.Kind == KindText || item.Type.Kind == KindFormField {
				remaining = append(remaining, item)
			} else if mode == ModeFull {
				other = append(other, item)
			}
		}
		if _, ok := sparseVerticalGutter(remaining); ok {
			lc.PagesWithColumns = append(lc.PagesWithColumns, page)
		}
		if mode == ModeFull {
			lines = append(lines, layoutPageLines(append(remaining, other...), tables, DefaultAdaptiveThreshold)...)
		}
	}

	sort.Slice(lc.PagesWithTables, func(i, j int) bool { return lc.PagesWithTables[i] < lc.PagesWithTables[j] })
	sort.Slice(lc.PagesWithColumns, func(i, j int) bool { return lc.PagesWithColumns[i] < lc.PagesWithColumns[j] })
	lc.IsComplex = len(lc.PagesWithTables) > 0 || len(lc.PagesWithColumns) > 0
	return lc, lines, nil
}
