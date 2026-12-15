// Package envx reads the environment variables titen's servers accept (PORT, TITEN_DRAIN_DELAY, ...). Every
// reader ignores unparsable or non-positive values, so a typo falls back to the safe default instead of disabling
// a protection. It is not public API.
package envx
