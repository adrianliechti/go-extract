// Package epub extracts local EPUB chapters in the package's reading order.
package epub

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io/fs"
	"mime"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/adrianliechti/go-extract/internal/archive"
	"github.com/adrianliechti/go-extract/internal/html"
	"github.com/adrianliechti/go-extract/internal/mdw"
	"github.com/adrianliechti/go-extract/internal/model"
	"golang.org/x/net/html/charset"
)

const (
	mediaType = "application/epub+zip"
	container = "META-INF/container.xml"
)

type item struct {
	ID   string `xml:"id,attr"`
	Href string `xml:"href,attr"`
	Type string `xml:"media-type,attr"`
}

type publication struct {
	XMLName  xml.Name `xml:"package"`
	Titles   []string `xml:"metadata>title"`
	Creators []string `xml:"metadata>creator"`
	Language string   `xml:"metadata>language"`
	Items    []item   `xml:"manifest>item"`
	Spine    []struct {
		ID     string `xml:"idref,attr"`
		Linear string `xml:"linear,attr"`
	} `xml:"spine>itemref"`
}

func readXML(pkg *archive.Package, name string, dst any) error {
	part, err := pkg.Read(name)
	if err != nil {
		return err
	}
	dec := xml.NewDecoder(bytes.NewReader(part.Data))
	dec.CharsetReader = charset.NewReaderLabel
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("epub: %s: %w", name, err)
	}
	return nil
}

// Resolve in the package namespace. Never open a local path or fetch an
// external resource. Decode URL escapes before checking for traversal.
func resolve(base, href string) string {
	u, err := url.Parse(href)
	if err != nil || u.IsAbs() || u.Host != "" || u.Path == "" || strings.HasPrefix(u.Path, "/") || strings.Contains(u.Path, "\\") {
		return ""
	}
	name := path.Join(path.Dir(base), u.Path)
	if name == "." || !fs.ValidPath(name) {
		return ""
	}
	return name
}

// A book can protect fonts independently of its chapters. Never interpret
// a protected resource as plain XML, HTML or an image attachment.
func protectedParts(pkg *archive.Package) (map[string]bool, error) {
	const encryption = "META-INF/encryption.xml"
	if !pkg.Has(encryption) {
		return nil, nil
	}
	protected := make(map[string]bool)

	var enc struct {
		Files []struct {
			URI string `xml:"URI,attr"`
		} `xml:"EncryptedData>CipherData>CipherReference"`
	}
	if err := readXML(pkg, encryption, &enc); err != nil {
		return nil, err
	}
	for _, f := range enc.Files {
		protected[resolve("", f.URI)] = true
	}
	if len(enc.Files) == 0 || protected[""] {
		return nil, model.ErrEncrypted
	}
	return protected, nil
}

func (it item) readable() bool {
	kind, _, _ := mime.ParseMediaType(it.Type)
	switch kind {
	case "application/xhtml+xml", "text/html", "image/svg+xml", "text/xml", "application/xml":
		return true
	}
	switch strings.ToLower(path.Ext(it.Href)) {
	case ".html", ".htm", ".xhtml", ".svg":
		return true
	}
	return false
}

// Extract reads an EPUB identified by its package media type and container.
func Extract(ctx context.Context, input model.Input, pkg *archive.Package, mimeType string) (*model.Document, error) {
	if mimeType != mediaType || !pkg.Has(container) {
		return nil, model.ErrUnsupportedFormat
	}
	var index struct {
		Roots []struct {
			Path string `xml:"full-path,attr"`
		} `xml:"rootfiles>rootfile"`
	}
	if err := readXML(pkg, container, &index); err != nil {
		return nil, err
	}
	if len(index.Roots) == 0 {
		return nil, fmt.Errorf("epub: missing package document")
	}
	root := index.Roots[0].Path
	protected, err := protectedParts(pkg)
	if err != nil {
		return nil, err
	}
	if protected[root] {
		return nil, model.ErrEncrypted
	}
	var book publication
	if err := readXML(pkg, root, &book); err != nil {
		return nil, err
	}
	manifest := make(map[string]item, len(book.Items))
	images := make(map[string]string)
	for _, it := range book.Items {
		it.Href = resolve(root, it.Href)
		manifest[it.ID] = it
		if kind, _, _ := mime.ParseMediaType(it.Type); strings.HasPrefix(kind, "image/") {
			images[it.Href] = kind
		}
	}
	meta := make(map[string]string)
	if len(book.Titles) > 0 {
		meta["title"] = mdw.FlattenSpace(book.Titles[0])
	}
	if len(book.Creators) > 0 {
		meta["author"] = mdw.FlattenSpace(strings.Join(book.Creators, ", "))
	}
	if book.Language != "" {
		meta["language"] = strings.TrimSpace(book.Language)
	}
	doc := &model.Document{Name: input.Name, Format: model.FormatEPUB, MediaType: mediaType, Metadata: meta}
	w := mdw.New()
	seen := make(map[string]bool)
	chapters, skipped := 0, 0
	for _, ref := range book.Spine {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if ref.Linear == "no" {
			continue
		}
		it := manifest[ref.ID]
		name := it.Href
		if name == "" || !pkg.Has(name) || seen[name] || !it.readable() {
			skipped++
			continue
		}
		if protected[name] {
			return nil, fmt.Errorf("epub: %s: %w", name, model.ErrEncrypted)
		}
		seen[name] = true
		part, err := pkg.Read(name)
		if err != nil {
			return nil, err
		}
		body, links, err := html.Chapter(ctx, part.Data, name, it.Type)
		if err != nil {
			return nil, fmt.Errorf("epub: %s: %w", name, err)
		}
		chapters++
		if w.Len() == 0 && meta["title"] != "" && !strings.HasPrefix(body, "# ") {
			w.Heading(1, mdw.EscapeProse(meta["title"], mdw.Heading, true))
		}
		w.Block(body)
		if err := w.Err(); err != nil {
			return nil, err
		}
		for _, img := range links {
			kind := images[img]
			if kind == "" || protected[img] || !pkg.Has(img) {
				continue
			}
			delete(images, img)
			data, err := pkg.Read(img)
			if err != nil {
				return nil, err
			}
			doc.Attachments = append(doc.Attachments, model.Attachment{Name: img, MediaType: kind, Inline: true, Data: data.Data})
		}
	}
	if chapters == 0 {
		return nil, fmt.Errorf("epub: no readable local chapters")
	}
	meta["chapter_count"] = strconv.Itoa(chapters)
	if skipped > 0 {
		meta["skipped_chapters"] = strconv.Itoa(skipped)
	}
	doc.Markdown = w.String()
	return doc, nil
}
