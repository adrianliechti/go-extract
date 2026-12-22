// Package delimited converts identified CSV and TSV inputs to Markdown tables.
package delimited

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"mime"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/adrianliechti/go-extract/internal/mdw"
	"github.com/adrianliechti/go-extract/internal/model"
	"github.com/adrianliechti/go-extract/internal/text"
	"golang.org/x/text/encoding/japanese"
)

type Extractor struct{}

func format(input model.Input) model.Format {
	mediaType, _, _ := mime.ParseMediaType(input.MediaType)
	switch mediaType {
	case "text/csv", "application/csv":
		return model.FormatCSV
	case "text/tab-separated-values", "text/tsv":
		return model.FormatTSV
	case "text/html", "application/xhtml+xml", "message/rfc822", "text/markdown", "text/x-markdown":
		return model.FormatUnknown
	}
	switch strings.ToLower(filepath.Ext(input.Name)) {
	case ".csv":
		return model.FormatCSV
	case ".tsv":
		return model.FormatTSV
	}
	return model.FormatUnknown
}

// Supports requires a hint. Ordinary text often contains commas or tabs.
func (Extractor) Supports(input model.Input) bool {
	return format(input) != model.FormatUnknown
}

func (Extractor) Extract(ctx context.Context, input model.Input) (*model.Document, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	kind := format(input)
	if kind == model.FormatUnknown {
		return nil, model.ErrUnsupportedFormat
	}
	w := mdw.New()
	if !w.Admit(uint64(len(input.Data))) {
		return nil, w.Err()
	}
	_, params, _ := mime.ParseMediaType(input.MediaType)
	data, err := decode(input.Data, params["charset"])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", kind, err)
	}
	mediaType := "text/csv"
	separators := ",;\t|"
	if kind == model.FormatTSV {
		mediaType = "text/tab-separated-values"
		separators = "\t"
	} else if first, rest, ok := bytes.Cut(data, []byte("\n")); ok {
		// Excel may prefix a CSV with a delimiter directive.
		first = bytes.TrimSuffix(first, []byte("\r"))
		if len(first) == 5 && bytes.EqualFold(first[:4], []byte("sep=")) && strings.IndexByte(separators, first[4]) >= 0 {
			separators, data = string(first[4:]), rest
		}
	}

	sep, rows, cols := dimensions(data, separators)
	// Bound the field index and record buffers allocated by encoding/csv,
	// even for a single record made entirely of separator characters.
	if cols > 16_384 {
		return nil, fmt.Errorf("%w: %s exceeds 16384 columns", model.ErrResourceLimit, kind)
	}
	r := csv.NewReader(bytes.NewReader(data))
	r.Comma, r.FieldsPerRecord, r.ReuseRecord = sep, -1, true
	noHeader := strings.EqualFold(params["header"], "absent")
	count := rows
	if noHeader && rows > 0 {
		count++
	}
	w.TableRows(count, cols, func(yield func([]string) bool) {
		if noHeader && !yield(nil) {
			return
		}
		for {
			if err = ctx.Err(); err != nil {
				return
			}
			row, readErr := r.Read()
			if readErr == io.EOF {
				return
			}
			if readErr != nil {
				err = fmt.Errorf("%s: %w", kind, readErr)
				return
			}
			for i := range row {
				row[i] = mdw.EscapeCell(row[i])
			}
			if !yield(row) {
				return
			}
		}
	})
	if err != nil {
		return nil, err
	}
	if w.Err() != nil {
		return nil, w.Err()
	}
	return &model.Document{
		Name: input.Name, Format: kind, MediaType: mediaType,
		Markdown: w.String(),
		Metadata: map[string]string{
			"row_count":    strconv.Itoa(rows),
			"column_count": strconv.Itoa(cols),
		},
	}, nil
}

func decode(data []byte, label string) ([]byte, error) {
	data, err := text.DecodeCharset(data, label)
	if err != nil {
		return nil, err
	}
	if rest, bom := bytes.CutPrefix(data, []byte("\xef\xbb\xbf")); bom {
		data = rest
	} else if label == "" && !utf8.Valid(data) {
		// Japanese Excel exports often omit the encoding declaration.
		// Require multiple complete Japanese characters and a clean decode
		// to avoid treating an arbitrary invalid byte as a character.
		if decoded, decodeErr := japanese.ShiftJIS.NewDecoder().Bytes(data); decodeErr == nil && !bytes.ContainsRune(decoded, utf8.RuneError) {
			count := 0
			for _, r := range string(decoded) {
				if (r >= 0x3040 && r <= 0x30ff) || (r >= 0x4e00 && r <= 0x9fff) {
					count++
				}
				if count >= 4 {
					data = decoded
					break
				}
			}
		}
	}
	if !text.Detect(data) {
		return nil, fmt.Errorf("expected text in UTF-8 or the declared charset")
	}
	if !bytes.Contains(data, []byte("\n")) && bytes.Contains(data, []byte("\r")) {
		data = bytes.ReplaceAll(data, []byte("\r"), []byte("\n"))
	}
	return data, nil
}

// dimensions counts separators outside quoted fields, including across lines.
// A doubled quote toggles twice and leaves the quoted state unchanged. The
// CSV reader does the actual field parsing and reports malformed input.
func dimensions(data []byte, separators string) (rune, int, int) {
	type stats struct{ count, first, widest, hits, consistent int }
	counts := make([]stats, len(separators))
	rows := 0
	quoted, nonempty := false, false
	endRecord := func() {
		if !nonempty {
			return
		}
		for i := range counts {
			s := &counts[i]
			if rows == 0 {
				s.first = s.count
			}
			if s.count > 0 {
				s.hits++
				if s.count == s.first {
					s.consistent++
				}
			}
			s.widest = max(s.widest, s.count+1)
			s.count = 0
		}
		nonempty = false
		rows++
	}
	for _, b := range data {
		switch {
		case b == '"':
			quoted = !quoted
		case quoted || b == '\r':
			continue
		case b == '\n':
			endRecord()
			continue
		default:
			if i := strings.IndexByte(separators, b); i >= 0 {
				counts[i].count++
			}
		}
		nonempty = true
	}
	endRecord()
	best := 0
	for i, s := range counts {
		b := counts[best]
		if s.hits > b.hits || s.hits == b.hits && (s.consistent > b.consistent || s.consistent == b.consistent && s.first > b.first) {
			best = i
		}
	}
	return rune(separators[best]), rows, counts[best].widest
}
