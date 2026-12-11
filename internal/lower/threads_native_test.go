package lower_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"pert/internal/check"
	"pert/internal/interp"
	"pert/internal/llvm"
	"pert/internal/lower"
	"pert/internal/source"
	"pert/internal/types"
)

// O15, H1-H5, H9-H10, H17, H19, H22 and I24-I25.
func TestScopedThreadsNative(t *testing.T) {
	dir := filepath.Join("testdata", "threads")
	code, err := os.ReadFile(filepath.Join(dir, "rows.pert"))
	if err != nil {
		t.Fatal(err)
	}
	harness, err := os.ReadFile(filepath.Join(dir, "harness.c"))
	if err != nil {
		t.Fatal(err)
	}
	prog := checkedProgram(t, []string{"app::threads"}, []*source.File{{Path: "app/src/threads.pert", Bytes: code}})
	if ds := append(check.Ownership(prog), check.Loans(prog)...); len(ds) != 0 {
		t.Fatalf("ownership and loans: %+v", ds)
	}
	m, err := lower.Module(prog, prog.Packages[0].Modules[0], target)
	if err != nil {
		t.Fatal(err)
	}
	ll, err := llvm.Emit(m, target, "13.0")
	if err != nil {
		t.Fatal(err)
	}
	// The fixture injects EAGAIN and observes successful joins at the
	// native boundaries. Success still calls the real pthread functions.
	nativeWitness := strings.NewReplacer(
		"@pthread_create(", "@fixture_pthread_create(",
		"@pthread_join(", "@fixture_pthread_join(",
	)
	ll = nativeWitness.Replace(ll) + threadFixtureEntries

	// The shared case takes the I24 path and produces 6 in both engines.
	// The writable path is outside I24, even if all its elements are bytes.
	u8 := types.Typ[types.U8]
	for _, reach := range []uint64{0, 1} {
		r := interp.Run(m, "app::threads::split_control", []interp.Value{{Type: u8, Bits: reach}}, nil)
		if reach == 0 && (r.Unavailable != "" || r.Trap != nil || r.Value.Type != u8 || r.Value.Bits != 6) {
			t.Fatalf("reference control path: %+v", r)
		}
		if reach == 1 && !strings.Contains(r.Unavailable, "split_write") {
			t.Fatalf("reference writable path: %+v", r)
		}
	}
	for _, opt := range []string{"-O0", "-O2"} {
		t.Run(opt, func(t *testing.T) {
			exe := buildHarness(t, ll, string(harness), opt)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if out, err := exec.CommandContext(ctx, exe).CombinedOutput(); err != nil {
				t.Fatalf("harness: %v\n%s", err, out)
			}
			if out, err := exec.CommandContext(ctx, exe, "trap").CombinedOutput(); err == nil ||
				!strings.Contains(string(out), `"kind":"assert_failed"`) {
				t.Fatalf("worker trap: %v\n%s", err, out)
			}
			if out, err := exec.CommandContext(ctx, exe, "never-edges").CombinedOutput(); err != nil {
				t.Fatalf("never worker reservation edges: %v\n%s", err, out)
			}
			out, err := exec.CommandContext(ctx, exe, "never").CombinedOutput()
			exit, ok := err.(*exec.ExitError)
			if !ok || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGABRT ||
				!strings.Contains(string(out), `"kind":"assert_failed"`) {
				t.Fatalf("never worker trap: %v\n%s", err, out)
			}
		})
	}
}

// These host entries provide the opaque Threads grant to the fixture.
const threadFixtureEntries = `
define i32 @run_fixture(i1 zeroext %early) {
  %v = call i32 @"app::threads::run"({} zeroinitializer, i1 %early)
  ret i32 %v
}
define i32 @propagated_fixture(i1 zeroext %early) {
  %v = call i32 @"app::threads::propagated_spawn_code"({} zeroinitializer, i1 %early)
  ret i32 %v
}
define zeroext i8 @function_value_fixture() {
  %v = call i8 @"app::threads::worker_function_value"({} zeroinitializer)
  ret i8 %v
}
define i32 @split_fixture(i64 %at) {
  %v = call i32 @"app::threads::split_run"({} zeroinitializer, i64 %at)
  ret i32 %v
}
define i64 @split_read_fixture(i64 %at) {
  %v = call i64 @"app::threads::split_read_run"({} zeroinitializer, i64 %at)
  ret i64 %v
}
define i8 @leave_fixture() {
  %storage = alloca [2 x i8]
  store [2 x i8] zeroinitializer, ptr %storage
  %data = insertvalue { ptr, i64 } poison, ptr %storage, 0
  %slice = insertvalue { ptr, i64 } %data, i64 2, 1
  call void @"app::threads::leave_early"({} zeroinitializer, { ptr, i64 } %slice)
  %v = load i8, ptr %storage
  ret i8 %v
}
define zeroext i8 @view_fixture() {
  %v = call i8 @"app::threads::returned_view"({} zeroinitializer)
  ret i8 %v
}
define zeroext i8 @result_fixture() {
  %v = call i8 @"app::threads::returned_result"({} zeroinitializer)
  ret i8 %v
}
define i32 @joined_fixture() {
  %v = call i32 @"app::threads::joined_all"({} zeroinitializer)
  ret i32 %v
}
define zeroext i8 @joined_large_fixture() {
  %v = call i8 @"app::threads::joined_large"({} zeroinitializer)
  ret i8 %v
}
define zeroext i8 @unit_on_error_fixture() {
  %v = call i8 @"app::threads::joined_on_error"({} zeroinitializer)
  ret i8 %v
}
define void @owned_payload_fixture(ptr %allocator) {
  call void @"app::threads::owned_payload"({} zeroinitializer, ptr %allocator)
  ret void
}
define void @borrowed_payloads_fixture(ptr %allocator) {
  call void @"app::threads::borrowed_payloads"({} zeroinitializer, ptr %allocator)
  ret void
}
define void @joined_payloads_fixture(ptr %allocator) {
  call void @"app::threads::joined_payloads"({} zeroinitializer, ptr %allocator)
  ret void
}
define void @trap_fixture() {
  call void @"app::threads::worker_trap"({} zeroinitializer)
  ret void
}
define i32 @never_fixture(i1 zeroext %early) {
  %v = call i32 @"app::threads::never_spawn_code"({} zeroinitializer, i1 %early)
  ret i32 %v
}
`
