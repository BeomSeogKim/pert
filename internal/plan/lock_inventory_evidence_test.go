package plan

import (
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/source"
)

func TestLockInventoryEvidence(t *testing.T) {
	root := t.TempDir()
	graphPackage(t, filepath.Join(root, "alpha"), graphPlan("alpha", linuxGraphTarget))
	graphPackage(t, filepath.Join(root, "beta"), graphPlan("beta", linuxGraphTarget+`,"bindings":["z.bind"]`))
	p := graphRoot(t, linuxGraphTarget+`,"bindings":["a.bind"],"dependencies":{"beta":{"path":"beta"},"alpha":{"path":"alpha"}}`)
	g := ResolveGraphEvidence(p, root, GraphPins)
	if g.Outcome != "" || len(g.Diagnostics) != 0 || g.Identity("alpha") == nil || g.Identity("beta") == nil {
		t.Fatalf("graph did not establish the two dependencies: %q, %v", g.Outcome, g.Diagnostics)
	}

	const surplusBinding = `"app/extra.bind"`
	bindings := `{` + surplusBinding + `:"` + dA + `"}`
	deps := `{` + lockDep("stray", "stray") + `}`
	noCompiler := strings.Replace(evidenceLockHeader, `{"compiler":"`+dA+`"}`, "{}", 1)
	reversed := noCompiler + `,"bindings":` + bindings + `,"dependencies":` + deps + "}"
	absent := evidenceLockHeader + "}"
	complete := evidenceLockHeader + `,"dependencies":{` + lockDep("alpha", "alpha") + "," + lockDep("beta", "beta") +
		`},"bindings":{"app/a.bind":"` + dA + `","beta/z.bind":"` + dA + `"}}`

	for _, tc := range []struct {
		name, text string
		spans      []string
		missing    map[int]MissingLockEntry
	}{
		{
			name: "offsets-and-ties", text: reversed,
			spans: []string{"{}", bindings, bindings, surplusBinding, deps, deps, `"stray"`},
			missing: map[int]MissingLockEntry{
				1: {Section: "bindings", Key: "app/a.bind"},
				2: {Section: "bindings", Key: "beta/z.bind"},
				4: {Section: "dependencies", Key: "alpha"},
				5: {Section: "dependencies", Key: "beta"},
			},
		},
		{
			name: "absent-sections", text: absent,
			spans: []string{absent, absent, absent, absent},
			missing: map[int]MissingLockEntry{
				0: {Section: "dependencies", Key: "alpha"},
				1: {Section: "dependencies", Key: "beta"},
				2: {Section: "bindings", Key: "app/a.bind"},
				3: {Section: "bindings", Key: "beta/z.bind"},
			},
		},
		{name: "clean", text: complete},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, parseCodes := operationLockOf(tc.text)
			if parseCodes != "" {
				t.Fatal(parseCodes)
			}

			var want []diag.Occurrence
			for _, token := range tc.spans {
				start := strings.Index(tc.text, token)
				if start < 0 {
					t.Fatalf("fixture span %q absent", token)
				}
				want = append(want, diag.At("PLAN.0018", diag.Error, source.Span{
					File: l.f, Start: start, End: start + len(token),
				}, ""))
			}

			ds, missing := CheckLockInventoryWithEvidence(l, g)
			first := slices.Clone(ds)
			firstMissing := maps.Clone(missing)
			projected := slices.Clone(ds)
			for i := range projected {
				projected[i].Msg = ""
			}
			if !reflect.DeepEqual(projected, want) || !maps.Equal(missing, tc.missing) {
				t.Fatalf("inventory diagnostics = %#v, missing = %v; want %#v, %v", projected, missing, want, tc.missing)
			}

			legacy := CheckLockInventory(l, g)
			ordinary := CheckLock(p, l, map[string]string{"alpha": "alpha", "beta": "beta"}, []string{"app/a.bind", "beta/z.bind"})
			repeat, repeatMissing := CheckLockInventoryWithEvidence(l, g)
			if !reflect.DeepEqual(first, legacy) || !reflect.DeepEqual(first, ordinary) ||
				!reflect.DeepEqual(first, repeat) || !maps.Equal(firstMissing, repeatMissing) {
				t.Fatalf("inventory differs between original, legacy, ordinary and repeated calls")
			}
			if !reflect.DeepEqual(first, ds) || !maps.Equal(firstMissing, missing) {
				t.Fatal("later calls changed the first result")
			}
			if len(ds) != 0 {
				ds[0].Msg = ""
			}
			clear(missing)
			if !reflect.DeepEqual(first, repeat) || !maps.Equal(firstMissing, repeatMissing) {
				t.Fatal("editing the first result changed the repeated result")
			}
		})
	}
}

func TestLockInventoryEvidenceUnestablished(t *testing.T) {
	p := graphRoot(t, linuxGraphTarget+`,"dependencies":{"unread":{"path":"unread"}}`)
	g := ResolveGraphEvidence(p, t.TempDir(), GraphPins)
	if g.Outcome != "missing_prerequisite" || len(g.Unresolved) != 1 || g.Identity("unread") != nil {
		t.Fatalf("graph did not leave the supplier unresolved: %q, %v", g.Outcome, g.Unresolved)
	}
	present := evidenceLock(t, lockDep("unread", "unread"), `"unread/possible.bind":"`+dA+`"`)
	absent := evidenceLock(t, "", "")
	unchecked, ds := ParseLock(present.f)
	if len(ds) != 0 {
		t.Fatal(ds)
	}

	for _, tc := range []struct {
		name string
		lock *Lock
		g    GraphEvidence
	}{
		{"possible-surplus", present, g},
		{"unproved-missing", absent, g},
		{"no-lock", nil, g},
		{"unchecked-lock", unchecked, g},
		{"no-root", present, GraphEvidence{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, missing := CheckLockInventoryWithEvidence(tc.lock, tc.g)
			if got != nil || len(missing) != 0 || CheckLockInventory(tc.lock, tc.g) != nil {
				t.Fatalf("inventory = %v, missing = %v; want no findings", got, missing)
			}
		})
	}
}
