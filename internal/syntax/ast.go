// Package syntax holds the syntax tree of a Pert source file (chapter 02)
// and its parser.
package syntax

import "pert/internal/source"

// Every node records the span of its first through last token (S1).

type Ident struct {
	Name string // "_" for a discard binding
	Sp   source.Span
}

// Path is `id {"::" id}`; a qualified path has at least two segments.
type Path struct {
	Segs []*Ident
	Sp   source.Span
}

type File struct {
	Decls []Decl
	Sp    source.Span
}

type Vis int

const (
	Private Vis = iota
	Pub
	PubPackage // pub(package)
)

type Mode int

const (
	NoMode Mode = iota
	Read
	Write
)

// Attr is `"@" id [ "(" items(attrArg) ")" ]`.
type Attr struct {
	Name    *Ident
	HasArgs bool // parentheses written, even if empty
	Args    []*AttrArg
	Sp      source.Span
}

// AttrArg is `[id "="] (path | literal)`; Value is *PathExpr or *Lit.
type AttrArg struct {
	Key   *Ident
	Value Expr
	Sp    source.Span
}

// Decl is one of *ImportDecl, *FnDecl, *ExternDecl, *StructDecl,
// *EnumDecl, *ConstDecl.
type Decl interface{ declNode() }

type ImportDecl struct {
	Attrs []*Attr
	Path  *Path
	Alias *Ident
	Sp    source.Span
}

type Param struct {
	Name *Ident
	Mode Mode
	Type Type
	Sp   source.Span
}

type FnDecl struct {
	Attrs  []*Attr
	Vis    Vis
	Name   *Ident
	Params []*Param
	Result Type // nil when absent
	Body   *Block
	Sp     source.Span
}

// ExternDecl is `extern(C, "lib") fn name(params) [-> type];`.
type ExternDecl struct {
	Attrs  []*Attr
	Vis    Vis
	ABI    *Ident // "C"
	Lib    *Lit   // the text literal
	Name   *Ident
	Params []*Param
	Result Type
	Sp     source.Span
}

type Field struct {
	Vis  Vis
	Name *Ident
	Type Type
	Sp   source.Span
}

type StructDecl struct {
	Attrs  []*Attr
	Vis    Vis
	Name   *Ident
	Fields []*Field
	Sp     source.Span
}

// Variant is `id [ "(" list(type) ")" | "=" expr ]`.
type Variant struct {
	Name    *Ident
	Payload []Type // nil without parentheses
	Discr   Expr   // nil without "="
	Sp      source.Span
}

type EnumDecl struct {
	Attrs    []*Attr
	Vis      Vis
	Name     *Ident
	Variants []*Variant
	Sp       source.Span
}

type ConstDecl struct {
	Attrs []*Attr
	Vis   Vis
	Name  *Ident
	Type  Type
	Value Expr
	Sp    source.Span
}

func (*ImportDecl) declNode() {}
func (*FnDecl) declNode()     {}
func (*ExternDecl) declNode() {}
func (*StructDecl) declNode() {}
func (*EnumDecl) declNode()   {}
func (*ConstDecl) declNode()  {}

// Type is one of *NamedType, *UnitType, *ArrayType, *FnType.

type Type interface{ typeNode() }

// Origin is the `from (id | "static")` after a data type (Y9).
type Origin struct {
	Name   *Ident // nil when Static
	Static bool
	Sp     source.Span
}

type NamedType struct {
	Path *Path
	Args []Type // nil without angle brackets
	From *Origin
	Sp   source.Span
}

type UnitType struct {
	From *Origin
	Sp   source.Span
}

type ArrayType struct {
	Elem Type
	Len  Expr
	From *Origin
	Sp   source.Span
}

type FnKind int

const (
	PlainFn   FnKind = iota
	NoallocFn        // @noalloc fn(...)
	ExternCFn        // extern(C) fn(...)
)

type TypeParam struct {
	Name *Ident // nil when unnamed
	Mode Mode
	Type Type
	Sp   source.Span
}

type FnType struct {
	Kind   FnKind
	Params []*TypeParam
	Result Type
	Sp     source.Span
}

func (*NamedType) typeNode() {}
func (*UnitType) typeNode()  {}
func (*ArrayType) typeNode() {}
func (*FnType) typeNode()    {}

// Stmt is one of the statement nodes below.
type Stmt interface{ stmtNode() }

type Block struct {
	Stmts []Stmt
	Sp    source.Span
}

// LetStmt is `("let" | "var") id [":" type] "=" expr`.
type LetStmt struct {
	Var   bool
	Name  *Ident
	Type  Type
	Value Expr
	Sp    source.Span
}

type ReturnStmt struct {
	Value Expr // nil when absent
	Sp    source.Span
}

type BreakStmt struct{ Sp source.Span }
type ContinueStmt struct{ Sp source.Span }

// IfStmt: Else is nil, *Block or *IfStmt.
type IfStmt struct {
	Cond Expr
	Then *Block
	Else Stmt
	Sp   source.Span
}

type WhileStmt struct {
	Cond Expr
	Body *Block
	Sp   source.Span
}

// ForStmt is `for binding in expr [".." expr] block`; End is nil without
// a range.
type ForStmt struct {
	Binding *Ident
	Iter    Expr
	End     Expr
	Body    *Block
	Sp      source.Span
}

type StmtArm struct {
	Pats []Pattern
	Body *Block
	Sp   source.Span
}

type MatchStmt struct {
	Subject Expr
	Arms    []*StmtArm
	Sp      source.Span
}

// SplitStmt is `split_write(write place, expr) as a, b block else block`.
type SplitStmt struct {
	Place      Expr
	Index      Expr
	A, B       *Ident
	Body, Else *Block
	Sp         source.Span
}

// SpawnStmt is `thread::spawn(expr, path(args)) as h block else (e) block`.
type SpawnStmt struct {
	Scope   Expr
	Fn      *Path
	Args    []*Arg
	Handle  *Ident
	Body    *Block
	ErrBind *Ident
	Else    *Block
	Sp      source.Span
}

// DiscardStmt is `_ = expr;`.
type DiscardStmt struct {
	Value Expr
	Sp    source.Span
}

type ExprStmt struct {
	X  Expr
	Sp source.Span
}

// AssignStmt: Op is one of the assignOp spellings ("=", "+=", ...).
type AssignStmt struct {
	Op     string
	Target Expr
	Value  Expr
	Sp     source.Span
}

func (*Block) stmtNode()        {}
func (*LetStmt) stmtNode()      {}
func (*ReturnStmt) stmtNode()   {}
func (*BreakStmt) stmtNode()    {}
func (*ContinueStmt) stmtNode() {}
func (*IfStmt) stmtNode()       {}
func (*WhileStmt) stmtNode()    {}
func (*ForStmt) stmtNode()      {}
func (*MatchStmt) stmtNode()    {}
func (*SplitStmt) stmtNode()    {}
func (*SpawnStmt) stmtNode()    {}
func (*DiscardStmt) stmtNode()  {}
func (*ExprStmt) stmtNode()     {}
func (*AssignStmt) stmtNode()   {}

// Pattern is one of *WildPat, *LitPat, *UnitPat, *VariantPat.
type Pattern interface{ patNode() }

type WildPat struct{ Sp source.Span }

// LitPat: Neg is the leading "-" of an integer pattern.
type LitPat struct {
	Neg bool
	Lit *Lit
	Sp  source.Span
}

type UnitPat struct{ Sp source.Span }

// VariantPat: Head is qualified or one of Some, None, Ok, Err; Bindings is
// nil without parentheses.
type VariantPat struct {
	Head     *Path
	Bindings []*Ident
	Sp       source.Span
}

func (*WildPat) patNode()    {}
func (*LitPat) patNode()     {}
func (*UnitPat) patNode()    {}
func (*VariantPat) patNode() {}

// Expr is one of the expression nodes below.
type Expr interface{ exprNode() }

type PathExpr struct {
	Path *Path
	Sp   source.Span
}

// Lit is a literal token: Kind is "int", "float", "char", "text" or
// "bool"; Text is its exact spelling.
type Lit struct {
	Kind string
	Text string
	Sp   source.Span
}

type BinaryExpr struct {
	Op   string
	X, Y Expr
	Sp   source.Span
}

type UnaryExpr struct {
	Op string // "!", "~", "-"
	X  Expr
	Sp source.Span
}

type Arg struct {
	Write bool // `write place`
	X     Expr
	Sp    source.Span
}

type FieldInit struct {
	Name  *Ident
	Value Expr
	Sp    source.Span
}

// CallExpr: exactly one of Args and Fields is used (Y20); both are nil for
// an empty call.
type CallExpr struct {
	Fun    Expr
	Args   []*Arg
	Fields []*FieldInit
	Sp     source.Span
}

// IndexExpr: Index is nil for the whole-array form `x[..]`.
type IndexExpr struct {
	X     Expr
	Index Expr
	Sp    source.Span
}

type SelectExpr struct {
	X    Expr
	Name *Ident
	Sp   source.Span
}

type TryExpr struct {
	X  Expr
	Sp source.Span
}

type ParenExpr struct {
	X  Expr
	Sp source.Span
}

type UnitExpr struct{ Sp source.Span }

// ArrayExpr: `[e; n]` sets Elems to [e] and Repeat to n.
type ArrayExpr struct {
	Elems  []Expr
	Repeat Expr
	Sp     source.Span
}

type TypedCallExpr struct {
	Head  *Ident
	TArgs []Type
	Args  []*Arg
	Sp    source.Span
}

// LayoutExpr: Op is "sizeof", "alignof" or "offsetof"; Field only for
// offsetof.
type LayoutExpr struct {
	Op    string
	Type  Type
	Field *Ident
	Sp    source.Span
}

type MoveExpr struct {
	Place Expr
	Sp    source.Span
}

// IfExpr: Else is an arm value or *IfExpr.
type IfExpr struct {
	Cond Expr
	Then Expr
	Else Expr
	Sp   source.Span
}

type ValueArm struct {
	Pats  []Pattern
	Value Expr
	Sp    source.Span
}

type MatchExpr struct {
	Subject Expr
	Arms    []*ValueArm
	Sp      source.Span
}

// ArmReturn, ArmBreak and ArmContinue occur only as an arm value.
type ArmReturn struct {
	Value Expr
	Sp    source.Span
}
type ArmBreak struct{ Sp source.Span }
type ArmContinue struct{ Sp source.Span }

func (*PathExpr) exprNode()      {}
func (*Lit) exprNode()           {}
func (*BinaryExpr) exprNode()    {}
func (*UnaryExpr) exprNode()     {}
func (*CallExpr) exprNode()      {}
func (*IndexExpr) exprNode()     {}
func (*SelectExpr) exprNode()    {}
func (*TryExpr) exprNode()       {}
func (*ParenExpr) exprNode()     {}
func (*UnitExpr) exprNode()      {}
func (*ArrayExpr) exprNode()     {}
func (*TypedCallExpr) exprNode() {}
func (*LayoutExpr) exprNode()    {}
func (*MoveExpr) exprNode()      {}
func (*IfExpr) exprNode()        {}
func (*MatchExpr) exprNode()     {}
func (*ArmReturn) exprNode()     {}
func (*ArmBreak) exprNode()      {}
func (*ArmContinue) exprNode()   {}
