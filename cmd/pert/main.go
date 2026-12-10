// Command pert is the Pert toolchain (X27).
package main

import (
	"fmt"
	"os"

	"pert/internal/driver"
	"pert/internal/result"
)

var commands = map[string]bool{
	"plan": true, "check": true, "build": true, "run": true, "test": true,
	"bench": true, "fmt": true, "query": true, "explain": true, "guide": true,
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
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
		r.Command = r.PlanID // unavailable: not a command
		r.Outcome = "invalid_invocation"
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
	if jsonOut {
		if err := r.WriteJSON(os.Stdout); err != nil {
			return 3
		}
	} else if r.Command == "fmt" {
		if err := driver.WriteFmtText(os.Stdout, r); err != nil {
			return 3
		}
	} else if r.Command == "query" || r.Command == "explain" {
		if err := driver.WriteLookupText(os.Stdout, r); err != nil {
			return 3
		}
	} else if r.Command == "test" {
		if err := driver.WriteTestText(os.Stdout, r); err != nil {
			return 3
		}
	} else if r.Command == "check" || r.Command == "build" {
		// X17: both encodings use the same result.
		if err := r.WriteText(os.Stdout); err != nil {
			return 3
		}
	} else {
		fmt.Printf("result %s %v %s\n", r.Schema, r.Command, r.Outcome)
	}
	return result.ExitStatus(r.Outcome)
}
