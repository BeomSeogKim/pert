// Package interp executes the I20 subset of pre-optimization Pert IR.
package interp

import (
	"fmt"

	"pert/internal/ir"
	"pert/internal/source"
	"pert/internal/types"
)

var (
	unit     = types.Typ[types.Unit]
	u8       = types.Typ[types.U8]
	size     = types.Typ[types.Usize]
	boolType = types.Typ[types.Bool]
)

// Trap is the first executed language trap, with its original D3 span.
type Trap struct {
	Kind string
	Site source.Span
}

func (t *Trap) Error() string { return t.Kind }

// Observation records a fixture-declared effect or cleanup in execution order.
type Observation struct {
	Kind   string
	Detail string
}

// Double replaces a direct extern declaration identified by its IR name.
// The fixture supplies a deterministic function and the observations it makes.
// The double must respect the declared types and foreign obligations (I10, I20).
type Double func(args []Value) (Value, []Observation)

// Result contains one of a typed return, a trap, or an unavailable reason.
// Observations that already happened are retained in all three cases.
type Result struct {
	Value        Value
	Trap         *Trap
	Unavailable  string
	Observations []Observation
}

// Run executes entry in an IR module for aarch64-apple-darwin. A fixture owns
// its input regions and can inspect them afterwards. Replay each mutation on
// fresh regions.
func Run(module *ir.Module, entry string, args []Value, doubles map[string]Double) Result {
	if module.Target != "aarch64-apple-darwin" {
		return Result{Unavailable: fmt.Sprintf("unsupported target %q", module.Target)}
	}
	e := execution{funcs: make(map[string]*ir.Func), doubles: doubles}
	for _, fn := range module.Funcs {
		e.funcs[fn.Name] = fn
	}
	value, err := e.call(entry, args)
	if err == nil && !conforms(value, value.Type) {
		value, err = Value{}, fmt.Errorf("return from %s has no live backing region", entry)
	}
	result := Result{Value: value, Observations: e.observations}
	switch err := err.(type) {
	case nil:
	case *Trap:
		result.Trap = err
	default:
		result.Unavailable = err.Error()
	}
	return result
}

type execution struct {
	funcs        map[string]*ir.Func
	doubles      map[string]Double
	observations []Observation
}

type frame struct {
	values map[*ir.Value]Value
	slots  map[*ir.Slot]*Region
}

// I7, I8: execute compiler-produced typed IR, checking the bindings we consume.
func (e *execution) call(name string, args []Value) (Value, error) {
	fn := e.funcs[name]
	if fn == nil {
		return Value{}, fmt.Errorf("missing IR function %q", name)
	}
	if len(args) != len(fn.Params) || !supported(fn.Result) {
		return Value{}, fmt.Errorf("unsupported signature or argument count for %s", name)
	}
	for i, param := range fn.Params {
		if !conforms(args[i], param.Type) {
			return Value{}, fmt.Errorf("unsupported argument %d for %s (want %s)", i, name, param.Type)
		}
	}
	if fn.Extern {
		double := e.doubles[name]
		if double == nil {
			return Value{}, fmt.Errorf("no test double for foreign call %s", name)
		}
		value, observations := double(args)
		e.observations = append(e.observations, observations...)
		if !conforms(value, fn.Result) {
			return Value{}, fmt.Errorf("test double for %s did not return %s", name, fn.Result)
		}
		value.Type = fn.Result
		return value, nil
	}
	if len(fn.Blocks) == 0 {
		return Value{}, fmt.Errorf("missing entry block for %s", name)
	}
	f := frame{values: make(map[*ir.Value]Value), slots: make(map[*ir.Slot]*Region)}
	defer func() {
		for _, region := range f.slots {
			region.dead = true
		}
	}()
	block := fn.Blocks[0]
	for {
		if block == nil || len(args) != len(block.Params) {
			return Value{}, fmt.Errorf("invalid block edge in %s", name)
		}
		for i, param := range block.Params {
			if !conforms(args[i], param.Type) {
				return Value{}, fmt.Errorf("invalid block argument in %s", name)
			}
			value := args[i]
			value.Type = param.Type
			f.values[param] = value
		}
		for _, op := range block.Ops {
			operands, err := f.operands(op.Args)
			if err != nil {
				return Value{}, err
			}
			value, err := e.operation(&f, op, operands)
			if err != nil {
				return Value{}, err
			}
			if op.Result != nil {
				if !conforms(value, op.Result.Type) {
					return Value{}, fmt.Errorf("unsupported result type %s for operation %d", op.Result.Type, op.Kind)
				}
				value.Type = op.Result.Type
				f.values[op.Result] = value
			}
		}
		var edge []*ir.Value
		switch term := block.Term.(type) {
		case *ir.Jump:
			block, edge = term.To, term.Args
		case *ir.Branch:
			condition := f.values[term.Cond]
			if condition.Type != boolType {
				return Value{}, fmt.Errorf("invalid branch condition in %s", name)
			}
			block, edge = term.Else, term.ElseArgs
			if condition.Bits != 0 {
				block, edge = term.Then, term.ThenArgs
			}
		case *ir.Switch:
			subject := f.values[term.Value]
			width := integerWidth(subject.Type)
			if width == 0 && subject.Type != boolType || len(term.Values) != len(term.Cases) {
				return Value{}, fmt.Errorf("invalid switch in %s", name)
			}
			block = term.Default
			for i, key := range term.Values {
				if subject.Bits == key&bitMask(max(1, width)) {
					block = term.Cases[i]
					break
				}
			}
		case *ir.Return:
			value := Value{Type: unit}
			if term.Value != nil {
				value = f.values[term.Value]
			}
			if !conforms(value, fn.Result) {
				return Value{}, fmt.Errorf("invalid return value in %s", name)
			}
			value.Type = fn.Result
			return value, nil
		case *ir.Trap:
			return Value{}, &Trap{term.Kind, term.Site}
		default:
			return Value{}, fmt.Errorf("unsupported terminator %T", term)
		}
		var err error
		args, err = f.operands(edge)
		if err != nil {
			return Value{}, err
		}
	}
}

func (f *frame) operands(refs []*ir.Value) ([]Value, error) {
	args := make([]Value, len(refs))
	for i, ref := range refs {
		value, ok := f.values[ref]
		if !ok {
			return nil, fmt.Errorf("operand v%d is undefined", ref.ID)
		}
		args[i] = value
	}
	return args, nil
}

func (e *execution) operation(f *frame, op *ir.Op, args []Value) (Value, error) {
	t := types.Type(unit)
	if op.Result != nil {
		t = op.Result.Type
	}
	switch op.Kind {
	case ir.Release:
		return Value{}, fmt.Errorf("implicit cleanup is outside the I24 reference subset")
	case ir.Const:
		return constant(t, op.Lit)
	case ir.Add, ir.Sub, ir.Mul, ir.Neg, ir.Div, ir.Rem:
		bits, trap, err := arithmetic(op.Kind, args, "trap")
		if trap != "" {
			return Value{}, &Trap{trap, op.Site}
		}
		return Value{Type: t, Bits: bits}, err
	case ir.Eq, ir.Ne, ir.Lt, ir.Le, ir.Gt, ir.Ge:
		return comparison(op.Kind, args[0], args[1])
	case ir.Call:
		return e.call(op.Callee, args)
	case ir.FuncAddr, ir.CallIndirect:
		// I24, I25: the deterministic table covers direct calls only.
		return Value{}, fmt.Errorf("function values and indirect calls are unavailable in the reference interpreter")
	case ir.Intrinsic:
		return intrinsic(op, args, t)
	case ir.MakeVariant:
		return variant(t, op.Variant, args...)
	case ir.VariantTag:
		return Value{Type: size, Bits: uint64(args[0].Tag)}, nil
	case ir.VariantPayload:
		if args[0].Tag == op.Variant && args[0].Payload != nil && (len(op.Fields) == 0 || op.Fields[0] == 0) {
			return *args[0].Payload, nil
		}
	case ir.MakeArray:
		array, ok := t.(*types.Array)
		if !ok || array.Elem != u8 || uint64(len(args)) != array.Len {
			break
		}
		data := make([]byte, len(args))
		for i, arg := range args {
			data[i] = byte(arg.Bits)
		}
		return Value{Type: t, Bytes: data}, nil
	case ir.Store:
		array, ok := op.Slot.Type.(*types.Array)
		if !ok || array.Elem != u8 || op.Slot.Ref != nil || !conforms(args[0], array) {
			break
		}
		region := f.slots[op.Slot]
		if region == nil {
			f.slots[op.Slot] = NewRegion(args[0].Bytes)
		} else {
			copy(region.bytes, args[0].Bytes)
		}
		return Value{Type: unit}, nil
	case ir.Load:
		// I24: a byte-array value read whole from its slot.
		array, ok := op.Slot.Type.(*types.Array)
		region := f.slots[op.Slot]
		if !ok || array.Elem != u8 || op.Slot.Ref != nil || region == nil || region.dead {
			break
		}
		return Value{Type: t, Bytes: append([]byte(nil), region.bytes...)}, nil
	case ir.SlotView:
		if region := f.slots[op.Slot]; region != nil {
			return Value{Type: t, Address: Address{Region: region}, Length: uint64(len(region.bytes))}, nil
		}
	case ir.SplitLen, ir.SplitPart:
		return Value{}, fmt.Errorf("unsupported split_write operation (I24)")
	case ir.ThreadReserve, ir.ThreadReady, ir.ThreadStart, ir.ThreadJoin:
		return Value{}, fmt.Errorf("unsupported scoped thread operation (I24)")
	case ir.ViewLen:
		return length(args[0])
	case ir.ViewIndex:
		view, index := args[0], args[1].Bits
		if !byteView(view.Type) {
			break
		}
		if index >= view.Length {
			return Value{}, &Trap{"index_out_of_bounds", op.Site}
		}
		data, err := view.Address.bytesAt(index, 1)
		if err != nil {
			return Value{}, err
		}
		return Value{Type: u8, Bits: uint64(data[0])}, nil
	}
	return Value{}, fmt.Errorf("unsupported IR operation %d", op.Kind)
}
