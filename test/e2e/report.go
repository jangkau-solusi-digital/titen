package main

import (
	"fmt"
	"strings"
	"sync"
)

// report collects check results and prints them as a table at the end.
type report struct {
	results []result
	mu      sync.Mutex
}

// result is one check: what was expected, whether it held, and the evidence.
type result struct {
	group  string
	name   string
	detail string
	ok     bool
}

// check records a result; detail is shown either way, so a pass still shows its evidence.
func (r *report) check(group, name string, ok bool, detail string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.results = append(r.results, result{group: group, name: name, ok: ok, detail: fmt.Sprintf(detail, args...)})
}

// print writes the table and returns how many checks failed.
func (r *report) print() int {
	failed := 0
	group := ""

	for _, res := range r.results {
		if res.group != group {
			group = res.group
			fmt.Printf("\n%s\n%s\n", group, strings.Repeat("─", len(group)))
		}

		mark := "✅"
		if !res.ok {
			mark = "❌"
			failed++
		}

		fmt.Printf("%s %-58s %s\n", mark, res.name, res.detail)
	}

	fmt.Printf("\n%d checks, %d failed\n", len(r.results), failed)

	return failed
}
