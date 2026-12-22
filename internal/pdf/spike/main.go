// Command spike reports page, content and font coverage for PDF fixtures.
package main

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/adrianliechti/go-extract/internal/pdf/reader"
)

type result struct {
	name       string
	pages      int
	contentLen int
	fonts      int
	fontProgs  int
	err        string
}

func main() {
	dir := "internal/pdf/testdata/fixtures"
	if len(os.Args) > 1 {
		dir = os.Args[1]
	}

	var paths []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if strings.EqualFold(filepath.Ext(p), ".pdf") {
			paths = append(paths, p)
		}
		return nil
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "walk:", err)
		os.Exit(1)
	}

	var results []result
	for _, p := range paths {
		results = append(results, probe(p))
	}

	sort.Slice(results, func(i, j int) bool { return results[i].name < results[j].name })

	fmt.Printf("%-46s %6s %10s %6s %6s  %s\n", "FIXTURE", "PAGES", "CONTENT", "FONTS", "PROGS", "ERROR")
	fmt.Println(strings.Repeat("-", 100))
	var ok, fail int
	for _, r := range results {
		status := r.err
		if status == "" {
			ok++
		} else {
			fail++
		}
		fmt.Printf("%-46s %6d %10d %6d %6d  %s\n", r.name, r.pages, r.contentLen, r.fonts, r.fontProgs, status)
	}
	fmt.Println(strings.Repeat("-", 100))
	fmt.Printf("ok=%d fail=%d\n", ok, fail)
}

func probe(path string) result {
	r := result{name: filepath.Base(path)}

	data, err := os.ReadFile(path)
	if err != nil {
		r.err = err.Error()
		return r
	}

	var password string
	if r.name == "encrypted-secret123.pdf" {
		password = "secret123"
	}
	f, err := reader.Open(context.Background(), data, password)
	if err != nil {
		r.err = "read: " + err.Error()
		return r
	}
	r.pages = len(f.Pages)
	for i, p := range f.Pages {
		data, err := f.PageContent(p)
		if err != nil && r.err == "" {
			r.err = fmt.Sprintf("page %d: %v", i+1, err)
		}
		r.contentLen += len(data)
		for _, ref := range f.Dict(p.Resources["Font"]) {
			if font := f.Dict(ref); font != nil {
				r.fonts++
				for range f.FontPrograms(font) {
					r.fontProgs++
					break
				}
			}
		}
	}
	return r
}
