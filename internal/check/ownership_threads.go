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
	c.argument(&syntax.Arg{X: s.Place, Sp: bodySpan(s.Place), Write: true}, syntax.Write)
	c.expr(s.Index, ownershipRead)
	if c.state == nil {
		return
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
	c.state = joinOwnership(success, c.state)
}

// H2: reservation failure precedes every argument evaluation and transfer.
func (c *ownershipChecker) spawn(s *syntax.SpawnStmt) {
	c.expr(s.Scope, ownershipRead)
	if c.state == nil {
		return
	}
	failure := maps.Clone(c.state)
	path := s.Fn.Segs
	worker, _ := c.info.Uses[path[len(path)-1]].(*Func)
	if worker != nil && worker.Type != nil && len(worker.Type.Params) == len(s.Args) {
		depth := len(c.arguments)
		for i, arg := range s.Args {
			c.argument(arg, worker.Type.Params[i].Mode)
		}
		c.arguments = c.arguments[:depth]
	}
	if c.state != nil {
		depth := len(c.tasks)
		if task, ok := c.info.Defs[s.Handle].(*Local); ok {
			if _, ok := task.Type.(*scopedTask); ok {
				c.bind(s.Handle, false)
				c.tasks = append(c.tasks, task)
			}
		}
		c.block(s.Body)
		c.finishTasks(depth, s.Body.Sp)
		c.tasks = c.tasks[:depth]
	}
	success := c.state
	c.state = failure
	c.bind(s.ErrBind, false)
	c.block(s.Else)
	delete(c.state, c.info.Defs[s.ErrBind])
	c.state = joinOwnership(success, c.state)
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
