package pdf

import (
	"html"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSyntheticTableCorpus scores the complete pinned Synthetic Table Bench.
// Use the physical cells so a merged header is comparable to the reference
// pipe table, even when Markdown emission requires rowspan or colspan.
func TestSyntheticTableCorpus(t *testing.T) {
	if testing.Short() {
		t.Skip("full external table corpus")
	}
	root := os.Getenv("GO_EXTRACT_SYNTHETIC_TABLES")
	if root == "" {
		root = externalFixturePath("corpora", "synthetic-table-bench")
		if _, err := os.Stat(root); os.IsNotExist(err) {
			t.Skip("run task corpus-synthetic-tables or set GO_EXTRACT_SYNTHETIC_TABLES")
		}
	}
	files, err := filepath.Glob(filepath.Join(root, "data", "test", "*", "pdfs", "*.pdf"))
	if err != nil || len(files) != 246 {
		t.Fatalf("expected 246 pinned PDFs under %s, got %d: %v", root, len(files), err)
	}
	var searchable, expected, extracted, matched int
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		d, err := load(t.Context(), data, "")
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		pages, err := d.extract(t.Context(), nil, false)
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		hasText := false
		got := make(map[string]int)
		for _, page := range pages {
			hasText = hasText || countTextItems(page) > 0
			for _, table := range detectPageTables(page.items, page.rects, page.lines, page.page) {
				for _, row := range table.cells {
					if tableRowEmpty(row) {
						continue
					}
					cells := make([]string, len(row))
					for i, cell := range row {
						cells[i] = cell.text
					}
					got[normalizedRow(cells)]++
					extracted++
				}
			}
		}
		if !hasText {
			continue // The other documents require OCR.
		}
		searchable++
		name := strings.TrimSuffix(filepath.Base(file), ".pdf") + ".md"
		ref, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "ground_truth", name))
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.Lines(string(ref)) {
			line = strings.TrimSpace(line)
			if !strings.HasPrefix(line, "|") || strings.Trim(line, "|-: ") == "" {
				continue
			}
			key := normalizedRow(strings.Split(line[1:len(line)-1], "|"))
			expected++
			if got[key] > 0 {
				matched++
				got[key]-- // A repeated row can be matched only once per occurrence.
			}
		}
	}
	t.Logf("%d searchable PDFs, %d of %d reference rows matched, %d extra rows", searchable, matched, expected, extracted-matched)
	if searchable != 107 || expected != 3212 || matched < 3208 || extracted-matched > 7 {
		t.Error("pinned corpus table fidelity regressed")
	}
}

func normalizedRow(cells []string) string {
	for i, cell := range cells {
		s := strings.ReplaceAll(html.UnescapeString(cell), "**", "")
		cells[i] = strings.Join(strings.Fields(s), " ")
	}
	return strings.Join(cells, "\t")
}
