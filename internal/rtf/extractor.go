package rtf

import (
	"bytes"
	"context"
	"mime"
	"path/filepath"
	"strings"

	"github.com/adrianliechti/go-extract/internal/model"
)

// Extractor adapts RTF conversion to the unified extraction interface.
type Extractor struct {
	Options Options
}

// NewExtractor returns a unified RTF extractor.
func NewExtractor(opts Options) *Extractor {
	return &Extractor{Options: opts}
}

// Supports reports whether input has an RTF document header.
func (e *Extractor) Supports(input model.Input) bool {
	if Detect(input.Data) {
		return true
	}
	// Some exporters write a sequence of standalone paragraph and row
	// groups. Only accept these fragments with an explicit RTF hint.
	media, _, _ := mime.ParseMediaType(input.MediaType)
	if !strings.EqualFold(filepath.Ext(input.Name), ".rtf") && media != "text/rtf" && media != "application/rtf" {
		return false
	}
	head := bytes.TrimSpace(input.Data)
	return bytes.HasPrefix(head, []byte(`{\pard`)) || bytes.HasPrefix(head, []byte(`{\trowd`))
}

// Extract converts RTF into a format-neutral document.
func (e *Extractor) Extract(ctx context.Context, input model.Input) (*model.Document, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !e.Supports(input) {
		return nil, ErrNotRTF
	}
	doc, err := convert(input.Data, e.Options)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return &model.Document{
		Name:      input.Name,
		Format:    model.FormatRTF,
		MediaType: "application/rtf",
		Markdown:  doc.Markdown,
	}, nil
}

var _ model.Extractor = (*Extractor)(nil)
