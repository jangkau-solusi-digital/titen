package client

import (
	"net/url"

	"github.com/jangkau-solusi-digital/titen/internal/redact"
)

// RedactURL returns u as a string that is safe to log or put on a span: user info and fragment are dropped and
// the values of query parameters whose name looks secret (it contains token, secret, key, password, sig, auth,
// code, otp, pin, cvv, nik, ... ignoring case, "_" and "-") are replaced with REDACTED. Use it when logging URLs
// yourself (net/http's *url.Error carries the raw URL).
func RedactURL(u *url.URL) string { return redact.URL(u) }

// RedactError returns err with the URL of a *url.Error (what http.Client.Do returns for transport failures)
// redacted like RedactURL, so the error is safe to log or return to callers. Other errors are returned unchanged.
func RedactError(err error) error { return redact.URLError(err) }
