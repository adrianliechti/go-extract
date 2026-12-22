package html

import (
	"context"
	"net/url"
	"strings"

	"golang.org/x/net/html/atom"
)

// Chapter converts a local ebook chapter without repeating its document
// title. Link destinations and image names are relative to the book root.
func Chapter(ctx context.Context, data []byte, file, contentType string) (string, []string, error) {
	doc, err := parse(data, contentType)
	if err != nil {
		return "", nil, err
	}
	// In fixed-layout books an SVG can itself be a complete page. Keep
	// text and referenced images, never paths, scripts or style sheets.
	for n := range doc.Descendants() {
		if n.Namespace != "svg" {
			continue
		}
		switch n.Data {
		case "svg", "text":
			n.DataAtom, n.Data = atom.Div, "div"
		case "image":
			n.DataAtom, n.Data = atom.Img, "img"
			setAttr(n, "src", attr(n, "href"))
		case "title", "desc", "defs", "metadata":
			n.DataAtom = atom.Template
		}
	}
	base := &url.URL{Path: "/" + file}
	if _, err := prepare(doc, Options{BaseURL: base.String()}); err != nil {
		return "", nil, err
	}
	var images []string
	for n := range doc.Descendants() {
		key := "href"
		switch n.DataAtom {
		case atom.Img:
			key = "src"
		case atom.A:
		default:
			continue
		}
		u, err := url.Parse(attr(n, key))
		if err != nil || u.IsAbs() || u.Host != "" {
			continue
		}
		u.Path = strings.TrimPrefix(u.Path, "/")
		u.RawPath = ""
		if key == "src" {
			images = append(images, u.Path)
		} else if u.Path == file && u.Fragment != "" {
			u.Path = ""
		}
		setAttr(n, key, u.String())
	}
	md, err := render(ctx, doc)
	return strings.TrimSpace(md), images, err
}
