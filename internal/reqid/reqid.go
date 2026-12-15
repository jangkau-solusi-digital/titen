package reqid

import "github.com/jangkau-solusi-digital/titen"

// MaxLen bounds incoming and generated request IDs.
const MaxLen = 128

// Attr is the span attribute holding the request ID, so a log line and its trace share the same ID.
const Attr = "titen.request.id"

// Resolve returns incoming when it is a valid ID, else what gen returns when that is valid, else a fresh UUIDv7
// (time ordered, so IDs sort by arrival and index well). gen may be nil.
func Resolve(incoming string, gen func() string) string {
	if Valid(incoming) {
		return incoming
	}

	if gen != nil {
		if id := gen(); Valid(id) {
			return id
		}
	}

	return titen.NewRequestID()
}

// Valid accepts 1–128 characters of [A-Za-z0-9._:-].
func Valid(id string) bool {
	if id == "" || len(id) > MaxLen {
		return false
	}

	for i := range len(id) {
		if !validChar(id[i]) {
			return false
		}
	}

	return true
}

func validChar(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	case c == '-', c == '_', c == '.', c == ':':
		return true
	}

	return false
}
