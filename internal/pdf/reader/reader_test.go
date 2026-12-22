package reader

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/adrianliechti/go-extract/internal/model"
	"github.com/adrianliechti/go-extract/internal/pdf/content"
)

func classicPDF(prefix, kids string) ([]byte, int) {
	var b bytes.Buffer
	b.WriteString(prefix + "%PDF-1.4\n")
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /MediaBox [10 20 310 220] /Resources << /Font << /A 5 0 R >> >> /Kids [" + kids + "] >>",
		"<< /Type /Page /Parent 2 0 R /Contents [4 0 R 6 0 R] >>",
		"<< /Length 7 0 R >>\nstream\nBT (endstream) Tj\nendstream",
		"<< /Type /Font /BaseFont /Helvetica >>",
		"<< /Length 99 >>\nstream\nET\nendstream",
		"17",
		"<< /Type /Page /Parent 2 0 R /CropBox [12 25 303 200] >>",
		"<< /Title (Original) >>",
	}
	offsets := make([]int, len(objects))
	for i, obj := range objects {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, obj)
	}
	start := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size 10 /Info 9 0 R /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", start)
	return b.Bytes(), start
}

func TestInheritedPagesAndStreamLengths(t *testing.T) {
	const kids = "3 0 R 20 0 R 8 0 R"
	const prefix = "\xef\xbb\xbf\r\n"
	data, start := classicPDF("", kids)
	absolute, _ := classicPDF(prefix, kids)
	shifted := bytes.Replace(data, fmt.Appendf(nil, "startxref\n%d", start), fmt.Appendf(nil, "startxref\n%d", start+2), 1)
	for _, input := range [][]byte{data, shifted, absolute, append([]byte(prefix), data...)} {
		f, err := Open(t.Context(), input, "")
		if err != nil {
			t.Fatal(err)
		}
		if len(f.Pages) != 3 || f.Pages[0].MediaBox == nil || *f.Pages[0].MediaBox != [4]float32{10, 20, 310, 220} {
			t.Fatalf("unexpected pages: %+v", f.Pages)
		}
		a, missing, blank := f.Pages[0], f.Pages[1], f.Pages[2]
		if a.CropBox != nil || blank.CropBox == nil || blank.CropBox[0] != 12 || blank.MediaBox == nil {
			t.Fatal("incorrect inherited page boxes")
		}
		if font := f.Dict(f.Dict(a.Resources["Font"])["A"]); font["BaseFont"] != content.Name("Helvetica") {
			t.Fatalf("font = %v", font)
		}
		got, err := f.PageContent(a)
		if err != nil || string(got) != "BT (endstream) Tj\nET\n" {
			t.Fatalf("contents = %q, %v", got, err)
		}
		if _, err := f.PageContent(missing); err == nil {
			t.Fatal("missing page should report an error")
		}
		if b, err := f.PageContent(blank); err != nil || len(b) != 0 {
			t.Fatalf("blank page = %q, %v", b, err)
		}
	}
}

func TestIncrementalRevisionWins(t *testing.T) {
	data, prev := classicPDF("", "3 0 R")
	b := bytes.NewBuffer(data)
	info := b.Len()
	b.WriteString("9 1 obj\n<< /Title (Revised) >>\nendobj\n")
	start := b.Len()
	fmt.Fprintf(b, "xref\n4 1\n0000000000 00001 f \n9 1\n%010d 00001 n \n", info)
	fmt.Fprintf(b, "trailer << /Prev %d /Size 10 /Info 9 1 R >>\nstartxref\n%d\n%%%%EOF", prev, start)
	f, err := Open(t.Context(), b.Bytes(), "")
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := f.Info["Title"].(content.String); !ok || string(v) != "Revised" {
		t.Fatalf("title = %v", f.Info)
	}
	if f.Resolve(content.Ref{ID: 9}) != nil || f.Resolve(content.Ref{ID: 4}) != nil {
		t.Fatal("old object generation or freed object was resolved")
	}
	if got, err := f.PageContent(f.Pages[0]); err == nil || !bytes.Contains(got, []byte("ET")) {
		t.Fatalf("expected surviving stream and an error, got %q, %v", got, err)
	}
}

func TestInvalidPageAndCrossReferenceTrees(t *testing.T) {
	cycle, _ := classicPDF("", "2 0 R")
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Open(canceled, cycle, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled open: %v", err)
	}
	for _, data := range [][]byte{cycle, []byte("%PDF-1.5\nxref\ntrailer << /Prev 9 >>\nstartxref\n9"), []byte("%PDF-1.7\nstartxref\n999")} {
		if _, err := Open(t.Context(), data, ""); err == nil {
			t.Errorf("accepted invalid page tree or cross-reference")
		}
	}
	data := []byte("%PDF-1.4\nxref\n0 1000001\nstartxref\n9")
	if _, err := Open(t.Context(), data, ""); !errors.Is(err, model.ErrResourceLimit) {
		t.Fatalf("large object count error = %v", err)
	}
}

// These independent, single-page samples were written by pikepdf/qpdf
// with reader and writer as user and owner passwords respectively.
// Revisions 4 through 6 also use compressed objects and xref streams.
func TestPasswordRevisions(t *testing.T) {
	for rev := 2; rev <= 6; rev++ {
		t.Run(fmt.Sprint(rev), func(t *testing.T) {
			data, err := os.ReadFile(fmt.Sprintf("testdata/protected-r%d.pdf", rev))
			if err != nil {
				t.Fatal(err)
			}
			untouched := bytes.Clone(data)
			for _, pw := range []string{"", "invalid"} {
				if _, err := Open(t.Context(), data, pw); !errors.Is(err, ErrEncrypted) {
					t.Fatalf("invalid credentials: %v", err)
				}
			}
			for _, pw := range []string{"reader", "writer"} {
				f, err := Open(t.Context(), data, pw)
				if err != nil {
					t.Fatal(err)
				}
				if len(f.Pages) != 1 {
					t.Fatalf("pages = %d", len(f.Pages))
				}
				if title, ok := f.Info["Title"].(content.String); !ok || string(title) != "Small fixture" {
					t.Fatalf("title = %v", f.Info)
				}
				body, err := f.PageContent(f.Pages[0])
				if err != nil || !strings.Contains(string(body), "(Readable content)") {
					t.Fatalf("content = %q, %v", body, err)
				}
			}
			if !bytes.Equal(data, untouched) {
				t.Fatal("input PDF changed during extraction")
			}
		})
	}
}

func FuzzOpen(f *testing.F) {
	data, _ := classicPDF("", "3 0 R")
	f.Add(data)
	f.Add([]byte("%PDF-1.4\nxref\nstartxref\n9"))
	f.Fuzz(func(t *testing.T, data []byte) {
		pdf, err := Open(t.Context(), data, "")
		if err == nil {
			for _, page := range pdf.Pages[:min(5, len(pdf.Pages))] {
				_, _ = pdf.PageContent(page)
			}
		}
	})
}

func TestRecoverClassicIndex(t *testing.T) {
	data, _ := classicPDF("", "3 0 R")
	// Offset all objects except the catalog. The original numbers no
	// longer match the file, including the offset of the index itself.
	damaged := bytes.Replace(data, []byte("2 0 obj"), []byte("Print job 41 started\r\n2 0 obj"), 1)
	f, err := Open(t.Context(), damaged, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Pages) != 1 {
		t.Fatalf("got %d pages", len(f.Pages))
	}
	if body, err := f.PageContent(f.Pages[0]); err != nil || string(body) != "BT (endstream) Tj\nET\n" {
		t.Fatalf("page contents: %q, %v", body, err)
	}
	for _, bad := range [][]byte{
		bytes.Replace(damaged, []byte("/Size 10"), []byte("/Prev 123 /Size 10"), 1),
		bytes.Replace(damaged, []byte("2 0 obj"), []byte("1 0 obj\n<<>>\nendobj\n2 0 obj"), 1),
	} {
		if _, err := Open(t.Context(), bad, ""); err == nil {
			t.Fatal("accepted ambiguous index")
		}
	}
}

func TestRecoverClassicIndexRetainsPasswordCheck(t *testing.T) {
	data, err := os.ReadFile("testdata/protected-r2.pdf")
	if err != nil {
		t.Fatal(err)
	}
	damaged := bytes.Replace(data, []byte("startxref"), []byte("startx"), 1)
	if _, err := Open(t.Context(), damaged, ""); !errors.Is(err, ErrEncrypted) {
		t.Fatalf("missing password: %v", err)
	}
	f, err := Open(t.Context(), damaged, "reader")
	if err != nil {
		t.Fatal(err)
	}
	if body, err := f.PageContent(f.Pages[0]); err != nil || !bytes.Contains(body, []byte("(Readable content)")) {
		t.Fatalf("recovered page: %q, %v", body, err)
	}
}
