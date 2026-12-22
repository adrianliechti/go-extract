package pdf

import (
	"context"
	"strconv"
	"strings"

	"github.com/adrianliechti/go-extract/internal/model"
)

// Extractor adapts the PDF processor to the unified extraction interface.
type Extractor struct {
	Options Options
}

// NewExtractor returns a unified PDF extractor.
func NewExtractor(opts Options) *Extractor {
	return &Extractor{Options: opts}
}

// Supports reports whether input has a PDF header near its beginning.
func (e *Extractor) Supports(input model.Input) bool {
	return looksLikePDF(input.Data)
}

// Extract processes a PDF into a format-neutral document.
func (e *Extractor) Extract(ctx context.Context, input model.Input) (*model.Document, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	result, err := Process(ctx, input.Data, e.Options)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	metadata := map[string]string{
		"page_count": strconv.FormatUint(uint64(result.PageCount), 10),
		"pdf_type":   result.Type.String(),
		"confidence": strconv.FormatFloat(float64(result.Confidence), 'f', -1, 32),
	}
	if result.Title != "" {
		metadata["title"] = result.Title
	}
	if result.HasEncodingIssues {
		metadata["has_encoding_issues"] = "true"
	}
	setPages := func(key string, numbers []uint32) {
		if len(numbers) == 0 {
			return
		}
		pages := make([]string, len(numbers))
		for i, page := range numbers {
			pages[i] = strconv.FormatUint(uint64(page), 10)
		}
		metadata[key] = strings.Join(pages, ",")
	}
	setPages("pages_needing_ocr", result.PagesNeedingOCR)
	setPages("pages_using_embedded_ocr", result.PagesUsingEmbeddedOCR)
	setPages("pages_with_tables", result.Layout.PagesWithTables)
	setPages("pages_with_columns", result.Layout.PagesWithColumns)

	return &model.Document{
		Name:      input.Name,
		Format:    model.FormatPDF,
		MediaType: "application/pdf",
		Markdown:  result.Markdown,
		Metadata:  metadata,
	}, nil
}

var _ model.Extractor = (*Extractor)(nil)
