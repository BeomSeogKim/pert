// Package ir is the typed IR of chapter 08 (I7): per function, blocks with
// typed parameters, ordered operations and one explicit terminator each,
// keeping types, checked arithmetic, trap sites and source provenance.
// Mutable locals and places live in slots reached by Load and Store; every
// other value is defined once (SSA), and control flow passes values
// through block parameters.
package ir

import (
	"pert/internal/source"
	"pert/internal/types"
)

// Module is the IR of one Pert module for one target.
type Module struct {
	Path   string // the module path
	Target string // target ID
	Funcs  []*Func
}

// Func is one function. Exported names the external symbol of an
// @export function ("" otherwise); Extern marks a declaration without
// body and ExternSymbol is its declared C symbol (A13).
type Func struct {
	Name         string // the package-qualified declaration ID
	Exported     string
	Extern       bool
	ExternSymbol string
	CABI         bool // uses the C ABI (export or extern, A19)
	Params       []*Value
	Result       types.Type
	Slots        []*Slot
	Blocks       []*Block // Blocks[0] is the entry; its Params are Func.Params
	Span         source.Span

	PrivateSymbol string // compiler-assigned private linkage name (J43)
}

// Slot is the storage of a mutable local or of a place that needs an
// address (an array that is indexed or viewed). A slot with Ref is the
// caller's storage lent through a write parameter (O8, O10): Ref is that
// parameter, a pointer to Type, and the function allocates nothing for it.
type Slot struct {
	ID   int
	Name string // the source name, for provenance
	Type types.Type
	Ref  *Value
	// Static is the value of a constant kept in static storage (B1, T35):
	// the slot names that storage, which is never written. Name is then
	// the constant's declaration ID, which names the storage.
	Static *StaticValue
}

// StaticValue is a constant value of Type. Lit holds a scalar in Go syntax,
// quoted UTF-8 for a static text view, or a variant's tag. Elems holds array
// elements, struct fields in declared order, or a variant's active payloads.
type StaticValue struct {
	Type  types.Type
	Lit   string
	Elems []*StaticValue
	// Repeat, when not zero, is an array's length; Elems holds its one
	// repeated element. Zero marks a value of all zero bytes.
	Repeat uint64
	Zero   bool
}

// Value is an SSA value: a block parameter or the result of an Op.
type Value struct {
	ID   int
	Type types.Type
}

// Block is a basic block.
type Block struct {
	ID     int
	Params []*Value
	Ops    []*Op
	Term   Term
}

// OpKind is an operation.
type OpKind int

const (
	Const OpKind = iota // Result = Lit (integer, bool, unit; a char as its scalar value)
	Add                 // checked integer arithmetic: traps integer_overflow at Site
	Sub
	Mul
	Div // checked: traps zero_divisor and overflow
	Rem
	Neg
	BitAnd // unchecked bitwise and shifts (shifts check the count: invalid_shift_count)
	BitOr
	BitXor
	Shl
	Shr
	Not
	Eq // comparisons give bool
	Ne
	Lt
	Le
	Gt
	Ge
	Convert        // integer conversion accepted by T5: widen or same width
	Call           // direct call of Callee with Args
	Intrinsic      // a chapter 09 intrinsic named Callee, with TypeArgs
	MakeVariant    // enum, Option or Result value: Variant index, Args = payload
	VariantTag     // the variant index of Args[0], as usize
	VariantPayload // payload Fields[0] (0 when Fields is empty) of Args[0], known to be variant Variant
	MakeArray      // Args are the elements
	Load           // Slot -> value
	Store          // Args[0] -> Slot
	SlotView       // a View of the whole array in Slot, or at the RawPtr Args[0] when Slot is nil (a[..], O18)
	ViewLen        // the length of a view, usize
	ViewIndex      // checked element read: traps index_out_of_bounds at Site
	MakeStruct     // Args are the fields in declaration order (T15)
	Field          // the field of Args[0] reached by the field indices Fields
	StoreField     // Args[0] -> the field of Slot reached by Fields
	CallIndirect   // call through function value Args[0] with Args[1:] (S26, Y11)
	SlotAddr       // the address of Slot, a RawPtr to its type (a write place, O10)
	FieldAddr      // the address of the field of the RawPtr Args[0] reached by Fields
	ElemAddr       // the address of element Args[1] of the view or array pointer Args[0]: traps index_out_of_bounds at Site
	FuncAddr       // the named function Callee as a value (T25)
	SplitLen       // length of the writable sequence Args[0] at the O15 split
	SplitPart      // writable slice of Args[0] starting at Args[1], with length Args[2]
	ThreadReserve  // create a gated native worker for Callee, yielding its context (H1)
	ThreadReady    // whether reservation of context Args[0] succeeded
	ThreadStart    // dispatch context Args[0] with the remaining arguments to Callee (H2)
	ThreadJoin     // join or release context Args[0], optionally yielding the result of Callee (H3-H5)
	LoadAddr       // the value at the RawPtr Args[0]
	StoreAddr      // Args[1] -> the place at the RawPtr Args[0]
	Release        // release the owned value Args[0] in O23 order
)

// Op is one operation. Result is nil when the operation has no value.
type Op struct {
	Kind     OpKind
	Result   *Value
	Args     []*Value
	Lit      string       // Const: the decoded literal in Go syntax ("42", "true", "()"); atomic Intrinsic: the H16 ordering
	Callee   string       // Call, FuncAddr: the declaration ID; Intrinsic: its name
	TypeArgs []types.Type // Intrinsic: the B4 type arguments
	Variant  int          // MakeVariant, VariantPayload
	Slot     *Slot        // Load, Store, SlotView, StoreField, SlotAddr
	Fields   []int        // Field, StoreField, FieldAddr: field indices, outermost first; VariantPayload: the payload position
	Site     source.Span  // source provenance; for a trapping op its trap site
}

// Term is a block terminator.
type Term interface{ term() }

// Jump passes Args to the parameters of To.
type Jump struct {
	To   *Block
	Args []*Value
}

// Branch goes to Then or Else on a bool.
type Branch struct {
	Cond               *Value
	Then, Else         *Block
	ThenArgs, ElseArgs []*Value
	Selected           *Block // checked successor under I2, I19 and G30, if known
}

// Switch goes to Cases[i] when the integer Value equals Values[i], else to
// Default (nil only when the cases are exhaustive).
type Switch struct {
	Value    *Value
	Values   []uint64
	Cases    []*Block
	Default  *Block
	Selected *Block // checked successor for a known E2 propagation tag
}

// Return returns Value (nil for unit).
type Return struct{ Value *Value }

// Trap stops with a B10 trap kind at Site (assert_failed, unreachable_executed, ...).
type Trap struct {
	Kind string
	Site source.Span
}

func (*Jump) term()   {}
func (*Branch) term() {}
func (*Switch) term() {}
func (*Return) term() {}
func (*Trap) term()   {}
