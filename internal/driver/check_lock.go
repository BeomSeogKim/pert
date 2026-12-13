package driver

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"pert/internal/diag"
	"pert/internal/plan"
	"pert/internal/toolchain"
)

func logicalBindings(p *plan.Plan) []string {
	// The plan stores J3 relative paths, while the lock and toolchain
	// verifier use G25 logical paths.
	bindings := make([]string, len(p.Bindings))
	for i, path := range p.Bindings {
		bindings[i] = p.Package + "/" + path
	}
	return bindings
}

func (c *checkRun) verifyLock(lock *plan.Lock) ([]string, []diag.Occurrence) {
	defer c.measure("verify")()
	tc, root, ds := openToolchain(c.plan.Toolchain, c.dir)
	if len(ds) != 0 {
		for _, target := range c.targets() {
			c.missingPins[target] = true
		}
		return nil, ds
	}
	c.toolchain = tc
	c.stdlibPin = lock.Toolchains[c.plan.Toolchain].Components["stdlib"]

	p := *c.plan
	dir := c.dir
	var deps map[string]toolchain.ResolvedDependency
	if len(c.packages) > 1 {
		dir = c.packages[0].Dir
		deps = resolvedDependencies(c.packages)
	} else {
		p.Bindings = logicalBindings(c.plan)
	}
	var verified []string
	c.targetInputs = make(map[string]toolchain.TargetInputs)
	// J17, G13: Verify returns targetless diagnostics. Verify each target
	// alongside its shared pins so a bad descriptor gates only that target.
	for _, target := range c.plan.Targets {
		p.Targets = []plan.Target{target}
		var inputs toolchain.TargetInputs
		var findings []diag.Occurrence
		if deps != nil {
			inputs, findings = toolchain.VerifyTargetWithDependencies(&p, lock, tc, dir, deps)
		} else {
			inputs, findings = toolchain.VerifyTarget(&p, lock, tc, dir)
		}
		if len(findings) != 0 {
			c.missingPins[target.ID] = true
			ds = append(ds, localPinDiagnostics(findings, dir, root, target.ID)...)
		} else {
			c.targetInputs[target.ID] = inputs
			verified = append(verified, target.ID)
		}
	}
	return verified, ds
}

// J37: openToolchain opens the locally selected toolchain named name. When
// it cannot, each diagnostic names the directory it looked in and whether
// PERT_TOOLCHAIN_ROOT or the default chose it.
func openToolchain(name, dir string) (*toolchain.Toolchain, string, []diag.Occurrence) {
	root := toolchain.Root(name)
	tc, ds := toolchain.Open(root)
	if len(ds) == 0 {
		return tc, root, nil
	}
	where := "; looked in " + strconv.Quote(root) + ", named by PERT_TOOLCHAIN_ROOT (J37)"
	if os.Getenv("PERT_TOOLCHAIN_ROOT") == "" {
		where = "; looked in " + strconv.Quote(root) + ", the default $HOME/.pert/toolchains/" + name +
			" because PERT_TOOLCHAIN_ROOT is not set (J37)"
	}
	ds = localPinDiagnostics(ds, dir, root, "")
	for i := range ds {
		ds[i].Msg += where
	}
	return nil, root, ds
}

// G25: filesystem errors from the toolchain can name paths below either
// physical root. Keep those paths local to their respective logical roots.
func localPinDiagnostics(ds []diag.Occurrence, dir, toolchainRoot, target string) []diag.Occurrence {
	for i := range ds {
		ds[i].Target = target
		for _, root := range []string{toolchainRoot, dir} {
			if prefix := filepath.Clean(root); prefix != "." && prefix != string(filepath.Separator) {
				ds[i].Msg = strings.ReplaceAll(ds[i].Msg, prefix+string(filepath.Separator), "")
			}
		}
	}
	return ds
}
