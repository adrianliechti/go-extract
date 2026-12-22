package html

import (
	"context"
	"strconv"
	"strings"

	"github.com/adrianliechti/go-extract/internal/latex"
	"github.com/adrianliechti/go-extract/internal/mdw"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

type renderer struct {
	ctx context.Context
	w   *mdw.Writer
	err error
}

func render(ctx context.Context, doc *html.Node) (string, error) {
	r := renderer{ctx: ctx, w: mdw.New()}
	r.blocks(doc)
	if r.err != nil {
		return "", r.err
	}
	return r.w.String(), r.w.Err()
}

func isBlock(tag atom.Atom) bool {
	switch tag {
	case atom.Html, atom.Body, atom.Main, atom.Article, atom.Section, atom.Header, atom.Footer,
		atom.Nav, atom.Aside, atom.Address, atom.Div, atom.P, atom.Form, atom.Fieldset, atom.Figure,
		atom.Figcaption, atom.Details, atom.Summary, atom.Blockquote, atom.Pre, atom.Table,
		atom.Ul, atom.Ol, atom.Li, atom.Dl, atom.Dt, atom.Dd, atom.Hr,
		atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6:
		return true
	}
	return false
}

// Emit consecutive inline siblings as one paragraph. Only list items and
// quotes require buffering their inner blocks to add indentation or prefixes.
func (r *renderer) blocks(parent *html.Node) {
	var line inlineText
	flush := func() {
		if line.b.Len() > 0 {
			r.w.Block(line.b.String())
		}
		line = inlineText{}
	}
	for n := range parent.ChildNodes() {
		if r.err != nil || r.w.Err() != nil {
			return
		}
		if r.err = r.ctx.Err(); r.err != nil {
			return
		}
		if n.DataAtom == atom.Head {
			continue
		}
		if !isBlock(n.DataAtom) && !(n.DataAtom == atom.Math && attr(n, "display") == "block") {
			line.add(n)
			continue
		}
		flush()
		switch n.DataAtom {
		case atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6:
			r.w.Heading(int(n.Data[1]-'0'), r.inline(n, mdw.Heading))
		case atom.Math:
			r.w.Block(equation(n))
		case atom.Hr:
			r.w.Rule()
		case atom.Pre:
			r.w.Block(codeBlock(n))
		case atom.Blockquote:
			if body := r.innerBlocks(n); body != "" {
				r.w.Block("> " + strings.ReplaceAll(body, "\n", "\n> "))
			}
		case atom.Ul, atom.Ol:
			r.list(n)
		case atom.Dt:
			if term := r.inline(n, mdw.Inline); term != "" {
				if !strings.HasPrefix(term, "**") || !strings.HasSuffix(term, "**") {
					term = "**" + term + "**"
				}
				r.w.Block(term)
			}
		case atom.Table:
			r.table(n)
		default:
			r.blocks(n)
		}
	}
	flush()
}

func (r *renderer) innerBlocks(n *html.Node) string {
	parent := r.w
	r.w = mdw.New()
	r.blocks(n)
	if r.err == nil {
		r.err = r.w.Err()
	}
	body := strings.TrimRight(r.w.String(), "\n")
	r.w = parent
	return body
}

func (r *renderer) list(n *html.Node) {
	ordered := n.DataAtom == atom.Ol
	number := listNumber(n, "start", 1)
	for li := range n.ChildNodes() {
		if li.DataAtom != atom.Li {
			continue
		}
		body := r.innerBlocks(li)
		if r.err != nil || r.w.Err() != nil {
			break
		}
		if ordered {
			number = listNumber(li, "value", number)
			indent := strings.Repeat(" ", len(strconv.Itoa(number))+2)
			r.w.OrderedListItem(0, number, strings.ReplaceAll(body, "\n", "\n"+indent))
			number++
		} else {
			r.w.ListItem(0, 0, strings.ReplaceAll(body, "\n", "\n  "))
		}
	}
	r.w.EndList()
}

func listNumber(n *html.Node, key string, fallback int) int {
	if v, err := strconv.ParseUint(attr(n, key), 10, 30); err == nil && v < 1_000_000_000 {
		return int(v)
	}
	return fallback
}

func (r *renderer) inline(n *html.Node, where mdw.TextContext) string {
	s := inlineText{where: where}
	s.children(n)
	return strings.TrimSpace(s.b.String())
}

type inlineText struct {
	b         strings.Builder
	where     mdw.TextContext
	space     bool
	leading   bool
	cellBreak bool
	styles    uint8
}

func (s *inlineText) children(n *html.Node) {
	for child := range n.ChildNodes() {
		s.add(child)
	}
}

func (s *inlineText) write(value string) {
	if value == "" {
		return
	}
	if s.cellBreak {
		s.b.WriteString("<br>")
		s.cellBreak, s.space = false, false
	}
	if s.space {
		if s.b.Len() == 0 {
			s.leading = true
		} else if !strings.HasSuffix(s.b.String(), "\n") {
			s.b.WriteByte(' ')
		}
		s.space = false
	}
	s.b.WriteString(value)
}

func (s *inlineText) add(n *html.Node) {
	if n.Type == html.TextNode {
		const whitespace = " \n\t\r\f"
		if n.Data == "" {
			return
		}
		s.space = s.space || strings.IndexByte(whitespace, n.Data[0]) >= 0
		value := mdw.FlattenSpace(n.Data)
		if value != "" {
			start := s.b.Len() == 0 && s.styles == 0 || strings.HasSuffix(s.b.String(), "\n")
			s.write(mdw.EscapeProse(value, s.where, start))
		}
		s.space = strings.IndexByte(whitespace, n.Data[len(n.Data)-1]) >= 0
		return
	}
	if n.Type != html.ElementNode {
		return
	}
	switch n.DataAtom {
	case atom.Br:
		s.space, s.cellBreak = false, false
		switch s.where {
		case mdw.Heading:
			s.space = true
		case mdw.TableCell:
			s.b.WriteString("<br>")
		default:
			s.b.WriteString("  \n")
		}
	case atom.Math:
		s.write(equation(n))
	case atom.Code, atom.Kbd, atom.Samp, atom.Var:
		if code := mdw.FlattenSpace(nodeText(n)); code != "" {
			s.write(mdw.CodeSpan(code))
		}
	case atom.Img:
		label := mdw.EscapeInline(mdw.FlattenSpace(attr(n, "alt")))
		s.write(link(n, label, true))
	case atom.Strong, atom.B, atom.Em, atom.I, atom.Del, atom.S, atom.Strike, atom.A, atom.Sub, atom.Sup, atom.U, atom.Mark:
		var style uint8
		switch n.DataAtom {
		case atom.Strong, atom.B:
			style = 1
		case atom.Em, atom.I:
			style = 2
		case atom.Del, atom.S, atom.Strike:
			style = 4
		case atom.Sub:
			style = 8
		case atom.Sup:
			style = 16
		case atom.U:
			style = 32
		case atom.Mark:
			style = 64
		}
		if s.styles&style != 0 {
			s.children(n)
			return
		}
		inner := inlineText{where: s.where, styles: s.styles | style}
		inner.children(n)
		value := inner.b.String()
		if value == "" {
			s.space = s.space || inner.space
			return
		}
		s.space = s.space || inner.leading
		switch n.DataAtom {
		case atom.A:
			s.write(link(n, value, false))
		case atom.Sub, atom.Sup, atom.U, atom.Mark:
			tag := n.DataAtom.String()
			s.write("<" + tag + ">" + value + "</" + tag + ">")
		case atom.Strong, atom.B:
			s.write("**" + value + "**")
		case atom.Em, atom.I:
			s.write("*" + value + "*")
		default:
			s.write("~~" + value + "~~")
		}
		s.space = inner.space
	default:
		block := isBlock(n.DataAtom)
		if block {
			s.blockBoundary()
		}
		s.children(n)
		if block {
			s.blockBoundary()
		}
	}
}

// Defer separators until more text arrives, avoiding a trailing break
// for the very common case of a single paragraph inside a cell.
func (s *inlineText) blockBoundary() {
	if s.where == mdw.TableCell {
		s.cellBreak = s.b.Len() > 0 && !strings.HasSuffix(s.b.String(), "<br>")
	} else if s.b.Len() > 0 {
		s.space = true
	}
}

func link(n *html.Node, label string, image bool) string {
	key, prefix := "href", ""
	if image {
		key, prefix = "src", "!"
	}
	raw := attr(n, key)
	target := mdw.EscapeURL(raw)
	if strings.HasPrefix(raw, "cid:") {
		target = "cid:" + mdw.EscapeURL(raw[4:])
	}
	if target == "" || (!image && label == "") {
		return label
	}
	if title := mdw.FlattenSpace(attr(n, "title")); title != "" {
		escaped := strings.ReplaceAll(html.EscapeString(title), "|", "&#124;")
		target += " \"" + escaped + "\""
	}
	return prefix + "[" + label + "](" + target + ")"
}

func codeBlock(n *html.Node) string {
	var b strings.Builder
	var lang string
	for child := range n.Descendants() {
		switch {
		case child.Type == html.TextNode:
			b.WriteString(child.Data)
		case child.DataAtom == atom.Br:
			b.WriteByte('\n')
		case child.DataAtom == atom.Code:
			for _, class := range strings.Fields(attr(child, "class")) {
				if name, ok := strings.CutPrefix(class, "language-"); ok && !strings.ContainsAny(name, "`<>") {
					lang = name
					break
				}
			}
		}
	}
	code := strings.TrimSuffix(b.String(), "\n")
	if code == "" {
		return ""
	}
	fence := mdw.CodeFence(code, 3)
	return fence + lang + "\n" + code + "\n" + fence
}

func equation(n *html.Node) string {
	formula := mdw.FlattenSpace(mathElement(n))
	if formula == "" {
		return ""
	}
	if attr(n, "display") == "block" {
		return "$$" + formula + "$$"
	}
	return "$" + formula + "$"
}

func mathElement(n *html.Node) string {
	var text strings.Builder
	var args []string
	for child := range n.ChildNodes() {
		switch child.Type {
		case html.ElementNode:
			args = append(args, mathElement(child))
		case html.TextNode:
			text.WriteString(child.Data)
		}
	}
	return latex.MathML(n.Data, text.String(), args)
}
