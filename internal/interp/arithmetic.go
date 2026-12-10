package interp

import (
	"fmt"
	"math/big"
	"strconv"

	"pert/internal/ir"
	"pert/internal/types"
)

func integerWidth(t types.Type) int {
	if !types.IsInteger(t) {
		return 0
	}
	switch t.(*types.Basic).Kind {
	case types.I8, types.U8:
		return 8
	case types.I16, types.U16:
		return 16
	case types.I32, types.U32:
		return 32
	default:
		return 64
	}
}

func bitMask(width int) uint64 { return 1<<width - 1 }

func signed(bits uint64, width int) int64 {
	return int64(bits<<(64-width)) >> (64 - width)
}

func constant(t types.Type, text string) (Value, error) {
	value := Value{Type: t}
	width := integerWidth(t)
	switch {
	case types.IsSigned(t):
		n, err := strconv.ParseInt(text, 10, width)
		value.Bits = uint64(n) & bitMask(width)
		return value, err
	case width != 0:
		n, err := strconv.ParseUint(text, 10, width)
		value.Bits = n
		return value, err
	case t == boolType && text == "true":
		value.Bits = 1
		return value, nil
	case t == boolType && text == "false", t == unit && text == "()":
		return value, nil
	}
	return Value{}, fmt.Errorf("unsupported constant %q of type %s", text, t)
}

func exact(v Value) *big.Int {
	n := new(big.Int)
	if types.IsSigned(v.Type) {
		return n.SetInt64(signed(v.Bits, integerWidth(v.Type)))
	}
	return n.SetUint64(v.Bits)
}

// E16-E19: compute the exact result before choosing its fixed-width outcome.
// Quo and Rem truncate toward zero, including MIN % -1.
func arithmetic(kind ir.OpKind, args []Value, mode string) (bits uint64, trap string, err error) {
	t := args[0].Type
	width := integerWidth(t)
	if width == 0 || kind == ir.Neg && !types.IsSigned(t) {
		return 0, "", fmt.Errorf("unsupported arithmetic type %s", t)
	}
	x := exact(args[0])
	if kind == ir.Neg {
		x.Neg(x)
	} else {
		y := exact(args[1])
		switch kind {
		case ir.Add:
			x.Add(x, y)
		case ir.Sub:
			x.Sub(x, y)
		case ir.Mul:
			x.Mul(x, y)
		case ir.Div, ir.Rem:
			if y.Sign() == 0 {
				return 0, "zero_divisor", nil
			}
			if kind == ir.Div {
				x.Quo(x, y)
			} else {
				x.Rem(x, y)
			}
		}
	}
	modulus := new(big.Int).Lsh(big.NewInt(1), uint(width))
	lo, hi := new(big.Int), new(big.Int).Set(modulus)
	if types.IsSigned(t) {
		hi.Rsh(hi, 1)
		lo.Neg(hi)
	}
	hi.Sub(hi, big.NewInt(1))
	if x.Cmp(lo) < 0 || x.Cmp(hi) > 0 {
		switch mode {
		case "wrapping":
		case "saturating":
			if x.Cmp(lo) < 0 {
				x.Set(lo)
			} else {
				x.Set(hi)
			}
		default:
			return 0, "integer_overflow", nil
		}
	}
	return x.Mod(x, modulus).Uint64(), "", nil
}

func comparison(kind ir.OpKind, left, right Value) (Value, error) {
	if !types.Identical(left.Type, right.Type) {
		return Value{}, fmt.Errorf("mismatched comparison types %s and %s", left.Type, right.Type)
	}
	t := left.Type
	var order int
	switch {
	case types.IsInteger(t):
		order = exact(left).Cmp(exact(right))
	case kind == ir.Eq || kind == ir.Ne:
		switch {
		case t == boolType:
			order = int(left.Bits) - int(right.Bits)
		case fieldlessEnum(t):
			order = left.Tag - right.Tag
		default:
			return Value{}, fmt.Errorf("unsupported equality type %s", t)
		}
	default:
		return Value{}, fmt.Errorf("unsupported ordered comparison type %s", t)
	}
	result := Value{Type: boolType}
	matches := [...]bool{order == 0, order != 0, order < 0, order <= 0, order > 0, order >= 0}
	if matches[kind-ir.Eq] {
		result.Bits = 1
	}
	return result, nil
}

func fieldlessEnum(t types.Type) bool {
	named, ok := t.(*types.Named)
	return ok && supported(named)
}
