package latex

import "strings"

// MathML renders one presentation element from its literal text and its
// already rendered children. The HTML and XML readers supply the same
// operands without needing a second document tree.
func MathML(name, text string, args []string) string {
	text = strings.Join(strings.Fields(text), " ")
	switch name {
	case "annotation", "annotation-xml", "mphantom", "script", "style":
		return ""
	case "semantics":
		// Annotations can repeat the equation in other source languages.
		if len(args) > 0 {
			return args[0]
		}
		return ""
	case "mo":
		switch text {
		case "\u2061", "\u2062", "\u2063", "\u2064":
			return " "
		case "=", "+", "−", "-", "⋅", "×", "÷", "±", "≠", "≤", "≥", "≈", "<", ">", "→":
			return " " + strings.TrimSpace(Escape(text)) + " "
		}
	case "mtext", "ms":
		if text != "" {
			return `\text{` + Escape(text) + "}"
		}
	case "mspace":
		return " "
	case "msqrt":
		return `\sqrt{` + strings.Join(args, "") + "}"
	case "mfenced":
		return "(" + strings.Join(args, ", ") + ")"
	case "mtable":
		return `\begin{matrix}` + strings.Join(args, ` \\ `) + `\end{matrix}`
	case "mtr", "mlabeledtr":
		return strings.Join(args, " & ")
	}
	if len(args) >= 2 {
		a, b := strings.TrimSpace(args[0]), strings.TrimSpace(args[1])
		switch name {
		case "mfrac":
			return `\frac{` + a + "}{" + b + "}"
		case "mroot":
			return `\sqrt[` + b + "]{" + a + "}"
		case "msup", "msub", "msubsup", "mover", "munder", "munderover":
			if strings.ContainsAny(a, " ^_") {
				a = "{" + a + "}"
			}
			if name == "msup" || name == "mover" {
				return a + "^{" + b + "}"
			}
			result := a + "_{" + b + "}"
			if len(args) == 3 {
				result += "^{" + strings.TrimSpace(args[2]) + "}"
			}
			return result
		}
	}
	if len(args) == 0 {
		return Escape(text)
	}
	return strings.Join(args, "")
}
