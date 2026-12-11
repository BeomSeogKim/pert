package lower

import (
	"pert/internal/ir"
	"pert/internal/source"
	"pert/internal/syntax"
)

// O22, O24, I5: the checked edge lists live owners and abandoned
// temporaries in execution order, after any outgoing value was evaluated.
func (b *builder) cleanups(edge any) {
	if !b.live() {
		return
	}
	for _, site := range b.cleanup.Edges[edge] {
		var value *ir.Value
		switch {
		case site.Task != nil:
			b.closeTask(site.Task, site.Span)
			continue
		case site.Binding == nil:
			value = b.temporaries[site.Value]
		default:
			local := b.bindings[b.info.Defs[site.Binding]]
			value = local.value
			if local.slot != nil {
				value = b.emit(ir.Op{Kind: ir.Load, Slot: local.slot}, site.Type, site.Span)
			}
		}
		b.release(value, site.Span)
	}
}

func (b *builder) releaseIgnored(subject *ir.Value, pat syntax.Pattern) {
	for _, site := range b.cleanup.IgnoredPattern(pat) {
		value := subject
		if site.Variant >= 0 {
			value = b.emit(ir.Op{Kind: ir.VariantPayload, Args: []*ir.Value{subject}, Variant: site.Variant, Fields: []int{site.Position}}, site.Type, site.Span)
		}
		b.release(value, site.Span)
	}
}

func (b *builder) release(value *ir.Value, site source.Span) {
	if value == nil {
		b.unsupported(site, "cleanup without an evaluated owner")
		return
	}
	b.emit(ir.Op{Kind: ir.Release, Args: []*ir.Value{value}}, nil, site)
}
