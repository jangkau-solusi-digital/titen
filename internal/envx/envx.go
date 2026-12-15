package envx

import (
	"os"
	"strconv"
	"strings"
	"time"
)

// Str returns the trimmed value of key ("" when unset).
func Str(key string) string { return strings.TrimSpace(os.Getenv(key)) }

// Addr returns the listen address in key: a bare port ("8081") becomes ":8081", full addresses are kept. It
// returns "" when key is unset.
func Addr(key string) string {
	v := Str(key)
	if _, err := strconv.Atoi(v); err == nil {
		return ":" + v
	}

	return v
}

// FillDuration sets *v from key when no option set it (*v <= 0) and key holds a positive duration.
func FillDuration(v *time.Duration, key string) {
	if *v > 0 {
		return
	}

	if d, err := time.ParseDuration(Str(key)); err == nil && d > 0 {
		*v = d
	}
}

// FillInt sets *v from key when no option set it (*v <= 0) and key holds a positive integer.
func FillInt(v *int, key string) {
	if *v > 0 {
		return
	}

	if n, err := strconv.Atoi(Str(key)); err == nil && n > 0 {
		*v = n
	}
}

// Default sets *v to def when it is zero or negative.
func Default[T int | int64 | time.Duration](v *T, def T) {
	if *v <= 0 {
		*v = def
	}
}
