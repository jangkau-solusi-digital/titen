// Package redact hides the values of sensitive keys (password, token, api_key, ...) in JSON, URL-encoded forms
// and header or metadata names, for the payload logging of titen's servers, and in URL query strings, for the
// HTTP client's logs and spans. It holds the one list of keys titen treats as secret. It is not public API.
package redact
