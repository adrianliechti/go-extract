// Package reader opens the parts of a PDF needed for text extraction. It
// resolves indirect objects on demand, without decoding raster images or
// walking unrelated annotations, actions, attachments and metadata streams.
package reader

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/adrianliechti/go-extract/internal/model"
	"github.com/adrianliechti/go-extract/internal/pdf/content"
)

var ErrEncrypted = model.ErrEncrypted

const (
	maxObjects = 1_000_000
	maxStream  = 128 << 20
	maxDecoded = 512 << 20
)

type Page struct {
	Dict      content.Dict
	Resources content.Dict
	MediaBox  *[4]float32
	CropBox   *[4]float32
}

type File struct {
	Pages []Page
	Info  content.Dict

	ctx      context.Context
	data     []byte
	entries  map[int]*entry
	trailer  content.Dict
	streams  map[*content.Stream][]byte
	inflater io.ReadCloser
	decoded  int
	depth    int
	crypt    *security
	err      error
}

// A zero offset is a free entry. A nonzero container stores the object in
// an object stream at the given index instead of a byte offset.
type entry struct {
	offset, generation int
	container, index   int
	value              content.Object
	loaded, indexed    bool
	freeRevision       uint16
}

func Open(ctx context.Context, data []byte, password string) (*File, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f := &File{
		ctx: ctx, data: data,
		entries: make(map[int]*entry), trailer: make(content.Dict),
		streams: make(map[*content.Stream][]byte),
	}
	if err := f.readXRefs(); err != nil {
		if f.err != nil {
			return nil, f.err
		}
		if errors.Is(err, model.ErrResourceLimit) || ctx.Err() != nil {
			return nil, err
		}
		if recoverErr := f.rebuildIndex(); recoverErr != nil {
			return nil, fmt.Errorf("%w: %w", err, recoverErr)
		}
	}
	if enc := f.trailer["Encrypt"]; enc != nil && enc != (content.Null{}) {
		// The encryption dictionary and file ID are always plaintext.
		d := f.Dict(enc)
		ids := f.Array(f.trailer["ID"])
		var id content.String
		if len(ids) > 0 {
			id, _ = ids[0].(content.String)
		}
		var err error
		f.crypt, err = authenticate(ctx, d, id, []byte(password))
		if err != nil {
			return nil, err
		}
	}
	f.Info = f.Dict(f.trailer["Info"])
	catalog := f.Dict(f.trailer["Root"])
	if f.err != nil {
		return nil, f.err
	}
	if err := f.pages(catalog["Pages"], Page{}, map[content.Ref]bool{}, 0); err != nil {
		return nil, err
	}
	if f.err != nil {
		return nil, f.err
	}
	return f, nil
}

func (f *File) pages(value content.Object, inherited Page, visited map[content.Ref]bool, depth int) error {
	if err := f.ctx.Err(); err != nil {
		return err
	}
	if depth >= 128 || len(f.Pages) >= maxObjects {
		return fmt.Errorf("%w: PDF page tree", model.ErrResourceLimit)
	}
	if ref, ok := value.(content.Ref); ok {
		if visited[ref] {
			return fmt.Errorf("pdf: cyclic or duplicate page reference %d", ref.ID)
		}
		visited[ref] = true
	}
	d := f.Dict(value)
	if f.err != nil {
		return f.err
	}
	if d == nil {
		if depth == 0 {
			return errors.New("pdf: missing page tree")
		}
		// Keep a failed page in its original slot. Omitting it silently
		// changes every following page number, including selection and OCR.
		f.Pages = append(f.Pages, Page{})
		return nil
	}
	if res := f.Dict(d["Resources"]); res != nil {
		inherited.Resources = res
	}
	if box := f.Rectangle(d["MediaBox"]); box != nil {
		inherited.MediaBox = box
	}
	if box := f.Rectangle(d["CropBox"]); box != nil {
		inherited.CropBox = box
	}
	if kids := f.Array(d["Kids"]); kids != nil {
		for _, child := range kids {
			if err := f.pages(child, inherited, visited, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	if d["Type"] == content.Name("Pages") {
		return errors.New("pdf: missing page tree children")
	}
	inherited.Dict = d
	f.Pages = append(f.Pages, inherited)
	return nil
}

// Rectangle resolves the four coordinates of a PDF rectangle.
func (f *File) Rectangle(o content.Object) *[4]float32 {
	a := f.Array(o)
	if len(a) != 4 {
		return nil
	}
	var box [4]float32
	for i := range box {
		n, ok := content.Float(f.Resolve(a[i]))
		if !ok {
			return nil
		}
		box[i] = float32(n)
	}
	return &box
}

// Resolve follows indirect references. Mark the object before reading it
// so a circular length or filter reference cannot re-enter the same parser.
func (f *File) Resolve(o content.Object) content.Object {
	ref, indirect := o.(content.Ref)
	if !indirect {
		return o
	}
	e := f.entries[ref.ID]
	if e == nil || ref.Generation != e.generation || f.err != nil {
		return nil
	}
	if e.loaded {
		return e.value
	}
	if f.depth >= 64 {
		f.err = fmt.Errorf("%w: too many indirect references", model.ErrResourceLimit)
		return nil
	}
	e.loaded = true
	f.depth++
	defer func() { f.depth-- }()
	var value content.Object
	var err error
	switch {
	case e.container > 0:
		value, err = f.compressed(ref.ID, e)
	case e.offset > 0:
		var found content.Ref
		found, value, err = f.indirect(e.offset)
		if found != ref {
			return nil
		}
		if err == nil && f.crypt != nil {
			value, err = f.crypt.strings(ref, value)
		}
	}
	if err != nil {
		// A broken optional object need not sink the whole file. Resource
		// limits are different: they must be visible to the caller.
		if errors.Is(err, model.ErrResourceLimit) {
			f.err = err
		}
		return nil
	}
	e.value = f.Resolve(value)
	return e.value
}

func (f *File) Dict(o content.Object) content.Dict {
	switch v := f.Resolve(o).(type) {
	case content.Dict:
		return v
	case *content.Stream:
		return v.Dict
	}
	return nil
}

func (f *File) Array(o content.Object) content.Array {
	a, _ := f.Resolve(o).(content.Array)
	return a
}

func (f *File) number(o content.Object) int {
	n, _ := content.Int(f.Resolve(o))
	if n < 0 || n > 1<<31-1 {
		return -1
	}
	return int(n)
}

// PageContent joins separate content streams in the author's order, with a
// separator so adjacent tokens cannot accidentally merge.
func (f *File) PageContent(page Page) ([]byte, error) {
	if page.Dict == nil {
		return nil, errors.New("pdf: missing page dictionary")
	}
	o := f.Resolve(page.Dict["Contents"])
	if f.err != nil {
		return nil, f.err
	}
	switch v := o.(type) {
	case nil, content.Null:
		if o == nil && page.Dict["Contents"] != nil {
			return nil, errors.New("pdf: missing page contents")
		}
		return nil, nil
	case content.Array:
		var b bytes.Buffer
		var damaged error
		for _, item := range v {
			if err := f.ctx.Err(); err != nil {
				return nil, err
			}
			data, err := f.stream(item, true)
			if err != nil {
				if f.err != nil || f.ctx.Err() != nil || errors.Is(err, ErrEncrypted) {
					return nil, err
				}
				damaged = err
			}
			if len(data) >= maxStream-b.Len() {
				return nil, errPageLimit
			}
			b.Write(data)
			b.WriteByte('\n')
		}
		return b.Bytes(), damaged
	default:
		return f.stream(v, true)
	}
}

// Err reports a resource failure encountered during optional object reads.
func (f *File) Err() error { return f.err }
