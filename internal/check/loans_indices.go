package check

import (
	"strconv"
	"strings"
)

// O14, O20: an array component describes a half-open interval of possible
// indices. A singleton uses its index as the component name.
type loanIndices struct{ start, end uint64 }

func (r loanIndices) part() string {
	start := strconv.FormatUint(r.start, 10)
	if r.end-r.start == 1 {
		return start
	}
	return start + ":" + strconv.FormatUint(r.end, 10)
}

func loanIndexRange(part string) (loanIndices, bool) {
	if part == "" || part[0] < '0' || part[0] > '9' {
		return loanIndices{}, false
	}
	start, end, interval := strings.Cut(part, ":")
	lo, err := strconv.ParseUint(start, 10, 64)
	if err != nil {
		return loanIndices{}, false
	}
	if !interval {
		return loanIndices{lo, lo + 1}, lo != ^uint64(0)
	}
	hi, err := strconv.ParseUint(end, 10, 64)
	return loanIndices{lo, hi}, err == nil
}

func loanPartsOverlap(a, b string) bool {
	if a == b || a == "*" || b == "*" {
		return true
	}
	left, indexed := loanIndexRange(a)
	if !indexed {
		return false
	}
	right, indexed := loanIndexRange(b)
	return indexed && left.overlap(right)
}

func (r loanIndices) overlap(other loanIndices) bool {
	return max(r.start, other.start) < min(r.end, other.end)
}

// O20, I3: keep the parts of ref outside an exact destination. An index
// interval may contribute to both the replaced element and its siblings.
func loanKeepOtherComponents(out loanRefs, ref loanRef, destination []string, prefix string) {
	if len(destination) == 0 {
		return
	}
	part, rest, ok := strings.Cut(ref.path, "/")
	target := destination[0]
	if ok && part == target {
		ref.path = rest
		loanKeepOtherComponents(out, ref, destination[1:], prefix+target+"/")
		return
	}
	r, interval := loanIndexRange(part)
	index, indexed := loanIndexRange(target)
	if !ok || !interval || !indexed || !r.overlap(index) {
		ref.path = prefix + ref.path
		out[ref] = struct{}{}
		return
	}
	if r.start < index.start {
		left := loanIndices{r.start, index.start}
		other := ref
		other.path = prefix + left.part() + "/" + rest
		out[other] = struct{}{}
	}
	if index.end < r.end {
		right := loanIndices{index.end, r.end}
		other := ref
		other.path = prefix + right.part() + "/" + rest
		out[other] = struct{}{}
	}
	ref.path = rest
	loanKeepOtherComponents(out, ref, destination[1:], prefix+target+"/")
}
