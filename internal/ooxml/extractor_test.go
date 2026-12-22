package ooxml_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/adrianliechti/go-extract/internal/model"
	"github.com/adrianliechti/go-extract/internal/ooxml"
)

func TestExtractorReportsOfficeVariantMediaTypes(t *testing.T) {
	word := minimalOfficePackage(t, "word/document.xml")
	excel := minimalOfficePackage(t, "xl/workbook.xml")
	powerPoint := minimalOfficePackage(t, "ppt/presentation.xml")

	tests := []struct {
		name      string
		data      []byte
		format    model.Format
		mediaType string
	}{
		{"file.docx", word, model.FormatDOCX, "application/vnd.openxmlformats-officedocument.wordprocessingml.document"},
		{"file.docm", word, model.FormatDOCX, "application/vnd.ms-word.document.macroEnabled.12"},
		{"file.dotx", word, model.FormatDOCX, "application/vnd.openxmlformats-officedocument.wordprocessingml.template"},
		{"file.dotm", word, model.FormatDOCX, "application/vnd.ms-word.template.macroEnabled.12"},
		{"file.xlsx", excel, model.FormatXLSX, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"},
		{"file.xlsm", excel, model.FormatXLSX, "application/vnd.ms-excel.sheet.macroEnabled.12"},
		{"file.xltx", excel, model.FormatXLSX, "application/vnd.openxmlformats-officedocument.spreadsheetml.template"},
		{"file.xltm", excel, model.FormatXLSX, "application/vnd.ms-excel.template.macroEnabled.12"},
		{"file.pptx", powerPoint, model.FormatPPTX, "application/vnd.openxmlformats-officedocument.presentationml.presentation"},
		{"file.pptm", powerPoint, model.FormatPPTX, "application/vnd.ms-powerpoint.presentation.macroEnabled.12"},
		{"file.ppsx", powerPoint, model.FormatPPTX, "application/vnd.openxmlformats-officedocument.presentationml.slideshow"},
		{"file.ppsm", powerPoint, model.FormatPPTX, "application/vnd.ms-powerpoint.slideshow.macroEnabled.12"},
		{"file.potx", powerPoint, model.FormatPPTX, "application/vnd.openxmlformats-officedocument.presentationml.template"},
		{"file.potm", powerPoint, model.FormatPPTX, "application/vnd.ms-powerpoint.template.macroEnabled.12"},
	}

	extractor := ooxml.NewExtractor(ooxml.Options{})
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			input := model.Input{Name: test.name, Data: test.data}
			if !extractor.Supports(input) {
				t.Fatal("Supports rejected OOXML package")
			}
			doc, err := extractor.Extract(context.Background(), input)
			if err != nil {
				t.Fatal(err)
			}
			if doc.Format != test.format || doc.MediaType != test.mediaType {
				t.Fatalf("format/media type = %q, %q; want %q, %q", doc.Format, doc.MediaType, test.format, test.mediaType)
			}
		})
	}
}

func TestExtractorUsesMatchingMediaTypeHintWithoutExtension(t *testing.T) {
	data := minimalOfficePackage(t, "ppt/presentation.xml")
	input := model.Input{
		Name:      "upload",
		MediaType: "application/vnd.openxmlformats-officedocument.presentationml.slideshow; version=1",
		Data:      data,
	}

	doc, err := ooxml.NewExtractor(ooxml.Options{}).Extract(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	if doc.MediaType != "application/vnd.openxmlformats-officedocument.presentationml.slideshow" {
		t.Fatalf("MediaType = %q", doc.MediaType)
	}
}

func minimalOfficePackage(t *testing.T, mainPart string) []byte {
	t.Helper()
	return buildOOXML(t, []testPackagePart{
		{name: "[Content_Types].xml", text: basicContentTypes()},
		{name: "_rels/.rels", text: rootDocumentRels(mainPart)},
		{name: mainPart, text: `<?xml version="1.0"?><root/>`},
	})
}

func TestDetectionUsesConfiguredPackageLimits(t *testing.T) {
	parts := []testPackagePart{
		{name: "[Content_Types].xml", text: basicContentTypes()},
		{name: "_rels/.rels", text: rootDocumentRels("word/document.xml")},
		{name: "word/document.xml", text: "<document><body/></document>"},
	}
	for i := 0; i < 4094; i++ {
		parts = append(parts, testPackagePart{name: fmt.Sprintf("parts/part%d", i)})
	}
	input := model.Input{Data: buildOOXML(t, parts)}
	small := ooxml.NewExtractor(ooxml.Options{})
	if !small.Supports(input) {
		t.Fatal("Office package would fall back to plain ZIP")
	}
	if _, err := small.Extract(t.Context(), input); !errors.Is(err, ooxml.ErrResourceLimit) {
		t.Fatalf("expected entry limit, got %v", err)
	}
	large := ooxml.NewExtractor(ooxml.Options{MaxArchiveEntries: 5000})
	if !large.Supports(input) {
		t.Fatal("did not respect the configured entry limit during detection")
	}
	if _, err := large.Extract(t.Context(), input); err != nil {
		t.Fatal(err)
	}
}
