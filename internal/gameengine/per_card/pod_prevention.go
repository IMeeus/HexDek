package per_card

import (
	"github.com/hexdek/hexdek/internal/gameast"
	"github.com/hexdek/hexdek/internal/gameengine"
)

// registerPodPrevention wires the prevention spells whose second half the
// parser keeps only as text.
func registerPodPrevention(r *Registry) {
	r.OnResolve("Deflecting Palm", deflectingPalm)
	r.OnResolve("Take the Bait", takeTheBait)
}

// deflectingPalm: "The next time a source of your choice would deal damage to
// you this turn, prevent that damage. If damage is prevented this way,
// Deflecting Palm deals that much damage to that source's controller."
//
// The chosen source is the strongest creature attacking the caster.
// Without one, the next damage from any opponent's source is taken instead.
func deflectingPalm(gs *gameengine.GameState, item *gameengine.StackItem) {
	if gs == nil || item == nil || item.Card == nil {
		return
	}
	seat, name := item.Controller, item.Card.DisplayName()
	gameengine.AddPreventionShield(gs, gameengine.PreventionShield{
		TargetSeat: seat, Amount: -1, SourceCard: name, ExpiresEndOfTurn: true,
		OthersSourcesOnly: true, NextInstance: true, OnlySource: StrongestAttackerOn(gs, seat),
		AfterPrevent: func(gs *gameengine.GameState, src *gameengine.Permanent, amount int) {
			if src != nil {
				gameengine.DealDamage(gs, src.Controller, amount, name)
			}
		},
	})
}

// StrongestAttackerOn returns the creature with the highest power attacking
// seat, or nil.
func StrongestAttackerOn(gs *gameengine.GameState, seat int) *gameengine.Permanent {
	var best *gameengine.Permanent
	for _, s := range gs.Seats {
		if s == nil {
			continue
		}
		for _, p := range s.Battlefield {
			if p == nil || !p.IsAttacking() {
				continue
			}
			if def, ok := gameengine.AttackerDefender(p); !ok || def != seat {
				continue
			}
			if best == nil || gs.PowerOf(p) > gs.PowerOf(best) {
				best = p
			}
		}
	}
	return best
}

// takeTheBait: "Prevent all combat damage that would be dealt to you and
// planeswalkers you control this turn. Untap all attacking creatures and goad
// them. After this phase, there is an additional combat phase." The parser
// kept the untap but not the goad, so the whole spell resolves here.
func takeTheBait(gs *gameengine.GameState, item *gameengine.StackItem) {
	if gs == nil || item == nil || item.Card == nil {
		return
	}
	name := item.Card.DisplayName()
	gameengine.AddPreventionShield(gs, gameengine.PreventionShield{
		TargetSeat: item.Controller, Amount: -1, SourceCard: name,
		ExpiresEndOfTurn: true, CombatOnly: true,
	})
	for _, s := range gs.Seats {
		if s == nil {
			continue
		}
		for _, p := range s.Battlefield {
			if p != nil && p.IsCreature() && p.IsAttacking() {
				gameengine.UntapPermanent(gs, p, name)
				gameengine.GoadCreature(gs, item.Controller, p)
			}
		}
	}
	src := &gameengine.Permanent{Card: item.Card, Controller: item.Controller, Owner: item.Controller, Flags: map[string]int{}}
	gameengine.ResolveEffect(gs, src, &gameast.ExtraCombat{AfterThis: true})
}
