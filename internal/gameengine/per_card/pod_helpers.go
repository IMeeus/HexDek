package per_card

import (
	"github.com/hexdek/hexdek/internal/gameengine"
)

// Shared by the pod_*.go handlers.

func podIsType(gs *gameengine.GameState, p *gameengine.Permanent, t string) bool {
	return p != nil && p.Card != nil && (gs.HasTypeOf(p, t) || cardHasKeyword(p.Card, "changeling"))
}

func podTargetable(gs *gameengine.GameState, p *gameengine.Permanent, bySeat int) bool {
	if p == nil || p.Card == nil || p.PhasedOut || gs.HasKeywordOf(p, "shroud") {
		return false
	}
	return p.Controller == bySeat || !gs.HasKeywordOf(p, "hexproof")
}

func podCreatureWorth(gs *gameengine.GameState, p *gameengine.Permanent) int {
	return 3*gs.PowerOf(p) + gs.ToughnessOf(p) + 2*cardCMC(p.Card)
}

// podBestCreature returns the most valuable creature on the given seats that
// bySeat can target and keep accepts (nil keep = any).
func podBestCreature(gs *gameengine.GameState, bySeat int, seats []int, keep func(*gameengine.Permanent) bool) *gameengine.Permanent {
	var best *gameengine.Permanent
	for _, i := range seats {
		if gs.Seats[i] == nil {
			continue
		}
		for _, p := range gs.Seats[i].Battlefield {
			if p == nil || !p.IsCreature() || !podTargetable(gs, p, bySeat) || keep != nil && !keep(p) {
				continue
			}
			if best == nil || podCreatureWorth(gs, p) > podCreatureWorth(gs, best) {
				best = p
			}
		}
	}
	return best
}

// podChosenCreature is the spell's announced creature target, else the best
// opposing one.
func podChosenCreature(gs *gameengine.GameState, item *gameengine.StackItem, keep func(*gameengine.Permanent) bool) *gameengine.Permanent {
	for _, t := range item.Targets {
		if p := t.Permanent; p != nil && p.Controller != item.Controller && p.IsCreature() && (keep == nil || keep(p)) {
			return p
		}
	}
	return podBestCreature(gs, item.Controller, gs.LivingOpponents(item.Controller), keep)
}

func podSpellSource(item *gameengine.StackItem) *gameengine.Permanent {
	return &gameengine.Permanent{Card: item.Card, Controller: item.Controller, Owner: item.Controller, Flags: map[string]int{}}
}

// podFreeCast casts card from zone without paying its mana cost. Instants and
// sorceries are exiled afterwards when exile is set.
func podFreeCast(gs *gameengine.GameState, seat int, card *gameengine.Card, zone, source string, exile bool) bool {
	if card == nil || gameengine.CardHasCounterSpell(card) && len(gs.Stack) == 0 {
		return false
	}
	if blocked, _ := gameengine.SpellCapBlocksCast(gs, seat, card); blocked {
		return false
	}
	g := gameengine.NewFreeCastFromExilePermission(seat, source)
	g.Zone, g.ExileOnResolve = zone, exile
	gameengine.RegisterZoneCastGrant(gs, card, g)
	if _, err := gameengine.CastFromZone(gs, seat, card, zone, g, nil); err != nil {
		gameengine.RemoveZoneCastGrant(gs, card)
		return false
	}
	return true
}

// podFreeCastBest tries the matching cards from the most expensive down.
func podFreeCastBest(gs *gameengine.GameState, seat int, cards []*gameengine.Card, zone, source string, exile bool, keep func(*gameengine.Card) bool) *gameengine.Card {
	tried := map[*gameengine.Card]bool{}
	for {
		c := bestCardBy(cards, func(c *gameengine.Card) bool { return !tried[c] && !cardHasType(c, "land") && keep(c) })
		if c == nil {
			return nil
		}
		tried[c] = true
		if podFreeCast(gs, seat, c, zone, source, exile) {
			return c
		}
	}
}

func podAllGraveyards(gs *gameengine.GameState) (out []*gameengine.Card) {
	for _, s := range gs.Seats {
		if s != nil && !s.LeftGame {
			out = append(out, s.Graveyard...)
		}
	}
	return
}

func podAttach(gs *gameengine.GameState, eq, target *gameengine.Permanent) {
	if eq == nil || target == nil || eq == target || eq.AttachedTo == target {
		return
	}
	eq.AttachedTo = target
	gs.InvalidateCharacteristicsCache()
	gs.LogEvent(gameengine.Event{Kind: "attach", Seat: target.Controller, Source: eq.Card.DisplayName(),
		Details: map[string]interface{}{"attached_to": target.Card.DisplayName()}})
}

func podCounters(gs *gameengine.GameState, p *gameengine.Permanent, kind string, n int) {
	if p == nil || n <= 0 {
		return
	}
	if m, cancelled := gameengine.FirePutCounterEvent(gs, p, kind, n, p); !cancelled && m > 0 {
		p.AddCounter(kind, m)
	}
	gs.InvalidateCharacteristicsCache()
}

// podSteal gives seat control of p: until end of turn (untapped, hasty), or
// for as long as source stays on the battlefield.
func podSteal(gs *gameengine.GameState, p *gameengine.Permanent, seat int, source *gameengine.Permanent) bool {
	if p == nil {
		return false
	}
	prev := p.Controller
	if !gameengine.ApplyControlChange(gs, p, seat) {
		return false
	}
	if source != nil {
		gameengine.RegisterSourceControlGrant(gs, p, prev, source.Timestamp)
	} else {
		gameengine.RegisterTempControlGrant(gs, p, prev)
		gameengine.UntapPermanent(gs, p, "gain control")
		grantKeywordUntilEOT(gs, p, "haste")
	}
	gs.LogEvent(gameengine.Event{Kind: "gain_control", Seat: seat, Source: p.Card.DisplayName(),
		Details: map[string]interface{}{"from": prev}})
	return true
}

// podDamagePlayer deals damage from a named source to a player.
func podDamagePlayer(gs *gameengine.GameState, seat, n int, source string) {
	if n > 0 {
		gameengine.DealDamage(gs, seat, n, source)
	}
}

// podSacrificeAtEndStep sacrifices p at the beginning of the next end step.
func podSacrificeAtEndStep(gs *gameengine.GameState, p *gameengine.Permanent, name string) {
	gs.RegisterDelayedTrigger(&gameengine.DelayedTrigger{
		TriggerAt: "next_end_step", ControllerSeat: p.Controller, SourceCardName: name, OneShot: true,
		EffectFn: func(gs *gameengine.GameState) {
			if gameengine.IsEffectivelyOnBattlefield(gs, p) {
				gameengine.SacrificePermanent(gs, p, name)
			}
		},
	})
}

// podThreatOrder lists seat's living opponents, most life first.
func podBiggestOpponent(gs *gameengine.GameState, seat int) int {
	best := -1
	score := func(i int) int {
		n := gs.Seats[i].Life
		for _, p := range gs.Seats[i].Battlefield {
			if p != nil && p.IsCreature() && !p.PhasedOut {
				n += 2 * gs.PowerOf(p)
			}
		}
		return n
	}
	for _, o := range gs.LivingOpponents(seat) {
		if best < 0 || score(o) > score(best) {
			best = o
		}
	}
	return best
}

func podDiscardHand(gs *gameengine.GameState, seat int) int {
	hand := append([]*gameengine.Card(nil), gs.Seats[seat].Hand...)
	for _, c := range hand {
		gameengine.DiscardCard(gs, c, seat)
	}
	return len(hand)
}

func podTokenCopy(gs *gameengine.GameState, card *gameengine.Card, seat int) *gameengine.Permanent {
	toks := mintTokens(gs, seat, 1, nil, false, func() *gameengine.Card {
		return gameengine.MintTokenAsCopyOf(gs, card, seat, "")
	})
	if len(toks) == 0 {
		return nil
	}
	return toks[0]
}

func podSelf(_ *gameengine.GameState, perm *gameengine.Permanent, ctx map[string]interface{}) bool {
	return ctx["perm"] == perm
}

func podMyTurn(gs *gameengine.GameState, perm *gameengine.Permanent, _ map[string]interface{}) bool {
	return gs.Active == perm.Controller
}
