package toolchain

import (
	"fmt"

	"pert/internal/diag"
	"pert/internal/plan"
	"pert/internal/targetfile"
)

// TargetInputs contains only data read from bytes verified against the lock
// (G6, G11-G13, J17, J19). Package bindings are needed when source has externs.
type TargetInputs struct {
	Descriptor   targetfile.Descriptor
	Signatures   map[string]targetfile.Signature
	BindingError error
}

// VerifyTarget verifies the shared pins and the one target in p, then
// decodes the target tree and merges its platform and package signatures.
func VerifyTarget(p *plan.Plan, lock *plan.Lock, tc *Toolchain, dir string) (TargetInputs, []diag.Occurrence) {
	inputs, result := verifyTarget(p, lock, tc, dir, nil)
	return inputs, result.occurrences
}

// VerifyTargetWithDependencies verifies the pins and decodes the signatures
// for one target (G13, J17, J19). Start with a clean parsed full root plan and
// lock and a complete resolved graph. The lexical route uses
// CheckLockWithDependencies on the full root plan, parsed lock and complete
// dependency set, with the same written path in each lock row and dependency.
//
// The identity-aware route uses plan.ParseLockForOperation and a clean, closed,
// unambiguous graph from plan.ResolveGraphEvidence in plan.GraphPins mode (J4).
// Require successful plan.CheckLockInventory for the selected toolchain and
// compiler key, every root target, all non-root packages and all logical
// bindings (J16, J18, J46), and successful plan.CheckDependencyLockPaths for
// every required row's directory identity (J45). Use the canonical RootDir as
// dir and the same graph's complete PinPackages view to build deps. Key deps by
// non-root package name and use each validated plan and proved root-relative
// route. Any graph or route gap prevents the call.
//
// After either route succeeds, pass the requested single-target root view as
// p and the selected installed toolchain as tc. All plans retain the
// package-relative binding paths returned by plan.Parse.
func VerifyTargetWithDependencies(p *plan.Plan, lock *plan.Lock, tc *Toolchain, dir string, deps map[string]ResolvedDependency) (TargetInputs, []diag.Occurrence) {
	inputs, result := verifyTargetWithDependencies(p, lock, tc, dir, deps)
	return inputs, result.occurrences
}

func verifyTargetWithDependencies(p *plan.Plan, lock *plan.Lock, tc *Toolchain, dir string, deps map[string]ResolvedDependency) (TargetInputs, dependencyPinResult) {
	root := *p
	root.Bindings = logicalBindingPaths(p)
	return verifyTarget(&root, lock, tc, dir, deps)
}

func verifyTarget(p *plan.Plan, lock *plan.Lock, tc *Toolchain, dir string, deps map[string]ResolvedDependency) (TargetInputs, dependencyPinResult) {
	id := p.Targets[0].ID
	targetFiles := map[string][]byte{"descriptor.json": nil, "bindings.json": nil}
	packageFiles := make(map[string][]byte)
	result := verify(p, lock, tc, dir, deps, targetFiles, packageFiles)
	if len(result.occurrences) != 0 {
		return TargetInputs{}, result
	}
	d, err := targetfile.DecodeDescriptor(targetFiles["descriptor.json"], id)
	if err != nil {
		result.occurrences = []diag.Occurrence{occ("TARGET.0003", "Cannot read descriptor.json for "+id+": "+err.Error())}
		return TargetInputs{}, result
	}
	platform, err := targetfile.DecodeBindings(targetFiles["bindings.json"])
	if err == nil && (len(platform) != 1 || platform[id] == nil) {
		err = fmt.Errorf("expected a catalog for %s", id)
	}
	var own []targetfile.Signature
	if err == nil {
		own, err = platform.For(id)
	}
	if err != nil {
		result.occurrences = []diag.Occurrence{occ("TARGET.0003", "Cannot read platform bindings.json for "+id+": "+err.Error())}
		return TargetInputs{}, result
	}

	in := TargetInputs{Descriptor: d, Signatures: make(map[string]targetfile.Signature)}
	in.add(own)
	for _, path := range sortedKeys(packageFiles) {
		// G13: only this target's section is evidence for this target.
		b, err := targetfile.DecodeBindings(packageFiles[path])
		var entries []targetfile.Signature
		if err == nil {
			entries, err = b.For(id)
		}
		if err == nil {
			err = in.add(entries)
		}
		if err != nil {
			in.BindingError = fmt.Errorf("%s: %w", path, err)
			break
		}
	}
	return in, result
}

func (in TargetInputs) add(entries []targetfile.Signature) error {
	for _, entry := range entries {
		if _, ok := in.Signatures[entry.Symbol]; ok {
			return fmt.Errorf("more than one binding supplies %q", entry.Symbol)
		}
		in.Signatures[entry.Symbol] = entry
	}
	return nil
}
