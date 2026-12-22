package html

import (
	"strconv"
	"strings"

	"github.com/adrianliechti/go-extract/internal/mdw"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Email often uses tables solely for layout. Give cells their own blocks
// without turning an entire message into a grid or joining adjacent words.
func unwrapLayoutTable(n *html.Node) {
	n.Data, n.DataAtom = "div", atom.Div
	for child := range n.ChildNodes() {
		switch child.DataAtom {
		case atom.Thead, atom.Tbody, atom.Tfoot, atom.Tr, atom.Td, atom.Th, atom.Caption:
			unwrapLayoutTable(child)
		}
	}
}

// Pipe tables cannot express nested tables, spans or lists. Preserve
// structure in a restricted HTML subset in these cases. A large ragged
// table also stays sparse, without padding each row to its widest sibling.
func (r *renderer) table(n *html.Node) {
	if complexTable(n) {
		var b strings.Builder
		writeTableHTML(&b, n, false)
		r.w.Block(b.String())
		return
	}
	var rows [][]string
	for node := range n.Descendants() {
		switch node.DataAtom {
		case atom.Caption:
			r.w.Block(r.inline(node, mdw.Inline))
		case atom.Tr:
			var row []string
			for cell := range node.ChildNodes() {
				if cell.DataAtom == atom.Td || cell.DataAtom == atom.Th {
					row = append(row, r.inline(cell, mdw.TableCell))
				}
			}
			if len(row) > 0 {
				rows = append(rows, row)
			}
		}
	}
	r.w.Table(rows)
}

func complexTable(table *html.Node) bool {
	var rows, width, cols int
	for n := range table.Descendants() {
		switch n.DataAtom {
		case atom.Table, atom.Pre, atom.Ul, atom.Ol, atom.Blockquote, atom.Hr,
			atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6:
			return true
		case atom.Code, atom.Kbd, atom.Samp, atom.Var:
			if strings.Contains(nodeText(n), "|") {
				return true
			}
		case atom.Tr:
			rows++
			cols = 0
		case atom.Td, atom.Th:
			for _, key := range []string{"rowspan", "colspan"} {
				if span := attr(n, key); span != "" && span != "1" {
					return true
				}
			}
			cols++
			width = max(width, cols)
		}
	}
	return uint64(rows)*uint64(width) > 1_000_000
}

func writeTableHTML(b *strings.Builder, n *html.Node, pre bool) {
	if n.Type == html.TextNode {
		s := html.EscapeString(n.Data)
		if pre {
			// A blank line terminates an HTML block in CommonMark.
			s = strings.ReplaceAll(s, "\n", "&#10;")
		} else {
			if n.Parent != nil {
				switch n.Parent.DataAtom {
				case atom.Table, atom.Thead, atom.Tfoot, atom.Tbody, atom.Tr:
					if strings.TrimSpace(s) == "" {
						return
					}
				}
			}
			s = strings.ReplaceAll(s, "\n", " ")
		}
		b.WriteString(s)
		return
	}
	if n.Type != html.ElementNode {
		return
	}
	tag := ""
	switch n.DataAtom {
	case atom.Math:
		b.WriteString(html.EscapeString(equation(n)))
		return
	case atom.Table, atom.Caption, atom.Thead, atom.Tbody, atom.Tfoot, atom.Tr, atom.Td, atom.Th,
		atom.B, atom.Strong, atom.Em, atom.I, atom.S, atom.Del, atom.U, atom.Sub, atom.Sup, atom.Mark, atom.Kbd, atom.Samp, atom.Var, atom.Code,
		atom.Pre, atom.A, atom.Img, atom.P, atom.Div, atom.Blockquote, atom.Ul, atom.Ol, atom.Li,
		atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6, atom.Br, atom.Hr:
		tag = n.DataAtom.String()
	}
	if tag != "" {
		b.WriteString("<" + tag)
		attribute := func(key, value string) {
			if value != "" {
				b.WriteString(" " + key + "=\"" + html.EscapeString(value) + "\"")
			}
		}
		switch n.DataAtom {
		case atom.Td, atom.Th:
			for _, key := range []string{"rowspan", "colspan"} {
				if span, err := strconv.ParseUint(attr(n, key), 10, 16); err == nil {
					attribute(key, strconv.FormatUint(span, 10))
				}
			}
		case atom.A:
			attribute("href", attr(n, "href"))
		case atom.Img:
			attribute("src", attr(n, "src"))
			attribute("alt", attr(n, "alt"))
		}
		b.WriteByte('>')
		if tag == "br" || tag == "hr" || tag == "img" {
			return
		}
	}
	for child := range n.ChildNodes() {
		writeTableHTML(b, child, pre || tag == "pre")
	}
	if tag != "" {
		b.WriteString("</" + tag + ">")
	}
}
