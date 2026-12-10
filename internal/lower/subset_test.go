package lower_test

import (
	"os"
	"strings"
	"testing"

	"pert/internal/ir"
	"pert/internal/llvm"
	"pert/internal/lower"
	"pert/internal/source"
	"pert/internal/syntax"
)

// T15, T18, S13, I3, I4: the widened subset lowers and emits. The native
// behaviour is tested from a C harness in the driver.
func TestLowerSubset(t *testing.T) {
	data, err := os.ReadFile("../driver/testdata/subset/src/subset.pert")
	if err != nil {
		t.Fatal(err)
	}
	prog := checkedProgram(t, []string{"app::subset"}, []*source.File{{Path: "app/src/subset.pert", Bytes: data}})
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
	for _, kind := range []ir.OpKind{ir.MakeStruct, ir.Field, ir.StoreField, ir.Div, ir.Rem,
		ir.Shl, ir.Shr, ir.BitAnd, ir.BitOr, ir.BitXor, ir.Neg, ir.Not} {
		if kinds[kind] == 0 {
			t.Errorf("no operation of kind %d", kind)
		}
	}
	ll, err := llvm.Emit(m, target, "13.0")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"{ { i32, i32 }, { i32, i32 }, [0 x i8], i32 }", // T15: declaration order
		"freeze {} zeroinitializer",                     // an empty struct
		"insertvalue { i32, i32 } undef, i32 %v",        // fields by declaration index
		"getelementptr inbounds { { i32, i32 }, { i32, i32 }, [0 x i8], i32 }, ptr %slot0, i32 0, i32 0, i32 0",
		"srem i32",
		"; trap zero_divisor",
		"; trap invalid_shift_count",
		"ashr i32",
		"lshr i32",
	} {
		if !strings.Contains(ll, want) {
			t.Errorf("missing %q in:\n%s", want, ll)
		}
	}
}

// T18, I1: field initializers are evaluated in written order.
func TestLowerFieldOrder(t *testing.T) {
	src := "struct P { a: u8, b: u8 }\nfn one() -> u8 { return 1; }\nfn two() -> u8 { return 2; }\n" +
		"fn f() -> P { return P(b: two(), a: one()); }\n"
	prog := checkedProgram(t, []string{"app::p"}, []*source.File{{Path: "app/src/p.pert", Bytes: []byte(src)}})
	m, err := lower.Module(prog, prog.Packages[0].Modules[0], target)
	if err != nil {
		t.Fatal(err)
	}
	f := m.Funcs[2]
	var calls []string
	var construct *ir.Op
	for _, op := range f.Blocks[0].Ops {
		switch op.Kind {
		case ir.Call:
			calls = append(calls, op.Callee)
		case ir.MakeStruct:
			construct = op
		}
	}
	if strings.Join(calls, " ") != "app::p::two app::p::one" {
		t.Fatalf("evaluation order: %v", calls)
	}
	if construct == nil || len(construct.Args) != 2 || construct.Args[0].ID < construct.Args[1].ID {
		t.Fatalf("fields must be placed by declaration: %+v", construct)
	}
}

// O1: a struct value moves into a call. Bodies does not type move(...)
// yet (T41), so the marker (p) is replaced by a typed move here.
func TestLowerStructMove(t *testing.T) {
	src := "struct P { a: u8, b: u8 }\nfn sum(p: P) -> u8 { return p.a + p.b; }\n" +
		"fn f() -> u8 { var p = P(a: 1, b: 2); return sum((p)); }\n"
	prog := checkedProgram(t, []string{"app::p"}, []*source.File{{Path: "app/src/p.pert", Bytes: []byte(src)}})
	fn := prog.Packages[0].Modules[0].File.Decls[2].(*syntax.FnDecl)
	call := fn.Body.Stmts[1].(*syntax.ReturnStmt).Value.(*syntax.CallExpr)
	marker := call.Args[0].X.(*syntax.ParenExpr)
	move := &syntax.MoveExpr{Place: marker.X, Sp: marker.Sp}
	prog.Info.Types[move] = prog.Info.Types[marker]
	call.Args[0].X = move
	m, err := lower.Module(prog, prog.Packages[0].Modules[0], target)
	if err != nil {
		t.Fatal(err)
	}
	var loaded, passed *ir.Value
	for _, op := range m.Funcs[1].Blocks[0].Ops {
		switch op.Kind {
		case ir.Load:
			loaded = op.Result
		case ir.Call:
			passed = op.Args[0]
		}
	}
	if loaded == nil || passed != loaded {
		t.Fatalf("the call must receive the moved slot value: %v %v", loaded, passed)
	}
	if _, err := llvm.Emit(m, target, "13.0"); err != nil {
		t.Fatal(err)
	}
}
