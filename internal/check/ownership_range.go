package check

import (
	"maps"

	"pert/internal/syntax"
	"pert/internal/types"
)

// E32: first discover the stores, then track the current element in the
// ownership state so that mutually exclusive branches join normally.
type rangeLoop struct {
	binding *Local
	stores  map[Object]map[any]bool // whether each store runs in this loop directly
	arrays  map[Object]*rangeArray
}

type rangeArray struct {
	root    Object
	binding *Local
	levels  []resultLevel
	entry   argumentResult
	stores  map[*syntax.AssignStmt]bool // true for the range binding, false for a constant index
}

type rangeResultKind uint8

const (
	rangeCurrent rangeResultKind = iota // element selected by this iteration
	rangeOther                          // obligations outside a tracked store to the current element
	rangeAlias                          // obligations installed by constant-index stores, carried across iterations
)

type rangeResult struct {
	Object
	binding *Local
	kind    rangeResultKind
}

func (a *rangeArray) key(kind rangeResultKind) rangeResult {
	return rangeResult{a.root, a.binding, kind}
}

func (a *rangeArray) result(state ownershipState, kind rangeResultKind) argumentResult {
	return resultFromState(state[a.key(kind)])
}

func (a *rangeArray) set(state ownershipState, kind rangeResultKind, value argumentResult) {
	state[a.key(kind)] = resultStatus(value)
}

func (c *ownershipChecker) noteStore(root Object, node any) {
	if root == nil {
		return
	}
	for _, loop := range c.ranges {
		if loop.stores == nil {
			continue
		}
		if loop.stores[root] == nil {
			loop.stores[root] = make(map[any]bool)
		}
		loop.stores[root][node] = c.loop.rangeBinding == loop.binding
	}
}

func (c *ownershipChecker) prepareRangeStores(loop *rangeLoop, entry ownershipState) ownershipState {
	after := c.state
	c.state = entry
	loop.arrays = make(map[Object]*rangeArray)
	for root, stores := range loop.stores {
		if array := c.classifyRangeStores(root, loop.binding, stores); array != nil {
			array.entry = c.rangeArrayResult(array)
			loop.arrays[root] = array
		}
	}
	c.state = after
	loop.stores = nil
	if len(loop.arrays) != 0 {
		entry = maps.Clone(entry)
		for _, array := range loop.arrays {
			array.set(entry, rangeAlias, noArgumentResult)
		}
	}
	return entry
}

// E32 applies to stable array places. Keep the ordinary overlap checks
// for roots with other writes, including those in nested loops, which
// can run repeatedly for one value of the outer binding.
func (c *ownershipChecker) classifyRangeStores(root Object, binding *Local, stores map[any]bool) *rangeArray {
	array := &rangeArray{root: root, binding: binding, stores: make(map[*syntax.AssignStmt]bool)}
	hasRangeIndex := false
	for node, direct := range stores {
		s, ok := node.(*syntax.AssignStmt)
		if !direct || !ok || s.Op != "=" {
			return nil
		}
		x, ok := ungroupOwnership(s.Target).(*syntax.IndexExpr)
		if !ok || x.Index == nil || !ownsResult(c.info.Types[s.Target]) {
			return nil
		}
		if _, ok := c.info.Types[x.X].(*types.Array); !ok {
			return nil
		}
		indexed := c.placeObject(x.Index) == binding
		if !indexed {
			if _, constant := constantIndex(x.Index); !constant {
				return nil
			}
		}
		_, levels, ok := c.fieldPart(x.X)
		if !ok && indexed && len(stores) == 1 {
			// For a sole store such as a[j][i], the first computed index
			// determines the part whose whole-value summary must be updated.
			_, levels, ok = c.fieldPart(dynamicResultBase(x.X))
		}
		if !ok || len(array.levels) != 0 && levels[len(levels)-1].path != array.levels[len(array.levels)-1].path {
			return nil
		}
		array.levels = levels
		array.stores[s] = indexed
		hasRangeIndex = hasRangeIndex || indexed
	}
	if !hasRangeIndex {
		return nil
	}
	return array
}

func (c *ownershipChecker) rangeStore(s *syntax.AssignStmt) (*rangeArray, bool) {
	root := c.rootObject(s.Target)
	for _, loop := range c.ranges {
		if array := loop.arrays[root]; array != nil {
			if indexed, ok := array.stores[s]; ok {
				return array, indexed
			}
		}
	}
	return nil, false
}

func (c *ownershipChecker) rangeArrayResult(a *rangeArray) argumentResult {
	if len(a.levels) > 1 {
		if part, known := c.partState(a.root, a.levels[len(a.levels)-1].path); known {
			return resultFromState(part)
		}
	}
	return resultFromState(c.state[a.root])
}

// E4, E5, E31, E32: keep the whole array summary available to cleanup
// and transfers. An exact current-element store replaces its contribution;
// a constant destination may alias it and may also affect a later iteration.
func (c *ownershipChecker) updateRangeStore(s *syntax.AssignStmt) bool {
	a, indexed := c.rangeStore(s)
	if a == nil {
		return false
	}
	written := c.argumentResult(s.Value)
	if !indexed {
		for _, kind := range []rangeResultKind{rangeCurrent, rangeOther, rangeAlias} {
			a.set(c.state, kind, max(a.result(c.state, kind), written))
		}
		return false
	}
	a.set(c.state, rangeCurrent, written)
	whole := max(a.result(c.state, rangeOther), written)
	if len(a.levels) == 1 {
		c.setResult(a.root, whole)
	} else {
		c.updateResultPart(a.root, a.levels, whole)
	}
	return true
}
