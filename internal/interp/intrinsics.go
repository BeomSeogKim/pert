package interp

import (
	"fmt"
	"strings"

	"pert/internal/ir"
	"pert/internal/types"
)

func intrinsic(op *ir.Op, args []Value, t types.Type) (Value, error) {
	switch op.Callee {
	case "assert", "assert_eq":
		passed := args[0]
		if op.Callee == "assert_eq" {
			if len(args) == 3 {
				passed = args[2] // X6: lowering computed the structural equality.
			} else {
				var err error
				passed, err = comparison(ir.Eq, args[0], args[1])
				if err != nil {
					return Value{}, err
				}
			}
		}
		if passed.Bits == 0 {
			return Value{}, &Trap{"assert_failed", op.Site}
		}
		return Value{Type: unit}, nil
	case "len":
		return length(args[0])
	case "raw_read_bytes":
		if args[0].Address == (Address{}) && args[1].Bits == 0 {
			return Value{Type: t}, nil
		}
		view := Value{Type: t, Address: args[0].Address, Length: args[1].Bits}
		_, err := view.Address.bytesAt(0, view.Length)
		return view, err
	case "raw_data":
		if byteView(args[0].Type) {
			return Value{Type: t, Address: args[0].Address}, nil
		}
	case "raw_store":
		return rawStore(args[0], args[1])
	case "load_be":
		return loadBE(args[0], args[1].Bits, t)
	case "checked_slice":
		return checkedSlice(args[0], args[1].Bits, args[2].Bits, t)
	case "convert":
		// T5: the checker has established that this conversion preserves
		// every value of the source type.
		width := integerWidth(t)
		arg := args[0]
		if width != 0 && types.IsInteger(arg.Type) {
			bits := arg.Bits
			if types.IsSigned(arg.Type) {
				bits = uint64(signed(bits, integerWidth(arg.Type)))
			}
			return Value{Type: t, Bits: bits & bitMask(width)}, nil
		}
	case "checked_add", "checked_sub", "checked_mul", "checked_neg", "checked_div", "checked_rem",
		"wrapping_add", "wrapping_sub", "wrapping_mul", "wrapping_neg",
		"saturating_add", "saturating_sub", "saturating_mul", "saturating_neg":
		mode, name, _ := strings.Cut(op.Callee, "_")
		kind := map[string]ir.OpKind{
			"add": ir.Add, "sub": ir.Sub, "mul": ir.Mul,
			"neg": ir.Neg, "div": ir.Div, "rem": ir.Rem,
		}[name]
		bits, trap, err := arithmetic(kind, args, mode)
		if err != nil {
			return Value{}, err
		}
		if mode == "checked" {
			if trap != "" {
				return variant(t, 0)
			}
			return variant(t, 1, Value{Type: args[0].Type, Bits: bits})
		}
		return Value{Type: t, Bits: bits}, nil
	}
	if strings.HasPrefix(op.Callee, "atomic_") {
		return Value{}, fmt.Errorf("atomic operations are outside the I24 reference subset")
	}
	return Value{}, fmt.Errorf("unsupported intrinsic %q", op.Callee)
}

// E29, B11: check the full range before reading any bytes.
func loadBE(view Value, at uint64, t types.Type) (Value, error) {
	result, ok := t.(*types.Result)
	if !ok || !byteView(view.Type) {
		return Value{}, fmt.Errorf("unsupported load_be type")
	}
	width := uint64(integerWidth(result.Ok) / 8)
	if width == 0 || result.Ok == size || result.Ok == types.Typ[types.Isize] {
		return Value{}, fmt.Errorf("unsupported load_be word %s", result.Ok)
	}
	if at > view.Length || width > view.Length-at {
		failure, err := variant(result.Err, 0)
		if err != nil {
			return Value{}, err
		}
		return variant(t, 1, failure)
	}
	data, err := view.Address.bytesAt(at, width)
	if err != nil {
		return Value{}, err
	}
	var bits uint64
	for _, b := range data {
		bits = bits<<8 | uint64(b)
	}
	return variant(t, 0, Value{Type: result.Ok, Bits: bits})
}

// T12, B7, K6: preserve the backing region and use a half-open byte interval.
func checkedSlice(view Value, start, end uint64, t types.Type) (Value, error) {
	option, ok := t.(*types.Option)
	if !ok || !byteView(view.Type) || !byteView(option.Elem) {
		return Value{}, fmt.Errorf("unsupported checked_slice type")
	}
	if start > end || end > view.Length {
		return variant(t, 0)
	}
	p := view.Address
	p.Offset += start
	return variant(t, 1, Value{Type: option.Elem, Address: p, Length: end - start})
}
