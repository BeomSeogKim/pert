package check

import (
	"fmt"
	"maps"
	"slices"

	"pert/internal/source"
	"pert/internal/syntax"
	"pert/internal/types"
)

// O15, O20: both halves store views into the same array, at offsets
// that the component tracker treats as unknown indices.
type splitSource struct {
	root  Object
	parts []string
}

func (s splitSource) elementPath(tail []string) []string {
	return slices.Concat(s.parts, []string{"*"}, tail)
}

func (s splitSource) elementViews(refs loanRefs) loanRefs {
	for _, part := range s.parts {
		refs = loanProject(refs, part)
	}
	return loanProject(refs, "*")
}

// O15: both half-loans originate in the same place, but range identity
// distinguishes siblings from an overlapping borrow of the original.
func (c *loanWalk) split(s *syntax.SplitStmt) {
	place := s.Place
	if wholeArrayPlace(place) {
		place = ungroupOwnership(place).(*syntax.IndexExpr).X
	}
	base := c.expr(place, true)
	c.expr(s.Index, false)
	source := c.splitSource(place)
	if wholeArrayPlace(s.Place) {
		root, parts, _ := c.fieldPath(place)
		if _, local := root.(*Local); local {
			source = splitSource{root: root, parts: parts}
		}
	}
	if source.root != nil {
		if c.splitSources == nil {
			c.splitSources = make(map[Object]splitSource)
		}
		for _, id := range []*syntax.Ident{s.A, s.B} {
			if obj, ok := c.info.Defs[id].(*Local); ok {
				c.splitSources[obj] = source
			}
		}
	}
	failure := c.tails
	if owner := (ownershipChecker{info: c.info}); owner.mutable(s.Place) {
		backing := func(in loanState) loanRefs { return loanBacking(in[base]) }
		c.emit(loanEvent{at: s.Sp, uses: []loanSlot{base}, access: loanExclusive, places: backing})
		part := fmt.Sprintf("@%d:", s.Sp.Start)
		for i, id := range []*syntax.Ident{s.A, s.B} {
			obj, _ := c.info.Defs[id].(*Local)
			if obj == nil || obj.Type == invalid {
				continue
			}
			places := func(in loanState) loanRefs {
				refs := make(loanRefs)
				for ref := range loanBacking(in[base]) {
					if ref.field != "" {
						ref.field += "."
					}
					ref.field += fmt.Sprintf("%s%d", part, i)
					refs[ref] = struct{}{}
				}
				return refs
			}
			c.emit(loanEvent{
				at: id.Sp, uses: []loanSlot{base}, def: c.objectSlot(obj),
				value: func(in loanState) loanRefs { return loanRetag(places(in), loanSplit) },
			})
		}
	}
	c.block(s.Body)
	success := c.tails
	c.tails = failure
	c.block(s.Else)
	c.tails = append(success, c.tails...)
}

// H2, H9, I5: the failure edge never acquires worker loans. On success
// keep them in one slot, killed by a join or an implicit scope exit.
func (c *loanWalk) spawn(s *syntax.SpawnStmt) {
	c.expr(s.Scope, false)
	failure := c.tails
	worker, _ := c.info.Uses[s.Fn.Segs[len(s.Fn.Segs)-1]].(*Func)
	if worker != nil && worker.Type != nil && len(worker.Type.Params) == len(s.Args) {
		var held []loanSlot
		values := make([]loanSlot, len(s.Args))
		owner := ownershipChecker{info: c.info}
		c.operands(len(s.Args), func(i int) []loanSlot {
			arg, borrowed := s.Args[i], len(held)
			switch mode := worker.Type.Params[i].Mode; {
			case mode == syntax.Read && !arg.Write:
				values[i] = c.expr(arg.X, true)
				held = append(held, c.threadBorrow(arg, values[i], loanThreadRead, true))
			case mode == syntax.Write && arg.Write && owner.mutable(arg.X):
				place := arg.X
				if wholeArrayPlace(place) {
					place = ungroupOwnership(place).(*syntax.IndexExpr).X
				}
				values[i] = c.expr(place, true)
				held = append(held, c.threadBorrow(arg, values[i], loanThreadWrite, true))
			default:
				values[i] = c.take(arg.X)
				if mode == syntax.NoMode && loanContainsView(worker.Type.Params[i].Type) {
					held = append(held, c.threadBorrow(arg, values[i], loanThreadRead, false))
				}
			}
			return append([]loanSlot{values[i]}, held[borrowed:]...)
		})

		task := c.slot()
		if obj, ok := c.info.Defs[s.Handle].(*Local); ok {
			task = c.objectSlot(obj)
		}
		contract := c.byFn[worker.Type]
		uses := append(values, held...)
		c.define(task, s.Sp, uses, func(in loanState) loanRefs {
			refs := make(loanRefs)
			for _, v := range held {
				maps.Copy(refs, in[v])
			}
			if contract.valid {
				var origins loanRefs
				if contract.static {
					origins = loanRefs{{root: loanStatic}: {}}
				} else {
					i := contract.param
					origins = loanResultOrigins(in[values[i]], s.Args[i].X, worker.Type.Params[i])
				}
				for origin := range origins {
					for ref := range loanTypedRefs(worker.Type.Result, origin.root) {
						ref.kind, ref.field = loanThreadResult, origin.field
						ref.inlinePayload = origin.inlinePayload
						refs[ref] = struct{}{}
					}
				}
			}
			return refs
		})
		depth := len(c.tasks)
		c.tasks = append(c.tasks, task)
		c.block(s.Body)
		c.finishTasks(depth, loanEnd(s.Body.Sp))
		c.tasks = c.tasks[:depth]
	}
	success := c.tails
	c.tails = failure
	c.block(s.Else)
	c.tails = append(success, c.tails...)
}

func (c *loanWalk) threadBorrow(arg *syntax.Arg, value loanSlot, mode loanKind, borrowPlace bool) loanSlot {
	out := c.slot()
	backing := func(in loanState) loanRefs {
		if borrowPlace {
			return loanArgumentBacking(in[value], arg.X)
		}
		return make(loanRefs)
	}
	views := func(in loanState) loanRefs {
		refs := make(loanRefs)
		if mode == loanThreadRead {
			for ref := range in[value] {
				if ref.kind == loanView {
					refs[ref] = struct{}{}
				}
			}
		}
		return refs
	}
	places := func(in loanState) loanRefs {
		refs := backing(in)
		maps.Copy(refs, views(in))
		return refs
	}
	e := loanEvent{
		at: arg.Sp, uses: []loanSlot{value}, def: out, places: places, access: mode,
		value: func(in loanState) loanRefs {
			// O21 (T162): a view the worker reads stays a view, which a
			// write overlaps (LOAN.0001) and a move outlives (LOAN.0007).
			refs := loanRetag(backing(in), mode)
			maps.Copy(refs, loanRetag(views(in), loanThreadView))
			return refs
		},
	}
	if mode == loanThreadRead && borrowPlace {
		e.threadRead = value
	}
	c.emit(e)
	return out
}

// H10: an explicit join transfers the result's originating view loan
// to its new SSA value, while ending the worker's borrow.
func (c *loanWalk) joinTask(task loanSlot, at source.Span, out loanSlot, result types.Type) {
	if out != 0 {
		c.define(out, at, []loanSlot{task}, func(in loanState) loanRefs {
			refs := make(loanRefs)
			if _, view := result.(*types.View); !view {
				refs[loanRef{kind: loanTemporary}] = struct{}{}
			}
			for ref := range in[task] {
				if ref.kind == loanThreadResult {
					ref.kind = loanView
					refs[ref] = struct{}{}
				}
			}
			return refs
		})
	}
	c.define(task, at, []loanSlot{task}, nil)
}

func (c *loanWalk) finishTasks(depth int, at source.Span) {
	for i := len(c.tasks) - 1; i >= depth; i-- {
		c.joinTask(c.tasks[i], at, 0, nil)
	}
}
