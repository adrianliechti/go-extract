// Package text reads plain text and Markdown without rewriting the content.
// UTF-8 is the default. A UTF-16 BOM or declared MIME charset selects a decoder.
package text

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"mime"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/adrianliechti/go-extract/internal/model"
	"golang.org/x/net/html/charset"
	"golang.org/x/text/encoding/unicode"
)

// Format identifies the supported text flavor.
type Format string

// Supported text formats.
const (
	FormatUnknown  Format = ""
	FormatText     Format = "text"
	FormatMarkdown Format = "markdown"
)

// ErrNotText means the input could not be identified and decoded as text.
var ErrNotText = errors.New("text: input is not identified text")

// Detect reports whether data is UTF-8 text without binary control bytes.
func Detect(data []byte) bool {
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return false
	}
	for _, value := range data {
		if value < 0x20 && value != '\n' && value != '\r' && value != '\t' && value != '\f' && value != '\b' {
			return false
		}
	}
	return true
}

// DetectFormat classifies textual input using its media type and filename.
func DetectFormat(input model.Input) Format {
	format, _ := prepare(input)
	return format
}

func prepare(input model.Input) (Format, []byte) {
	mediaType, params, _ := mime.ParseMediaType(input.MediaType)
	extension := strings.ToLower(filepath.Ext(input.Name))
	format := FormatUnknown
	switch mediaType {
	case "text/html", "application/xhtml+xml", "message/rfc822":
		return FormatUnknown, nil
	case "text/markdown", "text/x-markdown":
		format = FormatMarkdown
	default:
		switch extension {
		case ".md", ".markdown", ".mdown", ".mkd", ".mkdn":
			format = FormatMarkdown
		case ".txt", ".text", ".log":
			format = FormatText
		case ".htm", ".html", ".xhtml", ".eml":
			return FormatUnknown, nil
		default:
			if mediaType == "text/plain" {
				format = FormatText
			}
		}
	}
	if format == FormatUnknown {
		return FormatUnknown, nil
	}
	data, err := DecodeCharset(input.Data, params["charset"])
	if err != nil || !Detect(data) {
		return FormatUnknown, nil
	}
	return format, data
}

// DecodeCharset honors byte order marks before MIME parameters. Preserve
// UTF-8 input verbatim, including a BOM, for plain-text pass-through.
func DecodeCharset(data []byte, label string) ([]byte, error) {
	switch {
	case bytes.HasPrefix(data, []byte("\xef\xbb\xbf")):
		return data, nil
	case bytes.HasPrefix(data, []byte("\xff\xfe")), bytes.HasPrefix(data, []byte("\xfe\xff")):
		if len(data)%2 != 0 {
			return nil, ErrNotText
		}
		return unicode.UTF16(unicode.BigEndian, unicode.ExpectBOM).NewDecoder().Bytes(data)
	case label == "" || strings.EqualFold(label, "utf-8") || strings.EqualFold(label, "utf8"):
		return data, nil
	}
	enc, _ := charset.Lookup(label)
	if enc == nil {
		return nil, fmt.Errorf("unknown charset %q", label)
	}
	return enc.NewDecoder().Bytes(data)
}

// Extractor passes text through to a format-neutral document.
type Extractor struct{}

// NewExtractor returns a unified text and Markdown extractor.
func NewExtractor() *Extractor {
	return &Extractor{}
}

// Supports reports whether input is identified plain text or Markdown.
func (e *Extractor) Supports(input model.Input) bool {
	return DetectFormat(input) != FormatUnknown
}

type matchedText struct {
	Extractor
	format Format
	data   []byte
}

// Match returns a one-input extractor so the dispatcher can reuse the
// validated UTF-8 bytes. An invalid hint still falls through to other formats.
func Match(input model.Input) model.Extractor {
	format, data := prepare(input)
	if format == FormatUnknown {
		return nil
	}
	return &matchedText{format: format, data: data}
}

// Extract returns the content in UTF-8, preserving line endings.
func (e *Extractor) Extract(ctx context.Context, input model.Input) (*model.Document, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m := Match(input)
	if m == nil {
		return nil, ErrNotText
	}
	return m.Extract(ctx, input)
}

func (m *matchedText) Extract(ctx context.Context, input model.Input) (*model.Document, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	unified, mediaType := model.FormatText, "text/plain; charset=utf-8"
	if m.format == FormatMarkdown {
		unified, mediaType = model.FormatMarkdown, "text/markdown; charset=utf-8"
	}
	return &model.Document{
		Name:      input.Name,
		Format:    unified,
		MediaType: mediaType,
		Markdown:  string(m.data),
	}, nil
}

var _ model.Extractor = (*Extractor)(nil)
