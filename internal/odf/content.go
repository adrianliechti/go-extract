package odf

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/adrianliechti/go-extract/internal/latex"
	"github.com/adrianliechti/go-extract/internal/mdw"
	"github.com/adrianliechti/go-extract/internal/model"
)

type flow struct {
	listStyle string
	depth     int
	item      bool
	number    int
	title     *string
	isTitle   bool
}

func (p *parser) blocks(f flow) {
	p.walk(func(e xml.StartElement) {
		if !p.opts.IncludeHidden && (attr(e, text, "display") == "none" ||
			attr(e, presentation, "visibility") == "hidden" || attr(e, drawing, "display") == "none") {
			p.skip()
			return
		}
		switch e.Name {
		case xml.Name{Space: text, Local: "p"}, xml.Name{Space: text, Local: "h"}:
			p.paragraph(e, &f)
		case xml.Name{Space: text, Local: "list"}:
			p.list(e, f)
		case xml.Name{Space: table, Local: "table"}:
			p.readTable(e)
		case xml.Name{Space: drawing, Local: "page"}:
			p.slide()
		case xml.Name{Space: presentation, Local: "notes"}:
			if p.opts.SlideNotes {
				p.w.Block("**Notes**")
				p.blocks(flow{})
			} else {
				p.skip()
			}
		case xml.Name{Space: drawing, Local: "frame"}:
			frame := f
			frame.isTitle = attr(e, presentation, "class") == "title"
			p.blocks(frame)
		case xml.Name{Space: drawing, Local: "object"}:
			p.w.Block(strings.TrimSpace(p.object(e)))
		case xml.Name{Space: drawing, Local: "image"}:
			p.w.Block(p.image(e))
		case xml.Name{Space: text, Local: "tracked-changes"}, xml.Name{Space: text, Local: "deletion"},
			xml.Name{Space: office, Local: "annotation"}, xml.Name{Space: office, Local: "scripts"},
			xml.Name{Space: office, Local: "binary-data"}, xml.Name{Space: office, Local: "forms"}:
			p.skip()
		default:
			// Sections, groups, shapes and text boxes can all contain blocks.
			p.blocks(f)
		}
	}, nil)
}

func (p *parser) slide() {
	p.slides++
	var title string
	parent := p.w
	p.w = mdw.New()
	p.blocks(flow{title: &title})
	if title == "" {
		title = "Slide " + strconv.Itoa(p.slides)
	}
	parent.Heading(2, title)
	parent.Block(strings.TrimRight(p.w.String(), "\n"))
	p.w = parent
}

func (p *parser) paragraph(e xml.StartElement, f *flow) {
	s := p.styles[attr(e, text, "style-name")]
	if s.hidden && !p.opts.IncludeHidden {
		p.skip()
		return
	}
	level := 0
	if e.Name.Local == "h" {
		level, _ = strconv.Atoi(attr(e, text, "outline-level"))
		level = min(6, max(1, level))
	} else if s.parent == "Title" || s.parent == "Subtitle" {
		level = 1
		if s.parent == "Subtitle" {
			level = 2
		}
	}
	where := mdw.Inline
	if level > 0 || f.isTitle {
		where = mdw.Heading
	}
	if p.inCell {
		where = mdw.TableCell
	}
	lineStart := true
	value := strings.TrimSpace(p.inline(where, &lineStart))
	if value == "" {
		return
	}
	switch {
	case f.isTitle && f.title != nil && *f.title == "":
		*f.title = value
	case f.item:
		p.w.ListItem(f.depth-1, f.number, value)
		f.item = false
	case level > 0 && !p.inCell:
		p.w.Heading(level, value)
	default:
		p.w.Block(value)
	}
}

func (p *parser) list(e xml.StartElement, f flow) {
	if name := attr(e, text, "style-name"); name != "" {
		f.listStyle = name
	}
	f.depth++
	ordered := p.numbered[f.listStyle][f.depth]
	n := 0
	p.walk(func(child xml.StartElement) {
		f.item = child.Name.Local == "list-item"
		if f.item && ordered {
			n++
			if start, err := strconv.ParseUint(attr(child, text, "start-value"), 10, 30); err == nil {
				n = int(start)
			}
		}
		f.number = n
		p.blocks(f)
	}, nil)
	if f.depth == 1 {
		p.w.EndList()
	}
}

// Bound work across temporary cell and paragraph buffers, including
// whitespace that is later trimmed. Only the current expansion is pending
// in the writer. Earlier expansions may already be part of its output.
func (p *parser) admitExpansion(n uint64) bool {
	if p.err != nil {
		return false
	}
	if n > mdw.MaxOutputBytes-p.expanded {
		p.err = fmt.Errorf("%w: excessive OpenDocument expansion", model.ErrResourceLimit)
		return false
	}
	p.expanded += n
	return p.w.Admit(n)
}

func (p *parser) inline(where mdw.TextContext, lineStart *bool) string {
	var out strings.Builder
	p.walk(func(e xml.StartElement) {
		switch e.Name {
		case xml.Name{Space: text, Local: "s"}:
			count := p.repeat(e, text, "c")
			if p.admitExpansion(count) {
				out.WriteString(strings.Repeat(" ", int(count)))
			}
			p.skip()
		case xml.Name{Space: text, Local: "tab"}:
			out.WriteByte('\t')
			p.skip()
		case xml.Name{Space: text, Local: "line-break"}:
			if where == mdw.Inline {
				out.WriteString("  \n")
				*lineStart = true
			} else {
				out.WriteString("<br>")
			}
			p.skip()
		case xml.Name{Space: text, Local: "a"}, xml.Name{Space: drawing, Local: "a"}:
			out.WriteString(mdw.Link(p.inline(where, lineStart), attr(e, xlink, "href")))
		case xml.Name{Space: text, Local: "note"}:
			out.WriteString(p.note(e))
		case xml.Name{Space: text, Local: "span"}:
			name := attr(e, text, "style-name")
			s := p.styles[name]
			if !p.opts.IncludeHidden && (s.hidden || attr(e, text, "display") == "none") {
				p.skip()
				return
			}
			value := p.inline(where, lineStart)
			marker := ""
			if s.weight == "bold" || name == "Strong_20_Emphasis" {
				marker = "**"
			}
			if s.italic == "italic" || name == "Emphasis" {
				marker += "*"
			}
			if trimmed := strings.TrimSpace(value); marker != "" && trimmed != "" {
				value = strings.Replace(value, trimmed, marker+trimmed+marker, 1)
			}
			out.WriteString(value)
		case xml.Name{Space: drawing, Local: "object"}:
			out.WriteString(p.object(e))
		case xml.Name{Space: drawing, Local: "image"}:
			out.WriteString(p.image(e))
		case xml.Name{Space: "urn:oasis:names:tc:opendocument:xmlns:svg-compatible:1.0", Local: "desc"}:
			// Alternate descriptions belong to the frame, not adjacent prose.
			p.skip()
		case xml.Name{Space: office, Local: "annotation"}, xml.Name{Space: office, Local: "binary-data"},
			xml.Name{Space: text, Local: "deletion"}, xml.Name{Space: text, Local: "ruby-text"}:
			p.skip()
		default:
			out.WriteString(p.inline(where, lineStart))
		}
	}, func(b []byte) {
		out.WriteString(mdw.EscapeFragment(string(b), where, lineStart))
	})
	return out.String()
}

// A citation is a display label and can restart on every page. Assign
// unambiguous labels while keeping the note body out of the paragraph.
func (p *parser) note(e xml.StartElement) string {
	parent, inCell := p.w, p.inCell
	p.w, p.inCell = mdw.New(), false
	p.walk(func(child xml.StartElement) {
		if child.Name == (xml.Name{Space: text, Local: "note-body"}) {
			p.blocks(flow{})
		} else {
			p.skip()
		}
	}, nil)
	body := p.w.String()
	p.w, p.inCell = parent, inCell
	if p.err != nil || body == "" {
		return ""
	}
	var label string
	if attr(e, text, "note-class") == "endnote" {
		p.endnotes++
		label = "endnote-" + strconv.Itoa(p.endnotes)
	} else {
		p.footnotes++
		label = strconv.Itoa(p.footnotes)
	}
	if p.notes == nil {
		p.notes = mdw.New()
	}
	p.notes.Footnote(label, body)
	p.err = p.notes.Err()
	return "[^" + label + "]"
}

func (p *parser) image(e xml.StartElement) string {
	p.skip()
	if p.opts.SkipImages || p.err != nil {
		return ""
	}
	name := partName(e)
	if !p.pkg.Has(name) {
		return ""
	}
	// A frame may contain both an editable object and several fallback
	// renderings. Return only images from the package, never remote targets.
	switch strings.ToLower(path.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".svg", ".bmp", ".tiff", ".tif", ".webp":
	default:
		return ""
	}
	if !p.images[name] {
		entry, err := p.pkg.Read(name)
		if err != nil {
			p.err = err
			return ""
		}
		p.images[name] = true
		p.doc.Attachments = append(p.doc.Attachments, model.Attachment{
			Name: name, MediaType: entry.MediaType, Inline: true, Data: entry.Data,
		})
	}
	return "!" + mdw.Link(mdw.EscapeInline(path.Base(name)), name)
}

func (p *parser) repeat(e xml.StartElement, space, key string) uint64 {
	value := attr(e, space, key)
	if value == "" {
		return 1
	}
	n, err := strconv.ParseUint(value, 10, 32)
	if err != nil || n == 0 {
		p.err = fmt.Errorf("%w: invalid %s count %q", model.ErrResourceLimit, key, value)
		return 0
	}
	return n
}

func partName(e xml.StartElement) string {
	ref, err := url.Parse(attr(e, xlink, "href"))
	if err != nil || ref.IsAbs() || ref.Host != "" || strings.HasPrefix(ref.Path, "/") {
		return ""
	}
	name := path.Clean(ref.Path)
	if name == "." || name == ".." || strings.HasPrefix(name, "../") {
		return ""
	}
	return name
}

// OpenDocument stores charts and formulas in separate subdocuments.
// Render a chart once. Reuse a formula wherever the author placed it.
// A subdocument cannot recursively load more objects.
func (p *parser) object(e xml.StartElement) string {
	p.skip()
	name := partName(e)
	if p.err != nil || p.objects == nil || name == "" {
		return ""
	}
	if cached, ok := p.objects[name]; ok {
		if !p.admitExpansion(uint64(len(cached))) {
			return ""
		}
		return cached
	}
	p.objects[name] = ""
	part := path.Join(name, "content.xml")
	if !p.pkg.Has(part) {
		return ""
	}
	entry, err := p.pkg.Read(part)
	if err != nil {
		p.err = err
		return ""
	}
	sub := &parser{
		ctx: p.ctx, pkg: p.pkg, doc: &model.Document{}, opts: Options{SkipImages: true},
		dec: xml.NewDecoder(bytes.NewReader(entry.Data)), w: mdw.New(),
		styles: make(map[string]formatting), numbered: make(map[string]map[int]bool),
	}
	sub.readDocument("chart", true)
	if sub.err == nil {
		sub.err = sub.w.Err()
	}
	if sub.err != nil {
		if errors.Is(sub.err, model.ErrResourceLimit) || p.ctx.Err() != nil {
			p.err = sub.err
		}
		return ""
	}
	if sub.formula != "" && p.admitExpansion(uint64(len(sub.formula))+2) {
		p.objects[name] = "$" + sub.formula + "$"
		return p.objects[name]
	}
	if chart := strings.TrimSpace(sub.w.String()); chart != "" && !p.inCell && p.admitExpansion(uint64(len(chart))+4) {
		return "\n\n" + chart + "\n\n"
	}
	return ""
}

const mathNS = "http://www.w3.org/1998/Math/MathML"

func (p *parser) mathElement(e xml.StartElement) string {
	var text strings.Builder
	var args []string
	p.walk(func(child xml.StartElement) {
		if child.Name.Space != mathNS || child.Name.Local == "annotation" || child.Name.Local == "annotation-xml" {
			p.skip()
			return
		}
		args = append(args, p.mathElement(child))
	}, func(b []byte) {
		text.Write(b)
	})
	return latex.MathML(e.Name.Local, text.String(), args)
}
