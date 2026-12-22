package odf

import (
	"errors"
	"testing"

	"github.com/adrianliechti/go-extract/internal/mdw"
	"github.com/adrianliechti/go-extract/internal/model"
)

func TestExpansionBudget(t *testing.T) {
	p := parser{w: mdw.New(), expanded: mdw.MaxOutputBytes - 4}
	p.w.Block("earlier text")
	if !p.admitExpansion(4) {
		t.Fatal("previous output was counted twice")
	}
	if p.admitExpansion(1) || !errors.Is(p.err, model.ErrResourceLimit) {
		t.Fatalf("expansion limit: %v", p.err)
	}
}

func TestRepeatedCellsCheckedBeforeWriting(t *testing.T) {
	// Each value alone fits, but repeating both would exceed the limit.
	const count = 2_000_000
	g := grid{total: count, end: 2, rows: []row{{
		count: count,
		cells: []cell{{0, 1, "a repeated value"}, {1, 1, "another repeated value"}},
	}}}
	p := parser{ctx: t.Context(), w: mdw.New()}
	g.flush(&p)
	if p.w.Len() != 0 || !errors.Is(p.w.Err(), model.ErrResourceLimit) {
		t.Fatalf("wrote %d bytes, error %v", p.w.Len(), p.w.Err())
	}
}
