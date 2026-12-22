package latex

import "testing"

func TestEscape(t *testing.T) {
	tests := []struct{ in, want string }{
		{"x", "x"},
		{"50%", `50\%`},
		{"a_b", `a\_b`},
		{"{x}", `\{x\}`},
		{"$", `\$`},
	}
	for _, tc := range tests {
		if got := Escape(tc.in); got != tc.want {
			t.Errorf("Escape(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
