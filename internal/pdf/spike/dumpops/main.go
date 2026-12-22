// Command dumpops prints the operator sequence for one page of a PDF.
//
// Usage: dumpops <pdf> [page]
package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strconv"

	"github.com/adrianliechti/go-extract/internal/pdf/content"
	"github.com/adrianliechti/go-extract/internal/pdf/reader"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: dumpops <pdf> [page]")
		os.Exit(1)
	}
	page := 1
	if len(os.Args) > 2 {
		page, _ = strconv.Atoi(os.Args[2])
	}

	data, err := os.ReadFile(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	f, err := reader.Open(context.Background(), data, os.Getenv("PDFPW"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "read:", err)
		os.Exit(1)
	}
	if page < 1 || page > len(f.Pages) {
		fmt.Fprintln(os.Stderr, "page out of range")
		os.Exit(1)
	}

	raw, err := f.PageContent(f.Pages[page-1])
	if err != nil {
		fmt.Fprintln(os.Stderr, "content:", err)
		os.Exit(1)
	}

	ops, err := content.Decode(raw)
	if err != nil {
		fmt.Fprintln(os.Stderr, "decode:", err)
	}

	w := bufio.NewWriter(os.Stdout)
	defer w.Flush()
	for _, op := range ops {
		fmt.Fprintln(w, op.Operator)
	}
}
