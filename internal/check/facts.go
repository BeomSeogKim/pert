package check

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"pert/internal/facts"
	"pert/internal/lit"
	"pert/internal/source"
	"pert/internal/syntax"
	"pert/internal/types"
)

// PrimitiveObligation is a precondition of a primitive unchecked operation
// or a condition on a later access through its result, with the provisions
// that govern it (A34).
type PrimitiveObligation struct {
	Kind       string // "precondition" or "access"
	Text       string
	Provisions []string
}

// trustedIntrinsics are the operations whose privilege column in the
// intrinsic table of chapter 09 is "trusted" (B9), with the obligations
// that their contract column and K15 give (A28-A30, B9, K13-K15).
var trustedIntrinsics = map[string][]PrimitiveObligation{
	"raw_read_bytes": {
		{"precondition", "p and n designate one live, initialized, readable region, or p is null and n is zero.", []string{"B9", "A28", "K15"}},
		{"precondition", "No conflicting mutation of the region for the whole use of the view and of every view derived from it.", []string{"B9", "A29"}},
	},
	"raw_data": {
		{"access", "A later access through the pointer is valid only inside the region of the view while the backing storage and the documented access rights hold.", []string{"A30", "K13"}},
		{"access", "The pointer may be null when the view is empty.", []string{"B9", "K13", "K15"}},
	},
	"raw_store": {
		{"precondition", "The destination is valid, aligned and exclusively accessible for the store.", []string{"B9", "K14"}},
		{"precondition", "The allocation the destination designates is live and the written range satisfies I10.", []string{"A28", "K15"}},
	},
}

// PrimitiveObligations returns the obligations of the primitive unchecked
// operation name (A34).
func PrimitiveObligations(name string) []PrimitiveObligation {
	return trustedIntrinsics[name]
}

// Facts returns the ordinary-view fact rows for every resolved package on
// target, after Collect and Resolve (P11-P14, P26, P28, G26, X29).
func Facts(prog *Program, target string) *facts.Set {
	set := &facts.Set{Target: target, Incomplete: map[facts.EdgeKey]bool{}}
	if len(prog.Packages) == 0 {
		return set
	}
	for _, pkg := range prog.Packages {
		for _, mod := range pkg.Modules {
			b := &factBuilder{prog: prog, set: set, mod: mod, excluded: prog.excludedArms[target].nodes}
			b.module()
		}
	}
	contracts, _ := noallocFor(prog, target)
	for _, result := range contracts {
		// X29, P9: the ordinary view has no facts for test declarations.
		if fn, ok := result.Func.Decl.(*syntax.FnDecl); ok && hasAttr(fn.Attrs, "test") {
			continue
		}
		set.Contracts = append(set.Contracts, facts.Contract{
			Owner: noallocID(result.Func), Declared: result.Declared, Status: result.Status,
		})
	}
	sort.SliceStable(set.Params, func(i, j int) bool {
		a, b := set.Params[i], set.Params[j]
		if a.Owner != b.Owner {
			return a.Owner < b.Owner
		}
		return a.Index < b.Index
	})
	sort.SliceStable(set.Calls, func(i, j int) bool {
		a, b := set.Calls[i], set.Calls[j]
		if a.Owner != b.Owner {
			return a.Owner < b.Owner
		}
		return a.Site.Start < b.Site.Start
	})
	sort.SliceStable(set.Trusts, func(i, j int) bool {
		a, b := set.Trusts[i], set.Trusts[j]
		if a.Owner != b.Owner {
			return a.Owner < b.Owner
		}
		return a.Site.Start < b.Site.Start
	})
	return set
}

type factBuilder struct {
	prog  *Program
	set   *facts.Set
	mod   *Module
	owner string // the function whose body is being walked
	// P24: an arm that G10 excludes for the target contributes no row.
	excluded map[any]bool
}

func (b *factBuilder) module() {
	b.set.Modules = append(b.set.Modules, facts.Module{ID: b.mod.Path, Path: b.mod.Src.Path})
	imports := map[*syntax.ImportDecl]*Import{}
	for _, imp := range b.mod.Imports {
		imports[imp.Decl] = imp
	}
	for _, decl := range b.mod.File.Decls {
		switch d := decl.(type) {
		case *syntax.ImportDecl:
			if hasAttr(d.Attrs, "test") {
				// X26, X29: a test-only import is an Import fact only in test
				// plans, and its failure leaves no ordinary row unknown.
				continue
			}
			if imp := imports[d]; imp != nil && imp.Target != nil {
				b.set.Imports = append(b.set.Imports, facts.Import{
					Owner: b.mod.Path, To: imp.Target.Path, Site: b.importSite(d),
				})
			} else {
				// P24: a failed import binding leaves the module's imports incomplete.
				b.set.Incomplete[facts.EdgeKey{Edge: "imports", Owner: b.mod.Path}] = true
			}
		case *syntax.FnDecl:
			if hasAttr(d.Attrs, "test") {
				// X1, X29, P9: a test function is compiled only in the test
				// plan; the ordinary view has no row from it or its body,
				// and its failure leaves no ordinary row unknown (P24).
				continue
			}
			id := b.decl(d, d.Name, "fn", d.Vis, d.Attrs, d.Sp)
			b.params(id, d.Params)
			if hasAttr(d.Attrs, "trusted") {
				b.set.Trusts = append(b.set.Trusts, facts.Trust{
					Site: d.Sp, Owner: id, Kind: "trusted_fn", Assumptions: assumptions(nil, "", false),
				})
			}
			b.owner = id
			b.block(d.Body)
			// O26, C11: release query evidence remains scoped to the root.
			if b.mod.Package == b.prog.Packages[0] && d.Body != nil && !b.prog.declFailed(b.set.Target, d) {
				for _, release := range FunctionCleanup(b.prog, b.set.Target, d).Sites {
					fact := facts.Release{Owner: id, Type: release.Type.String(), Site: release.Span, Explicit: release.Explicit}
					if release.Binding != nil {
						fact.Binding = release.Binding.Name
					}
					b.set.Releases = append(b.set.Releases, fact)
				}
			}
		case *syntax.ExternDecl:
			id := b.decl(d, d.Name, "extern_fn", d.Vis, d.Attrs, d.Sp)
			b.params(id, d.Params)
		case *syntax.StructDecl:
			b.decl(d, d.Name, "struct", d.Vis, d.Attrs, d.Sp)
		case *syntax.EnumDecl:
			b.decl(d, d.Name, "enum", d.Vis, d.Attrs, d.Sp)
		case *syntax.ConstDecl:
			b.decl(d, d.Name, "const", d.Vis, d.Attrs, d.Sp)
		}
	}
}

func (b *factBuilder) decl(decl syntax.Decl, name *syntax.Ident, kind string, vis syntax.Vis, attrs []*syntax.Attr, span source.Span) string {
	id := b.mod.Path + "::" + name.Name
	// P12, P24, D21: keep known rows and mark the affected edge sets.
	if b.prog.declFailed(b.set.Target, decl) {
		for _, edge := range []string{"calls", "params", "contract", "sites"} {
			b.set.Incomplete[facts.EdgeKey{Edge: edge, Owner: id}] = true
		}
		for _, edge := range []string{"imports", "sites"} {
			b.set.Incomplete[facts.EdgeKey{Edge: edge, Owner: b.mod.Path}] = true
		}
	}
	visibility := "private"
	switch vis {
	case syntax.Pub:
		visibility = "pub"
	case syntax.PubPackage:
		visibility = "package"
	}
	b.set.Decls = append(b.set.Decls, facts.Decl{
		ID: id, Module: b.mod.Path, Kind: kind, Visibility: visibility,
		Exported: hasAttr(attrs, "export"), Span: span,
	})
	return id
}

func hasAttr(attrs []*syntax.Attr, name string) bool {
	return findAttr(attrs, name) != nil
}

func findAttr(attrs []*syntax.Attr, name string) *syntax.Attr {
	for _, a := range attrs {
		if a.Name.Name == name {
			return a
		}
	}
	return nil
}

// AttrText returns the decoded text of the one literal argument of the
// attribute name, and whether it is present.
func AttrText(attrs []*syntax.Attr, name string) (string, bool) {
	return basis(attrs, name)
}

// basis returns the decoded text of the one literal argument of the
// attribute name, and whether it is present.
func basis(attrs []*syntax.Attr, name string) (string, bool) {
	a := findAttr(attrs, name)
	if a == nil || len(a.Args) != 1 {
		return "", false
	}
	l, ok := a.Args[0].Value.(*syntax.Lit)
	if !ok || l.Kind != "text" {
		return "", false
	}
	return lit.Text(l.Text), true
}

// importSite spans the import declaration from the "import" keyword
// through its semicolon (J33); attributes before the keyword are skipped.
func (b *factBuilder) importSite(d *syntax.ImportDecl) source.Span {
	src := b.mod.Src.Bytes
	start := d.Sp.Start
	if n := len(d.Attrs); n > 0 {
		pos := d.Attrs[n-1].Sp.End
		for pos < d.Sp.End {
			switch {
			case src[pos] == ' ' || src[pos] == '\t' || src[pos] == '\n' || src[pos] == '\r':
				pos++
			case strings.HasPrefix(string(src[pos:d.Sp.End]), "//"):
				for pos < d.Sp.End && src[pos] != '\n' {
					pos++
				}
			default:
				start = pos
				pos = d.Sp.End
			}
		}
	}
	return source.Span{File: d.Sp.File, Start: start, End: d.Sp.End}
}

// params records the Param rows of a function, keeping the written type
// for display and using the checked type for reachable authority (D29).
func (b *factBuilder) params(owner string, params []*syntax.Param) {
	for i, p := range params {
		row := facts.Param{Owner: owner, Index: i, Type: syntax.Dump(p.Type)}
		typ := b.prog.Info.TypeOf[p.Type]
		if typ == nil {
			// Facts also runs after Resolve alone. Only a bound, bare
			// capability is established without declaration typing (A27).
			if n, ok := p.Type.(*syntax.NamedType); ok && n.Args == nil && len(n.Path.Segs) == 1 {
				if obj, ok := b.prog.Info.Uses[n.Path.Segs[0]].(*Builtin); ok && obj.Kind == BuiltinType && authorityKinds[obj.Ident] {
					typ = nominalType(obj.Ident)
				}
			}
		}
		if typ != nil {
			authority, incomplete := paramAuthority(typ)
			row.Authority = authority
			if incomplete {
				// P24: an invalid branch leaves the edge incomplete
				// even when its primary error is in another declaration.
				b.set.Incomplete[facts.EdgeKey{Edge: "params", Owner: owner}] = true
			}
		}
		for _, kind := range row.Authority {
			if slices.Contains(facts.IOAuthorities, kind) {
				row.ExposesIO = true
				break
			}
		}
		b.set.Params = append(b.set.Params, row)
	}
}

// paramAuthority collects A5 grants from all reachable checked components.
// A6, A16 and F6 leave function values, raw pointers and Buffer as leaves.
func paramAuthority(typ types.Type) ([]string, bool) {
	seen := make(map[types.Type]bool)
	grants := make(map[string]bool)
	incomplete := false
	var visit func(types.Type)
	visit = func(t types.Type) {
		if t == nil || t == invalid {
			incomplete = true
			return
		}
		if seen[t] {
			return
		}
		seen[t] = true
		switch t := t.(type) {
		case *types.Named:
			if kind := grantKind(t); kind != "" {
				grants[kind] = true
				return
			}
			for _, field := range t.Obj.Fields {
				visit(field.Type)
			}
			for _, variant := range t.Obj.Variants {
				for _, payload := range variant.Payloads {
					visit(payload)
				}
			}
		case *types.Array:
			if t.Len != 0 {
				visit(t.Elem)
			}
		case *types.Slice:
			visit(t.Elem)
		case *types.View:
			visit(t.Seq)
		case *types.Option:
			visit(t.Elem)
		case *types.Result:
			visit(t.Ok)
			visit(t.Err)
		}
	}
	visit(typ)

	var authority []string
	for _, kind := range facts.Authorities {
		if grants[kind] {
			authority = append(authority, kind)
		}
	}
	return authority, incomplete
}

// assumptions is the P26 text: [declaration ID, @assume_noalloc basis,
// @assume_abi basis], null for an absent item. attrs may be nil.
func assumptions(attrs []*syntax.Attr, id string, useABI bool) string {
	noalloc, hasNoalloc := basis(attrs, "assume_noalloc")
	abi, hasABI := basis(attrs, "assume_abi")
	hasABI = hasABI && useABI
	item := func(s string, ok bool) string {
		if !ok {
			return "null"
		}
		return jsonText(s)
	}
	return "[" + item(id, hasNoalloc || hasABI) + "," + item(noalloc, hasNoalloc) + "," + item(abi, hasABI) + "]"
}

// jsonText is the P26 string encoding: only `"` and `\` escaped with a
// backslash, U+0000-U+001F and U+007F as lowercase \u00xx, all else
// written directly.
func jsonText(s string) string {
	var sb strings.Builder
	sb.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			sb.WriteByte('\\')
			sb.WriteRune(r)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&sb, `\u%04x`, r)
		default:
			sb.WriteRune(r)
		}
	}
	sb.WriteByte('"')
	return sb.String()
}

// call records the rows of a call expression whose callee resolved to
// obj; unknown marks a callee that is not a named function.
func (b *factBuilder) call(obj Object, unknown bool, site source.Span) {
	if unknown {
		b.set.Calls = append(b.set.Calls, facts.Call{Owner: b.owner, Site: site})
		return
	}
	switch o := obj.(type) {
	case *Func:
		id := o.Module.Path + "::" + o.Ident.Name
		b.set.Calls = append(b.set.Calls, facts.Call{Owner: b.owner, To: id, Site: site})
		if ext, ok := o.Decl.(*syntax.ExternDecl); ok {
			assumed := b.prog.abiAssumptions[b.set.Target]
			b.set.Trusts = append(b.set.Trusts, facts.Trust{
				Site: site, Owner: b.owner, Kind: "foreign_call", Assumptions: assumptions(ext.Attrs, id, assumed == nil || assumed[ext]),
			})
		}
	case *Builtin:
		if _, ok := trustedIntrinsics[o.Ident]; ok && o.Kind == BuiltinFunc {
			b.set.Trusts = append(b.set.Trusts, facts.Trust{
				Site: site, Owner: b.owner, Kind: "unchecked_op", Primitive: o.Ident, Assumptions: assumptions(nil, "", false),
			})
		}
	case *Local, *Param, *Const:
		b.call(nil, true, site)
	}
}

func (b *factBuilder) callee(fun syntax.Expr, site source.Span) {
	// A17, A32, P26: a callback's boundary is foreign even when the
	// declaration and its assumptions are unavailable.
	if f, ok := b.prog.Info.Types[fun].(*types.Func); ok && f.C {
		b.call(nil, true, site)
		b.set.Trusts = append(b.set.Trusts, facts.Trust{
			Site: site, Owner: b.owner, Kind: "foreign_call", Assumptions: assumptions(nil, "", false),
		})
		return
	}
	for {
		p, ok := fun.(*syntax.ParenExpr)
		if !ok {
			break
		}
		fun = p.X
	}
	if p, ok := fun.(*syntax.PathExpr); ok {
		b.call(b.prog.Info.Uses[p.Path.Segs[len(p.Path.Segs)-1]], false, site)
		return
	}
	b.call(nil, true, site)
}

func (b *factBuilder) block(block *syntax.Block) {
	if block == nil {
		return
	}
	for _, s := range block.Stmts {
		b.stmt(s)
	}
}

func (b *factBuilder) stmt(stmt syntax.Stmt) {
	switch s := stmt.(type) {
	case *syntax.Block:
		b.block(s)
	case *syntax.LetStmt:
		b.expr(s.Value)
	case *syntax.ReturnStmt:
		b.expr(s.Value)
	case *syntax.IfStmt:
		b.expr(s.Cond)
		if !b.excluded[s.Then] {
			b.block(s.Then)
		}
		if s.Else != nil && !b.excluded[s.Else] {
			b.stmt(s.Else)
		}
	case *syntax.WhileStmt:
		b.expr(s.Cond)
		b.block(s.Body)
	case *syntax.ForStmt:
		b.expr(s.Iter)
		b.expr(s.End)
		b.block(s.Body)
	case *syntax.MatchStmt:
		b.expr(s.Subject)
		// S17, P11: a shared arm contributes the rows of its body once.
		for _, arm := range s.Arms {
			if !b.excluded[arm] {
				b.block(arm.Body)
			}
		}
	case *syntax.SplitStmt:
		b.expr(s.Place)
		b.expr(s.Index)
		b.block(s.Body)
		b.block(s.Else)
	case *syntax.SpawnStmt:
		b.expr(s.Scope)
		// H21: the worker must be reachable for policy and authority.
		b.call(b.prog.Info.Uses[s.Fn.Segs[len(s.Fn.Segs)-1]], false, s.Fn.Sp)
		b.args(s.Args)
		b.block(s.Body)
		b.block(s.Else)
	case *syntax.DiscardStmt:
		b.expr(s.Value)
	case *syntax.ExprStmt:
		b.expr(s.X)
	case *syntax.AssignStmt:
		b.expr(s.Target)
		b.expr(s.Value)
	}
}

func (b *factBuilder) args(args []*syntax.Arg) {
	for _, a := range args {
		b.expr(a.X)
	}
}

func (b *factBuilder) expr(expr syntax.Expr) {
	switch e := expr.(type) {
	case *syntax.BinaryExpr:
		b.expr(e.X)
		b.expr(e.Y)
	case *syntax.UnaryExpr:
		b.expr(e.X)
	case *syntax.CallExpr:
		if e.Fields == nil {
			b.callee(e.Fun, e.Sp)
		}
		b.expr(e.Fun)
		b.args(e.Args)
		for _, f := range e.Fields {
			b.expr(f.Value)
		}
	case *syntax.IndexExpr:
		b.expr(e.X)
		b.expr(e.Index)
	case *syntax.SelectExpr:
		b.expr(e.X)
	case *syntax.TryExpr:
		// E2, E3, P11: propagation contributes only the operand's calls.
		b.expr(e.X)
	case *syntax.ParenExpr:
		b.expr(e.X)
	case *syntax.ArrayExpr:
		for _, elem := range e.Elems {
			b.expr(elem)
		}
		b.expr(e.Repeat)
	case *syntax.TypedCallExpr:
		b.call(b.prog.Info.Uses[e.Head], false, e.Sp)
		b.args(e.Args)
	case *syntax.MoveExpr:
		b.expr(e.Place)
	case *syntax.IfExpr:
		b.expr(e.Cond)
		if !b.excluded[e.Then] {
			b.expr(e.Then)
		}
		if e.Else == nil || !b.excluded[e.Else] {
			b.expr(e.Else)
		}
	case *syntax.MatchExpr:
		b.expr(e.Subject)
		// S17, P11: alternatives share one body and its sites.
		for _, arm := range e.Arms {
			if !b.excluded[arm] {
				b.expr(arm.Value)
			}
		}
	case *syntax.ArmReturn:
		b.expr(e.Value)
	}
}
