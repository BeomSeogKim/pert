package check

import (
	"maps"

	"pert/internal/diag"
	"pert/internal/source"
	"pert/internal/syntax"
)

func calledTask(info *Info, e *syntax.CallExpr) *Local {
	if path := bodyPath(e.Fun); path != nil {
		if builtin, ok := info.Uses[path.Segs[len(path.Segs)-1]].(*Builtin); ok &&
			(builtin.Name() == "drop" || builtin.Name() == "thread::join") {
			_, local := taskPlace(info, e.Args)
			return local
		}
	}
	return nil
}

// H3, Q4: retain the first consumption as related evidence even when
// only some reaching arms have consumed the handle.
func (c *ownershipChecker) joinTask(local *Local, at source.Span) {
	status := c.state[local]
	if status.flags != ownershipInitialized {
		if !c.solvingLoop && status.joinedAt.File != nil {
			d := diag.At("THREAD.0009", diag.Error, at, "task handle was already consumed on a reaching path")
			d.Related = []diag.Related{{Role: "first_consumption", Span: diag.FromSource(status.joinedAt)}}
			c.diagnostics = append(c.diagnostics, d)
		}
		return
	}
	c.state[local] = ownershipStatus{flags: ownershipMoved, joinedAt: at}
}

// O15, O35: only the success arm initializes the exclusive bindings.
func (c *ownershipChecker) split(s *syntax.SplitStmt) {
	fullDepth := len(c.fullTemps)
	root := c.rootObject(s.Place)
	initialized := c.state[root].flags == ownershipInitialized
	c.argument(&syntax.Arg{X: s.Place, Sp: bodySpan(s.Place), Write: true}, syntax.Write)
	c.expr(s.Index, ownershipRead)
	c.endFull(s.Index, fullDepth) // O22, O37 (R12-2): before the split body
	if c.state == nil {
		return
	}
	// O4, O6, O15: a live root must still back the selected place
	// when the split lends it. Checking the root does not reevaluate it.
	if initialized {
		c.readObject(root, bodySpan(s.Place))
	}
	failure := maps.Clone(c.state)
	c.bind(s.A, true)
	c.bind(s.B, true)
	c.block(s.Body)
	delete(c.state, c.info.Defs[s.A])
	delete(c.state, c.info.Defs[s.B])
	success := c.state
	c.state = failure
	c.block(s.Else)
	c.state = c.join(s.Sp, s.Body.Sp, s.Else.Sp, success, c.state)
}

// H2: reservation failure precedes every argument evaluation and transfer.
func (c *ownershipChecker) spawn(s *syntax.SpawnStmt) {
	fullDepth := len(c.fullTemps)
	c.expr(s.Scope, ownershipRead)
	c.endFull(s.Scope, fullDepth) // O22, O37 (T137): before the reservation
	if c.state == nil {
		return
	}
	failure := maps.Clone(c.state)
	path := s.Fn.Segs
	worker, _ := c.info.Uses[path[len(path)-1]].(*Func)
	ownerDepth := len(c.owners)
	taskType := &scopedTask{result: bodyUnit}
	if worker != nil && worker.Type != nil {
		taskType.result = worker.Type.Result
	}
	// H2, H4: the reservation is live during argument evaluation. Once
	// dispatched, the same cleanup joins the worker if still outstanding.
	c.owners = append(c.owners, cleanupOwner{id: s.Handle, typ: taskType, task: s})
	if worker != nil && worker.Type != nil && len(worker.Type.Params) == len(s.Args) {
		depth, full := len(c.arguments), len(c.fullTemps)
		// H2, O37 (T153): the arguments are evaluated only after a
		// successful reservation, so a temporary read in place there
		// exists on that path only; it ends there, after dispatch.
		var mixed []syntax.Expr
		for i, arg := range s.Args {
			read := worker.Type.Params[i].Mode == syntax.Read && !arg.Write
			if read {
				c.allowMixed(arg.X) // T153: it ends after dispatch
			}
			c.argument(arg, worker.Type.Params[i].Mode)
			if read && c.mixed(arg.X) != nil {
				mixed = append(mixed, arg.X)
			}
		}
		// The argument list held each mixed value through the later
		// arguments; after the list, it ends with the other temporaries.
		c.arguments = c.arguments[:depth]
		if c.state != nil {
			c.fullTemps = append(c.fullTemps, mixed...)
		}
		c.endFull(SpawnArguments{Spawn: s}, full)
	}
	if c.state != nil {
		depth := len(c.tasks)
		if task, ok := c.info.Defs[s.Handle].(*Local); ok {
			if _, ok := task.Type.(*scopedTask); ok {
				c.bind(s.Handle, false)
				c.tasks = append(c.tasks, task)
				c.owners[ownerDepth].obj = task
			}
		}
		c.block(s.Body)
		c.releaseOwners(s.Body, scopeEnd(s.Body.Sp), ownerDepth)
		c.finishTasks(depth, s.Body.Sp)
		c.tasks = c.tasks[:depth]
	}
	c.owners = c.owners[:ownerDepth]
	success := c.state
	c.state = failure
	c.bind(s.ErrBind, false)
	c.block(s.Else)
	delete(c.state, c.info.Defs[s.ErrBind])
	c.state = c.join(s.Sp, s.Body.Sp, s.Else.Sp, success, c.state)
}

// H4: all normal edges leaving the parent scope consume its handle.
func (c *ownershipChecker) finishTasks(depth int, at source.Span) {
	c.checkTasks(depth, at)
	for _, local := range c.tasks[depth:] {
		delete(c.state, local)
	}
}

// H4, E2: checking an Err edge must leave the handle state of the Ok
// edge intact.
func (c *ownershipChecker) checkTasks(depth int, at source.Span) {
	for _, local := range c.tasks[depth:] {
		if local.Type.(*scopedTask).result != bodyUnit && c.state[local].flags&ownershipInitialized != 0 {
			c.report("THREAD.0002", at, "normal exit leaves "+local.Name()+" without an explicit join")
		}
	}
}
