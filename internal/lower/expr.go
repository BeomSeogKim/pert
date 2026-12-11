package lower

import (
	"strconv"

	"pert/internal/check"
	"pert/internal/ir"
	"pert/internal/lit"
	"pert/internal/source"
	"pert/internal/syntax"
	"pert/internal/types"
)

func (b *builder) expr(e syntax.Expr) *ir.Value {
	if owned, mixed := b.cleanup.Mixed[e]; mixed && b.live() {
		// T142, O36, O37: each evaluation starts with no owned value.
		b.setFlag(b.mixedFlag(e, owned), false, e)
	}
	v := b.exprValue(e)
	if slot := b.mixedFlags[e]; slot != nil && b.live() && b.cleanup.Mixed[e] == nil {
		b.setFlag(slot, true, e) // an owned arm made the value
	}
	if slot := b.condFlags[e]; slot != nil && b.live() {
		// T161: this path made the temporary; keep it for the release at
		// the end of the full expression, which this path need not
		// dominate.
		held := b.condValues[e]
		if held == nil {
			held = &ir.Slot{ID: len(b.fn.Slots), Type: v.Type}
			b.fn.Slots = append(b.fn.Slots, held)
			if b.condValues == nil {
				b.condValues = make(map[syntax.Expr]*ir.Slot)
			}
			b.condValues[e] = held
		}
		b.emit(ir.Op{Kind: ir.Store, Slot: held, Args: []*ir.Value{v}}, nil, check.ExprSpan(e))
		b.setFlag(slot, true, e)
	}
	if _, tracked := b.temporaries[e]; tracked {
		b.temporaries[e] = v
	}
	return v
}

func (b *builder) exprValue(e syntax.Expr) *ir.Value {
	if !b.live() {
		return nil
	}
	t := b.info.Types[e]
	if b.addrArms[e] {
		t = &types.RawPtr{Elem: t} // T145: a conditional lent as a place
	}
	switch e := e.(type) {
	case *syntax.Lit:
		return b.literal(e, t, false, e.Sp)
	case *syntax.UnitExpr:
		return b.constant(unit, "()", e.Sp)
	case *syntax.ParenExpr:
		return b.expr(e.X)
	case *syntax.PathExpr:
		switch obj := b.use(e.Path).(type) {
		case *check.Local, *check.Param:
			got := b.bindings[obj]
			if got.slot != nil {
				return b.emit(ir.Op{Kind: ir.Load, Slot: got.slot}, t, e.Sp)
			}
			return got.value
		case *check.VariantObj:
			return b.emit(ir.Op{Kind: ir.MakeVariant, Variant: obj.Variant.Index}, t, e.Sp)
		case *check.Const:
			return b.constRef(obj, e.Sp)
		case *check.TargetConst:
			return b.targetConst(obj, e.Sp)
		case *check.Func:
			// T25: a named free function captures no environment.
			return b.emit(ir.Op{Kind: ir.FuncAddr, Callee: declID(obj)}, t, e.Sp)
		default:
			b.unsupported(e.Sp, "value reference %q", e.Path.Segs[len(e.Path.Segs)-1].Name)
		}
	case *syntax.UnaryExpr:
		if l, ok := e.X.(*syntax.Lit); e.Op == "-" && ok {
			return b.literal(l, t, true, e.Sp)
		}
		kind := ir.Not // ! on bool and E21 ~ on an integer
		switch e.Op {
		case "!", "~":
		case "-":
			kind = ir.Neg // E16: checked signed negation; E23: float negation
		default:
			b.unsupported(e.Sp, "unary %s", e.Op)
			return nil
		}
		x := b.expr(e.X)
		if b.live() {
			return b.emit(ir.Op{Kind: kind, Args: []*ir.Value{x}}, t, e.Sp)
		}
	case *syntax.BinaryExpr:
		return b.binary(e, t)
	case *syntax.ArrayExpr:
		return b.array(e, t)
	case *syntax.IndexExpr:
		return b.index(e, t)
	case *syntax.CallExpr:
		return b.call(e, t)
	case *syntax.TypedCallExpr:
		builtin, ok := b.info.Uses[e.Head].(*check.Builtin)
		if !ok {
			b.unsupported(e.Sp, "typed call to %s", e.Head.Name)
			return nil
		}
		var ts []types.Type
		for _, a := range e.TArgs {
			ts = append(ts, b.info.TypeOf[a])
		}
		return b.intrinsic(builtin.Name(), e.Args, ts, t, e.Sp)
	case *syntax.IfExpr:
		return b.ifExpr(e, t)
	case *syntax.MatchExpr:
		return b.matchExpr(e, t)
	case *syntax.ArmReturn:
		b.returnValue(e, e.Value)
	case *syntax.ArmBreak:
		b.cleanups(e)
		b.breakLoop(e.Sp)
	case *syntax.ArmContinue:
		b.cleanups(e)
		b.continueLoop(e.Sp)
	case *syntax.SelectExpr:
		// T15: a field read projects the evaluated aggregate.
		x := b.expr(e.X)
		if b.live() {
			if check.IsBuffer(x.Type) && e.Name.Name == "bytes" {
				return b.emit(ir.Op{Kind: ir.Intrinsic, Callee: "buffer_bytes", Args: []*ir.Value{x}}, t, e.Sp)
			}
			return b.emit(ir.Op{Kind: ir.Field, Args: []*ir.Value{x},
				Fields: []int{fieldIndex(x.Type, e.Name.Name)}}, t, e.Sp)
		}
	case *syntax.TryExpr:
		return b.tryExpr(e)
	case *syntax.LayoutExpr:
		return b.layout(e, e.Sp)
	case *syntax.MoveExpr:
		// O1, O4: a move transfers the place's current value; the
		// ownership pass has already ended the source's initialization.
		return b.expr(e.Place)
	}
	return nil
}

// T2, I16: signed literals, including the minimum value, are decoded as a
// single constant. Unary minus here is part of the literal's spelling.
// Y5, T3: a float literal is rounded once to its type, and its Lit is the
// shortest decimal that reads back as exactly that value ("-0" included).
func (b *builder) literal(e *syntax.Lit, t types.Type, neg bool, site source.Span) *ir.Value {
	switch e.Kind {
	case "bool":
		return b.constant(t, e.Text, site)
	case "int":
		n, _ := lit.Int(e.Text)
		if neg {
			n.Neg(n)
		}
		return b.constant(t, n.String(), site)
	case "float":
		v, _, ok := lit.Float(e.Text, neg, t.String())
		if !ok {
			b.unsupported(site, "float literal outside %s", t)
			return nil
		}
		return b.constant(t, strconv.FormatFloat(v, 'g', -1, 64), site)
	case "char":
		// T1, Y6: a char is its Unicode scalar value.
		return b.constant(t, strconv.Itoa(int(lit.Char(e.Text))), site)
	case "text":
		// T14, B1: a static View<Text> of the literal's UTF-8 bytes.
		return b.constant(t, strconv.Quote(lit.Text(e.Text)), site)
	default:
		b.unsupported(site, "%s literal", e.Kind)
		return nil
	}
}

// T29, I19: materialize simple constants at the use site. Expressions
// needing target constant evaluation cannot be evaluated at run time.
func (b *builder) constRef(obj *check.Const, site source.Span) *ir.Value {
	seen := make(map[*check.Const]bool)
	for {
		if seen[obj] {
			b.unsupported(site, "cycle in constant %s", obj.Name())
			return nil
		}
		seen[obj] = true
		e := obj.Decl.Value
		for {
			p, ok := e.(*syntax.ParenExpr)
			if !ok {
				break
			}
			e = p.X
		}
		t := b.info.Types[e]
		switch e := e.(type) {
		case *syntax.Lit:
			return b.literal(e, t, false, site)
		case *syntax.UnaryExpr:
			if l, ok := e.X.(*syntax.Lit); ok && e.Op == "-" {
				return b.literal(l, t, true, site)
			}
		case *syntax.UnitExpr:
			return b.constant(unit, "()", site)
		case *syntax.LayoutExpr:
			return b.layout(e, site)
		case *syntax.PathExpr:
			switch ref := b.use(e.Path).(type) {
			case *check.Const:
				obj = ref
				continue
			case *check.VariantObj:
				return b.emit(ir.Op{Kind: ir.MakeVariant, Variant: ref.Variant.Index}, t, site)
			case *check.TargetConst:
				return b.targetConst(ref, site)
			}
		}
		// T29, I19: Bodies evaluated the initializer at the width of
		// the first target; another width needs its own evaluation.
		if slot := b.constSlot(obj); slot != nil {
			// B1, T35: an aggregate constant is read from its static storage.
			return b.emit(ir.Op{Kind: ir.Load, Slot: slot}, slot.Type, site)
		}
		if v := b.constValue(obj); v != nil {
			switch {
			case v.Text != nil:
				return b.constant(v.Type, strconv.Quote(*v.Text), site) // T14, B1
			case v.Variant != nil:
				return b.emit(ir.Op{Kind: ir.MakeVariant, Variant: v.Variant.Index}, v.Type, site)
			case isFloat(v.Type):
				return b.constant(v.Type, strconv.FormatFloat(v.Float, 'g', -1, 64), site) // T3: exact in the type
			case v.Number != nil:
				return b.constant(v.Type, v.Number.String(), site)
			default:
				return b.constant(v.Type, strconv.FormatBool(v.Bool), site)
			}
		}
		b.unsupported(site, "initializer of constant %s", obj.Name())
		return nil
	}
}

// G8, G27: a pinned target constant is the variant of the target being
// lowered.
func (b *builder) targetConst(obj *check.TargetConst, site source.Span) *ir.Value {
	if b.target.ID != "" {
		values := b.target.Values()
		for _, v := range obj.Type.Obj.Variants {
			if v.Name == values[obj.Index] {
				return b.emit(ir.Op{Kind: ir.MakeVariant, Variant: v.Index}, obj.Type, site)
			}
		}
	}
	b.unsupported(site, "%s for target %q", obj.Name(), b.target.ID)
	return nil
}

// T17, K12: a layout query is a usize constant of the target; every v0
// target has 64-bit pointers and usize (G1).
func (b *builder) layout(e *syntax.LayoutExpr, site source.Span) *ir.Value {
	return b.constant(size, strconv.FormatUint(check.LayoutValue(b.info, e, b.target.PointerBits), 10), site)
}

var binaryOps = map[string]ir.OpKind{
	"+": ir.Add, "-": ir.Sub, "*": ir.Mul, "/": ir.Div, "%": ir.Rem,
	"&": ir.BitAnd, "|": ir.BitOr, "^": ir.BitXor, "<<": ir.Shl, ">>": ir.Shr,
	"==": ir.Eq, "!=": ir.Ne, "<": ir.Lt, "<=": ir.Le, ">": ir.Gt, ">=": ir.Ge,
}

// I1, I2: the left operand is evaluated before the right operand, and a
// short-circuit operator passes the left value straight to the join.
func (b *builder) binary(e *syntax.BinaryExpr, t types.Type) *ir.Value {
	if a, ok := b.info.Types[e.X].(*types.Array); ok && check.LargeArray(a) && (e.Op == "==" || e.Op == "!=") {
		// E26, E27, K8 (T162): a large array stays in storage; its
		// elements compare through views of the two places, in order.
		vx := b.sequence(e.X, e.Sp, true, nil)
		if !b.live() {
			return nil
		}
		vy := b.sequence(e.Y, e.Sp, true, nil)
		if !b.live() {
			return nil
		}
		eq := b.equalElements([]*ir.Value{vx, vy}, e.Sp)
		if e.Op == "!=" && eq != nil {
			return b.emit(ir.Op{Kind: ir.Eq, Args: []*ir.Value{eq, b.constant(boolean, "false", e.Sp)}}, t, e.Sp)
		}
		return eq
	}
	x := b.expr(e.X)
	if !b.live() {
		return nil
	}
	if e.Op == "&&" || e.Op == "||" {
		// I2, T24: if the left operand continued, a never result means
		// the checker established that evaluating the right is mandatory.
		if t == types.Typ[types.Never] {
			return b.expr(e.Y)
		}
		rhs, join := b.block(), b.block(boolean)
		branch := &ir.Branch{Cond: x, Then: rhs, Else: join, ElseArgs: []*ir.Value{x}}
		if e.Op == "||" {
			branch.Then, branch.Else = join, rhs
			branch.ThenArgs, branch.ElseArgs = branch.ElseArgs, nil
		}
		b.end(branch)
		b.current = rhs
		y := b.expr(e.Y)
		if b.live() {
			b.end(&ir.Jump{To: join, Args: []*ir.Value{y}})
		}
		b.current = join
		return join.Params[0]
	}
	op, ok := binaryOps[e.Op]
	if !ok {
		b.unsupported(e.Sp, "binary %s", e.Op)
		return nil
	}
	y := b.expr(e.Y)
	if !b.live() {
		return nil
	}
	if op >= ir.Eq && op <= ir.Ge {
		if x.Type == unit {
			text := "false"
			if op == ir.Eq {
				text = "true"
			}
			return b.constant(boolean, text, e.Sp)
		}
		if !scalarComparison(x.Type) {
			if op != ir.Eq && op != ir.Ne {
				b.unsupported(e.Sp, "comparison on %s", x.Type)
				return nil
			}
			eq := b.equal(x, y, e.Sp)
			if op == ir.Ne {
				// != is == false, a bool equality of I24.
				return b.emit(ir.Op{Kind: ir.Eq, Args: []*ir.Value{eq, b.constant(boolean, "false", e.Sp)}}, t, e.Sp)
			}
			return eq
		}
	}
	return b.emit(ir.Op{Kind: op, Args: []*ir.Value{x, y}}, t, e.Sp)
}

// E24, E25: floats compare by IEEE value, which the LLVM layer emits as
// ordered comparisons and unordered inequality.
func scalarComparison(t types.Type) bool {
	if types.IsInteger(t) || t == boolean || t == types.Typ[types.Char] || t == types.Typ[types.F32] || t == types.Typ[types.F64] {
		return true
	}
	if n, ok := t.(*types.Named); ok && n.Obj.Kind == types.EnumType {
		for _, v := range n.Obj.Variants {
			if v.Payload != nil {
				return false
			}
		}
		return true
	}
	return false
}

// I1, I2, T9: listed elements evaluate left to right; a repeated element
// evaluates once, including for an empty result.
func (b *builder) array(e *syntax.ArrayExpr, t types.Type) *ir.Value {
	if e.Repeat != nil && check.LargeArray(t) {
		slot := b.largeRepeat(e, nil)
		if !b.live() {
			return nil
		}
		return b.emit(ir.Op{Kind: ir.Load, Slot: slot}, t, e.Sp)
	}
	var elems []*ir.Value
	for _, el := range e.Elems {
		elems = append(elems, b.expr(el))
		if !b.live() {
			return nil
		}
	}
	if e.Repeat != nil {
		array, ok := t.(*types.Array)
		if !ok {
			b.unsupported(e.Sp, "repeat array with a nonconstant length")
			return nil
		}
		n := array.Len
		// MakeArray carries an operand per element. Guard: check answers
		// TOOL.0015 beyond this bound (check.MaxRepeatElements).
		if n > check.MaxRepeatElements {
			b.unsupported(e.Sp, "repeat array with %d elements (IR operand limit is %d)", n, check.MaxRepeatElements)
			return nil
		}
		value := elems[0]
		elems = make([]*ir.Value, n)
		for i := range elems {
			elems[i] = value
		}
	}
	return b.emit(ir.Op{Kind: ir.MakeArray, Args: elems}, t, e.Sp)
}

func (b *builder) index(e *syntax.IndexExpr, t types.Type) *ir.Value {
	var viewType types.Type
	if e.Index == nil {
		viewType = t // O18: the result of a whole-array borrow is itself a view.
	}
	// T135: an element of a large array is read through its storage.
	view := b.sequence(e.X, e.Sp, e.Index == nil || check.LargeArray(b.info.Types[e.X]), viewType)
	if !b.live() || e.Index == nil {
		return view
	}
	index := b.expr(e.Index)
	if !b.live() {
		return nil
	}
	return b.emit(ir.Op{Kind: ir.ViewIndex, Args: []*ir.Value{view, index}}, t, e.Sp)
}

// O18, I1, I7: borrow the array's slot when the expression names a
// binding, and the address of a field or element place (Y23) otherwise.
// B7, O36, O37: an array temporary is evaluated into a frame slot when
// the operation can borrow a fresh value.
func (b *builder) sequence(e syntax.Expr, site source.Span, fromPlace bool, view types.Type) *ir.Value {
	a, ok := b.info.Types[e].(*types.Array)
	if !ok {
		return b.expr(e)
	}
	if _, ok := view.(*types.View); !ok {
		view = &types.View{Seq: &types.Slice{Elem: a.Elem}}
	}
	slot := b.bindings[b.object(e)].slot
	if k, ok := b.object(e).(*check.Const); ok && slot == nil {
		slot = b.constSlot(k) // B1: a constant array is traversed in place
	}
	if slot == nil {
		if fromPlace && b.cellPlace(e) {
			ptr := b.placeAddr(e, site)
			if !b.live() {
				return nil
			}
			return b.emit(ir.Op{Kind: ir.SlotView, Args: []*ir.Value{ptr}}, view, site)
		}
		v := b.expr(e)
		if !b.live() {
			return nil
		}
		slot = b.slot("", v, site)
	}
	return b.emit(ir.Op{Kind: ir.SlotView, Slot: slot}, view, site)
}

// S26, I1, I5: evaluate an indirect callee before arguments in source order.
func (b *builder) call(e *syntax.CallExpr, t types.Type) *ir.Value {
	defer b.cleanups(e)
	var op ir.Op
	switch fn := b.object(e.Fun).(type) {
	case *check.TypeObj:
		return b.construct(e, fn.Named)
	case *check.Func:
		if fn.Fn != nil && attr(fn.Fn.Attrs, "test") != nil && !b.test {
			// Guard: X30 rejects a call of a test outside test bodies
			// at check (NAME.0001); X1 compiles tests only in the test
			// plan.
			b.unsupported(e.Sp, "call to @test function %s outside a test", declID(fn))
			return nil
		}
		op = ir.Op{Kind: ir.Call, Callee: declID(fn)}
	case *check.VariantObj:
		op = ir.Op{Kind: ir.MakeVariant, Variant: fn.Variant.Index}
	case *check.Builtin:
		if fn.Name() == "thread::join" || fn.Name() == "drop" {
			if task, ok := b.task(e.Args); ok {
				return b.emit(ir.Op{Kind: ir.ThreadJoin, Callee: task.worker, Args: []*ir.Value{task.value}}, t, e.Sp)
			}
		}
		return b.intrinsic(fn.Name(), e.Args, nil, t, e.Sp)
	default:
		callee := b.expr(e.Fun)
		if !b.live() {
			return nil
		}
		var args []*ir.Value
		if ft, ok := b.info.Types[e.Fun].(*types.Func); ok && lendsRead(ft) {
			args = b.lentArguments(e.Args, ft)
		} else {
			args = b.arguments(e.Args, false, nil)
		}
		if !b.live() {
			return nil
		}
		op = ir.Op{Kind: ir.CallIndirect, Args: append([]*ir.Value{callee}, args...)}
		if t == types.Typ[types.Never] {
			// T24, S26 (T143): as a direct never call.
			b.emit(op, nil, e.Sp)
			b.end(&ir.Trap{Kind: "unreachable_executed", Site: e.Sp})
			return nil
		}
		return b.emit(op, t, e.Sp)
	}
	if ft, ok := b.info.Types[e.Fun].(*types.Func); ok && op.Kind == ir.Call && lendsRead(ft) {
		op.Args = b.lentArguments(e.Args, ft)
	} else {
		op.Args = b.arguments(e.Args, false, nil)
	}
	if !b.live() {
		return nil
	}
	if t == types.Typ[types.Never] {
		// T24, I7: a never call has no value and does not return; the
		// trap after it is never executed.
		b.emit(op, nil, e.Sp)
		b.end(&ir.Trap{Kind: "unreachable_executed", Site: e.Sp})
		return nil
	}
	return b.emit(op, t, e.Sp)
}

// T18, I1: field initializers are evaluated in written order and placed
// in declaration order (T15); the constructor's expression type can be
// never even though its resolved callee names a struct (T24).
func (b *builder) construct(e *syntax.CallExpr, named *types.Named) *ir.Value {
	fields := make([]*ir.Value, len(named.Obj.Fields))
	for _, init := range e.Fields {
		v := b.expr(init.Value)
		if !b.live() {
			return nil
		}
		fields[fieldIndex(named, init.Name.Name)] = v
	}
	return b.emit(ir.Op{Kind: ir.MakeStruct, Args: fields}, named, e.Sp)
}

func (b *builder) intrinsic(name string, args []*syntax.Arg, ts []types.Type, t types.Type, site source.Span) *ir.Value {
	if !loweredIntrinsics[name] {
		// Guard: loweredIntrinsics lists every name check's intrinsicArity
		// accepts (T124 compared the two lists); check rejects the rest.
		b.unsupported(site, "intrinsic %s", name)
		return nil
	}
	if atomicOperation(name) {
		return b.atomic(name, args, t, site)
	}
	var sliceView types.Type
	if name == "checked_slice" {
		if option, ok := t.(*types.Option); ok {
			sliceView = option.Elem
		}
	}
	vals := b.arguments(args, name == "checked_slice", sliceView)
	if !b.live() {
		return nil
	}
	switch name {
	case "assert_eq":
		if vals[0].Type == unit {
			return b.constant(unit, "()", site) // E25: () == () is true
		}
		if !scalarComparison(vals[0].Type) {
			// X6: use structural equality and keep the already evaluated
			// operands for the evidence on failure.
			eq := b.equal(vals[0], vals[1], site)
			if !b.live() {
				return nil
			}
			vals = append(vals, eq)
		}
	case "equal_elements":
		return b.equalElements(vals, site)
	case "drop": // F2: the ownership plan records the explicit release.
		return b.constant(unit, "()", site)
	case "copy":
		// O2: an SSA value is immutable, so the copy is the value itself.
		return vals[0]
	case "checked_enum":
		return b.checkedEnum(vals[0], ts[0], t, site)
	case "unreachable":
		// E10-E11: the call traps at its own site and never completes.
		b.end(&ir.Trap{Kind: "unreachable_executed", Site: site})
		return nil
	}
	return b.emit(ir.Op{Kind: ir.Intrinsic, Callee: name, TypeArgs: ts, Args: vals}, t, site)
}

func (b *builder) arguments(args []*syntax.Arg, borrowFirst bool, view types.Type) []*ir.Value {
	var vals []*ir.Value
	for i, a := range args {
		var v *ir.Value
		switch {
		case i == 0 && borrowFirst:
			// B7, O37: a place lends its storage; a fresh array lends
			// a temporary slot. Evaluating it normally tracks cleanup.
			_, array := b.info.Types[a.X].(*types.Array)
			v = b.sequence(a.X, a.Sp, array && b.cellPlace(a.X), view)
		case a.Write:
			v = b.writeArg(a)
		default:
			v = b.expr(a.X)
		}
		if !b.live() {
			return nil
		}
		vals = append(vals, v)
	}
	return vals
}

// O10, O18: a write argument lends its place. A slice is lent as the
// {ptr, len} view of its storage (a[..] of an array, or a slice that is
// itself lent); any other place is lent as its address.
func (b *builder) writeArg(a *syntax.Arg) *ir.Value {
	t := b.info.Types[a.X]
	if wholeArrayPlace(a.X) {
		x := ungroup(a.X).(*syntax.IndexExpr).X
		if _, array := b.info.Types[x].(*types.Array); !array || b.bindings[b.object(x)].slot != nil {
			return b.expr(a.X)
		}
		ptr := b.placeAddr(x, a.Sp)
		if !b.live() {
			return nil
		}
		return b.emit(ir.Op{Kind: ir.SlotView, Args: []*ir.Value{ptr}}, t, a.Sp)
	}
	if _, slice := t.(*types.Slice); slice {
		return b.expr(a.X)
	}
	return b.placeAddr(a.X, a.Sp)
}

// O10, O14, O35, I3: the address of a mutable place, its subexpressions
// evaluated left to right. An element index is checked as a read is.
func (b *builder) placeAddr(e syntax.Expr, site source.Span) *ir.Value {
	t := &types.RawPtr{Elem: b.info.Types[e]}
	switch x := e.(type) {
	case *syntax.ParenExpr:
		return b.placeAddr(x.X, site)
	case *syntax.IfExpr, *syntax.MatchExpr:
		return b.addrOf(x, site) // O36 (T145): the selected arm's place
	case *syntax.PathExpr:
		slot := b.bindings[b.use(x.Path)].slot
		if k, ok := b.use(x.Path).(*check.Const); ok && slot == nil {
			slot = b.constSlot(k) // B1: a constant's place is its static storage
		}
		if slot == nil {
			b.unsupported(x.Sp, "write place without storage")
			return nil
		}
		return b.emit(ir.Op{Kind: ir.SlotAddr, Slot: slot}, t, x.Sp)
	case *syntax.SelectExpr:
		base := b.placeAddr(x.X, site)
		if !b.live() {
			return nil // T24, I3: a diverging base never selects a field
		}
		field := fieldIndex(b.info.Types[x.X], x.Name.Name)
		if field < 0 {
			b.unsupported(x.Sp, "write place .%s", x.Name.Name)
			return nil
		}
		return b.emit(ir.Op{Kind: ir.FieldAddr, Args: []*ir.Value{base}, Fields: []int{field}}, t, x.Sp)
	case *syntax.IndexExpr:
		if x.Index == nil {
			break
		}
		var base *ir.Value
		if _, array := b.info.Types[x.X].(*types.Array); array {
			base = b.placeAddr(x.X, site)
		} else {
			base = b.expr(x.X)
		}
		if !b.live() {
			return nil
		}
		index := b.expr(x.Index)
		if !b.live() {
			return nil
		}
		return b.emit(ir.Op{Kind: ir.ElemAddr, Args: []*ir.Value{base, index}}, t, x.Sp)
	}
	b.unsupported(site, "write place")
	return nil
}

func ungroup(e syntax.Expr) syntax.Expr {
	for {
		p, ok := e.(*syntax.ParenExpr)
		if !ok {
			return e
		}
		e = p.X
	}
}

// constSlot returns the static storage of an aggregate constant evaluated
// at this target's width, nil for any other constant (B1, T35). Every
// function names the one storage of the declaration.
func (b *builder) constSlot(k *check.Const) *ir.Slot {
	if got := b.bindings[k].slot; got != nil {
		return got
	}
	v := b.constValue(k)
	if v == nil || !v.Aggregate() {
		return nil
	}
	slot := &ir.Slot{ID: len(b.fn.Slots), Name: k.Module.Path + "::" + k.Name(), Type: v.Type, Static: staticValue(v)}
	b.fn.Slots = append(b.fn.Slots, slot)
	b.bindings[k] = binding{slot: slot}
	return slot
}

func staticValue(v *check.ConstValue) *ir.StaticValue {
	s := &ir.StaticValue{Type: v.Type, Repeat: v.Repeat, Zero: v.Zero()}
	switch {
	case v.Variant != nil && v.Aggregate():
		// T22: the active variant's tag and its payloads in order.
		s.Lit = strconv.Itoa(v.Variant.Index)
		s.Elems = make([]*ir.StaticValue, len(v.Elems))
		for i, elem := range v.Elems {
			s.Elems[i] = staticValue(elem)
		}
	case v.Aggregate():
		s.Elems = make([]*ir.StaticValue, len(v.Elems))
		for i, elem := range v.Elems {
			s.Elems[i] = staticValue(elem)
		}
	case v.Variant != nil:
		s.Lit = strconv.Itoa(v.Variant.Index)
	case v.Text != nil:
		s.Lit = strconv.Quote(*v.Text) // T14, B1
	case v.Number != nil:
		s.Lit = v.Number.String()
	case isFloat(v.Type):
		s.Lit = strconv.FormatFloat(v.Float, 'g', -1, 64)
	default:
		s.Lit = strconv.FormatBool(v.Bool)
	}
	return s
}

func lendsRead(f *types.Func) bool {
	for i := range f.Params {
		if lentRead(f, i) {
			return true
		}
	}
	return false
}

// lentArguments evaluates call arguments left to right (I1), passing a
// lent read parameter the address of its argument's storage: a place's
// own, or a slot of this frame that holds a temporary (I7, O19).
func (b *builder) lentArguments(args []*syntax.Arg, f *types.Func) []*ir.Value {
	var vals []*ir.Value
	for i, a := range args {
		if !lentRead(f, i) {
			vals = append(vals, b.arguments(args[i:i+1], false, nil)...)
		} else if b.cellPlace(a.X) {
			vals = append(vals, b.addrOf(a.X, a.Sp)) // O36, I7, B-14 (T145)
		} else {
			v := b.expr(a.X)
			if b.live() {
				slot := b.slot("", v, a.Sp)
				vals = append(vals, b.emit(ir.Op{Kind: ir.SlotAddr, Slot: slot}, &types.RawPtr{Elem: v.Type}, a.Sp))
			}
		}
		if !b.live() {
			return nil
		}
	}
	return vals
}

// storagePlace reports an expression whose storage placeAddr can name: a
// binding with a slot, a constant in static storage, or a field or a
// checked element of one.
func (b *builder) storagePlace(e syntax.Expr) bool {
	switch x := e.(type) {
	case *syntax.IfExpr, *syntax.MatchExpr:
		return true // O36 (T145): addrOf lends the selected arm's storage
	case *syntax.ParenExpr:
		return b.storagePlace(x.X)
	case *syntax.PathExpr:
		if k, ok := b.use(x.Path).(*check.Const); ok {
			return b.constSlot(k) != nil
		}
		return b.bindings[b.use(x.Path)].slot != nil
	case *syntax.SelectExpr:
		return b.storagePlace(x.X)
	case *syntax.IndexExpr:
		_, array := b.info.Types[x.X].(*types.Array)
		return x.Index != nil && array && b.storagePlace(x.X)
	}
	return false
}

// constValue is k's value on the target being lowered: Bodies' value when
// it was evaluated at this width, else an evaluation with the target's
// pinned constants and layout (G8, I19).
func (b *builder) constValue(k *check.Const) *check.ConstValue {
	if v := k.Value; v != nil && v.PtrBits == b.target.PointerBits {
		return v
	}
	return b.program.TargetConstValue(k, b.target)
}

// largeRepeat fills slot, or a fresh slot when slot is nil, with a large
// repeat array literal e in index order and returns the slot; it returns
// nil for any other expression (T9, T135). The element is evaluated once;
// it copies implicitly, so the storage holds no owner.
func (b *builder) largeRepeat(e syntax.Expr, slot *ir.Slot) *ir.Slot {
	a, ok := ungroup(e).(*syntax.ArrayExpr)
	array, isArray := b.info.Types[e].(*types.Array)
	if !ok || a.Repeat == nil || !isArray || !check.LargeArray(array) {
		return nil
	}
	value := b.expr(a.Elems[0])
	if !b.live() {
		return nil
	}
	if slot == nil {
		slot = &ir.Slot{ID: len(b.fn.Slots), Type: array}
		b.fn.Slots = append(b.fn.Slots, slot)
	}
	site := a.Sp
	view := b.emit(ir.Op{Kind: ir.SlotView, Slot: slot}, &types.View{Seq: &types.Slice{Elem: array.Elem}}, site)
	zero := b.constant(size, "0", site)
	limit := b.constant(size, strconv.FormatUint(array.Len, 10), site)
	head, body, done := b.block(size), b.block(), b.block()
	b.end(&ir.Jump{To: head, Args: []*ir.Value{zero}})
	b.current = head
	index := head.Params[0]
	more := b.emit(ir.Op{Kind: ir.Lt, Args: []*ir.Value{index, limit}}, boolean, site)
	b.end(&ir.Branch{Cond: more, Then: body, Else: done})
	b.current = body
	addr := b.emit(ir.Op{Kind: ir.ElemAddr, Args: []*ir.Value{view, index}}, &types.RawPtr{Elem: array.Elem}, site)
	b.emit(ir.Op{Kind: ir.StoreAddr, Args: []*ir.Value{addr, value}}, nil, site)
	next := b.emit(ir.Op{Kind: ir.Add, Args: []*ir.Value{index, b.constant(size, "1", site)}}, size, site)
	b.end(&ir.Jump{To: head, Args: []*ir.Value{next}})
	b.current = done
	return slot
}

// isFloat reports f32 or f64 (T3).
func isFloat(t types.Type) bool {
	return t == types.Typ[types.F32] || t == types.Typ[types.F64]
}

// addrOf is the address of the storage that lends e (O36, B-14, T145): a
// place's own address; for a conditional, the address its selected arm
// lends, joined across the arms; for any other value, a frame slot that
// holds it.
func (b *builder) addrOf(e syntax.Expr, site source.Span) *ir.Value {
	x := ungroup(e)
	if conditionalArms(x) != nil {
		if b.addrArms == nil {
			b.addrArms = make(map[syntax.Expr]bool)
		}
		b.addrArms[x] = true
		return b.expr(x)
	}
	if b.cellPlace(x) {
		return b.placeAddr(x, site)
	}
	v := b.expr(x)
	if !b.live() {
		return nil
	}
	slot := b.slot("", v, site)
	return b.emit(ir.Op{Kind: ir.SlotAddr, Slot: slot}, &types.RawPtr{Elem: v.Type}, site)
}
