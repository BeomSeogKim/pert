package main

import (
	"bytes"
	"strings"
	"testing"
)

// V1, V26, V27: without a command, the command is unavailable with
// invalid_invocation in both encodings, and the exit status is 2.
func TestNoCommand(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "result 1.0 {\"unavailable\":\"invalid_invocation\"} invalid_invocation\n"},
		{[]string{"nonsense"}, "result 1.0 {\"unavailable\":\"invalid_invocation\"} invalid_invocation\n"},
		{[]string{"--json"}, `{"schema":"1.0","command":{"unavailable":"invalid_invocation"},`},
	} {
		var out bytes.Buffer
		if status := run(tc.args, &out); status != 2 {
			t.Errorf("pert %v: exit %d, want 2", tc.args, status)
		}
		if !strings.HasPrefix(out.String(), tc.want) {
			t.Errorf("pert %v printed %q, want a start of %q", tc.args, out.String(), tc.want)
		}
	}
}
