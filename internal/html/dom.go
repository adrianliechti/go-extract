package html

import (
	"net/url"
	"strings"

	"github.com/adrianliechti/go-extract/internal/mdw"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return strings.TrimSpace(a.Val)
		}
	}
	return ""
}

func setAttr(n *html.Node, key, value string) {
	for i := range n.Attr {
		if n.Attr[i].Key == key {
			n.Attr[i].Val = value
			return
		}
	}
	n.Attr = append(n.Attr, html.Attribute{Key: key, Val: value})
}

// Filter before collecting metadata. For example, a title in an embedded
// SVG or a base element in a template does not describe the document.
func prepare(doc *html.Node, opts Options) (string, error) {
	removeNodes(doc, hidden)
	var title, documentBase string
	var main, article, articleBody *html.Node
	var articles, bodies int
	for n := range doc.Descendants() {
		if n.Type != html.ElementNode {
			continue
		}
		switch n.DataAtom {
		case atom.Title:
			if title == "" && n.Parent.DataAtom == atom.Head {
				title = strings.Join(strings.Fields(nodeText(n)), " ")
			}
		case atom.Base:
			if documentBase == "" {
				documentBase = attr(n, "href")
			}
		}
		if opts.MainContentOnly && main == nil {
			role := attr(n, "role")
			switch {
			case n.DataAtom == atom.Main || strings.EqualFold(role, "main"):
				if hasMainContent(n) {
					main = n
				}
			case n.DataAtom == atom.Article || strings.EqualFold(role, "article"):
				if hasMainContent(n) {
					articles++
					article = n
				}
			case attr(n, "itemprop") == "articleBody":
				if hasMainContent(n) {
					bodies++
					articleBody = n
				}
			}
		}
	}
	if main == nil {
		switch {
		case articles == 1:
			main = article
		case articles == 0 && bodies == 1:
			main = articleBody
		}
	}
	if main != nil {
		removeNodes(main, peripheral)
		main.Parent.RemoveChild(main)
		for doc.FirstChild != nil {
			doc.RemoveChild(doc.FirstChild)
		}
		doc.AppendChild(main)
	}
	baseURL := strings.TrimSpace(opts.BaseURL)
	if baseURL == "" {
		baseURL = documentBase
	}
	base, _ := url.Parse(baseURL)
	if baseURL == "" || base != nil && base.Scheme != "" && base.Scheme != "http" && base.Scheme != "https" {
		base = nil
	}
	// A large <base> repeated for thousands of short links can generate
	// considerably more output than the original HTML.
	budget := mdw.New()
	var urlBytes uint64
	for n := range doc.Descendants() {
		if n.Type != html.ElementNode {
			continue
		}
		switch n.DataAtom {
		case atom.A:
			href := resolve(base, attr(n, "href"))
			urlBytes += uint64(len(href))
			setAttr(n, "href", href)
		case atom.Img:
			src := resolve(base, attr(n, "src"))
			if src == "" {
				src = resolve(base, attr(n, "data-src"))
			}
			if src == "" {
				// Preserve the label even for a missing or embedded data URL.
				alt := attr(n, "alt")
				n.Type, n.Data, n.DataAtom, n.Attr = html.TextNode, alt, 0, nil
			} else {
				urlBytes += uint64(len(src))
				setAttr(n, "src", src)
			}
		case atom.Table:
			if role := strings.ToLower(attr(n, "role")); role == "presentation" || role == "none" {
				unwrapLayoutTable(n)
			}
		}
		if !budget.Admit(urlBytes) {
			return "", budget.Err()
		}
	}
	return title, nil
}

func peripheral(n *html.Node) bool {
	switch n.DataAtom {
	case atom.Nav, atom.Aside, atom.Footer:
		return true
	}
	switch strings.ToLower(attr(n, "role")) {
	case "navigation", "complementary", "contentinfo":
		return true
	}
	return false
}

// Test the landmark before pruning anything. Empty placeholders and menus
// alone should never discard the rest of the page.
func hasMainContent(n *html.Node) bool {
	for child := range n.ChildNodes() {
		switch child.Type {
		case html.TextNode:
			if strings.TrimSpace(child.Data) != "" {
				return true
			}
		case html.ElementNode:
			if peripheral(child) || child.DataAtom == atom.Head {
				continue
			}
			if child.DataAtom == atom.Img && (attr(child, "src") != "" || attr(child, "alt") != "" || attr(child, "data-src") != "") {
				return true
			}
			if hasMainContent(child) {
				return true
			}
		}
	}
	return false
}

func removeNodes(parent *html.Node, skip func(*html.Node) bool) {
	for n := parent.FirstChild; n != nil; {
		next := n.NextSibling
		if n.Type == html.ElementNode {
			if skip(n) {
				parent.RemoveChild(n)
			} else {
				removeNodes(n, skip)
			}
		}
		n = next
	}
}

func hidden(n *html.Node) bool {
	switch n.DataAtom {
	case atom.Svg, atom.Template, atom.Object, atom.Embed, atom.Script, atom.Style, atom.Iframe, atom.Noscript, atom.Textarea, atom.Input, atom.Canvas:
		return true
	}
	for _, a := range n.Attr {
		switch a.Key {
		case "hidden":
			return true
		case "aria-hidden":
			if strings.EqualFold(strings.TrimSpace(a.Val), "true") {
				return true
			}
		case "style":
			if hiddenStyle(a.Val) {
				return true
			}
		}
	}
	return false
}

// Later inline declarations override earlier ones at the same priority.
func hiddenStyle(style string) bool {
	type property struct{ hidden, important bool }
	var display, visibility, content property
	for decl := range strings.SplitSeq(strings.ToLower(style), ";") {
		key, value, ok := strings.Cut(decl, ":")
		if !ok {
			continue
		}
		var dest *property
		switch strings.TrimSpace(key) {
		case "display":
			dest = &display
		case "visibility":
			dest = &visibility
		case "content-visibility":
			dest = &content
		default:
			continue
		}
		value, priority, _ := strings.Cut(value, "!")
		important := strings.TrimSpace(priority) == "important"
		if !dest.important || important {
			value = strings.TrimSpace(value)
			dest.important = important
			dest.hidden = dest == &display && value == "none" ||
				dest != &display && value == "hidden" || dest == &visibility && value == "collapse"
		}
	}
	return display.hidden || visibility.hidden || content.hidden
}

func resolve(base *url.URL, raw string) string {
	if raw == "" {
		return ""
	}
	link, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	switch link.Scheme {
	case "", "https", "http", "mailto", "tel", "cid":
	default:
		return ""
	}
	// A second round of entity decoding by a Markdown reader must not
	// turn a relative path into an active scheme.
	if decoded := html.UnescapeString(raw); decoded != raw && !link.IsAbs() {
		if u, err := url.Parse(strings.TrimSpace(decoded)); err != nil || u.IsAbs() {
			return ""
		}
	}
	if base != nil && !link.IsAbs() {
		link = base.ResolveReference(link)
	}
	return link.String()
}

func nodeText(node *html.Node) string {
	var text strings.Builder
	for n := range node.Descendants() {
		if n.Type == html.TextNode {
			text.WriteString(n.Data)
		}
	}
	return text.String()
}
