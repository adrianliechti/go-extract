package extract_test

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/adrianliechti/go-extract"
)

// TestExtractionCorpus exercises the public dispatcher against the optional
// xberg corpus. Keep this opt-in, since some manuals have thousands of pages.
func TestExtractionCorpus(t *testing.T) {
	root := os.Getenv("GO_EXTRACT_CORPUS")
	if testing.Short() || root == "" {
		t.Skip("run task corpus-xberg and task test-corpus")
	}
	formats := map[string]extract.Format{
		".pdf": extract.FormatPDF, ".docx": extract.FormatDOCX, ".xlsx": extract.FormatXLSX, ".xlsm": extract.FormatXLSX,
		".pptx": extract.FormatPPTX, ".pptm": extract.FormatPPTX, ".ppsx": extract.FormatPPTX,
		".odt": extract.FormatODT, ".ods": extract.FormatODS, ".odp": extract.FormatODP,
		".epub": extract.FormatEPUB, ".rtf": extract.FormatRTF, ".csv": extract.FormatCSV, ".tsv": extract.FormatTSV,
		".html": extract.FormatHTML, ".htm": extract.FormatHTML, ".xhtml": extract.FormatHTML,
		".eml": extract.FormatEML, ".msg": extract.FormatMSG, ".zip": extract.FormatZIP, ".tar": extract.FormatTAR, ".gz": extract.FormatGZIP,
	}
	// These fixtures are intentionally malformed, protected or unsafe.
	reject := map[string]error{
		"pdf/corrupt_truncated.pdf":                                            nil,
		"email/bad_outlook.msg":                                                extract.ErrUnsupportedFormat,
		"epub/edge-cases/depth/synthetic_nested_30000.epub":                    extract.ErrResourceLimit,
		"epub/edge-cases/encoding/epubcheck_ocf_encryption_unknown_valid.epub": extract.ErrEncrypted,
		"epub/edge-cases/encoding/ia_whyiamsocialist441besa_lcp.epub":          extract.ErrEncrypted,
		"epub/edge-cases/unsafe-href/epubcheck_ocf_url_leaking_in_opf.epub":    nil,
		"epub/edge-cases/unsafe-href/epubcheck_ocf_url_path_absolute.epub":     nil,
	}
	d := extract.New(extract.Options{DisableRecursion: true})
	var converted, rejected int
	err := fs.WalkDir(os.DirFS(root), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && (entry.Name() == ".git" || name == "ground_truth") {
			return fs.SkipDir
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		ext := strings.ToLower(path.Ext(name))
		want := formats[ext]
		// Elsewhere .md and .txt are also used for reference output and documentation.
		if strings.HasPrefix(name, "text/") && ext == ".txt" {
			want = extract.FormatText
		}
		if strings.HasPrefix(name, "markdown/") && (ext == ".md" || ext == ".markdown") {
			want = extract.FormatMarkdown
		}
		if want == extract.FormatUnknown {
			return nil
		}
		doc, err := d.File(t.Context(), filepath.Join(root, name))
		if cause, bad := reject[name]; bad {
			if err == nil || cause != nil && !errors.Is(err, cause) {
				t.Errorf("%s: expected rejection (%v), got %v", name, cause, err)
			}
			rejected++
		} else if err != nil {
			t.Errorf("%s: %v", name, err)
		} else if doc.Format != want || !utf8.ValidString(doc.Markdown) {
			t.Errorf("%s: expected UTF-8 %s, got %s (valid UTF-8 %t)", name, want, doc.Format, utf8.ValidString(doc.Markdown))
		} else {
			converted++
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if converted == 0 {
		t.Fatal("no supported files found")
	}
	t.Logf("converted %d documents, checked %d expected rejections", converted, rejected)
}
