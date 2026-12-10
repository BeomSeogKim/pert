// Package policy holds the syntax tree of policy files (P2-P6, P17, J32)
// and the predicate grammar of the Q-D draft. Names, paths and literals
// reuse the node types of package syntax, so syntax.Dump renders a tree.
package policy

import (
	"pert/internal/source"
	"pert/internal/syntax"
)

// File is one policy file: `schema MAJOR.MINOR;` then its items (P2, P3).
type File struct {
	Schema *syntax.Lit // the version token, e.g. 1.0
	Items  []Item
	Sp     source.Span
}

// Item is a *Selector, *Rule or *Exemption.
type Item interface{ item() }

// Selector is `select ID = relation [where pred] [optional];` (P3).
type Selector struct {
	ID       *syntax.Ident
	Relation *syntax.Ident // Module or Decl
	Where    Pred          // nil when absent
	Optional bool
	Sp       source.Span
}

// Rule is `rule ID [exemptible] every ID must pred because STRING
// [repair STRING];` (P3).
type Rule struct {
	ID         *syntax.Ident
	Exemptible bool
	Every      *syntax.Ident // a selector ID
	Must       Pred
	Because    *syntax.Lit // a text literal
	Repair     *syntax.Lit // nil when absent
	Sp         source.Span
}

// Exemption is `exempt RULE at SITE because STRING;` (P17).
type Exemption struct {
	Rule    *syntax.Path
	Site    *Site
	Because *syntax.Lit
	Sp      source.Span
}

// Site is a J32 SITE. Head is import, call, param, trust, contract, decl or
// module; the other fields are set as that head's production gives them.
type Site struct {
	Head      string
	Owner     *syntax.Path
	To        *syntax.Path    // import, call; nil for `call X -> unknown`
	ToUnknown bool            // call X -> unknown
	Index     *syntax.Lit     // param: an integer literal
	Kind      *syntax.Ident   // trust: trusted_fn, unchecked_op or foreign_call
	HasAuth   bool            // trust: an authority set was written
	Authority []*syntax.Ident // trust: its members, possibly none
	Sp        source.Span
}

func (*Selector) item()  {}
func (*Rule) item()      {}
func (*Exemption) item() {}

// Pred is a predicate node of the Q-D draft grammar.
type Pred interface{ pred() }

// BinaryPred is `X and Y` or `X or Y`, folded left.
type BinaryPred struct {
	Op   string // "and" or "or"
	X, Y Pred
	Sp   source.Span
}

// NotPred is `not X`.
type NotPred struct {
	X  Pred
	Sp source.Span
}

// ParenPred is `( X )`.
type ParenPred struct {
	X  Pred
	Sp source.Span
}

// TruePred is `true`.
type TruePred struct{ Sp source.Span }

// UnderPred is `under([field,] qpath)`.
type UnderPred struct {
	Field *syntax.Ident // nil: the owning module of the subject
	Path  *syntax.Path
	Sp    source.Span
}

// InSelectorPred is `in_selector(ID)`.
type InSelectorPred struct {
	ID *syntax.Ident
	Sp source.Span
}

// ExistsPred is `exists(edge, pred)`.
type ExistsPred struct {
	Edge *syntax.Ident // imports, params, calls, contract or sites
	P    Pred
	Sp   source.Span
}

// EqPred is `field == value`.
type EqPred struct {
	Field *syntax.Ident
	Value *syntax.Path
	Sp    source.Span
}

// InPred is `field in { value, ... }`.
type InPred struct {
	Field  *syntax.Ident
	Values []*syntax.Path
	Sp     source.Span
}

// FieldPred is a bare Boolean field.
type FieldPred struct {
	Field *syntax.Ident
	Sp    source.Span
}

func (*BinaryPred) pred()     {}
func (*NotPred) pred()        {}
func (*ParenPred) pred()      {}
func (*TruePred) pred()       {}
func (*UnderPred) pred()      {}
func (*InSelectorPred) pred() {}
func (*ExistsPred) pred()     {}
func (*EqPred) pred()         {}
func (*InPred) pred()         {}
func (*FieldPred) pred()      {}
