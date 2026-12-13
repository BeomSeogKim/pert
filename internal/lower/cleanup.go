package lower

import (
	"strconv"

	"pert/internal/check"
	"pert/internal/ir"
	"pert/internal/source"
	"pert/internal/syntax"
	"pert/internal/types"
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
		case site.Binding == nil && b.condFlags[site.Value] != nil:
			// O36, O37, I2: release a temporary of a conditional operand
			// only after a path that made it, and once.
			slot, held := b.condFlags[site.Value], b.condValues[site.Value]
			if held == nil {
				continue // no path evaluated it
			}
			flag := b.emit(ir.Op{Kind: ir.Load, Slot: slot}, boolean, site.Span)
			b.ifArms(flag, nil, nil, func() *ir.Value {
				b.temporaries[site.Value] = b.emit(ir.Op{Kind: ir.Load, Slot: held}, held.Type, site.Span)
				b.release(b.lentValue(site), site.Span)
				b.setFlag(slot, false, site.Value)
				return nil
			}, func() *ir.Value { return nil })
			continue
		case site.Binding == nil && b.mixedFlags[ungroup(site.Value)] != nil:
			// T142, O36, O37: release a conditional's value only on the
			// paths where an owned arm made it.
			value = b.lentValue(site)
			flag := b.emit(ir.Op{Kind: ir.Load, Slot: b.mixedFlags[ungroup(site.Value)]}, boolean, site.Span)
			b.ifArms(flag, nil, nil, func() *ir.Value {
				b.release(value, site.Span)
				return nil
			}, func() *ir.Value { return nil })
			continue
		case site.Binding == nil:
			value = b.lentValue(site)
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

// mixedFlag returns the flag slot shared by the mixed conditional e and
// its owned arms (O36, O37).
func (b *builder) mixedFlag(e syntax.Expr, owned []syntax.Expr) *ir.Slot {
	if slot := b.mixedFlags[e]; slot != nil {
		return slot
	}
	if b.mixedFlags == nil {
		b.mixedFlags = make(map[syntax.Expr]*ir.Slot)
	}
	slot := &ir.Slot{ID: len(b.fn.Slots), Type: boolean}
	b.fn.Slots = append(b.fn.Slots, slot)
	b.mixedFlags[e] = slot
	for _, arm := range owned {
		b.mixedFlags[arm] = slot
	}
	return slot
}

func (b *builder) setFlag(slot *ir.Slot, value bool, e syntax.Expr) {
	v := b.constant(boolean, strconv.FormatBool(value), check.ExprSpan(e))
	b.emit(ir.Op{Kind: ir.Store, Slot: slot, Args: []*ir.Value{v}}, nil, check.ExprSpan(e))
}

// lentValue is the value a temporary cleanup releases: a conditional lent
// by address is read through that address (T145).
func (b *builder) lentValue(site check.Cleanup) *ir.Value {
	value := b.temporaries[site.Value]
	if value == nil {
		value = b.temporaries[ungroup(site.Value)]
	}
	if value == nil || !b.addrArms[ungroup(site.Value)] {
		return value
	}
	if _, lent := value.Type.(*types.RawPtr); !lent {
		return value
	}
	return b.emit(ir.Op{Kind: ir.LoadAddr, Args: []*ir.Value{value}}, site.Type, site.Span)
}

// conditionalFlags makes, at function entry, a cleared flag slot for each
// temporary of a conditional operand (CleanupPlan.Conditional, I2).
func (b *builder) conditionalFlags() {
	for _, site := range b.cleanup.Sites {
		if site.Value == nil || !b.cleanup.Conditional[site.Value] || b.condFlags[site.Value] != nil {
			continue
		}
		if b.condFlags == nil {
			b.condFlags = make(map[syntax.Expr]*ir.Slot)
		}
		var slot *ir.Slot
		if owned := b.cleanup.Mixed[site.Value]; owned != nil {
			slot = b.mixedFlag(site.Value, owned)
		} else {
			slot = &ir.Slot{ID: len(b.fn.Slots), Type: boolean}
			b.fn.Slots = append(b.fn.Slots, slot)
		}
		b.condFlags[site.Value] = slot
		b.setFlag(slot, false, site.Value)
	}
}
