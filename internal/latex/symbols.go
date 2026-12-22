// Package latex renders equations from Office and web documents.
package latex

import "strings"

// A trailing space keeps a command separate from the next symbol.
var mathSymbols = map[rune]string{
	'<': "\\lt ", '>': "\\gt ", '|': "\\vert ", '−': "-", '^': "\\hat{}", '~': "\\sim ",
	// Lowercase Greek.
	'α': "\\alpha ", 'β': "\\beta ", 'γ': "\\gamma ", 'δ': "\\delta ",
	'ε': "\\epsilon ", 'ζ': "\\zeta ", 'η': "\\eta ", 'θ': "\\theta ",
	'ι': "\\iota ", 'κ': "\\kappa ", 'λ': "\\lambda ", 'μ': "\\mu ",
	'ν': "\\nu ", 'ξ': "\\xi ", 'π': "\\pi ", 'ρ': "\\rho ",
	'σ': "\\sigma ", 'τ': "\\tau ", 'υ': "\\upsilon ", 'φ': "\\phi ",
	'χ': "\\chi ", 'ψ': "\\psi ", 'ω': "\\omega ",
	'ϑ': "\\vartheta ", 'ϕ': "\\varphi ", 'ϱ': "\\varrho ", 'ς': "\\varsigma ",

	// Uppercase Greek.
	'Γ': "\\Gamma ", 'Δ': "\\Delta ", 'Θ': "\\Theta ", 'Λ': "\\Lambda ",
	'Ξ': "\\Xi ", 'Π': "\\Pi ", 'Σ': "\\Sigma ", 'Υ': "\\Upsilon ",
	'Φ': "\\Phi ", 'Ψ': "\\Psi ", 'Ω': "\\Omega ",

	// Binary operators and relations.
	'×': "\\times ", '÷': "\\div ", '±': "\\pm ", '∓': "\\mp ",
	'⋅': "\\cdot ", '∗': "\\ast ", '⊕': "\\oplus ", '⊗': "\\otimes ",
	'≠': "\\neq ", '≤': "\\leq ", '≥': "\\geq ", '≈': "\\approx ",
	'≡': "\\equiv ", '∼': "\\sim ", '≅': "\\cong ", '∝': "\\propto ",
	'≪': "\\ll ", '≫': "\\gg ",

	// Set and logic.
	'∈': "\\in ", '∉': "\\notin ", '⊂': "\\subset ", '⊃': "\\supset ",
	'⊆': "\\subseteq ", '⊇': "\\supseteq ", '∪': "\\cup ", '∩': "\\cap ",
	'∅': "\\emptyset ", '∀': "\\forall ", '∃': "\\exists ",
	'∧': "\\land ", '∨': "\\lor ", '¬': "\\neg ",

	// Arrows.
	'→': "\\rightarrow ", '←': "\\leftarrow ", '↔': "\\leftrightarrow ",
	'⇒': "\\Rightarrow ", '⇐': "\\Leftarrow ", '⇔': "\\Leftrightarrow ",
	'↦': "\\mapsto ",

	// Calculus and misc.
	'∞': "\\infty ", '∂': "\\partial ", '∇': "\\nabla ", '√': "\\sqrt ",
	'∫': "\\int ", '∑': "\\sum ", '∏': "\\prod ", '∮': "\\oint ",
	'°': "^{\\circ}", '′': "'", '″': "''",
	'ℓ': "\\ell ", 'ℏ': "\\hbar ", 'ℵ': "\\aleph ",
	'ℝ': "\\mathbb{R}", 'ℕ': "\\mathbb{N}", 'ℤ': "\\mathbb{Z}",
	'ℚ': "\\mathbb{Q}", 'ℂ': "\\mathbb{C}",
	'…': "\\ldots ", '⋯': "\\cdots ", '⋮': "\\vdots ", '⋱': "\\ddots ",
	'∠': "\\angle ", '∴': "\\therefore ", '∵': "\\because ",

	// Spaces Word emits inside equations.
	' ': " ", ' ': "\\,", ' ': "\\;",
}

// Escape converts literal equation characters to LaTeX, mapping symbols
// that have commands and escaping the characters LaTeX reserves.
func Escape(s string) string {
	var b strings.Builder
	for _, r := range s {
		if cmd, ok := mathSymbols[r]; ok {
			b.WriteString(cmd)
			continue
		}
		switch r {
		case '{', '}', '%', '$', '&', '#', '_':
			b.WriteByte('\\')
			b.WriteRune(r)
		case '\\':
			b.WriteString("\\backslash ")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
