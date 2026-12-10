package driver

import (
	"path/filepath"
	"slices"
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
	root := toolchain.Root(c.plan.Toolchain)
	tc, ds := toolchain.Open(root)
	if len(ds) != 0 {
		for _, target := range c.targets() {
			c.missingPins[target] = true
		}
		return nil, localPinDiagnostics(ds, c.dir, root, "")
	}

	p := *c.plan
	p.Bindings = logicalBindings(c.plan)
	var verified []string
	// J17, G13: Verify returns targetless diagnostics. Verify each target
	// alongside its shared pins so a bad descriptor gates only that target.
	for _, target := range c.plan.Targets {
		p.Targets = []plan.Target{target}
		findings := toolchain.Verify(&p, lock, tc, c.dir)
		if len(findings) != 0 {
			c.missingPins[target.ID] = true
			ds = append(ds, localPinDiagnostics(findings, c.dir, root, target.ID)...)
		} else {
			verified = append(verified, target.ID)
		}
	}
	if len(verified) != 0 {
		// V8: order the whole component lines, including their digests.
		components := lock.Toolchains[p.Toolchain].Components
		lines := make([]string, 0, len(components))
		for name, digest := range components {
			lines = append(lines, "component "+digest+" "+name+"\n")
		}
		slices.Sort(lines)
		c.toolchainID = plan.FileDigest([]byte(strings.Join(lines, "")))
	}
	return verified, ds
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
