package check

import (
	"strings"

	"pert/internal/diag"
)

// importCycles finds strongly connected components with Tarjan's algorithm
// and chooses one cycle through the first module of each cyclic component (S23).
func importCycles(modules []*Module, graph map[*Module][]*Import) map[*Module][]*Import {
	index := make(map[*Module]int)
	low := make(map[*Module]int)
	active := make(map[*Module]bool)
	var stack []*Module
	cycles := make(map[*Module][]*Import)
	var visit func(*Module)
	visit = func(mod *Module) {
		index[mod] = len(index) + 1
		low[mod] = index[mod]
		stack = append(stack, mod)
		active[mod] = true
		for _, edge := range graph[mod] {
			target := edge.Target
			if index[target] == 0 {
				visit(target)
				low[mod] = min(low[mod], low[target])
			} else if active[target] {
				low[mod] = min(low[mod], index[target])
			}
		}
		if low[mod] != index[mod] {
			return
		}
		first := mod
		component := make(map[*Module]bool)
		for {
			last := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			delete(active, last)
			component[last] = true
			if last.Path < first.Path {
				first = last
			}
			if last == mod {
				break
			}
		}
		if cycle := cycleThrough(first, component, graph); len(cycle) != 0 {
			cycles[first] = cycle
		}
	}
	for _, mod := range modules {
		if index[mod] == 0 {
			visit(mod)
		}
	}
	return cycles
}

// cycleThrough searches in source order for a path back to first within its
// component. A singleton component can only produce a self-import witness.
func cycleThrough(first *Module, component map[*Module]bool, graph map[*Module][]*Import) []*Import {
	seen := make(map[*Module]bool)
	var path []*Import
	var search func(*Module) bool
	search = func(mod *Module) bool {
		seen[mod] = true
		for _, edge := range graph[mod] {
			target := edge.Target
			if !component[target] {
				continue
			}
			path = append(path, edge)
			if target == first || (!seen[target] && search(target)) {
				return true
			}
			path = path[:len(path)-1]
		}
		return false
	}
	search(first)
	return path
}

// cycleDiagnostic reports the S23 witness using the full import spans.
func cycleDiagnostic(first *Module, cycle []*Import) diag.Occurrence {
	paths := []string{first.Path}
	for _, edge := range cycle {
		paths = append(paths, edge.Target.Path)
	}
	d := diag.At("NAME.0007", diag.Error, cycle[0].Decl.Sp, "import cycle: "+strings.Join(paths, " -> "))
	for _, edge := range cycle[1:] {
		d.Related = append(d.Related, diag.Related{Role: "import", Span: diag.FromSource(edge.Decl.Sp)})
	}
	return d
}
