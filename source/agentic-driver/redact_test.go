package agentic

import "testing"

func TestRedactMatchesAKnownSecretByItsLength(t *testing.T) {
	for name, tc := range map[string]struct{ in, secret, want string }{
		"eight bytes are removed inside a word": {"x12345678y", "12345678", "x[REDACTED]y"},
		// A second, whole-word pass would match inside the placeholder.
		"eight bytes are replaced once":     {"pin REDACTED here", "REDACTED", "pin [REDACTED] here"},
		"short secret at the start":         {"4839 rejected", "4839", "[REDACTED] rejected"},
		"text after the last match is kept": {"a 4839 b 4839 c", "4839", "a [REDACTED] b [REDACTED] c"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := redact(tc.in, tc.secret); got != tc.want {
				t.Errorf("redact(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// A short secret stands as a word unless an ASCII letter, digit or underscore
// touches it. The bytes on both edges of each range are checked on both sides.
func TestShortSecretsAreBoundedByWordBytes(t *testing.T) {
	const secret = "#48#"
	for _, c := range "_09azAZ" {
		for _, in := range []string{string(c) + secret, secret + string(c)} {
			if got := redact(in, secret); got != in {
				t.Errorf("redact(%q) = %q, want it unchanged", in, got)
			}
		}
	}
	for _, c := range " /:@[^`{~" {
		n := string(c)
		if got, want := redact(n+secret+n, secret), n+redactPlaceholder+n; got != want {
			t.Errorf("redact(%q) = %q, want %q", n+secret+n, got, want)
		}
	}
}
