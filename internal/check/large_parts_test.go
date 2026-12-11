package check

import (
	"fmt"
	"strings"
	"testing"

	"pert/internal/syntax"
)

// T146, B-8: the ownership analysis of an array does the same work at
// every declared length; element parts are listed only for the elements
// a program stores by constant index, the rest stands as one part.
func TestOwnershipWorkIgnoresArrayLength(t *testing.T) {
	const body = `fn f(i: usize) {
	var buf = [7u8; N];
	buf[i] = 9u8;
	buf[0usize] = 5u8;
	buf[3usize] = buf[0usize];
	var w = [0x1234u16; N];
	w[2usize] = 4u16;
	w[i] = w[2usize];
	_ = convert<u64>(buf[3usize]) + convert<u64>(w[2usize]);
}`
	work := func(n int) (int, int) {
		prog := ownershipSource(t, strings.ReplaceAll(body, "N", fmt.Sprint(n)))
		fn := prog.Packages[0].Modules[0].File.Decls[0].(*syntax.FnDecl)
		c := analyzeOwnership(prog, "", fn)
		parts := 0
		for key := range c.state {
			if _, ok := key.(resultPart); ok {
				parts++
			}
		}
		return c.partWork, parts
	}
	smallWork, smallParts := work(16)
	largeWork, largeParts := work(1048576)
	if smallWork != largeWork || smallParts != largeParts || largeWork > 64 || largeParts > 16 {
		t.Fatalf("work %d (parts %d) at length 16, %d (parts %d) at 1048576", smallWork, smallParts, largeWork, largeParts)
	}
}
