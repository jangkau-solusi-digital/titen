package redact

import (
	"errors"
	"net/url"
)

// urlRedacted replaces secret query values: the placeholder semconv recommends for url.full.
const urlRedacted = "REDACTED"

// queryRedactor redacts the default keys plus urlKeys; URLs have no per-server extra keys.
var queryRedactor = New(urlKeys)

// URL returns u as a string that is safe to log or put on a span: user info and fragment are dropped and the
// values of sensitive query keys (the default keys plus key, sig, auth and code) become REDACTED. A nil u gives "".
func URL(u *url.URL) string {
	if u == nil {
		return ""
	}
	if u.User == nil && u.RawQuery == "" && u.Fragment == "" {
		return u.String()
	}

	cp := *u
	cp.User = nil
	cp.Fragment = ""
	cp.RawFragment = ""
	if cp.RawQuery != "" {
		cp.RawQuery = queryRedactor.pairs(cp.RawQuery, urlRedacted)
	}

	return cp.String()
}

// URLError returns err with the URL of a *url.Error (what http.Client.Do returns for transport failures) redacted
// like URL. Other errors, and a *url.Error whose URL doesn't parse, are returned unchanged.
func URLError(err error) error {
	var ue *url.Error
	if !errors.As(err, &ue) {
		return err
	}

	u, perr := url.Parse(ue.URL)
	if perr != nil {
		return err
	}

	redacted := *ue
	redacted.URL = URL(u)

	return &redacted
}
