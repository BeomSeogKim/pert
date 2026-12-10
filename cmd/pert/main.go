// Command pert is the Pert toolchain (X27).
package main

import (
	"io"
	"os"

	"pert/internal/diag"
	"pert/internal/driver"
	"pert/internal/result"
)

var commands = map[string]bool{
	"plan": true, "check": true, "build": true, "run": true, "test": true,
	"bench": true, "fmt": true, "query": true, "explain": true, "guide": true,
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout))
}

func run(args []string, stdout io.Writer) int {
	jsonOut := false
	var rest []string
	for _, a := range args {
		if a == "--json" {
			jsonOut = true
			continue
		}
		rest = append(rest, a)
	}
	var r *result.Result
	switch {
	case len(rest) == 0 || !commands[rest[0]]:
		r = result.New("", rest, "invalid_invocation")
		r.Command = diag.Unavailable{Reason: "invalid_invocation"} // V1: not a command
		r.Outcome = "invalid_invocation"
	case rest[0] == "plan":
		r = driver.Plan(".", rest[1:])
	case rest[0] == "check":
		r = driver.Check(".", rest[1:]...)
	case rest[0] == "fmt":
		r = driver.Fmt(".", rest[1:])
	case rest[0] == "build":
		r = driver.Build(".", rest[1:])
	case rest[0] == "query":
		r = driver.Query(".", rest[1:])
	case rest[0] == "explain":
		r = driver.Explain(".", rest[1:])
	case rest[0] == "test":
		r = driver.Test(".", rest[1:])
	default:
		// The other commands are not implemented yet.
		r = result.New(rest[0], rest[1:], "internal_failure")
	}
	var err error
	switch {
	case jsonOut:
		err = r.WriteJSON(stdout)
	case r.Command == "fmt":
		err = driver.WriteFmtText(stdout, r)
	case r.Command == "query" || r.Command == "explain":
		err = driver.WriteLookupText(stdout, r)
	case r.Command == "test":
		err = driver.WriteTestText(stdout, r)
	default:
		// X17: both encodings use the same result.
		err = r.WriteText(stdout)
	}
	if err != nil {
		return 3
	}
	return result.ExitStatus(r.Outcome)
}
