package titenpgx

import "strings"

const (
	tokEOF   tokKind = iota
	tokWord          // keyword or identifier, possibly qualified (schema.table, "Schema"."Table")
	tokOpen          // (
	tokClose         // )
	tokSemi          // ;
	tokOther         // operators, literals, parameters
)

// operations maps the upper-case first keyword of a statement to its canonical (interned) form. Only these names
// are used for span names and metric attributes, so a typo or an unusual statement can't create new series.
var operations = func() map[string]string {
	ops := []string{
		"SELECT", "INSERT", "UPDATE", "DELETE", "MERGE", "WITH", "VALUES", "TABLE", "COPY", "CALL", "DO",
		"BEGIN", "START", "COMMIT", "END", "ROLLBACK", "ABORT", "SAVEPOINT", "RELEASE", "PREPARE", "EXECUTE", "DEALLOCATE",
		"CREATE", "ALTER", "DROP", "TRUNCATE", "COMMENT", "GRANT", "REVOKE", "REINDEX", "CLUSTER", "REFRESH",
		"SET", "RESET", "SHOW", "DISCARD", "LOCK", "LISTEN", "NOTIFY", "UNLISTEN", "VACUUM", "ANALYZE", "EXPLAIN",
		"DECLARE", "FETCH", "MOVE", "CLOSE",
	}

	m := make(map[string]string, len(ops))
	for _, op := range ops {
		m[op] = op
	}

	return m
}()

// tableDDLModifiers may sit between CREATE/ALTER/DROP and TABLE.
var tableDDLModifiers = []string{"GLOBAL", "LOCAL", "TEMP", "TEMPORARY", "UNLOGGED"}

type tokKind uint8

type token struct {
	text  string
	depth int // parenthesis depth the token sits at; ( and ) report the outer depth
	kind  tokKind
	call  bool // a word directly followed by "(": a function call, not a table
}

type lexer struct {
	s     string
	pos   int
	depth int
}

// parseSQL extracts the operation name (e.g. "SELECT", "" when not recognised) and the first collection (table)
// the statement targets ("" when there is none or it can't be found cheaply), following the OTel database
// conventions: the collection is the first one found, written as in the query text (schema prefix and quotes kept).
//
// It is a small lexer, not a SQL parser: it skips comments, string literals (including E” and dollar quoting) and
// quoted identifiers, tracks parenthesis depth, and looks for the target keyword of each statement kind.
// It never allocates: the results are substrings of sql or interned constants.
func parseSQL(sql string) (op, table string) {
	lx := lexer{s: sql}

	t := lx.next()
	if t.kind != tokWord {
		return "", ""
	}

	op = operationName(t.text)
	if op == "WITH" {
		op, t = lx.cteOperation()
		if op == "WITH" {
			return op, ""
		}
	}

	return op, lx.tableFor(op, t.depth)
}

// sanitizeSQL returns sql with every string, number and dollar-quoted literal replaced by "?" and comments
// removed, keeping identifiers, keywords and $n placeholders: "SELECT * FROM users WHERE email = 'a@b.c' AND
// id = $1 -- hi" becomes "SELECT * FROM users WHERE email = ? AND id = $1".
func sanitizeSQL(sql string) string {
	var b strings.Builder
	b.Grow(len(sql))

	lx := lexer{s: sql}
	for lx.pos < len(sql) {
		start := lx.pos
		switch c := sql[start]; {
		case strings.HasPrefix(sql[start:], "--"):
			lx.skipLineComment()
			b.WriteByte(' ')
		case strings.HasPrefix(sql[start:], "/*"):
			lx.skipBlockComment()
			b.WriteByte(' ')
		case c == '\'':
			lx.skipString(false)
			b.WriteByte('?')
		case (c == 'e' || c == 'E') && strings.HasPrefix(sql[start+1:], "'"):
			lx.pos++
			lx.skipString(true)
			b.WriteByte('?')
		case c == '$':
			lx.skipDollar()
			b.WriteString(placeholderOr(sql[start:lx.pos]))
		case c == '"' || isIdentStart(c):
			lx.skipIdent()
			b.WriteString(sql[start:lx.pos])
		case isDigit(c) || (c == '.' && start+1 < len(sql) && isDigit(sql[start+1])):
			lx.skipNumber()
			b.WriteByte('?')
		default:
			lx.pos++
			b.WriteByte(c)
		}
	}

	return strings.Join(strings.Fields(b.String()), " ")
}

// next returns the next token, skipping whitespace, comments and string literals.
func (lx *lexer) next() token {
	for lx.pos < len(lx.s) {
		c := lx.s[lx.pos]
		switch {
		case isSpace(c):
			lx.pos++
		case strings.HasPrefix(lx.s[lx.pos:], "--"):
			lx.skipLineComment()
		case strings.HasPrefix(lx.s[lx.pos:], "/*"):
			lx.skipBlockComment()
		default:
			return lx.token(c)
		}
	}

	return token{kind: tokEOF, depth: lx.depth}
}

// token reads the token starting with c, which is not whitespace or a comment.
func (lx *lexer) token(c byte) token {
	switch {
	case c == '\'':
		lx.skipString(false)
	case c == '$':
		lx.skipDollar()
	case c == '(':
		lx.pos++
		lx.depth++

		return token{kind: tokOpen, depth: lx.depth - 1}
	case c == ')':
		lx.pos++
		lx.depth = max(lx.depth-1, 0)

		return token{kind: tokClose, depth: lx.depth}
	case c == ';':
		lx.pos++

		return token{kind: tokSemi, depth: lx.depth}
	case (c == 'e' || c == 'E') && strings.HasPrefix(lx.s[lx.pos+1:], "'"):
		lx.pos++
		lx.skipString(true)
	case c == '"' || isIdentStart(c):
		return lx.word()
	default:
		lx.pos++
	}

	return token{kind: tokOther, depth: lx.depth}
}

// word reads a possibly qualified identifier or keyword.
func (lx *lexer) word() token {
	s, start := lx.s, lx.pos

	lx.skipIdent()
	for lx.pos+1 < len(s) && s[lx.pos] == '.' && (s[lx.pos+1] == '"' || isIdentStart(s[lx.pos+1])) {
		lx.pos++
		lx.skipIdent()
	}

	i := lx.pos
	for i < len(s) && isSpace(s[i]) {
		i++
	}

	return token{kind: tokWord, text: s[start:lx.pos], depth: lx.depth, call: i < len(s) && s[i] == '('}
}

// cteOperation finds the statement's operation after WITH: the first data-modifying or SELECT keyword after the
// CTE definitions, at depth 0. It returns "WITH" when there is none.
func (lx *lexer) cteOperation() (string, token) {
	for t := lx.next(); t.kind != tokEOF && t.kind != tokSemi; t = lx.next() {
		if t.kind != tokWord || t.depth != 0 {
			continue
		}

		switch op := operationName(t.text); op {
		case "SELECT", "INSERT", "UPDATE", "DELETE", "MERGE":
			return op, t
		}
	}

	return "WITH", token{}
}

// tableFor reads the target table of an op statement whose keyword sat at depth.
func (lx *lexer) tableFor(op string, depth int) string {
	switch op {
	case "SELECT":
		return lx.selectFrom(depth)
	case "INSERT", "MERGE":
		return lx.targetAfter("INTO")
	case "UPDATE", "COPY":
		return lx.target()
	case "DELETE":
		return lx.targetAfter("FROM")
	case "TRUNCATE":
		return lx.target("TABLE")
	case "CREATE", "ALTER", "DROP":
		return lx.tableDDL()
	default:
		return ""
	}
}

// targetAfter reads a table name that must follow keyword (INSERT INTO t, DELETE FROM t).
func (lx *lexer) targetAfter(keyword string) string {
	t := lx.next()
	if t.kind != tokWord || !strings.EqualFold(t.text, keyword) {
		return ""
	}

	return lx.target()
}

// target reads a table name, skipping the optional words given plus ONLY (e.g. UPDATE ONLY t, TRUNCATE TABLE t).
func (lx *lexer) target(optional ...string) string {
	for {
		t := lx.next()
		if t.kind != tokWord {
			return ""
		}

		if !strings.EqualFold(t.text, "ONLY") && !containsFold(optional, t.text) {
			return t.text // a "(" after it is a column list, not a call
		}
	}
}

// tableDDL handles CREATE/ALTER/DROP [GLOBAL|LOCAL] [TEMP|TEMPORARY|UNLOGGED] TABLE [IF [NOT] EXISTS] [ONLY] name.
func (lx *lexer) tableDDL() string {
	for {
		t := lx.next()
		switch {
		case t.kind != tokWord:
			return ""
		case containsFold(tableDDLModifiers, t.text):
			continue
		case strings.EqualFold(t.text, "TABLE"):
			return lx.target("IF", "NOT", "EXISTS")
		default:
			return ""
		}
	}
}

// selectFrom finds the first FROM at the SELECT's depth and returns its table. A subquery in FROM is searched
// recursively; a set-returning function (FROM generate_series(...)) has no table.
func (lx *lexer) selectFrom(depth int) string {
	for {
		t := lx.next()
		switch {
		case t.kind == tokEOF || t.kind == tokSemi || (t.kind == tokClose && t.depth < depth):
			return ""
		case t.kind == tokWord && t.depth == depth && strings.EqualFold(t.text, "FROM"):
			return lx.fromItem(depth)
		}
	}
}

// fromItem reads what follows FROM: a table, a subquery (searched recursively) or a function call (no table).
func (lx *lexer) fromItem(depth int) string {
	n := lx.next()
	for n.kind == tokWord && (strings.EqualFold(n.text, "ONLY") || strings.EqualFold(n.text, "LATERAL")) {
		n = lx.next()
	}

	switch {
	case n.kind == tokWord && !n.call:
		return n.text
	case n.kind == tokOpen:
		return lx.selectFrom(depth + 1)
	default:
		return ""
	}
}

func (lx *lexer) skipIdent() {
	s := lx.s
	if s[lx.pos] != '"' {
		for lx.pos < len(s) && isIdentChar(s[lx.pos]) {
			lx.pos++
		}

		return
	}

	lx.pos++ // opening quote
	for lx.pos < len(s) {
		switch {
		case s[lx.pos] != '"':
			lx.pos++
		case strings.HasPrefix(s[lx.pos:], `""`): // escaped quote
			lx.pos += 2
		default:
			lx.pos++

			return
		}
	}
}

// skipNumber skips a numeric literal: 42, 3.14, 1e-9, 0x1F, 1_000.
func (lx *lexer) skipNumber() {
	s := lx.s
	for lx.pos < len(s) {
		c := s[lx.pos]
		switch {
		case isIdentChar(c) || c == '.':
			lx.pos++
		case (c == '+' || c == '-') && (s[lx.pos-1] == 'e' || s[lx.pos-1] == 'E'):
			lx.pos++
		default:
			return
		}
	}
}

func (lx *lexer) skipLineComment() {
	if i := strings.IndexByte(lx.s[lx.pos:], '\n'); i >= 0 {
		lx.pos += i + 1
	} else {
		lx.pos = len(lx.s)
	}
}

func (lx *lexer) skipBlockComment() {
	s, nest := lx.s, 0
	for lx.pos < len(s) {
		switch {
		case strings.HasPrefix(s[lx.pos:], "/*"):
			nest++
			lx.pos += 2
		case strings.HasPrefix(s[lx.pos:], "*/"):
			nest--
			lx.pos += 2
			if nest == 0 {
				return
			}
		default:
			lx.pos++
		}
	}
}

// skipString skips a '...' literal starting at lx.pos; backslash escapes apply to E'...' strings.
func (lx *lexer) skipString(backslash bool) {
	s := lx.s
	lx.pos++ // opening quote
	for lx.pos < len(s) {
		switch {
		case backslash && s[lx.pos] == '\\':
			lx.pos += 2
		case strings.HasPrefix(s[lx.pos:], "''"): // escaped quote
			lx.pos += 2
		case s[lx.pos] == '\'':
			lx.pos++

			return
		default:
			lx.pos++
		}
	}
}

// skipDollar skips a positional parameter ($1) or a dollar-quoted string ($$...$$, $tag$...$tag$).
func (lx *lexer) skipDollar() {
	s := lx.s
	end := lx.pos + 1
	for end < len(s) && isTagChar(s[end]) {
		end++
	}

	if end >= len(s) || s[end] != '$' {
		lx.pos = end // a parameter such as $1

		return
	}

	tag := s[lx.pos : end+1]
	if i := strings.Index(s[end+1:], tag); i >= 0 {
		lx.pos = end + 1 + i + len(tag)
	} else {
		lx.pos = len(s)
	}
}

// operationName returns the interned operation for word, or "" when it isn't a known statement keyword.
func operationName(word string) string {
	if len(word) > 16 {
		return ""
	}

	var buf [16]byte
	for i := range len(word) {
		c := word[i]
		if 'a' <= c && c <= 'z' {
			c -= 'a' - 'A'
		}
		buf[i] = c
	}

	return operations[string(buf[:len(word)])] // no allocation: the compiler optimises map[string(bytes)] lookups
}

func containsFold(words []string, w string) bool {
	for _, x := range words {
		if strings.EqualFold(x, w) {
			return true
		}
	}

	return false
}

// placeholderOr keeps a $n parameter as it is and replaces a dollar-quoted string with "?".
func placeholderOr(tok string) string {
	if len(tok) < 2 {
		return tok
	}

	for i := 1; i < len(tok); i++ {
		if !isDigit(tok[i]) {
			return "?"
		}
	}

	return tok
}

func isDigit(c byte) bool {
	return '0' <= c && c <= '9'
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
}

func isIdentStart(c byte) bool {
	return c == '_' || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || c >= 0x80
}

func isIdentChar(c byte) bool {
	return isIdentStart(c) || ('0' <= c && c <= '9') || c == '$'
}

// isTagChar reports whether c may appear in a dollar-quote tag or a parameter number.
func isTagChar(c byte) bool {
	return c == '_' || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || ('0' <= c && c <= '9')
}
