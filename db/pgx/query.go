package titenpgx

import (
	"context"
	"strings"
)

type queryNameKey struct{}

// WithQueryName names the queries run with the returned context, e.g. "User/FindByEmail". The name becomes
// db.query.summary on spans and metrics and the span name, so dashboards show "User/FindByEmail" instead of
// "SELECT users". A name in the SQL itself (a leading "-- name: X" comment) wins over the context's.
//
// Names must be at most 128 characters of letters, digits and "_ . / : -"; anything else is ignored and the
// summary falls back to "{operation} {table}".
func WithQueryName(ctx context.Context, name string) context.Context {
	return context.WithValue(ctx, queryNameKey{}, name)
}

// queryName returns the query's explicit name: a leading name comment in sql, else the context's, else "".
func queryName(ctx context.Context, sql string) string {
	if name := commentName(sql); validQueryName(name) {
		return name
	}

	if name, ok := ctx.Value(queryNameKey{}).(string); ok && validQueryName(name) {
		return name
	}

	return ""
}

// commentName reads a sqlc-style name from the comments leading sql: "-- name: FindUser :one" or
// "/* name: FindUser */" both give "FindUser". It only looks at comments before the statement and never allocates.
func commentName(sql string) string {
	for range maxLeadingComments {
		sql = strings.TrimLeft(sql, " \t\r\n")

		var body string
		switch {
		case strings.HasPrefix(sql, "--"):
			body, sql, _ = strings.Cut(sql[2:], "\n")
		case strings.HasPrefix(sql, "/*"):
			body, sql, _ = strings.Cut(sql[2:], "*/")
		default:
			return ""
		}

		if name, ok := nameField(body); ok {
			return name
		}
	}

	return ""
}

// nameField returns the first word after "name:" in a comment body.
func nameField(body string) (string, bool) {
	body = strings.TrimSpace(body)
	if len(body) < len(namePrefix) || !strings.EqualFold(body[:len(namePrefix)], namePrefix) {
		return "", false
	}

	fields := strings.Fields(body[len(namePrefix):])
	if len(fields) == 0 {
		return "", false
	}

	return fields[0], true
}

// validQueryName keeps names bounded and readable as a metric label.
func validQueryName(name string) bool {
	if name == "" || len(name) > maxQueryNameLen {
		return false
	}

	for i := range len(name) {
		c := name[i]
		if !isTagChar(c) && !strings.ContainsRune("./:-", rune(c)) {
			return false
		}
	}

	return true
}
