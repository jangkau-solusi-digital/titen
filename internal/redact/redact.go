package redact

import (
	"net/url"
	"strings"

	"github.com/jangkau-solusi-digital/titen/log"
)

// defaultKeys are always redacted in bodies, headers and metadata, matched as normalised substrings (see
// Redactor.Sensitive), so "token" also covers access_token and X-Refresh-Token.
var defaultKeys = []string{
	"password", "passwd", "secret", "token", "access_token", "refresh_token", "authorization", "api_key",
	"otp", "pin", "cvv", "card_number", "nik", "npwp",
}

// urlKeys are also redacted in URL query strings, where short names carry secrets: api keys (key), presigned URL
// signatures (sig, X-Amz-Signature), OAuth codes (code). In bodies they would hide status_code or author.
var urlKeys = []string{"key", "sig", "auth", "code"}

// redactedJSON replaces the value of a sensitive JSON key.
var redactedJSON = []byte(`"` + log.Redacted + `"`)

// Redactor hides the values of sensitive keys in JSON bodies, form bodies and header names.
type Redactor struct {
	keys []string // normalised
}

// New returns a Redactor for the default keys (password, secret, token, ...) plus extra.
func New(extra []string) Redactor {
	keys := make([]string, 0, len(defaultKeys)+len(extra))
	for _, k := range append(append([]string(nil), defaultKeys...), extra...) {
		if k = normalizeKey(k); k != "" {
			keys = append(keys, k)
		}
	}

	return Redactor{keys: keys}
}

// Sensitive reports whether a key name contains any redact key, ignoring case, "_" and "-".
func (rd Redactor) Sensitive(key string) bool {
	key = normalizeKey(key)
	for _, k := range rd.keys {
		if strings.Contains(key, k) {
			return true
		}
	}

	return false
}

// JSON replaces the values of sensitive keys with "[REDACTED]", keeping everything else byte for byte.
// It scans tokens instead of decoding, so it also works on a body cut at the size cap, keeps key order, and a
// sensitive key holding an object or array has the whole value replaced.
func (rd Redactor) JSON(b []byte) []byte {
	out := make([]byte, 0, len(b))

	for i := 0; i < len(b); {
		if b[i] != '"' {
			out = append(out, b[i])
			i++

			continue
		}

		end := skipString(b, i)
		out = append(out, b[i:end]...)
		key := b[i:end]
		i = end

		colon := skipSpace(b, i)
		if colon >= len(b) || b[colon] != ':' || !rd.Sensitive(unquote(key)) {
			continue
		}

		value := skipSpace(b, colon+1)
		out = append(out, b[i:value]...)
		out = append(out, redactedJSON...)
		i = skipValue(b, value)
	}

	return out
}

// Form replaces the values of sensitive keys in a URL-encoded form, keeping the order of the pairs.
func (rd Redactor) Form(b []byte) []byte {
	return []byte(rd.pairs(string(b), log.Redacted))
}

// pairs replaces the values of sensitive keys in "k=v&k=v" with placeholder, keeping everything else byte for
// byte. Keys are matched unescaped; a key without "=" has no value to hide.
func (rd Redactor) pairs(s, placeholder string) string {
	pairs := strings.Split(s, "&")
	for i, pair := range pairs {
		rawKey, _, hasValue := strings.Cut(pair, "=")

		key, err := url.QueryUnescape(rawKey)
		if err != nil {
			key = rawKey
		}

		if hasValue && rd.Sensitive(key) {
			pairs[i] = rawKey + "=" + placeholder
		}
	}

	return strings.Join(pairs, "&")
}

// normalizeKey lowercases k and drops "_" and "-", so "accessToken", "access_token" and "Access-Token" all match.
func normalizeKey(k string) string {
	var sb strings.Builder
	sb.Grow(len(k))

	for i := range len(k) {
		c := k[i]
		switch {
		case c == '_' || c == '-':
			continue
		case c >= 'A' && c <= 'Z':
			sb.WriteByte(c + ('a' - 'A'))
		default:
			sb.WriteByte(c)
		}
	}

	return sb.String()
}

// skipString returns the index just past the JSON string starting at b[i] (a '"'), or len(b) if it is cut off.
func skipString(b []byte, i int) int {
	for j := i + 1; j < len(b); j++ {
		switch b[j] {
		case '\\':
			j++
		case '"':
			return j + 1
		}
	}

	return len(b)
}

func skipSpace(b []byte, i int) int {
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\n' || b[i] == '\r') {
		i++
	}

	return i
}

// skipValue returns the index just past the JSON value starting at b[i]: a string, a balanced object or array, or
// a scalar up to the next delimiter. A value cut off by truncation runs to the end.
func skipValue(b []byte, i int) int {
	if i >= len(b) {
		return i
	}

	switch b[i] {
	case '"':
		return skipString(b, i)
	case '{', '[':
		return skipContainer(b, i)
	}

	for i < len(b) && !strings.ContainsRune(",}] \t\r\n", rune(b[i])) {
		i++
	}

	return i
}

// skipContainer skips a balanced object or array, ignoring brackets inside strings.
func skipContainer(b []byte, i int) int {
	depth := 0
	for i < len(b) {
		switch b[i] {
		case '"':
			i = skipString(b, i)
			continue
		case '{', '[':
			depth++
		case '}', ']':
			depth--
		}

		i++
		if depth == 0 {
			return i
		}
	}

	return i
}

// unquote strips the quotes of a raw JSON key. Escapes are left as is: key names with escapes are rare and the
// match is a substring anyway.
func unquote(raw []byte) string {
	s := strings.TrimPrefix(string(raw), `"`)
	return strings.TrimSuffix(s, `"`)
}
