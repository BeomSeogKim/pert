package lower_test

import (
	"strings"
	"testing"

	"pert/internal/ir"
	"pert/internal/llvm"
	"pert/internal/lower"
	"pert/internal/source"
)

// S14, O18, Y24: a bare array binding is traversed through a view of its
// slot, a bare slice directly, an array temporary through a spilled slot,
// and the unit pattern takes the default edge.
func TestLowerBareIterationAndUnitPattern(t *testing.T) {
	src := `fn f(a: [u8; 3], s: read Slice<u8>) -> u8 {
	var t: u8 = 0;
	for x in a { t += x; }
	for y in s { t += y; }
	for z in [4u8, 5] { t += z; }
	return t + match () { () => 1 };
}`
	prog := checkedProgram(t, []string{"app::a"}, []*source.File{{Path: "app/src/a.pert", Bytes: []byte(src)}})
	m, err := lower.Module(prog, prog.Packages[0].Modules[0], target)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[ir.OpKind]int{}
	for _, f := range m.Funcs {
		for _, b := range f.Blocks {
			for _, op := range b.Ops {
				kinds[op.Kind]++
			}
		}
	}
	if kinds[ir.SlotView] != 2 || kinds[ir.ViewLen] != 3 || kinds[ir.ViewIndex] != 3 {
		t.Errorf("SlotView %d, ViewLen %d, ViewIndex %d; want 2, 3, 3",
			kinds[ir.SlotView], kinds[ir.ViewLen], kinds[ir.ViewIndex])
	}
	if _, err := llvm.Emit(m, target, "13.0"); err != nil {
		t.Fatal(err)
	}
}

// T8, Y24: stage 0 lowers no char value, so a char match is unsupported in
// lowering although Bodies accepts it.
func TestLowerCharMatchUnsupported(t *testing.T) {
	src := "fn f(c: char) -> u8 { return match c { 'a' => 1, _ => 0 }; }"
	prog := checkedProgram(t, []string{"app::a"}, []*source.File{{Path: "app/src/a.pert", Bytes: []byte(src)}})
	_, err := lower.Module(prog, prog.Packages[0].Modules[0], target)
	if err == nil || !strings.Contains(err.Error(), "unsupported match on char") {
		t.Errorf("lowering error %v", err)
	}
}
