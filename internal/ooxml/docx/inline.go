package docx

import (
	"strings"

	"github.com/adrianliechti/go-extract/internal/mdw"
	"github.com/adrianliechti/go-extract/internal/ooxml/media"
	"github.com/adrianliechti/go-extract/internal/ooxml/opc"
)

// imageRef is an image discovered while rendering a paragraph.
type imageRef struct {
	alt string
	src string
}

// inlineText renders a paragraph's runs to Markdown, emitting emphasis markers
// around contiguous spans that share formatting rather than per run, so
// "**bo**​**ld**" collapses to "**bold**".
func (c *converter) inlineText(p *paragraph) string {
	context := mdw.Inline
	if _, heading := c.styles.paragraphHeading(p, c.styles.paragraphStyle(p.styleID())); heading {
		context = mdw.Heading
	}
	return c.inlineTextContext(p, context)
}

func (c *converter) inlineTextContext(p *paragraph, context mdw.TextContext) string {
	var b strings.Builder
	lineStart := true
	styleID := c.styles.paragraphStyle(p.styleID())

	// Track the currently open emphasis so adjacent runs with matching
	// formatting share one pair of markers.
	var openBold, openItalic, openStrike bool
	var pendingSpace strings.Builder
	flushSpace := func() {
		b.WriteString(mdw.EscapeFragment(pendingSpace.String(), context, &lineStart))
		pendingSpace.Reset()
	}

	closeAll := func() {
		if openStrike {
			b.WriteString("~~")
			openStrike = false
		}
		if openItalic {
			b.WriteString("*")
			openItalic = false
		}
		if openBold {
			b.WriteString("**")
			openBold = false
		}
	}

	emitText := func(r *run, linkTarget string) {
		if !c.w.Admit(uint64(b.Len()) + uint64(pendingSpace.Len()) + uint64(len(r.Text))) {
			return
		}
		txt := r.Text
		if txt == "" {
			return
		}

		// Emphasis markers must sit inside the text, not around whitespace, or
		// Markdown will not recognise them.
		lead, core, trail := splitSpace(txt)
		if core == "" {
			pendingSpace.WriteString(txt)
			return
		}

		code := r.isCode()
		wantBold := r.bold() && linkTarget == "" && !code
		wantItalic := r.italic() && linkTarget == "" && !code
		wantStrike := r.strike() && linkTarget == "" && !code

		if openBold != wantBold || openItalic != wantItalic || openStrike != wantStrike {
			closeAll()
		}
		// Delay trailing whitespace until the next run's formatting is known:
		// it belongs inside a continuing span, outside a closing delimiter.
		flushSpace()
		b.WriteString(mdw.EscapeFragment(lead, context, &lineStart))
		if wantBold && !openBold {
			b.WriteString("**")
			openBold = true
		}
		if wantItalic && !openItalic {
			b.WriteString("*")
			openItalic = true
		}
		if wantStrike && !openStrike {
			b.WriteString("~~")
			openStrike = true
		}

		if code {
			core = mdw.CodeSpan(strings.ReplaceAll(strings.ReplaceAll(core, "\r", " "), "\n", " "))
			if context == mdw.TableCell {
				core = strings.ReplaceAll(core, "|", `\|`)
			}
			lineStart = false
		} else {
			core = mdw.EscapeFragment(core, context, &lineStart)
		}

		if v := r.RPr.VertAlign; v != nil {
			switch v.Val {
			case "superscript":
				core = "<sup>" + core + "</sup>"
			case "subscript":
				core = "<sub>" + core + "</sub>"
			}
		}
		if linkTarget != "" {
			core = mdw.Link(core, linkTarget)
		}
		if !c.w.Admit(uint64(b.Len()) + uint64(len(core))) {
			return
		}
		b.WriteString(core)
		pendingSpace.WriteString(trail)
	}

	emit := func(source *run, target string) {
		format := c.styles.runFormatting(styleID, source.RPr)
		if format.Vanish.on() && !c.opts.IncludeHidden {
			return
		}
		r := run{RPr: &format}
		for _, ref := range source.Notes {
			r.Text = ref.before
			emitText(&r, target)
			if n := c.notes[ref.label]; n != nil {
				closeAll()
				flushSpace()
				b.WriteString("[^" + ref.label + "]")
				lineStart = false
				if !n.referenced {
					n.referenced = true
					c.noteOrder = append(c.noteOrder, n)
				}
			}
		}
		r.Text = source.Text
		emitText(&r, target)
	}

	for _, item := range p.Content {
		switch {
		case item.Run != nil:
			emit(item.Run, "")
		case item.Link != nil:
			closeAll()
			target := c.linkTarget(item.Link)
			for i := range item.Link.Runs {
				emit(&item.Link.Runs[i], target)
			}
		case item.Math != nil:
			closeAll()
			flushSpace()
			delim := "$"
			if item.Math.display {
				delim = "$$"
			}
			if b.Len() > 0 && !strings.HasSuffix(b.String(), " ") {
				b.WriteString(" ")
			}
			b.WriteString(delim + item.Math.latex + delim)
		}
	}
	closeAll()
	flushSpace()

	return strings.TrimRight(b.String(), " \t")
}

// splitSpace separates leading and trailing whitespace from the core text.
func splitSpace(s string) (lead, core, trail string) {
	core = strings.TrimLeft(s, " \t")
	lead = s[:len(s)-len(core)]
	trimmed := strings.TrimRight(core, " \t")
	trail = core[len(trimmed):]
	return lead, trimmed, trail
}

func (r *run) bold() bool {
	return r.RPr != nil && r.RPr.Bold.on()
}

func (r *run) italic() bool {
	return r.RPr != nil && r.RPr.Italic.on()
}

func (r *run) strike() bool {
	return r.RPr != nil && r.RPr.Strike.on()
}

// isCode reports a monospace run, which Word expresses through the font
// rather than a dedicated style.
func (r *run) isCode() bool {
	if r.RPr == nil || r.RPr.RFonts == nil {
		return false
	}
	switch strings.ToLower(r.RPr.RFonts.ASCII) {
	case "consolas", "courier", "courier new", "menlo", "monaco", "sf mono":
		return true
	}
	return false
}

// linkTarget resolves a hyperlink to a URL or an in-document anchor.
func (c *converter) linkTarget(h *hyperlink) string {
	if h.ID != "" {
		if rel, ok := c.rels[h.ID]; ok && rel.Type == opc.RelHyperlink {
			return rel.Resolve()
		}
	}
	if h.Anchor != "" {
		return "#" + h.Anchor
	}
	return ""
}

// resolveImage selects an available blip source and collects the image.
func (c *converter) resolveImage(blip media.Blip, alt string) (imageRef, bool) {
	name, ok := c.images.AddBlip(blip, c.rels)
	if !ok {
		return imageRef{}, false
	}
	if alt == "" {
		alt = "image"
	}
	return imageRef{alt: alt, src: c.images.Link(name)}, true
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
