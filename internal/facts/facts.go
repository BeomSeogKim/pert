// Package facts holds the policy fact schema 1.0 (P11-P14) and the fact
// rows one checked target and configuration produces (P9). The policy
// checker reads the schema; the policy evaluator reads the rows.
package facts

import "pert/internal/source"

// Kind is the type of one field of a fact table.
type Kind int

const (
	ModuleRef     Kind = iota // a module ID (a logical module path)
	DeclRef                   // a declaration ID (a package-qualified path)
	DeclOrUnknown             // Call.to: a declaration ID or Unknown
	Enum                      // one of Field.Enum
	Bool
	Text
	Int
	AuthoritySet // Set<Authority> of A1
	Site         // a byte span; not comparable in predicates
)

// Field is one column of a fact table.
type Field struct {
	Name string
	Kind Kind
	Enum []string // the values of an Enum field
}

// The enum values of schema 1.0.
var (
	DeclKinds      = []string{"fn", "extern_fn", "struct", "enum", "const"}
	Visibilities   = []string{"private", "package", "pub"}
	TrustKinds     = []string{"trusted_fn", "unchecked_op", "foreign_call"}
	NoallocStatus  = []string{"verified", "trust_dependent", "may_allocate", "unknown"}                                                                        // P13
	Authorities    = []string{"Allocator", "Stdin", "Stdout", "Stderr", "FilesRead", "FilesWrite", "Network", "Clock", "Random", "Args", "EnvRead", "Threads"} // A1, in its order
	IOAuthorities  = []string{"Stdin", "Stdout", "Stderr", "FilesRead", "FilesWrite", "Network"}                                                               // P14
	SchemaVersions = []string{"1.0"}
)

// Tables is schema 1.0 (P11): each table's fields in declaration order.
var Tables = map[string][]Field{
	"Module": {{Name: "id", Kind: ModuleRef}, {Name: "path", Kind: Text}},
	"Decl": {{Name: "id", Kind: DeclRef}, {Name: "module", Kind: ModuleRef},
		{Name: "kind", Kind: Enum, Enum: DeclKinds},
		{Name: "visibility", Kind: Enum, Enum: Visibilities},
		{Name: "exported", Kind: Bool}, {Name: "signature", Kind: Text}},
	"Param": {{Name: "owner", Kind: DeclRef}, {Name: "index", Kind: Int},
		{Name: "type", Kind: Text}, {Name: "authority", Kind: AuthoritySet},
		{Name: "exposes_io", Kind: Bool}},
	"Import": {{Name: "owner", Kind: ModuleRef}, {Name: "to", Kind: ModuleRef},
		{Name: "site", Kind: Site}},
	"Call": {{Name: "owner", Kind: DeclRef}, {Name: "to", Kind: DeclOrUnknown},
		{Name: "site", Kind: Site}},
	"Contract": {{Name: "owner", Kind: DeclRef}, {Name: "declared", Kind: Bool},
		{Name: "status", Kind: Enum, Enum: NoallocStatus}},
	"Trust": {{Name: "site", Kind: Site}, {Name: "owner", Kind: DeclRef},
		{Name: "kind", Kind: Enum, Enum: TrustKinds},
		{Name: "authority", Kind: AuthoritySet}, {Name: "assumptions", Kind: Text}},
}

// EdgeTable gives the table of each predicate edge (P12).
var EdgeTable = map[string]string{
	"imports": "Import", "params": "Param", "calls": "Call",
	"contract": "Contract", "sites": "Trust",
}

// EdgeSubjects gives the subject relations an edge accepts (P12).
var EdgeSubjects = map[string][]string{
	"imports": {"Module"}, "params": {"Decl"}, "calls": {"Decl"},
	"contract": {"Decl"}, "sites": {"Module", "Decl"},
}

// Module is a Module row. Uncertain marks a possible member whose
// existence the facts cannot settle (P8, P25).
type Module struct {
	ID        string // e.g. "app::codec::hot"
	Path      string // its G25 logical path
	Uncertain bool
}

// Decl is a Decl row.
type Decl struct {
	ID           string // e.g. "app::codec::hot::decode"
	Module       string
	Kind         string // one of DeclKinds
	Visibility   string // one of Visibilities
	Exported     bool
	Signature    string
	HasSignature bool
	Span         source.Span // the declaration, from its first attribute (Q-C)
	Uncertain    bool
}

// Param is a Param row.
type Param struct {
	Owner     string
	Index     int
	Type      string
	Authority []string // in the order of Authorities
	ExposesIO bool
}

// Import is an Import row; Site spans the import declaration (J33).
type Import struct {
	Owner, To string
	Site      source.Span
}

// Call is a Call row; an empty To is Unknown (an indirect call target).
type Call struct {
	Owner, To string
	Site      source.Span
}

// Contract is a Contract row.
type Contract struct {
	Owner    string
	Declared bool
	Status   string // one of NoallocStatus
}

// Release is O26/C11 query evidence, outside the policy table schema.
// It is a static source-origin site, regardless of execution count.
type Release struct {
	Owner, Type, Binding string
	Site                 source.Span
	Explicit             bool
}

// Trust is a Trust row (P26 gives Assumptions).
type Trust struct {
	Site        source.Span
	Owner       string
	Kind        string   // one of TrustKinds
	Primitive   string   // the operation of an unchecked_op row (A34)
	Authority   []string // in the order of Authorities
	Assumptions string
}

// EdgeKey names the edge set of one owner: Edge is a key of EdgeTable,
// Owner a module or declaration ID.
type EdgeKey struct{ Edge, Owner string }

// Set is every fact of one target and configuration. Incomplete marks the
// edge sets P24 calls incomplete (rows could come from code that failed
// checking or from unavailable signature evidence).
type Set struct {
	Target     string
	Modules    []Module
	Decls      []Decl
	Params     []Param
	Imports    []Import
	Calls      []Call
	Contracts  []Contract
	Trusts     []Trust
	Releases   []Release
	Incomplete map[EdgeKey]bool
}
