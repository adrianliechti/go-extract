package extract

import (
	"context"
	"errors"

	"github.com/adrianliechti/go-extract/internal/archive"
	"github.com/adrianliechti/go-extract/internal/epub"
	"github.com/adrianliechti/go-extract/internal/odf"
	"github.com/adrianliechti/go-extract/internal/ooxml"
	"github.com/adrianliechti/go-extract/internal/ooxml/opc"
)

// All ZIP-based formats share one central directory per input. Keep it
// local to Extract so the dispatcher never retains a caller's document.
type archiveExtractor struct {
	*archive.Extractor
	office       *ooxml.Extractor
	openDocument ODFOptions
}

func (e archiveExtractor) Extract(ctx context.Context, input Input) (*Document, error) {
	if !archive.HasZIPMagic(input.Data) {
		return e.Extractor.Extract(ctx, input)
	}
	// Start with the larger entry allowance. Each reader enforces its own
	// count and inflated sizes before reading any file contents.
	limit := max(archive.EntryLimit(e.Options.MaxEntries), archive.EntryLimit(e.office.Options.MaxArchiveEntries))
	z, err := archive.OpenZIP(input.Data, limit)
	if err != nil {
		return nil, err
	}
	var hasMediaType, hasOfficeTypes bool
	for _, f := range z.File {
		hasMediaType = hasMediaType || f.Name == "mimetype"
		hasOfficeTypes = hasOfficeTypes || opc.IsContentTypes(f.Name)
	}
	if hasOfficeTypes {
		doc, err := e.office.ExtractOpened(ctx, input, z)
		if !errors.Is(err, ErrUnsupportedFormat) {
			return doc, err
		}
	}
	if hasMediaType {
		pkg, err := archive.OpenPackage(z, e.Options)
		if errors.Is(err, ErrResourceLimit) {
			return nil, err
		}
		// Ordinary archives can contain a mimetype file, or even multiple
		// entries with the same name. Preserve normal ZIP handling for them.
		if err == nil {
			mime := pkg.MIMEType()
			if doc, err := odf.Extract(ctx, input, pkg, mime, e.openDocument); !errors.Is(err, ErrUnsupportedFormat) {
				return doc, err
			}
			if doc, err := epub.Extract(ctx, input, pkg, mime); !errors.Is(err, ErrUnsupportedFormat) {
				return doc, err
			}
		}
	}
	return e.Extractor.ExtractOpened(ctx, input, z)
}
