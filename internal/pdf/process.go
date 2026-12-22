package pdf

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math/bits"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/adrianliechti/go-extract/internal/model"
	"github.com/adrianliechti/go-extract/internal/pdf/content"
	"github.com/adrianliechti/go-extract/internal/pdf/reader"
)

// ProcessFile reads a PDF from disk and processes it according to opts.
func ProcessFile(ctx context.Context, path string, opts Options) (*Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Process(ctx, data, opts)
}

// Process processes a PDF held in memory.
func Process(ctx context.Context, data []byte, opts Options) (*Result, error) {
	start := time.Now()

	doc, err := load(ctx, data, opts.Password)
	if err != nil {
		return nil, err
	}

	res := &Result{
		PageCount: uint32(len(doc.xref.Pages)),
		Title:     doc.title(),
	}

	pages, err := doc.extract(ctx, opts.Pages, opts.UseEmbeddedOCR)
	if err != nil {
		return nil, err
	}
	for _, page := range pages {
		if page.usedEmbeddedOCR {
			res.PagesUsingEmbeddedOCR = append(res.PagesUsingEmbeddedOCR, page.page)
		}
	}

	res.Type, res.Confidence, res.PagesNeedingOCR, res.OCRReasonsByPage = classify(pages)
	var lines []TextLine
	res.Layout, lines, err = analyseLayout(ctx, pages, opts.Mode)
	if err != nil {
		return nil, err
	}
	for _, page := range res.OCRReasonsByPage {
		if slices.Contains(page.Reasons, OCRReasonSuspectedGarbledText) {
			res.HasEncodingIssues = true
			break
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if opts.Mode != ModeFull {
		res.ProcessingTime = time.Since(start)
		return res, nil
	}

	res.Markdown = toMarkdown(lines, calculateFontStats(lines), DefaultMarkdownOptions())
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	res.ProcessingTime = time.Since(start)
	return res, nil
}

// extract runs the content stream of every selected page. pages holds 1-indexed
// page numbers; an empty slice means the whole document.
func (d *document) extract(ctx context.Context, pages []uint32, useEmbeddedOCR bool) ([]pageExtraction, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	selected := map[uint32]bool{}
	for _, p := range pages {
		selected[p] = true
	}

	out := make([]pageExtraction, 0, len(d.xref.Pages))
	for n := 1; n <= len(d.xref.Pages); n++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(selected) > 0 && !selected[uint32(n)] {
			continue
		}
		// A page that fails to parse should not sink the whole document:
		// real-world PDFs routinely carry one corrupt page among good ones.
		pe, err := d.extractPage(ctx, n, false)
		if useEmbeddedOCR && err == nil && pe.hasInvisibleText && likelyScan(pe, &d.xref.Pages[n-1]) {
			// Reuse the decoded stream and font cache. Keep the visible
			// result if an optional text layer adds nothing or is damaged.
			layer, layerErr := d.extractPage(ctx, n, true)
			if errors.Is(layerErr, model.ErrResourceLimit) {
				return nil, layerErr
			}
			if layerErr == nil && countTextItems(layer) > countTextItems(pe) {
				pe = layer
				pe.usedEmbeddedOCR = true
			}
		}
		// Cancellation must abort extraction, not turn a page into an OCR fallback.
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if d.xref.Err() != nil {
			return nil, d.xref.Err()
		}
		if errors.Is(err, model.ErrResourceLimit) {
			return nil, err
		}
		if err != nil {
			pe.failed = true
		}
		out = append(out, pe)
	}
	return out, nil
}

// Scan producers often store only strips of ink on a white background.
// Estimate their coverage on an 8 by 8 grid so overlapping images and
// repeated logos count once, without having to decode any image data.
func likelyScan(p pageExtraction, attrs *reader.Page) bool {
	visible := countTextItems(p)
	if !p.hasImages || p.failed || visible >= minTextItemsPerPage {
		return false
	}
	box := attrs.CropBox
	if box == nil {
		box = attrs.MediaBox
	}
	if box == nil {
		return false
	}
	w, h := box[2]-box[0], box[3]-box[1]
	if w <= 0 || h <= 0 {
		return false
	}
	// A short letter can occupy only the top quarter of an otherwise
	// blank page. Require more coverage if the page also has printed text.
	required := 16
	if visible > 0 {
		required = 32
	}
	var covered uint64
	for _, it := range p.items {
		if it.Type.Kind != KindImage || it.Width <= 0 || it.Height <= 0 {
			continue
		}
		var columns uint64
		for x := range 8 {
			if it.X < w*float32(x+1)/8 && it.X+it.Width > w*float32(x)/8 {
				columns |= 1 << x
			}
		}
		for y := range 8 {
			if it.Y < h*float32(y+1)/8 && it.Y+it.Height > h*float32(y)/8 {
				covered |= columns << (8 * y)
			}
		}
		if bits.OnesCount64(covered) >= required {
			return true
		}
	}
	return false
}

// document wraps a loaded PDF.
type document struct {
	xref  *reader.File
	fonts map[content.Ref]*pageFont
}

// load opens the document without consulting system font or configuration files.
func load(ctx context.Context, data []byte, password string) (*document, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !looksLikePDF(data) {
		return nil, ErrNotAPDF
	}

	xref, err := reader.Open(ctx, data, password)
	if err != nil {
		return nil, err
	}
	return &document{xref: xref, fonts: make(map[content.Ref]*pageFont)}, nil
}

// looksLikePDF checks for the %PDF- header. Some generators emit leading
// whitespace or a byte-order mark, so the header is searched for near the
// start rather than required at offset zero.
func looksLikePDF(data []byte) bool {
	head := data[:min(1024, len(data))]
	before, _, ok := bytes.Cut(head, []byte("%PDF-"))
	if !ok {
		return false
	}
	if len(bytes.TrimSpace(bytes.TrimPrefix(before, []byte("\xef\xbb\xbf")))) == 0 {
		return true
	}
	// A stored archive entry may contain a complete PDF near byte zero.
	// Accept textual printer preambles only with additional PDF structure.
	return bytes.IndexByte(before, 0) < 0 && bytes.Contains(data, []byte("endobj")) && bytes.Contains(data, []byte("xref"))
}

// title returns the document title from the Info dictionary, if present.
func (d *document) title() string {
	title, _ := d.xref.Resolve(d.xref.Info["Title"]).(content.String)
	return strings.TrimSpace(decodeTextString(title))
}

// ProcessReader processes a PDF read from r.
func ProcessReader(ctx context.Context, r io.Reader, opts Options) (*Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	return Process(ctx, data, opts)
}
