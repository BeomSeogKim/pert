// Package registry holds the table of built-in diagnostic codes of
// chapter 17 (Q22). The table is generated from the chapter, never
// retyped.
package registry

import "strings"

//go:generate go run ./gen ../../spec/17-diagnostic-registry.md codes_gen.go

// Code is one row of the "Codes" table of chapter 17.
type Code struct {
	Code     string   // "PLAN.0001"
	Severity string   // "error" or "report"
	Fixture  string   // "M", "J" or "N"
	Meaning  string   // the "Trigger or report meaning" cell, verbatim
	Rules    []string // the "Source rules" cell split on ", "
}

// Domains lists the domain names in D7 order ("PLAN", "LEX", ...).
var Domains []string // assigned in codes_gen.go

// Codes lists every code in the order of the table.
var Codes []Code // assigned in codes_gen.go

// Lookup returns the entry of a code.
func Lookup(code string) (Code, bool) {
	for _, c := range Codes {
		if c.Code == code {
			return c, true
		}
	}
	return Code{}, false
}

// DomainIndex returns the D7 position (from 1) of a code's domain, or 0.
func DomainIndex(code string) int {
	domain, _, ok := strings.Cut(code, ".")
	if !ok {
		return 0
	}
	for i, d := range Domains {
		if d == domain {
			return i + 1
		}
	}
	return 0
}
