package check

import "testing"

// Q37, T4, T31, E20, E25–E27, S30: choose the diagnostic
// after establishing the operand types, and check its primary span.
func TestBatch11BinaryOperators(t *testing.T) {
	for _, op := range []string{"+", "-", "*", "/", "%", "&", "|", "^", "<<", ">>", "<", "<=", ">", ">=", "==", "!="} {
		t.Run(op+"/mismatch", func(t *testing.T) {
			src := "fn f() { _ = 1u8 " + op + " 2u16; }"
			if got := requiredConstCodes(t, map[string]string{"app::a": src}); got != "TYPE.0001@2u16" {
				t.Fatalf("got %q, want TYPE.0001 at the right operand", got)
			}
		})
	}
	for _, op := range []string{"+", "-", "*", "/", "%", "&", "|", "^", "<<", ">>", "<", "<=", ">", ">="} {
		t.Run(op+"/undefined", func(t *testing.T) {
			expr := "true " + op + " 1u8"
			src := "fn f() { _ = " + expr + "; }"
			if got := requiredConstCodes(t, map[string]string{"app::a": src}); got != "TYPE.0004@"+expr {
				t.Fatalf("got %q, want TYPE.0004 at %s", got, expr)
			}
		})
	}
	tests := []struct{ name, src, want string }{
		{"float shift", "fn f() { _ = 1.0f64 << 2u8; }", "TYPE.0004@1.0f64 << 2u8"},
		{"float remainder", "fn f() { _ = 1.0f64 % 2u8; }", "TYPE.0004@1.0f64 % 2u8"},
		{"float arithmetic", "fn f() { _ = 1.0f64 + 2.0f32; }", "TYPE.0001@2.0f32"},
		{"character ordering", "fn f() { _ = 'a' <= 2u8; }", "TYPE.0001@2u8"},
		{"boolean equality", "fn f() { _ = true != 2u8; }", "TYPE.0001@2u8"},
		{"logical and", "fn f() { _ = false && 2u8; }", "TYPE.0001@2u8"},
		{"logical or", "fn f() { _ = true || 2u8; }", "TYPE.0001@2u8"},
		{"logical undefined", "fn f() { _ = 2u8 && false; }", "TYPE.0004@2u8"},
		{"right view", "fn f(v: View<Bytes>) -> bool { return 1u8 == v; }", "TYPE.0001@v"},
		{"left view", "fn f(v: View<Bytes>) -> bool { return v == 1u8; }", "TYPE.0004@v == 1u8"},
		{"array element type", "fn f(x: read [u8; 2], y: read [u16; 2]) -> bool { return x == y; }", "TYPE.0001@y"},
		{"array literals", "fn f() -> bool { return [1u8, 2u8] == [1u16, 2u16]; }", "TYPE.0001@[1u16, 2u16]"},
		{"repeated arrays", "fn f() -> bool { return [1u8; 2] == [1u16; 2]; }", "TYPE.0001@[1u16; 2]"},
		{"nested repeated arrays", "fn f() -> bool { return [[1u8; 2]] == [[1u16; 2]]; }", "TYPE.0001@[[1u16; 2]]"},
		{"array length", "fn f(x: [u8; 2], y: [u8; 3]) -> bool { return x != y; }", "TYPE.0001@y"},
		{"array with views", "fn f(x: read [View<Bytes>; 2], y: read [u8; 2]) -> bool { return x == y; }", "TYPE.0004@x == y"},
		{"same array type", "fn f(x: read [u8; 2], y: read [u8; 2]) -> bool { return x == y; }", ""},
		{"contextual shift", "fn f() -> u8 { return 1u8 << 3; }", ""},
		{"compound shift mismatch", "fn f() { var x = 1u8; x <<= 2u16; }", "TYPE.0001@2u16"},
		{"compound shift undefined", "fn f() { var x = 1.0f64; x <<= 2u8; }", "TYPE.0004@x <<= 2u8;"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := requiredConstCodes(t, map[string]string{"app::a": tt.src}); got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

// Q37, D6: a binary failure has one primary diagnostic even when the
// surrounding expression needs the operator's result.
func TestBatch11OperatorContexts(t *testing.T) {
	tests := []struct{ name, src string }{
		{"initializer", "fn f() { let n: u8 = 1u8 << 2u16; }"},
		{"discard", "fn f() { _ = 1u8 << 2u16; }"},
		{"expression statement", "fn f() { 1u8 << 2u16; }"},
		{"assignment", "fn f() { var n = 0u8; n = 1u8 << 2u16; }"},
		{"return", "fn f() -> u8 { return 1u8 << 2u16; }"},
		{"if condition", "fn f() { if 1u8 < 2u16 {} }"},
		{"while condition", "fn f() { while 1u8 < 2u16 {} }"},
		{"if arm", "fn f(flag: bool) -> u8 { return if flag { 1u8 << 2u16 } else { 0u8 }; }"},
		{"match statement subject", "fn f() { match 1u8 < 2u16 { _ => {} } }"},
		{"match expression subject", "fn f() -> u8 { return match 1u8 < 2u16 { _ => 0u8 }; }"},
		{"match arm", "fn f(flag: bool) -> u8 { return match flag { true => 1u8 << 2u16, false => 0u8 }; }"},
		{"range bound", "fn f() { for n in 0u8..(1u8 << 2u16) { _ = n; } }"},
		{"index", "fn f(a: read [u8; 2]) -> u8 { return a[1usize << 2u16]; }"},
		{"argument", "fn g(n: u8) {} fn f() { g(1u8 << 2u16); }"},
		{"array element", "fn f() { let a: [u8; 1] = [1u8 << 2u16]; }"},
		{"struct field", "struct S { n: u8 } fn f() { _ = S(n: 1u8 << 2u16); }"},
		{"try operand", "fn f() -> Result<u8, u8> { return Ok(Ok(1u8 << 2u16)?); }"},
		{"spawn argument", "fn g(n: u8) {} fn f(t: read Threads) { thread::spawn(t, g(1u8 << 2u16)) as task { thread::join(move(task)); } else (_) {} }"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := requiredConstCodes(t, map[string]string{"app::a": tt.src}); got != "TYPE.0001@2u16" {
				t.Fatalf("got %q, want TYPE.0001 at the right operand", got)
			}
		})
	}
}

// S28, S40, O36, O40, F1: discarded values and place inspections
// use different contexts, also through parentheses and result arms.
func TestBatch11DiscardAndMatchBufferBytes(t *testing.T) {
	tests := []struct{ name, src, want string }{
		{"discard", "fn f(b: read Buffer) { _ = b.bytes; }", "TYPE.0001@b.bytes"},
		{"parenthesized discard", "fn f(b: read Buffer) { _ = ((b.bytes)); }", "TYPE.0001@b.bytes"},
		{"conditional discard", "fn f(b: read Buffer, flag: bool) { _ = if flag { b.bytes } else { unreachable() }; }", "TYPE.0001@b.bytes"},
		{"match arm discard", "fn f(b: read Buffer, flag: bool) { _ = match flag { true => unreachable(), false => b.bytes }; }", "TYPE.0001@b.bytes"},
		{"statement match", "fn f(b: read Buffer) -> u8 { match b.bytes { _ => { return 0u8; } } }", ""},
		{"expression match", "fn f(b: read Buffer) -> u8 { return match (b.bytes) { _ => 0u8 }; }", ""},
		{"match within discard", "fn f(b: read Buffer) { _ = match b.bytes { _ => 0u8 }; }", ""},
		{"projection within discard", "fn f(b: read Buffer) { _ = b.bytes[0usize]; }", ""},
		{"borrow within discard", "fn f(b: read Buffer) { _ = len(b.bytes); }", ""},
		{"view discard", "fn f(a: read [u8; 4]) { _ = a[..]; }", ""},
		{"direct Result discard", "fn f(r: read Result<u8, u8>) { _ = r; }", "RESULT.0001@r"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := requiredConstCodes(t, map[string]string{"app::a": tt.src}); got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}
