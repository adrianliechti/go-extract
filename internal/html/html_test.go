package html_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/adrianliechti/go-extract/internal/html"
)

func TestConvertDocumentWithTitleBaseURLAndTable(t *testing.T) {
	source := `<!doctype html>
<html>
  <head><title>Quarterly Report</title><base href="https://example.com/docs/"></head>
  <body>
    <h1>Report</h1>
    <p>An <strong>important</strong> <a href="details">update</a>.</p>
    <table><thead><tr><th>Name</th><th>Value</th></tr></thead><tbody><tr><td>Count</td><td>42</td></tr></tbody></table>
  </body>
</html>`

	doc, err := html.ConvertString(source, html.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if doc.Title != "Quarterly Report" {
		t.Fatalf("Title = %q", doc.Title)
	}
	for _, want := range []string{
		"# Report",
		"**important**",
		"[update](https://example.com/docs/details)",
		"| Name",
		"| Count",
	} {
		if !strings.Contains(doc.Markdown, want) {
			t.Errorf("Markdown missing %q:\n%s", want, doc.Markdown)
		}
	}
}

func TestConvertDecodesDeclaredCharset(t *testing.T) {
	doc, err := html.Convert(
		[]byte("<p>Gr\xfc\xdfe aus Z\xfcrich</p>"),
		html.Options{ContentType: "text/html; charset=iso-8859-1"},
	)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Markdown != "Grüße aus Zürich" {
		t.Fatalf("Markdown = %q", doc.Markdown)
	}
}

func TestConvertPreservesStrikethrough(t *testing.T) {
	for _, tag := range []string{"del", "s", "strike"} {
		t.Run(tag, func(t *testing.T) {
			doc, err := html.ConvertString("<p>An <"+tag+">old</"+tag+"> update.</p>", html.Options{})
			if err != nil {
				t.Fatal(err)
			}
			if doc.Markdown != "An ~~old~~ update." {
				t.Fatalf("Markdown = %q", doc.Markdown)
			}
		})
	}
}

func TestConvertPrependsTitleUnlessBodyStartsWithH1(t *testing.T) {
	for _, tc := range []struct {
		name  string
		title string
		body  string
		want  string
	}{
		{"paragraph", "Docs", "<p>Introduction</p>", "# Docs\n\nIntroduction"},
		{"leading H1", "Docs", "<h1>Guide</h1><p>Introduction</p>", "# Guide\n\nIntroduction"},
		{"leading H2", "Docs", "<h2>Details</h2>", "# Docs\n\n## Details"},
		{"later H1", "Docs", "<p>Introduction</p><h1>Guide</h1>", "# Docs\n\nIntroduction\n\n# Guide"},
		{"empty body", "Docs", "", "# Docs"},
		{"no title", "", "<p>Introduction</p>", "Introduction"},
		{"empty title", " \n\t ", "<p>Introduction</p>", "Introduction"},
		{"title whitespace and entities", "  Docs\n &amp;\t Guides  ", "<p>Introduction</p>", "# Docs & Guides\n\nIntroduction"},
		{"removed content before H1", "Docs", "<svg><text>Icon</text></svg><h1>Guide</h1>", "# Guide"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := "<html><head><title>" + tc.title + "</title></head><body>" + tc.body + "</body></html>"
			doc, err := html.ConvertString(source, html.Options{})
			if err != nil {
				t.Fatal(err)
			}
			if doc.Markdown != tc.want {
				t.Fatalf("Markdown = %q, want %q", doc.Markdown, tc.want)
			}
		})
	}
}

func TestConvertRemovesEmbeddedContent(t *testing.T) {
	for _, tc := range []struct {
		name   string
		source string
	}{
		{"svg", `<svg><title>Icon title</title><text>Icon label</text></svg>`},
		{"template", `<template><title>Template title</title><base href="https://noise.example/"><p>Template text</p></template>`},
		{"object", `<object data="widget"><p>Object fallback</p></object>`},
		{"embed", `<embed src="widget" type="application/pdf">`},
		{"script", `<script>alert("noise")</script>`},
		{"style", `<style>body { color: red; }</style>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := html.ConvertString(`<p>Before</p>`+tc.source+`<p><a href="next">After</a></p>`, html.Options{})
			if err != nil {
				t.Fatal(err)
			}
			if doc.Markdown != "Before\n\n[After](next)" || doc.Title != "" {
				t.Fatalf("Document = %#v", doc)
			}
		})
	}
}

func TestDetectHTMLAndRejectPlainText(t *testing.T) {
	if !html.Detect([]byte("<section><p>content</p></section>")) {
		t.Error("HTML fragment was not detected")
	}
	if html.Detect([]byte("plain text with 1 < 2")) {
		t.Error("plain text was detected as HTML")
	}
}

func TestMainContentAndVisibility(t *testing.T) {
	const source = `<title>Story</title><nav>Site links</nav><main>
		<h1>Feature</h1><p>Visible<span hidden>hidden</span>
		<span aria-hidden="TRUE">decorative</span><i style="DISPLAY : none !important">blank</i>
		<span style="color: red; visibility: hidden">secret</span> story.</p>
		<aside>Sidebar</aside><footer>Bottom</footer><div role="navigation">Menu</div></main>`
	for _, tc := range []struct {
		name, source, want string
	}{
		{"main", source, "# Feature\n\nVisible story."},
		{"role", `<div role="main"><h1>Title</h1><p>Article</p></div><p>Other</p>`, "# Title\n\nArticle"},
		{"article", `<p>Link</p><article><p>Body</p></article>`, "Body"},
		{"article role", `<p>Links</p><div role="article"><h2>News</h2><p>Story</p></div>`, "## News\n\nStory"},
		{"article microdata", `<header>Menu</header><div itemprop="articleBody">Story</div><p>More</p>`, "Story"},
		{"whole article", `<article><h1>Title</h1><div itemprop="articleBody">Story</div></article><p>More</p>`, "# Title\n\nStory"},
		{"multiple articles", `<article>First</article><article>Second</article>`, "First\n\nSecond"},
		{"fragment", `<p>Intro</p><aside>Keep all</aside>`, "Intro\n\nKeep all"},
		{"menu only", `<main><nav>Menu</nav></main><p>Body</p>`, "Menu\n\nBody"},
		{"placeholder", `<main></main><main>Reading</main><p>Footer</p>`, "Reading"},
		{"illustration", `<p>Home</p><main><img src="cover.png" alt="Cover"></main>`, "![Cover](cover.png)"},
		{"empty", `<main hidden>Placeholder</main><p>Fallback</p>`, "Fallback"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := html.ConvertString(tc.source, html.Options{MainContentOnly: true})
			if err != nil || doc.Markdown != tc.want {
				t.Fatalf("ConvertString = %#v, %v, want %q", doc, err, tc.want)
			}
		})
	}
	doc, err := html.ConvertString(source, html.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Site links", "Sidebar", "Bottom", "Menu", "Visible story."} {
		if !strings.Contains(doc.Markdown, want) {
			t.Errorf("missing %q in %q", want, doc.Markdown)
		}
	}
}

func TestTableStructure(t *testing.T) {
	source := `<table><caption>States</caption><tr><td>Name</td><td>Notes</td></tr>
		<tr><td>A | B</td><td>First<br>Second</td></tr></table>
		<table onclick="bad()"><tr><th colspan="2">Merged</th></tr>
		<tr><td rowspan="2"><ul><li>One</li><li>Two</li></ul></td>
		<td><table><tr><td><a href="news" style="color:red">Link</a></td></tr></table></td></tr>
		<tr><td>&lt;literal&gt; <code>a|b</code><script>noise()</script></td></tr></table>
		<table role="presentation"><tr><td>First column</td><td>Second column</td></tr></table>`
	doc, err := html.ConvertString(source, html.Options{BaseURL: "https://example.org/"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"| Name | Notes |", `| A \| B |`, "First<br>Second", "States",
		`<th colspan="2">Merged</th>`, `<td rowspan="2"><ul><li>One</li><li>Two</li>`, `<td><table>`,
		`<a href="https://example.org/news">Link</a>`, "&lt;literal&gt;", "<code>a|b</code>", "First column\n\nSecond column"} {
		if !strings.Contains(doc.Markdown, want) {
			t.Errorf("missing %q in %q", want, doc.Markdown)
		}
	}
	for _, forbidden := range []string{"onclick", "noise()", "color:red", "<script>"} {
		if strings.Contains(doc.Markdown, forbidden) {
			t.Errorf("unexpected %q in %q", forbidden, doc.Markdown)
		}
	}
}

func TestLinksImagesAndTitle(t *testing.T) {
	source := `<title>[Report](test) #</title><base href="https://ignore.example/">
		<a href="#here">here</a> <a href="../path?q=a&amp;b=1">search</a>
		<a href="mailto:me@example.org">mail</a> <img data-src="a(1) b.png" alt="pic [2]">
		<a href="javascript:alert(1)">plain link</a> <a href="javascript&amp;colon;bad">entity</a>
		<img src="data:image/png;base64,AAAA" alt="label">
		<img src="photo.jpg" alt="&lt;script&gt;test&lt;/script&gt;">
		<a href="file:///secret">private</a>`
	doc, err := html.ConvertString(source, html.Options{BaseURL: "https://example.org/docs/page.html"})
	if err != nil {
		t.Fatal(err)
	}
	if doc.Title != "[Report](test) #" {
		t.Errorf("unescaped title = %q", doc.Title)
	}
	for _, want := range []string{`# \[Report\](test) \#`, "[here](https://example.org/docs/page.html#here)",
		"[search](https://example.org/path?q=a&amp;b=1)", "[mail](mailto:me@example.org)",
		`![pic \[2\]](https://example.org/docs/a%281%29%20b.png)`, "plain link", "entity", "label", "private"} {
		if !strings.Contains(doc.Markdown, want) {
			t.Errorf("missing %q in %q", want, doc.Markdown)
		}
	}
	for _, forbidden := range []string{"javascript", "data:", "file:", "<script>", "ignore.example"} {
		if strings.Contains(doc.Markdown, forbidden) {
			t.Errorf("unexpected %q in %q", forbidden, doc.Markdown)
		}
	}
}

func TestUTF8AfterASCIIHeader(t *testing.T) {
	body := "Grüße aus Zürich 日本語"
	data := []byte("<!--" + strings.Repeat("x", 2048) + "--><p>" + body + "</p>")
	doc, err := html.Convert(data, html.Options{})
	if err != nil || doc.Markdown != body {
		t.Fatalf("Convert = %#v, %v", doc, err)
	}
}

func TestTableSpansDoNotExpandUntrustedCounts(t *testing.T) {
	source := `<table><tr><td rowspan="9999999999999" colspan="9999999999999">data</td></tr></table>`
	doc, err := html.ConvertString(source, html.Options{})
	if err != nil || doc.Markdown != "<table><tbody><tr><td>data</td></tr></tbody></table>" {
		t.Fatalf("Convert = %#v, %v", doc, err)
	}
}

func TestCodeListsAndInlineWhitespace(t *testing.T) {
	const source = "<p>Hello<strong> <b>world</b> </strong>and <em><i>friends</i></em>. " +
		"Use <code>a`b</code>.</p><pre><code class=\"language-go\">if n &lt; 4 {\n  // ```\n}\n</code></pre>" +
		"<blockquote><p>First</p><p>Second</p></blockquote>" +
		"<ol start=\"3\"><li>One</li><li value=\"7\">Two<ul><li>Nested</li></ul></li></ol>"
	doc, err := html.ConvertString(source, html.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Hello **world** and *friends*. Use ``a`b``.",
		"````go\nif n < 4 {\n  // ```\n}\n````", "> First\n> \n> Second", "3. One\n7. Two", "   - Nested"} {
		if !strings.Contains(doc.Markdown, want) {
			t.Errorf("missing %q in %q", want, doc.Markdown)
		}
	}
}

func TestMathMLAndSuperscripts(t *testing.T) {
	const eq = `<math><semantics><mrow><mi>E</mi><mo>=</mo><mi>m</mi><mo>⋅</mo><msup><mi>c</mi><mn>2</mn></msup></mrow>
	<annotation encoding="application/x-tex">alternative</annotation></semantics></math>`
	if !html.Detect([]byte(eq)) {
		t.Fatal("did not recognize a math fragment")
	}
	doc, err := html.ConvertString(`<p>Use `+eq+` with H<sub>2</sub>O<sup>+</sup>.</p>
		<math display="block"><mfrac><msqrt><mi>x</mi></msqrt><mroot><mi>y</mi><mn>3</mn></mroot></mfrac></math>
		<table><tr><td colspan="2">`+eq+`</td></tr></table>`, html.Options{})
	if err != nil {
		t.Fatal(err)
	}
	const want = "Use $E = m \\cdot c^{2}$ with H<sub>2</sub>O<sup>+</sup>.\n\n$$\\frac{\\sqrt{x}}{\\sqrt[3]{y}}$$\n\n"
	if !strings.HasPrefix(doc.Markdown, want) || strings.Count(doc.Markdown, "E = m") != 2 || strings.Contains(doc.Markdown, "alternative") {
		t.Fatalf("math markup: %q", doc.Markdown)
	}
}

func TestInlineStylePriority(t *testing.T) {
	doc, err := html.ConvertString(`<p style="display:none; display:block">Visible</p>
		<p style="visibility:hidden !important; visibility:visible">Invisible</p>
		<p style="visibility:hidden; content-visibility: visible">Invisible</p>
		<p style="display:none !important;display:inline!important">Here</p>`, html.Options{})
	if err != nil || doc.Markdown != "Visible\n\nHere" {
		t.Fatalf("inline priority: %#v, %v", doc, err)
	}
}

func TestDeclaredWindowsCharsetBeatsValidUTF8(t *testing.T) {
	for _, src := range []string{"<meta charset=windows-1252>", "<meta charset=iso-8859-1>"} {
		doc, err := html.Convert([]byte(src+"<p>\xc3\xa9</p>"), html.Options{})
		if err != nil || doc.Markdown != "Ã©" {
			t.Fatalf("declared encoding: %#v, %v", doc, err)
		}
	}
}

func FuzzHTMLConversion(f *testing.F) {
	for _, input := range []string{
		"<title>Title</title><article><h1>Text</h1></article>",
		"<table><tr><td rowspan=9><code>a|b</code><table>",
		"<main><ol start=3><li><strong>Test</li></ol></main>",
		"<base href='/report/'><a href='price?q=©'>link</a>",
		"<math><msup><mi>a</mi><mn>2</mn></msup></math>",
	} {
		f.Add([]byte(input))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 64<<10 {
			t.Skip()
		}
		d, err := html.Convert(data, html.Options{MainContentOnly: true})
		if err == nil && (!utf8.ValidString(d.Title) || !utf8.ValidString(d.Markdown)) {
			t.Error("invalid UTF-8 in extracted text")
		}
	})
}

func TestMixedTableCellContent(t *testing.T) {
	source := `<table><tr><td colspan="1"><p>One</p>Two<div><p>Three</p></div></td><td rowspan="1">A <mark>X</mark> <u>Y</u></td></tr></table>`
	d, err := html.ConvertString(source, html.Options{})
	if err != nil || d.Markdown != "| One<br>Two<br>Three | A <mark>X</mark> <u>Y</u> |\n| --- | --- |" {
		t.Fatalf("mixed cell content = %#v, %v", d, err)
	}
}
