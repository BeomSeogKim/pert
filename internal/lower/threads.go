package lower

import (
	"pert/internal/check"
	"pert/internal/ir"
	"pert/internal/source"
	"pert/internal/syntax"
	"pert/internal/types"
)

// O15: evaluate the place and midpoint once, then construct two native
// slice descriptors only on the success edge.
func (b *builder) split(s *syntax.SplitStmt) {
	seq := b.writeArg(&syntax.Arg{X: s.Place, Sp: s.Sp, Write: true})
	if !b.live() {
		return
	}
	at := b.expr(s.Index)
	b.cleanups(check.FullExpression{Node: s.Index}) // O37 (R12-2): before the split body
	if !b.live() {
		return
	}
	length := b.emit(ir.Op{Kind: ir.SplitLen, Args: []*ir.Value{seq}}, size, s.Sp)
	valid := b.emit(ir.Op{Kind: ir.Le, Args: []*ir.Value{at, length}}, boolean, s.Sp)
	b.ifArms(valid, nil, nil, func() *ir.Value {
		slice, ok := seq.Type.(*types.Slice)
		if !ok {
			slice = seq.Type.(*types.View).Seq.(*types.Slice)
		}
		if s.A.Name != "_" {
			zero := b.constant(size, "0", s.Sp)
			left := b.emit(ir.Op{Kind: ir.SplitPart, Args: []*ir.Value{seq, zero, at}}, slice, s.Sp)
			b.bind(s.A, left, s.Sp)
		}
		if s.B.Name != "_" {
			count := b.emit(ir.Op{Kind: ir.Sub, Args: []*ir.Value{length, at}}, size, s.Sp)
			right := b.emit(ir.Op{Kind: ir.SplitPart, Args: []*ir.Value{seq, at, count}}, slice, s.Sp)
			b.bind(s.B, right, s.Sp)
		}
		b.stmts(s.Body)
		return nil
	}, func() *ir.Value {
		b.stmts(s.Else)
		return nil
	})
}

type threadContext struct {
	spawn   *syntax.SpawnStmt
	binding check.Object
	value   *ir.Value
	worker  string
}

func (b *builder) task(args []*syntax.Arg) (threadContext, bool) {
	if len(args) == 1 {
		if move, ok := ungroup(args[0].X).(*syntax.MoveExpr); ok {
			for _, task := range b.tasks {
				if task.binding != nil && task.binding == b.object(move.Place) {
					return task, true
				}
			}
		}
	}
	return threadContext{}, false
}

// H1-H4: reserve before evaluating worker arguments. Normal control
// transfer unwinds a reservation even if argument evaluation has not yet
// reached dispatch.
func (b *builder) spawn(s *syntax.SpawnStmt) {
	b.expr(s.Scope)
	b.cleanups(check.FullExpression{Node: s.Scope}) // O37 (T137): before the reservation
	if !b.live() {
		return
	}
	worker := b.use(s.Fn).(*check.Func)
	callee := declID(worker)
	ptr := &types.RawPtr{Elem: unit}
	context := b.emit(ir.Op{Kind: ir.ThreadReserve, Callee: callee}, ptr, s.Sp)
	ready := b.emit(ir.Op{Kind: ir.ThreadReady, Args: []*ir.Value{context}}, boolean, s.Sp)
	b.ifArms(ready, nil, nil, func() *ir.Value {
		depth := len(b.tasks)
		b.tasks = append(b.tasks, threadContext{spawn: s, value: context, worker: callee})
		// H2, E4: dispatch transfers by-value arguments, including their
		// pending Results, to the worker's ordinary parameter storage.
		// H9, K17: a read parameter the worker lends by address receives
		// the caller's storage, as a direct call passes it.
		args := b.lentArguments(s.Args, worker.Type)
		if b.live() {
			b.emit(ir.Op{Kind: ir.ThreadStart, Callee: callee, Args: append([]*ir.Value{context}, args...)}, nil, s.Sp)
			b.cleanups(check.FullExpression{Node: check.SpawnArguments{Spawn: s}}) // O37 (T153)
			b.tasks[depth].binding = b.info.Defs[s.Handle]
			b.stmts(s.Body)
		}
		b.tasks = b.tasks[:depth]
		return nil
	}, func() *ir.Value {
		if s.ErrBind.Name != "_" {
			local := b.info.Defs[s.ErrBind].(*check.Local)
			err := b.emit(ir.Op{Kind: ir.MakeVariant}, local.Type, s.ErrBind.Sp)
			b.bind(s.ErrBind, err, s.ErrBind.Sp)
		}
		b.stmts(s.Else)
		return nil
	})
}

// H2, H4, H22: close the reservation at its checked release site.
func (b *builder) closeTask(spawn *syntax.SpawnStmt, site source.Span) {
	for _, task := range b.tasks {
		if task.spawn == spawn {
			b.emit(ir.Op{Kind: ir.ThreadJoin, Callee: task.worker, Args: []*ir.Value{task.value}}, nil, site)
			return
		}
	}
	b.unsupported(site, "cleanup without an active thread reservation")
}
