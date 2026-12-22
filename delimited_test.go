package extract_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/adrianliechti/go-extract"
)

func TestDelimitedFiles(t *testing.T) {
	for _, tc := range []struct {
		name, mime, data, want string
		format                 extract.Format
	}{
		{"costs.CSV", "text/plain", "\ufeffCity;Cost\r\nZürich;1,50\r\n", "| Zürich | 1,50 |", extract.FormatCSV},
		{"costs.csv", "", "sep=;\r\nCity;Value\r\nA,B,C;3,4,5", "| A,B,C | 3,4,5 |", extract.FormatCSV},
		{"", "text/csv; charset=windows-1252", "Col,Num\nZ\xfcrich,42", "| Zürich | 42 |", extract.FormatCSV},
		{"prices.csv", "", "Key|Amount\nA|12", "| Key | Amount |", extract.FormatCSV},
		{"", "text/csv; header=absent", "A,B\nC,D", "|  |  |\n| --- | --- |\n| A | B |", extract.FormatCSV},
		{"example.tsv", "", "text\tformula\nx,y\t=1+2", "| x,y | =1+2 |", extract.FormatTSV},
		{"", "text/tab-separated-values", "\xff\xfeA\x00\t\x00B\x00\n\x00a\x00\t\x00b\x00", "| a | b |", extract.FormatTSV},
		{"quoted.csv", "", "\"name, surname\",quote\n\"A, B\",\"a \"\"quote\"\"\n| **word**\"", "| A, B | a \"quote\"<br>\\| \\*\\*word\\*\\* |", extract.FormatCSV},
	} {
		t.Run(tc.name+"-"+tc.mime, func(t *testing.T) {
			doc, err := extract.Extract(t.Context(), extract.Input{Name: tc.name, MediaType: tc.mime, Data: []byte(tc.data)}, extract.Options{})
			if err != nil {
				t.Fatal(err)
			}
			if doc.Format != tc.format || !strings.Contains(doc.Markdown, tc.want) || doc.Metadata["row_count"] != "2" || doc.Metadata["column_count"] != "2" {
				t.Errorf("got %#v, want table containing %q", doc, tc.want)
			}
		})
	}
}

func TestCSVAttachmentAndRaggedRows(t *testing.T) {
	data := buildZIP(t, []mailAttachment{{name: "table.csv", data: []byte("A,B\n1,2,3\n<p>four</p>")}})
	doc, err := extract.Bytes(t.Context(), data, extract.Options{})
	if err != nil {
		t.Fatal(err)
	}
	child := doc.Attachments[0].Document
	const want = "| A | B |  |\n| --- | --- | --- |\n| 1 | 2 | 3 |\n| \\<p\\>four\\</p\\> |  |  |\n"
	if child == nil || child.Format != extract.FormatCSV || child.Markdown != want {
		t.Errorf("extracted attachment = %#v, want %q", child, want)
	}
}

func TestDelimitedErrorsAndLimits(t *testing.T) {
	if _, err := extract.Bytes(t.Context(), []byte("A,B\n1,2"), extract.Options{}); !errors.Is(err, extract.ErrUnsupportedFormat) {
		t.Errorf("unhinted data error = %v", err)
	}
	for _, data := range []string{"A,B\n\"unclosed,quote", "A,\x00data", "A,\xff"} {
		doc, err := extract.Extract(t.Context(), extract.Input{Name: "bad.csv", Data: []byte(data)}, extract.Options{})
		if err == nil || doc != nil {
			t.Errorf("invalid data returned %#v, %v", doc, err)
		}
	}
	for _, data := range []string{strings.Repeat(",", 16_384), strings.Repeat(",", 8000) + strings.Repeat("\n1", 3000)} {
		doc, err := extract.Extract(t.Context(), extract.Input{Name: "large.csv", Data: []byte(data)}, extract.Options{})
		if doc != nil || !errors.Is(err, extract.ErrResourceLimit) {
			t.Fatal("large CSV should return ErrResourceLimit")
		}
	}
}

func TestJapaneseCSV(t *testing.T) {
	const raw = "\x96\xbc\x91\x4f,\x94\x4e\x97\xee,\x8f\x5a\x8f\x8a\n"
	for _, media := range []string{"", "text/csv; charset=shift_jis"} {
		doc, err := extract.Extract(t.Context(), extract.Input{Name: "table.csv", MediaType: media, Data: []byte(raw)}, extract.Options{})
		if err != nil || !strings.Contains(doc.Markdown, "| 名前 | 年齢 | 住所 |") {
			t.Fatalf("Japanese CSV (%s): %#v, %v", media, doc, err)
		}
	}
	_, err := extract.Extract(t.Context(), extract.Input{MediaType: "text/csv; charset=utf-8", Data: []byte(raw)}, extract.Options{})
	if err == nil {
		t.Fatal("overrode an explicit UTF-8 declaration")
	}
}
