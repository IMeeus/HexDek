package per_card

import (
	"github.com/hexdek/hexdek/internal/gameengine"
)

// Instants and sorceries of the pod decks that resolved without doing their
// printed effect. OnResolve replaces the parsed effect, so each handler does
// the whole card.

func registerPodSpells(r *Registry) {
	useful := func(name string, f func(gs *pgs, seat int, c *pcard) bool) { gameengine.CastUseful[name] = f }
	oppCreature := func(gs *pgs, seat int, _ *pcard) bool {
		return podBestCreature(gs, seat, gs.LivingOpponents(seat), nil) != nil
	}

	// --- Elementals ---
	r.OnResolve("Shatter the Sky", func(gs *pgs, it *gameengine.StackItem) {
		src := podSpellSource(it)
		var all []*pperm
		for _, i := range gs.LivingSeats() {
			big := false
			for _, p := range gs.Seats[i].Battlefield {
				if p != nil && p.IsCreature() && !p.PhasedOut {
					all = append(all, p)
					big = big || gs.PowerOf(p) >= 4
				}
			}
			if big {
				gameengine.DrawCards(gs, i, 1, src)
			}
		}
		gameengine.DestroyPermanents(gs, all, src, true)
	})
	useful("Shatter the Sky", func(gs *pgs, seat int, _ *pcard) bool {
		mine, most := 0, 0
		for _, i := range gs.LivingSeats() {
			n := 0
			for _, p := range gs.Seats[i].Battlefield {
				if p != nil && p.IsCreature() && !p.PhasedOut {
					n += gs.PowerOf(p)
				}
			}
			if i == seat {
				mine = n
			} else if n > most {
				most = n
			}
		}
		return most >= mine+4
	})
	r.OnResolve("Kindred Summons", func(gs *pgs, it *gameengine.StackItem) {
		s := gs.Seats[it.Controller]
		t, x := podMostCommonType(gs, it.Controller)
		var put []cardEntry
		for _, c := range s.Library {
			if len(put) == x {
				break
			}
			if cardHasType(c, "creature") && (cardHasType(c, t) || cardHasKeyword(c, "changeling")) {
				put = append(put, cardEntry{seat: it.Controller, card: c})
			}
		}
		enterBattlefieldTogether(gs, put, false)
		shuffleLibraryPerCard(gs, it.Controller)
	})
	useful("Kindred Summons", func(gs *pgs, seat int, _ *pcard) bool { _, x := podMostCommonType(gs, seat); return x >= 2 })

	// --- Nelly Borca ---
	r.OnResolve("Immortal Obligation", func(gs *pgs, it *gameengine.StackItem) {
		c := podBestDeadCreature(gs, gs.LivingOpponents(it.Controller))
		if c == nil {
			return
		}
		for _, p := range gameengine.ReturnGraveyardCardsUnderControl(gs, c.Owner, []*pcard{c}, "immortal_obligation") {
			p.AddCounter("duty", 1)
			gameengine.GoadIndefinitely(gs, it.Controller, p)
			p.Flags[gameengine.CantAttackSeatFlag(it.Controller)] = 1
			p.Flags[gameengine.CantBlockSeatFlag(it.Controller)] = 1
		}
	})
	useful("Immortal Obligation", func(gs *pgs, seat int, _ *pcard) bool {
		// Someone else must be left for the creature to attack.
		opps := gs.LivingOpponents(seat)
		return len(opps) >= 2 && podBestDeadCreature(gs, opps) != nil
	})
	r.OnResolve("Mob Verdict", func(gs *pgs, it *gameengine.StackItem) {
		votes := map[int]int{}
		for _, i := range gs.LivingSeats() {
			others := gs.LivingOpponents(i)
			if len(others) == 0 {
				continue
			}
			v := others[rngIntn(gs, len(others))]
			if i == it.Controller {
				v = podBiggestOpponent(gs, i)
			}
			votes[v]++
		}
		src := podSpellSource(it)
		for _, o := range gs.LivingOpponents(it.Controller) {
			if n := 2 * votes[o]; n > 0 {
				podDamagePlayer(gs, o, n, it.Card.DisplayName())
				for _, p := range append([]*pperm(nil), gs.Seats[o].Battlefield...) {
					if p != nil && p.IsCreature() && !p.PhasedOut {
						gameengine.DealDamageByPermanent(gs, src, p, n)
					}
				}
			}
		}
		gameengine.DrawCards(gs, it.Controller, votes[it.Controller], src)
	})
	r.OnResolve("Prisoner's Dilemma", func(gs *pgs, it *gameengine.StackItem) {
		opps := gs.LivingOpponents(it.Controller)
		var silent, snitch []int
		for _, o := range opps {
			if rngIntn(gs, 2) == 0 {
				silent = append(silent, o)
			} else {
				snitch = append(snitch, o)
			}
		}
		who, n := silent, 12
		if len(snitch) == 0 {
			n = 4
		} else if len(silent) == 0 {
			who, n = snitch, 8
		}
		for _, o := range who {
			podDamagePlayer(gs, o, n, it.Card.DisplayName())
		}
	})
	r.OnResolve("Spectacular Showdown", func(gs *pgs, it *gameengine.StackItem) {
		overloaded, _ := it.CostMeta["overloaded"].(bool)
		hit := func(p *pperm) {
			podCounters(gs, p, "double strike", 1)
			gameengine.GoadCreature(gs, it.Controller, p)
		}
		if !overloaded {
			if t := podChosenCreature(gs, it, nil); t != nil {
				hit(t)
			}
			return
		}
		for _, i := range gs.LivingSeats() {
			for _, p := range gs.Seats[i].Battlefield {
				if p != nil && p.IsCreature() && !p.PhasedOut {
					hit(p)
				}
			}
		}
	})
	useful("Spectacular Showdown", oppCreature)
	r.OnResolve("Gideon's Sacrifice", gideonsSacrifice)

	// --- Terra ---
	r.OnResolve("Snort", func(gs *pgs, it *gameengine.StackItem) {
		src := podSpellSource(it)
		var hurt []int
		for _, i := range gs.LivingSeats() {
			s := gs.Seats[i]
			mine := i == it.Controller
			if len(s.Library) <= 5 || mine && len(s.Hand) > 3 || !mine && (len(s.Hand) > 2 || s.Life <= 10) {
				continue
			}
			podDiscardHand(gs, i)
			gameengine.DrawCards(gs, i, 5, src)
			if !mine {
				hurt = append(hurt, i)
			}
		}
		for _, i := range hurt {
			podDamagePlayer(gs, i, 5, it.Card.DisplayName())
		}
	})
	useful("Snort", func(gs *pgs, seat int, _ *pcard) bool { return len(gs.Seats[seat].Hand) <= 4 })
	r.OnResolve("Rise of the Dark Realms", func(gs *pgs, it *gameengine.StackItem) {
		var all []*pcard
		for _, c := range podAllGraveyards(gs) {
			if cardHasType(c, "creature") {
				all = append(all, c)
			}
		}
		gameengine.ReturnGraveyardCardsUnderControl(gs, it.Controller, all, "rise_of_the_dark_realms")
	})
	useful("Rise of the Dark Realms", func(gs *pgs, _ int, _ *pcard) bool {
		n := 0
		for _, c := range podAllGraveyards(gs) {
			if cardHasType(c, "creature") {
				n++
			}
		}
		return n >= 3
	})

	// --- Teval ---
	r.OnResolve("Lethal Scheme", func(gs *pgs, it *gameengine.StackItem) {
		if t := podChosenCreature(gs, it, nil); t != nil {
			gameengine.DestroyPermanent(gs, t, podSpellSource(it))
		}
	})
	useful("Lethal Scheme", oppCreature)
	r.OnResolve("Afterlife from the Loam", func(gs *pgs, it *gameengine.StackItem) {
		var pick []*pcard
		for _, i := range gs.LivingSeats() {
			if c := podBestDeadCreature(gs, []int{i}); c != nil {
				pick = append(pick, c)
			}
		}
		for _, p := range gameengine.ReturnGraveyardCardsUnderControl(gs, it.Controller, pick, "afterlife_from_the_loam") {
			gameengine.RegisterAddType(gs, p, "zombie")
		}
	})
	useful("Afterlife from the Loam", func(gs *pgs, _ int, _ *pcard) bool {
		n := 0
		for _, i := range gs.LivingSeats() {
			if podBestDeadCreature(gs, []int{i}) != nil {
				n++
			}
		}
		return n >= 2
	})

	// --- Cloud ---
	r.OnResolve("Clever Concealment", func(gs *pgs, it *gameengine.StackItem) {
		for _, p := range append([]*pperm(nil), gs.Seats[it.Controller].Battlefield...) {
			if p != nil && !p.IsLand() && !p.PhasedOut {
				gameengine.PhaseOut(gs, p)
			}
		}
	})
	r.OnResolve("Ultimate Magic: Holy", func(gs *pgs, it *gameengine.StackItem) {
		for _, p := range gs.Seats[it.Controller].Battlefield {
			if p != nil {
				grantKeywordUntilEOT(gs, p, "indestructible")
			}
		}
		if it.CastZone == "exile" {
			gameengine.AddPreventionShield(gs, gameengine.PreventionShield{
				TargetSeat: it.Controller, Amount: -1, SourceCard: it.Card.DisplayName(), ExpiresEndOfTurn: true,
			})
		}
	})
	// Both protect a board and are cast in response to mass removal
	// (saveBoardResponse in the hat), never on their own.
	never := func(*pgs, int, *pcard) bool { return false }
	useful("Clever Concealment", never)
	useful("Ultimate Magic: Holy", never)
	r.OnResolve("Cloud's Limit Break", cloudsLimitBreak)
	useful("Cloud's Limit Break", func(gs *pgs, seat int, _ *pcard) bool { return len(tappedOppCreatures(gs, seat)) > 0 })
	r.OnResolve("Lifestream's Blessing", func(gs *pgs, it *gameengine.StackItem) {
		x := podGreatestPower(gs, it.Controller)
		gameengine.DrawCards(gs, it.Controller, x, podSpellSource(it))
		if it.CastZone == "exile" {
			gameengine.GainLife(gs, it.Controller, 2*x, it.Card.DisplayName())
		}
	})
	useful("Lifestream's Blessing", func(gs *pgs, seat int, _ *pcard) bool { return podGreatestPower(gs, seat) >= 3 })
	r.OnResolve("Dispatch", func(gs *pgs, it *gameengine.StackItem) {
		t := podChosenCreature(gs, it, nil)
		if t == nil {
			return
		}
		gameengine.TapPermanentByEffect(gs, t, it.Card.DisplayName())
		if podArtifacts(gs, it.Controller) >= 3 {
			gameengine.ExilePermanent(gs, t, podSpellSource(it))
		}
	})
	useful("Dispatch", func(gs *pgs, seat int, c *pcard) bool { return podArtifacts(gs, seat) >= 3 && oppCreature(gs, seat, c) })

	// --- Sauron ---
	r.OnResolve("Treason of Isengard", func(gs *pgs, it *gameengine.StackItem) {
		if c := bestCardBy(gs.Seats[it.Controller].Graveyard, isInstantOrSorcery); c != nil {
			gameengine.MoveCard(gs, c, it.Controller, "graveyard", "library_top", "treason_of_isengard")
		}
		gameengine.Amass(gs, it.Controller, 2, "orc")
	})
	r.OnResolve("Summons of Saruman", func(gs *pgs, it *gameengine.StackItem) {
		x := it.ChosenX
		s := gs.Seats[it.Controller]
		if it.CastZone == "graveyard" {
			// Flashback: X is the number of graveyard cards exiled as a cost.
			x = len(s.Graveyard)
			if x > 6 {
				x = 6
			}
			gameengine.ExileWorstGraveyardCards(gs, it.Controller, x)
		}
		if x <= 0 {
			return
		}
		gameengine.Amass(gs, it.Controller, x, "orc")
		n := x
		if n > len(s.Library) {
			n = len(s.Library)
		}
		milled := append([]*pcard(nil), s.Library[:n]...)
		gameengine.MillBatch(gs, []int{it.Controller}, x, podSpellSource(it))
		podFreeCastBest(gs, it.Controller, milled, "graveyard", it.Card.DisplayName(), false, func(c *pcard) bool {
			return isInstantOrSorcery(c) && cardCMC(c) <= x && podHolds(s.Graveyard, c)
		})
	})
}

func podArtifacts(gs *pgs, seat int) (n int) {
	for _, p := range gs.Seats[seat].Battlefield {
		if p != nil && !p.PhasedOut && gs.HasTypeOf(p, "artifact") {
			n++
		}
	}
	return
}

func podGreatestPower(gs *pgs, seat int) (n int) {
	for _, p := range gs.Seats[seat].Battlefield {
		if p != nil && p.IsCreature() && !p.PhasedOut && gs.PowerOf(p) > n {
			n = gs.PowerOf(p)
		}
	}
	return
}

// podMostCommonType is the creature type seat controls most of, with the
// number of creatures of it.
func podMostCommonType(gs *pgs, seat int) (string, int) {
	best, most := "", 0
	seen := map[string]bool{}
	for _, p := range gs.Seats[seat].Battlefield {
		if p == nil || !p.IsCreature() {
			continue
		}
		for _, t := range p.Card.Types {
			if seen[t] || !gameengine.CardIsCreatureType(p.Card, t) || t == "creature" || t == "token" || t == "legendary" || t == "artifact" || t == "enchantment" || t == "land" {
				continue
			}
			seen[t] = true
			n := 0
			for _, q := range gs.Seats[seat].Battlefield {
				if q != nil && q.IsCreature() && !q.PhasedOut && podIsType(gs, q, t) {
					n++
				}
			}
			if n > most {
				best, most = t, n
			}
		}
	}
	return best, most
}

func podBestDeadCreature(gs *pgs, seats []int) *pcard {
	var all []*pcard
	for _, i := range seats {
		all = append(all, gs.Seats[i].Graveyard...)
	}
	return bestCardBy(all, func(c *pcard) bool { return cardHasType(c, "creature") })
}

func tappedOppCreatures(gs *pgs, seat int) (out []*pperm) {
	for _, o := range gs.LivingOpponents(seat) {
		if t := podBestCreature(gs, seat, []int{o}, func(p *pperm) bool { return p.Tapped }); t != nil {
			out = append(out, t)
		}
	}
	return
}

// cloudsLimitBreak pays for the best tier the caster has mana for: all tapped
// creatures {3}{W}, one per opponent {1}, or a single one {0}.
func cloudsLimitBreak(gs *pgs, it *gameengine.StackItem) {
	seat, src := gs.Seats[it.Controller], podSpellSource(it)
	perOpp := tappedOppCreatures(gs, it.Controller)
	if len(perOpp) == 0 {
		return
	}
	var all []*pperm
	mine, theirs := 0, 0
	for _, i := range gs.LivingSeats() {
		for _, p := range gs.Seats[i].Battlefield {
			if p != nil && p.IsCreature() && p.Tapped && !p.PhasedOut {
				all = append(all, p)
				if i == it.Controller {
					mine++
				} else {
					theirs++
				}
			}
		}
	}
	pay := func(n int) bool {
		return gameengine.EnsureTypedPool(seat).Total() >= n && gameengine.PayGenericCost(gs, seat, n, "", "tiered", it.Card.DisplayName())
	}
	if theirs > len(perOpp)+mine && pay(4) {
		gameengine.DestroyPermanents(gs, all, src, true)
		return
	}
	if len(perOpp) > 1 && pay(1) {
		gameengine.DestroyPermanents(gs, perOpp, src, true)
		return
	}
	best := perOpp[0]
	for _, p := range perOpp {
		if podCreatureWorth(gs, p) > podCreatureWorth(gs, best) {
			best = p
		}
	}
	gameengine.DestroyPermanent(gs, best, src)
}

// gideonsSacrifice sends all damage to its controller and their permanents
// this turn to one creature: an indestructible one if there is one.
func gideonsSacrifice(gs *pgs, it *gameengine.StackItem) {
	var chosen *pperm
	score := func(p *pperm) int {
		n := gs.ToughnessOf(p)
		if gs.HasKeywordOf(p, "indestructible") {
			n += 1000
		}
		if p.Card.DisplayName() == "Brash Taunter" || p.Card.DisplayName() == "Boros Reckoner" {
			n += 500
		}
		return n
	}
	seat := it.Controller
	for _, p := range gs.Seats[seat].Battlefield {
		if p != nil && p.IsCreature() && !p.PhasedOut && (chosen == nil || score(p) > score(chosen)) {
			chosen = p
		}
	}
	if chosen == nil {
		return
	}
	const handler = "gideons_sacrifice"
	busy := false
	gs.RegisterDamageReplacement(&gameengine.DamageReplacement{HandlerID: handler, Fn: func(gs *pgs, ctx *gameengine.DamageContext) {
		if busy || ctx.Amount <= 0 || ctx.TargetSeat != seat || ctx.TargetPerm == chosen || !gameengine.IsEffectivelyOnBattlefield(gs, chosen) {
			return
		}
		n := ctx.Amount
		ctx.Prevented, ctx.Amount = true, 0
		src := ctx.Source
		if src == nil {
			src = &pperm{Card: &pcard{Name: ctx.SourceName}, Controller: gs.Active, Owner: gs.Active, Flags: map[string]int{}}
		}
		busy = true
		gameengine.DealDamageByPermanent(gs, src, chosen, n)
		busy = false
	}})
	gs.RegisterDelayedTrigger(&gameengine.DelayedTrigger{
		TriggerAt: "end_of_turn", ControllerSeat: seat, SourceCardName: it.Card.DisplayName(), OneShot: true,
		EffectFn: func(gs *pgs) { removeDamageReplacementByHandler(gs, handler) },
	})
}
