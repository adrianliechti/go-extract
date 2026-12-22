package ooxml

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"mime"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/adrianliechti/go-extract/internal/archive"
	"github.com/adrianliechti/go-extract/internal/model"
	"github.com/adrianliechti/go-extract/internal/ooxml/opc"
)

// Extractor adapts the OOXML converter to the unified extraction interface.
type Extractor struct {
	Options Options
}

// NewExtractor returns a unified DOCX, XLSX, and PPTX extractor.
func NewExtractor(opts Options) *Extractor {
	return &Extractor{Options: opts}
}

// Supports reports whether input is a supported Office Open XML package.
func (e *Extractor) Supports(input model.Input) bool {
	if !archive.HasZIPMagic(input.Data) {
		return false
	}
	_, err := detect(input.Data, e.Options.limits())
	if errors.Is(err, ErrResourceLimit) {
		// A limit can stop detection before the main part is known. Keep a
		// recognizable Office package from falling through as a plain ZIP.
		if bytes.Contains(input.Data, []byte("[Content_Types].xml")) {
			return true
		}
		ext := filepath.Ext(input.Name)
		media, _, _ := mime.ParseMediaType(input.MediaType)
		for _, ft := range officeFileTypes {
			if strings.EqualFold(ft.extension, ext) || strings.EqualFold(ft.mediaType, media) {
				return true
			}
		}
	}
	return err == nil
}

// Extract converts an OOXML package into a format-neutral document.
func (e *Extractor) Extract(ctx context.Context, input model.Input) (*model.Document, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	doc, err := Convert(input.Data, e.Options)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	return asDocument(input, doc), nil
}

// ExtractOpened tries an already indexed ZIP. A content type map alone
// does not identify Word, Excel, or PowerPoint. Other OPC formats can
// still be handled as ordinary archives.
func (e *Extractor) ExtractOpened(ctx context.Context, input model.Input, zr *zip.Reader) (*model.Document, error) {
	pkg, err := opc.OpenReader(zr, e.Options.limits())
	if err != nil {
		if errors.Is(err, ErrResourceLimit) {
			return nil, err
		}
		return nil, model.ErrUnsupportedFormat
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	doc, err := convertPackage(pkg, e.Options)
	if errors.Is(err, ErrNotOOXML) || errors.Is(err, ErrUnsupportedFormat) {
		return nil, model.ErrUnsupportedFormat
	}
	if err != nil {
		return nil, err
	}
	return asDocument(input, doc), nil
}

func asDocument(input model.Input, doc *Document) *model.Document {
	format, mediaType := unifiedFormat(doc.Format, input)
	metadata := make(map[string]string)
	if doc.Title != "" {
		metadata["title"] = doc.Title
	}
	if len(doc.SheetNames) > 0 {
		metadata["sheet_names"] = strings.Join(doc.SheetNames, ",")
	}
	if doc.SlideCount > 0 {
		metadata["slide_count"] = strconv.Itoa(doc.SlideCount)
	}
	attachments := make([]model.Attachment, 0, len(doc.Images))
	for _, image := range doc.Images {
		attachments = append(attachments, model.Attachment{
			Name:      image.Name,
			MediaType: image.ContentType,
			Inline:    true,
			Data:      image.Data,
			Metadata:  map[string]string{"source_part": image.Part},
		})
	}

	return &model.Document{
		Name:        input.Name,
		Format:      format,
		MediaType:   mediaType,
		Markdown:    doc.Markdown,
		Metadata:    metadata,
		Attachments: attachments,
	}
}

type officeFileType struct {
	format    Format
	extension string
	mediaType string
}

// officeFileTypes covers the XML-based document, template, and slide-show
// extensions handled by the three OOXML converters. Macro-enabled packages
// use the same document XML; their VBA project is simply an opaque package
// part and is never executed.
var officeFileTypes = []officeFileType{
	{FormatDocx, ".docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document"},
	{FormatDocx, ".docm", "application/vnd.ms-word.document.macroEnabled.12"},
	{FormatDocx, ".dotx", "application/vnd.openxmlformats-officedocument.wordprocessingml.template"},
	{FormatDocx, ".dotm", "application/vnd.ms-word.template.macroEnabled.12"},
	{FormatXlsx, ".xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"},
	{FormatXlsx, ".xlsm", "application/vnd.ms-excel.sheet.macroEnabled.12"},
	{FormatXlsx, ".xltx", "application/vnd.openxmlformats-officedocument.spreadsheetml.template"},
	{FormatXlsx, ".xltm", "application/vnd.ms-excel.template.macroEnabled.12"},
	{FormatPptx, ".pptx", "application/vnd.openxmlformats-officedocument.presentationml.presentation"},
	{FormatPptx, ".pptm", "application/vnd.ms-powerpoint.presentation.macroEnabled.12"},
	{FormatPptx, ".ppsx", "application/vnd.openxmlformats-officedocument.presentationml.slideshow"},
	{FormatPptx, ".ppsm", "application/vnd.ms-powerpoint.slideshow.macroEnabled.12"},
	{FormatPptx, ".potx", "application/vnd.openxmlformats-officedocument.presentationml.template"},
	{FormatPptx, ".potm", "application/vnd.ms-powerpoint.template.macroEnabled.12"},
}

func unifiedFormat(format Format, input model.Input) (model.Format, string) {
	mediaType := officeMediaType(format, input)
	switch format {
	case FormatDocx:
		return model.FormatDOCX, mediaType
	case FormatXlsx:
		return model.FormatXLSX, mediaType
	case FormatPptx:
		return model.FormatPPTX, mediaType
	default:
		return model.FormatUnknown, "application/zip"
	}
}

func officeMediaType(format Format, input model.Input) string {
	extension := strings.ToLower(filepath.Ext(input.Name))
	for _, fileType := range officeFileTypes {
		if fileType.format == format && fileType.extension == extension {
			return fileType.mediaType
		}
	}

	mediaType, _, _ := mime.ParseMediaType(input.MediaType)
	for _, fileType := range officeFileTypes {
		if fileType.format == format && strings.EqualFold(fileType.mediaType, mediaType) {
			return fileType.mediaType
		}
	}

	for _, fileType := range officeFileTypes {
		if fileType.format == format {
			return fileType.mediaType
		}
	}
	return "application/zip"
}

var _ model.Extractor = (*Extractor)(nil)
