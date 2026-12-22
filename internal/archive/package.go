package archive

import (
	"archive/zip"
	"fmt"
	"io"
	"io/fs"
	"strings"
)

// Package provides bounded random access to ZIP-based document formats.
// Unreferenced parts (often large thumbnails or embedded objects) need not
// be inflated. The entire package still counts towards archive limits.
type Package struct {
	files map[string]*zip.File
}

func OpenPackage(z *zip.Reader, opts Options) (*Package, error) {
	limits := resolveLimits(opts)
	if uint64(len(z.File)) > limits.entries {
		return nil, fmt.Errorf("%w: archive has more than %d entries", ErrResourceLimit, limits.entries)
	}
	p := &Package{files: make(map[string]*zip.File, len(z.File))}
	var total uint64
	for _, f := range z.File {
		if f.UncompressedSize64 > limits.entry || f.UncompressedSize64 > limits.total-total {
			return nil, fmt.Errorf("%w: archive size limit at %q", ErrResourceLimit, f.Name)
		}
		total += f.UncompressedSize64
		if !f.Mode().IsRegular() || !fs.ValidPath(f.Name) || strings.Contains(f.Name, "\\") {
			continue
		}
		if p.Has(f.Name) {
			return nil, fmt.Errorf("archive: duplicate package part %q", f.Name)
		}
		p.files[f.Name] = f
	}
	return p, nil
}

func (p *Package) Has(name string) bool { return p.files[name] != nil }

// MIMEType reads the short root mimetype record, if present.
func (p *Package) MIMEType() string {
	if f := p.files["mimetype"]; f == nil || f.UncompressedSize64 > 128 {
		return ""
	}
	e, err := p.Read("mimetype")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(e.Data))
}

func (p *Package) Read(name string) (Entry, error) {
	f := p.files[name]
	if f == nil {
		return Entry{}, fmt.Errorf("archive: part %q: %w", name, fs.ErrNotExist)
	}
	r, err := f.Open()
	if err != nil {
		return Entry{}, err
	}
	defer r.Close()
	data, err := io.ReadAll(io.LimitReader(r, int64(f.UncompressedSize64)+1))
	if err != nil {
		return Entry{}, fmt.Errorf("archive: read %q: %w", name, err)
	}
	if uint64(len(data)) != f.UncompressedSize64 {
		return Entry{}, fmt.Errorf("archive: unexpected size of %q", name)
	}
	return Entry{Name: name, Data: data, MediaType: mediaTypeForName(name)}, nil
}
