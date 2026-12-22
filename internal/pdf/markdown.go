package pdf

import (
	"slices"
	"sort"
	"strings"
	"unicode"
)

// MarkdownOptions controls Markdown emission.
type MarkdownOptions struct {
	// FormatBold emits ** around bold runs.
	FormatBold bool
	// FormatItalic emits * around italic runs.
	FormatItalic bool
	// FormatUnderline emits <u> around underlined runs.
	FormatUnderline bool
	// IncludeImages emits a placeholder for each image XObject.
	IncludeImages bool
	// BaseFontSize overrides the detected body text size. Zero means detect.
	BaseFontSize float32
}

// DefaultMarkdownOptions matches the reference implementation's defaults.
func DefaultMarkdownOptions() MarkdownOptions {
	return MarkdownOptions{
		FormatBold:      true,
		FormatItalic:    true,
		FormatUnderline: true,
	}
}

// block is one emitted unit of Markdown: a heading, paragraph, or list item.
type blockKind uint8

const (
	blockParagraph blockKind = iota
	blockHeading
	blockList
	blockImage
	blockField
	blockCode
	blockTable
)

type block struct {
	kind  blockKind
	level int // heading level, 1-6
	text  string
	page  uint32
	// y and fontSize carry the source line's geometry so paragraph joining can
	// tell a wrapped line from the start of a new paragraph.
	y        float32
	fontSize float32
	// indent is the line's left edge, used to spot indented paragraph starts.
	indent float32
}

// toMarkdown converts grouped lines into Markdown.
func toMarkdown(lines []TextLine, stats fontStats, opts MarkdownOptions) string {
	blocks := classifyLines(lines, stats, opts)
	blocks = joinParagraphs(blocks)
	return renderBlocks(blocks)
}

// classifyLines turns each line into a block, deciding heading level from the
// line's font size relative to the document's body size.
func classifyLines(lines []TextLine, stats fontStats, opts MarkdownOptions) []block {
	base := stats.bodySize
	if opts.BaseFontSize > 0 {
		base = opts.BaseFontSize
	}

	blocks := make([]block, 0, len(lines))
	for i := range lines {
		line := &lines[i]
		if len(line.Items) == 1 && line.Items[0].layoutTable != nil {
			table := line.Items[0].layoutTable
			text := tableToMarkdown(table)
			if text != "" {
				blocks = append(blocks, block{
					kind: blockTable, text: text, page: line.Page, y: line.Y,
					fontSize: line.Items[0].FontSize, indent: line.Items[0].X,
				})
			}
			continue
		}
		plain := strings.TrimSpace(line.Text())
		if plain == "" {
			continue
		}

		geom := block{
			page:     line.Page,
			y:        line.Y,
			fontSize: line.Items[0].FontSize,
			indent:   line.Items[0].X,
		}

		if isImagePlaceholder(line) {
			if opts.IncludeImages {
				b := geom
				b.kind, b.text = blockImage, plain
				blocks = append(blocks, b)
			}
			continue
		}

		// Classify plain text before introducing style delimiters. Removing
		// Markdown markers afterwards also erases literal multiplication,
		// pointer types and wildcard expressions in the source.
		switch {
		case slices.ContainsFunc(line.Items, func(item TextItem) bool { return item.Type.Kind == KindFormField }):
			geom.kind, geom.text = blockField, plain
		case isListItem(plain):
			geom.kind = blockList
			geom.text = formatListItem(line.TextWithFormatting(opts.FormatBold, opts.FormatItalic, opts.FormatUnderline))
		case isCodeLine(line, plain):
			geom.kind, geom.text = blockCode, plain
		default:
			if level := headingLevel(line, plain, base); level > 0 {
				geom.kind, geom.level, geom.text = blockHeading, level, plain
			} else {
				geom.kind = blockParagraph
				geom.text = strings.TrimSpace(line.TextWithFormatting(opts.FormatBold, opts.FormatItalic, opts.FormatUnderline))
			}
		}
		blocks = append(blocks, geom)
	}
	return blocks
}

// headingLevel returns the heading level for a line, or 0 if it is body text.
//
// Size relative to the body font is the primary signal, since PDFs carry no
// structural markup. A wholly bold line at body size is treated as a minor
// heading only when it is short enough not to be a bold sentence.
func headingLevel(line *TextLine, text string, base float32) int {
	if base <= 0 || len(line.Items) == 0 {
		return 0
	}
	// A line ending in sentence punctuation is prose, however it is set.
	if r, ok := lastRune(text); ok && (r == '.' || r == ',' || r == ';' || r == ':') {
		return 0
	}
	// Headings are short. The bound is generous because wrapped headings and
	// numbered section titles run long.
	if len([]rune(text)) > 120 {
		return 0
	}

	size := line.Items[0].FontSize
	ratio := size / base

	switch {
	case ratio >= 1.8:
		return 1
	case ratio >= 1.5:
		return 2
	case ratio >= 1.25:
		return 3
	case ratio >= 1.1:
		return 4
	}

	// Same-size bold lines read as sub-headings when short and not prose.
	if allBold(line) && len([]rune(text)) <= 60 && countWords(text) <= 10 {
		return 4
	}
	return 0
}

func allBold(line *TextLine) bool {
	for i := range line.Items {
		if strings.TrimSpace(line.Items[i].Text) == "" {
			continue
		}
		if !line.Items[i].IsBold {
			return false
		}
	}
	return len(line.Items) > 0
}

// isImagePlaceholder reports a line consisting solely of an image item.
func isImagePlaceholder(line *TextLine) bool {
	return len(line.Items) == 1 && line.Items[0].Type.Kind == KindImage
}

// isCodeLine recognizes high-confidence source-code syntax. It deliberately
// avoids generic parentheses and punctuation so ordinary prose is not fenced.
func isCodeLine(line *TextLine, text string) bool {
	// An inline identifier in a different font is common in prose.
	allMono := len(line.Items) > 0
	for i := range line.Items {
		if !isMonospaceFont(line.Items[i].baseFont) {
			allMono = false
			break
		}
	}
	if allMono {
		return true
	}
	t := strings.TrimSpace(text)
	if t == "" {
		return false
	}
	for _, prefix := range []string{"print(", "printf(", "fmt.", "console."} {
		if strings.HasPrefix(t, prefix) {
			return true
		}
	}
	return strings.Contains(t, " := ") || strings.Contains(t, " => ") ||
		(strings.HasSuffix(t, ";") && strings.ContainsAny(t, "()={}"))
}

func isMonospaceFont(name string) bool {
	name = strings.ToLower(name)
	for _, pattern := range []string{
		"courier", "consolas", "monaco", "menlo", "mono", "fixed", "terminal",
		"typewriter", "source code", "fira code", "jetbrains", "inconsolata",
		"dejavu sans mono", "liberation mono",
	} {
		if strings.Contains(name, pattern) {
			return true
		}
	}
	return false
}

// isListItem reports text opening with a bullet, number, or letter marker.
func isListItem(text string) bool {
	t := strings.TrimLeft(text, " \t")

	for _, p := range []string{"• ", "- ", "* ", "○ ", "● ", "◦ "} {
		if strings.HasPrefix(t, p) {
			return true
		}
	}

	// A decimal, version number or initial inside a word is not a list.
	marker, _, ok := strings.Cut(t, " ")
	if !ok {
		return false
	}
	if len(marker) == 3 && marker[0] == '(' && marker[2] == ')' {
		return isASCIILetter(rune(marker[1])) || isASCIIDigit(rune(marker[1]))
	}
	if len(marker) < 2 || len(marker) > 10 || !strings.HasSuffix(marker, ".") && !strings.HasSuffix(marker, ")") {
		return false
	}
	prefix := marker[:len(marker)-1]
	if len(prefix) == 1 && isASCIILetter(rune(prefix[0])) {
		return true
	}
	for _, r := range prefix {
		if !isASCIIDigit(r) {
			return false
		}
	}
	return true
}

// formatListItem rewrites a bullet marker as a Markdown dash, leaving numbered
// and lettered markers alone because Markdown renders those natively.
func formatListItem(text string) string {
	t := strings.TrimLeft(text, " \t")

	for _, bullet := range []string{"•", "○", "●", "◦"} {
		if rest, ok := strings.CutPrefix(t, bullet); ok {
			return "- " + strings.TrimLeft(rest, " \t")
		}
		// A bullet inside a leading style run ("**● Label:** rest") must move
		// outside the wrapper, or Markdown will not see a list item at all.
		for _, wrapper := range []string{"**", "*", "<u>"} {
			if after, ok := strings.CutPrefix(t, wrapper); ok {
				if rest, ok := strings.CutPrefix(after, bullet); ok {
					closing := wrapper
					if wrapper == "<u>" {
						closing = "</u>"
					}
					if tail, ok := strings.CutPrefix(rest, closing); ok {
						return "- " + strings.TrimLeft(tail, " \t")
					}
					return "- " + wrapper + strings.TrimLeft(rest, " \t")
				}
			}
		}
	}

	return t
}

// joinParagraphs merges consecutive paragraph blocks on the same page into one,
// undoing the line wrapping of the original layout. A line ending in a hyphen
// is treated as a split word.
func joinParagraphs(blocks []block) []block {
	leading := typicalLeading(blocks)
	out := blocks[:0]
	for i := 0; i < len(blocks); {
		paragraph := blocks[i]
		i++
		if paragraph.kind == blockParagraph {
			// Join each line once. Repeatedly appending to the accumulated
			// string would copy an entire long paragraph for every line.
			var b strings.Builder
			first, last := i, paragraph.text
			for i < len(blocks) {
				next := &blocks[i]
				if next.kind != blockParagraph || next.page != paragraph.page ||
					startsNewParagraph(&paragraph, next, leading) || !continuesParagraph(last, next.text) {
					break
				}
				if strings.HasSuffix(last, "-") {
					b.WriteString(strings.TrimSuffix(last, "-"))
				} else {
					b.WriteString(last)
					b.WriteByte(' ')
				}
				paragraph.y, last = next.y, next.text
				i++
			}
			if i > first {
				b.WriteString(last)
				paragraph.text = b.String()
			}
		}
		out = append(out, paragraph)
	}
	return out
}

// startsNewParagraph reports a geometric break between two consecutive lines:
// extra leading, a size change, or a first-line indent.
//
// Word processors separate paragraphs by adding space rather than by any
// marker, so the vertical gap is the primary signal. It is measured against the
// larger of the two font sizes, since leading scales with type size.
func startsNewParagraph(prev, next *block, leading float32) bool {
	size := maxF32(prev.fontSize, next.fontSize)
	if size <= 0 {
		return false
	}
	// Reading down one column and returning to the top of the next produces an
	// upward Y jump. Never merge prose across that column-flow boundary.
	if next.y > prev.y+size*.5 {
		return true
	}

	// A size change mid-flow is a new block, not a wrapped line.
	if absF32(prev.fontSize-next.fontSize) > size*0.15 {
		return true
	}

	// Lines run down the page, so the gap is the drop in baseline. Compare it
	// against the document's own typical leading rather than a fixed multiple
	// of the type size: documents set their line spacing very differently, and
	// what marks a paragraph is spacing beyond that document's normal.
	if gap := prev.y - next.y; gap > leading*1.5 {
		return true
	}

	// A first-line indent relative to the previous line also opens a paragraph,
	// but only when the previous line ran full width — otherwise a short
	// wrapped line would look like an indent.
	return next.indent > prev.indent+size*0.75
}

// continuesParagraph reports whether the next line continues the previous one
// rather than starting a new paragraph. A previous line closed by sentence
// punctuation and a next line opening with a capital reads as a new paragraph.
func continuesParagraph(prev, next string) bool {
	last, ok := lastRune(prev)
	if !ok {
		return false
	}
	if last == '-' {
		return true
	}
	if last != '.' && last != '!' && last != '?' {
		return true
	}

	first, ok := firstRune(next)
	return ok && !unicode.IsUpper(first)
}

// renderBlocks emits the final Markdown, separating blocks by blank lines and
// keeping consecutive list items tight.
func renderBlocks(blocks []block) string {
	var b strings.Builder
	for i := 0; i < len(blocks); i++ {
		blk := blocks[i]
		if i > 0 {
			if blk.kind == blockList && blocks[i-1].kind == blockList {
				b.WriteByte('\n')
			} else {
				b.WriteString("\n\n")
			}
		}
		switch blk.kind {
		case blockHeading:
			b.WriteString(strings.Repeat("#", blk.level))
			b.WriteByte(' ')
			b.WriteString(blk.text)
		case blockCode:
			// A line of backticks inside a sample cannot close its fence.
			end, width := i, 3
			for end < len(blocks) && blocks[end].kind == blockCode {
				line := strings.TrimSpace(blocks[end].text)
				width = max(width, len(line)-len(strings.TrimLeft(line, "`"))+1)
				end++
			}
			fence := strings.Repeat("`", width)
			b.WriteString(fence)
			for _, line := range blocks[i:end] {
				b.WriteByte('\n')
				b.WriteString(line.text)
			}
			b.WriteByte('\n')
			b.WriteString(fence)
			i = end - 1
		case blockTable:
			b.WriteString(strings.TrimRight(blk.text, "\n"))
		default:
			b.WriteString(blk.text)
		}
	}

	if b.Len() > 0 {
		b.WriteByte('\n')
	}
	return b.String()
}

func isASCIILetter(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
}

func countWords(s string) int { return len(strings.Fields(s)) }

// typicalLeading estimates a document's normal line spacing: the median
// baseline drop between consecutive body lines. Paragraph breaks are then
// spacing beyond this document's own normal, rather than a fixed multiple of
// the type size, which varies far too much between documents to be useful.
func typicalLeading(blocks []block) float32 {
	var gaps []float32
	for i := 1; i < len(blocks); i++ {
		prev, cur := &blocks[i-1], &blocks[i]
		if prev.page != cur.page || prev.kind != blockParagraph || cur.kind != blockParagraph {
			continue
		}
		// Ignore column returns (negative drops) and page-scale jumps.
		if gap := prev.y - cur.y; gap > 0 && gap < 200 {
			gaps = append(gaps, gap)
		}
	}
	if len(gaps) == 0 {
		return 0
	}
	sort.Slice(gaps, func(i, j int) bool { return gaps[i] < gaps[j] })
	return gaps[len(gaps)/2]
}
