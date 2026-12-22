package agentic

import (
	"bytes"
	"cmp"
	"encoding/json"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// redactPlaceholder replaces anything recognised as secret material.
const redactPlaceholder = "[REDACTED]"

// authHeaderPattern matches the credential inside an Authorization header, as
// a CLI would echo one back when diagnosing a rejected request.
//
// It is anchored on the header name. A bare `(bearer|basic)\s+<8 or more>` also
// matches ordinary prose — "basic authentication required" becomes
// "[REDACTED] required" — and silently eating the explanation defeats the point
// of keeping stderr at all.
var authHeaderPattern = regexp.MustCompile(
	`(?i)((?:proxy-)?authorization"?\s*[:=]\s*"?(?:bearer|basic)\s+)[A-Za-z0-9._\-+/=]{8,}`)

// keyedTokenPattern matches the `sk-` family every provider in this library
// uses: Anthropic API keys and OAuth tokens, and OpenAI's keys.
//
// Shape-based, so it catches a secret the driver was never told about — the
// ambient case, where the credential came from the caller's own environment and
// the library has no copy of it to search for.
var keyedTokenPattern = regexp.MustCompile(`sk-[A-Za-z0-9_\-]{8,}`)

// redact removes recognisable secret material from s.
//
// An authentication endpoint echoes the rejected secret back, so stderr from a
// failed invocation is credential-carrying surface regardless of what the CLI
// intended to put there. This is a backstop against mistakes, never a licence
// to pass a secret somewhere it does not belong.
//
// known is credential material the driver injected itself. It is redacted by
// exact match, which is the only thing that works for a token format no pattern
// here anticipates, in each of the forms encodedForms lists. A form shorter than
// minRedactableSecret is matched only as a whole word.
func redact(s string, known ...string) string {
	var forms []string
	for _, secret := range known {
		forms = append(forms, encodedForms(secret)...)
	}
	// Longest first: a value that is part of a longer one would otherwise be
	// replaced first and leave the rest of the longer one readable.
	slices.SortFunc(forms, func(a, b string) int {
		return cmp.Or(len(b)-len(a), strings.Compare(a, b))
	})
	forms = slices.Compact(forms)

	for _, secret := range forms {
		if len(secret) < minRedactableSecret {
			continue
		}
		s = strings.ReplaceAll(s, secret, redactPlaceholder)
	}
	s = keyedTokenPattern.ReplaceAllString(s, redactPlaceholder)
	// ${1} keeps the header name and scheme, so the line still shows that an
	// Authorization header was present and of what kind.
	s = authHeaderPattern.ReplaceAllString(s, "${1}"+redactPlaceholder)
	// Short values go last: replacing one first could split a longer secret,
	// which then no longer matches.
	for _, secret := range forms {
		if secret != "" && len(secret) < minRedactableSecret {
			s = redactWord(s, secret)
		}
	}
	return s
}

// encodedForms lists secret as written, as the body of a JSON string with and
// without HTML escaping, and query- and path-escaped. Forms may repeat. Other
// encodings, such as base64, are not listed.
func encodedForms(secret string) []string {
	forms := []string{secret, url.QueryEscape(secret), url.PathEscape(secret)}
	for _, escapeHTML := range []bool{true, false} {
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(escapeHTML)
		// Encoding a string cannot fail.
		_ = enc.Encode(secret)
		quoted := strings.TrimSuffix(b.String(), "\n")
		forms = append(forms, quoted[1:len(quoted)-1])
	}
	return forms
}

// redactWord replaces secret where it stands as a whole word: neither
// neighbouring byte is an ASCII letter, digit or underscore.
func redactWord(s, secret string) string {
	var b strings.Builder
	done := 0
	for from := 0; ; {
		i := strings.Index(s[from:], secret)
		if i < 0 {
			break
		}
		start := from + i
		end := start + len(secret)
		if (start > 0 && isWordByte(s[start-1])) || (end < len(s) && isWordByte(s[end])) {
			from = start + 1
			continue
		}
		b.WriteString(s[done:start])
		b.WriteString(redactPlaceholder)
		done, from = end, end
	}
	b.WriteString(s[done:])
	return b.String()
}

func isWordByte(c byte) bool {
	return c == '_' || '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

// minRedactableSecret is how long a known secret must be before it is replaced
// wherever it occurs. A shorter one would match inside ordinary text, so it is
// replaced only as a whole word. A short value that is not secret, such as "1"
// or "true", is therefore blanked where it appears as a word, and a short secret
// glued to other word characters is left in.
const minRedactableSecret = 8

// maxDetail bounds what a CLI can push into an error message. A stack trace or
// an HTML error page from a proxy would otherwise carry kilobytes into a log.
const maxDetail = 256

// truncate bounds s, cutting on a rune boundary so the result is still valid
// UTF-8 rather than a replacement character in whatever renders it.
func truncate(s string) string {
	if len(s) <= maxDetail {
		return s
	}
	cut := maxDetail
	for cut > 0 && !isRuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

func isRuneStart(b byte) bool { return b&0xC0 != 0x80 }

// detail renders captured stderr for an error message: redacted, collapsed and
// bounded.
func detail(stderr []byte, known ...string) string {
	s := strings.TrimSpace(string(stderr))
	if s == "" {
		return ""
	}
	return truncate(redact(s, known...))
}
