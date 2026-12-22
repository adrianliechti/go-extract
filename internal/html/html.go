// Package html converts HTML documents and fragments to Markdown.
package html

import (
	"bytes"
	"context"
	"fmt"
	"mime"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/adrianliechti/go-extract/internal/mdw"
	"github.com/adrianliechti/go-extract/internal/model"
	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
	"golang.org/x/text/encoding/charmap"
)

// Options configures HTML conversion.
type Options struct {
	// BaseURL resolves relative links and image sources. When empty, the first
	// HTML <base href> value is used when present.
	BaseURL string

	// ContentType may include a charset parameter, for example
	// "text/html; charset=iso-8859-1". When empty, encoding is sniffed from the
	// document according to the HTML standard.
	ContentType string

	// MainContentOnly prefers a main landmark, a single article, or a unique
	// articleBody element. It excludes navigation, footers and sidebars in
	// the selected section. Otherwise the full visible body is retained.
	MainContentOnly bool
}

// Document is the result of converting HTML to Markdown.
type Document struct {
	Markdown string
	Title    string
}

// Convert decodes and converts an in-memory HTML document or fragment. A document
// title is prepended as an H1 unless the converted body already starts with one.
func Convert(data []byte, opts Options) (*Document, error) {
	return convert(context.Background(), data, opts)
}

func convert(ctx context.Context, data []byte, opts Options) (*Document, error) {
	doc, err := parse(data, opts.ContentType)
	if err != nil {
		return nil, err
	}
	title, err := prepare(doc, opts)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	result, err := render(ctx, doc)
	if err != nil {
		return nil, fmt.Errorf("html: convert to Markdown: %w", err)
	}
	markdown := strings.TrimSpace(result)
	if title != "" && !strings.HasPrefix(markdown, "# ") {
		markdown = strings.TrimSpace("# " + mdw.EscapeProse(title, mdw.Heading, true) + "\n\n" + markdown)
	}
	return &Document{
		Markdown: markdown,
		Title:    title,
	}, nil
}

// ConvertString converts a UTF-8 HTML string to Markdown.
func ConvertString(source string, opts Options) (*Document, error) {
	if opts.ContentType == "" {
		opts.ContentType = "text/html; charset=utf-8"
	}
	return Convert([]byte(source), opts)
}

// ToMarkdown converts HTML and returns only the generated Markdown.
func ToMarkdown(data []byte, opts Options) (string, error) {
	doc, err := Convert(data, opts)
	if err != nil {
		return "", err
	}
	return doc.Markdown, nil
}

// Detect reports whether data contains recognizable HTML markup.
func Detect(data []byte) bool {
	if len(bytes.TrimSpace(data)) == 0 || bytes.IndexByte(data, 0) >= 0 {
		return false
	}
	tokenizer := html.NewTokenizer(bytes.NewReader(data))
	for tokens := 0; tokens < 128; tokens++ {
		switch tokenizer.Next() {
		case html.ErrorToken:
			return false
		case html.DoctypeToken:
			if strings.EqualFold(strings.TrimSpace(string(tokenizer.Text())), "html") {
				return true
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			name, _ := tokenizer.TagName()
			if isHTMLTag(strings.ToLower(string(name))) {
				return true
			}
		}
	}
	return false
}

func isHTMLTag(name string) bool {
	switch name {
	case "html", "head", "body", "p", "div", "span", "main", "article", "section", "nav",
		"h1", "h2", "h3", "h4", "h5", "h6", "a", "img", "table", "thead", "tbody",
		"tr", "th", "td", "ul", "ol", "li", "blockquote", "pre", "code", "strong", "em", "br", "hr",
		"math", "sub", "sup", "b", "i", "del", "s", "strike", "u", "dl", "dt", "dd", "details", "summary", "figure", "figcaption":
		return true
	default:
		return false
	}
}

var xmlCharset = regexp.MustCompile(`^<\?xml\s+[^?]*\bencoding\s*=\s*["']([a-zA-Z0-9_.-]+)["']`)

func parse(data []byte, contentType string) (*html.Node, error) {
	// XHTML writers may declare their encoding solely in an XML prolog.
	if bytes.HasPrefix(data, []byte("<?xml")) {
		_, params, _ := mime.ParseMediaType(contentType)
		if match := xmlCharset.FindSubmatch(data[:min(len(data), 512)]); match != nil && params["charset"] == "" {
			contentType = "application/xhtml+xml; charset=" + string(match[1])
		}
	}
	enc, name, _ := charset.DetermineEncoding(data, contentType)
	// The sniffer only samples the first 1024 bytes. If that sample is
	// ASCII, prefer valid UTF-8 over its Windows-1252 fallback. An explicit
	// charset (including a meta declaration) still takes precedence.
	if name == "utf-8" {
		if !utf8.Valid(data) {
			data = bytes.ToValidUTF8(data, []byte("\ufffd"))
		}
	} else if enc != charmap.Windows1252 || !utf8.Valid(data) {
		var err error
		data, err = enc.NewDecoder().Bytes(data)
		if err != nil {
			return nil, fmt.Errorf("html: decode: %w", err)
		}
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	doc, err := html.Parse(bytes.NewReader(data))
	if err != nil {
		// x/net/html reports its built-in depth limit without a sentinel.
		if strings.Contains(err.Error(), "open stack of elements exceeds") {
			return nil, fmt.Errorf("%w: %w", model.ErrResourceLimit, err)
		}
		return nil, fmt.Errorf("html: parse: %w", err)
	}
	return doc, nil
}

// Extractor adapts HTML conversion to the unified extraction interface.
type Extractor struct {
	Options Options
}

// NewExtractor returns a unified HTML extractor.
func NewExtractor(opts Options) *Extractor {
	return &Extractor{Options: opts}
}

// Supports reports whether input is HTML based on its markup or text-format
// hints. A media type or .html-style extension permits plain HTML fragments.
func (e *Extractor) Supports(input model.Input) bool {
	mediaType, _, _ := mime.ParseMediaType(input.MediaType)
	if strings.EqualFold(mediaType, "text/html") || strings.EqualFold(mediaType, "application/xhtml+xml") {
		return len(input.Data) > 0
	}
	switch strings.ToLower(filepath.Ext(input.Name)) {
	case ".html", ".htm", ".xhtml":
		return len(input.Data) > 0
	default:
		return Detect(input.Data)
	}
}

// Extract converts HTML into a format-neutral document.
func (e *Extractor) Extract(ctx context.Context, input model.Input) (*model.Document, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	opts := e.Options
	if _, params, _ := mime.ParseMediaType(input.MediaType); params["charset"] != "" || opts.ContentType == "" {
		opts.ContentType = input.MediaType
	}
	doc, err := convert(ctx, input.Data, opts)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	metadata := make(map[string]string)
	if doc.Title != "" {
		metadata["title"] = doc.Title
	}
	return &model.Document{
		Name:      input.Name,
		Format:    model.FormatHTML,
		MediaType: "text/html",
		Markdown:  doc.Markdown,
		Metadata:  metadata,
	}, nil
}

var _ model.Extractor = (*Extractor)(nil)
