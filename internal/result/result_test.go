package result

import (
	"bytes"
	"strings"
	"testing"
)

func TestKeyOrderAndNoNull(t *testing.T) {
	var b bytes.Buffer
	if err := New("check", nil, "plan_error").WriteJSON(&b); err != nil {
		t.Fatal(err)
	}
	s := b.String()
	if strings.Contains(s, "null") || !strings.HasSuffix(s, "}\n") {
		t.Fatalf("bad envelope: %s", s)
	}
	keys := []string{"schema", "command", "selectors", "outcome", "plan_id",
		"input_hash", "configuration", "toolchain", "rule_set", "policy",
		"format", "targets", "diagnostics", "evidence", "end", "elapsed_ms"}
	last := -1
	for _, k := range keys {
		i := strings.Index(s, `"`+k+`":`)
		if i <= last {
			t.Fatalf("key %s missing or out of order in %s", k, s)
		}
		last = i
	}
}

func TestExitStatus(t *testing.T) {
	for o, want := range map[string]int{"satisfied": 0, "violated": 1,
		"invalid_invocation": 2, "internal_failure": 3, "no_such": 3} {
		if got := ExitStatus(o); got != want {
			t.Errorf("%s: got %d, want %d", o, got, want)
		}
	}
}
