package shared

import (
	"strings"
	"testing"
	"unicode/utf8"

	"pgregory.net/rapid"
)

// TestValidIDGrammarProp: ValidID accepts exactly the strings of the documented grammar, 1..64 characters
// of A-Z a-z 0-9 . _ : - that start with a letter or a digit.
func TestValidIDGrammarProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		good := rapid.StringMatching(`[A-Za-z0-9][A-Za-z0-9._:-]{0,63}`).Draw(t, "good")
		if !ValidID(good) {
			t.Fatalf("ValidID(%q) = false for a string of the grammar", good)
		}
		s := rapid.String().Draw(t, "any")
		want := len(s) >= 1 && len(s) <= MaxID && strings.ContainsRune("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789", rune(s[0]))
		for i := 0; want && i < len(s); i++ {
			want = strings.ContainsRune("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789._:-", rune(s[i]))
		}
		if ValidID(s) != want {
			t.Fatalf("ValidID(%q) = %v, want %v", s, !want, want)
		}
	})
}

// TestValidTextNProp: accepted text is non-blank, trimmed, within the limit and free of control
// characters; and any such text is accepted.
func TestValidTextNProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		limit := rapid.IntRange(1, 40).Draw(t, "limit")
		s := rapid.String().Draw(t, "s")
		if ValidTextN(s, limit) {
			if s == "" || s != strings.TrimSpace(s) || utf8.RuneCountInString(s) > limit || strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
				t.Fatalf("ValidTextN(%q, %d) accepted", s, limit)
			}
		}
		clean := rapid.StringMatching(`[A-Za-z0-9]([A-Za-z0-9 ]{0,38}[A-Za-z0-9])?`).Draw(t, "clean")
		if utf8.RuneCountInString(clean) <= limit && !ValidTextN(clean, limit) {
			t.Fatalf("ValidTextN(%q, %d) rejected clean text", clean, limit)
		}
		if utf8.RuneCountInString(clean) > limit && ValidTextN(clean, limit) {
			t.Fatalf("ValidTextN(%q, %d) accepted text over the limit", clean, limit)
		}
	})
}
