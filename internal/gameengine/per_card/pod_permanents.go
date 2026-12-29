package per_card

import (
	"strings"

	"github.com/hexdek/hexdek/internal/gameast"
	"github.com/hexdek/hexdek/internal/gameengine"
)

// Permanents of the pod decks whose text the parser keeps but nothing carries
// out. Each handler follows the card's printed text; choices go to what its
// controller would normally want.

type (
	pgs   = gameengine.GameState
	pperm = gameengine.Permanent
	pcard = gameengine.Card
	pctx  = map[string]interface{}
)

func registerPodPermanents(r *Registry) {
	ownETB := func(name string, f func(*pgs, *pperm)) {
		r.OnETB(name, f)
		r.OwnsETBTrigger(name)
	}
	dies := func(name string, f TriggerHandler) { r.OnTriggerIf(name, "creature_dies", f, podSelf) }
	acts := map[string]map[int]func(*pgs, *pperm, pctx){}
	act := func(name string, idx int, useful func(*pgs, *pperm) bool, f func(*pgs, *pperm, pctx)) {
		// The registry drops a second handler built from the same literal, so
		// a card's abilities share one.
		if acts[name] == nil {
			acts[name] = map[int]func(*pgs, *pperm, pctx){}
			r.OnActivated(name, func(gs *pgs, src *pperm, i int, ctx pctx) {
				if h := acts[name][i]; h != nil {
					h(gs, src, ctx)
				}
			})
		}
		acts[name][idx] = f
		r.OwnsActivatedEffect(name, idx)
		if useful != nil {
			prev := gameengine.ActivationUseful[name]
			gameengine.ActivationUseful[name] = func(gs *pgs, p *pperm, i int) bool {
				if i == idx {
					return useful(gs, p)
				}
				return prev == nil || prev(gs, p, i)
			}
		}
	}

	// --- Elementals ---
	r.OnTriggerIf("Risen Reef", "permanent_etb", risenReef, func(gs *pgs, p *pperm, ctx pctx) bool {
		e, _ := ctx["perm"].(*pperm)
		return e == p || e != nil && e.Controller == p.Controller && podIsType(gs, e, "elemental")
	})
	ownETB("Impulsivity", func(gs *pgs, p *pperm) {
		podFreeCastBest(gs, p.Controller, podAllGraveyards(gs), "graveyard", "Impulsivity", true, isInstantOrSorcery)
	})
	ownETB("Cavalier of Thorns", cavalierOfThornsEnters)
	dies("Cavalier of Thorns", func(gs *pgs, p *pperm, _ pctx) {
		podExileForGraveyardCard(gs, p, "library_top")
	})
	ownETB("Endurance", func(gs *pgs, p *pperm) {
		best := -1
		for _, o := range gs.LivingOpponents(p.Controller) {
			if n := len(gs.Seats[o].Graveyard); n > 0 && (best < 0 || n > len(gs.Seats[best].Graveyard)) {
				best = o
			}
		}
		if best < 0 {
			return
		}
		cards := append([]*pcard(nil), gs.Seats[best].Graveyard...)
		rngShuffle(gs, len(cards), func(i, j int) { cards[i], cards[j] = cards[j], cards[i] })
		for _, c := range cards {
			gameengine.MoveCard(gs, c, best, "graveyard", "library_bottom", "endurance")
		}
	})
	dies("Greenwarden of Murasa", func(gs *pgs, p *pperm, _ pctx) { podExileForGraveyardCard(gs, p, "hand") })
	elementalSpell := func(c *pcard) bool { return cardHasType(c, "elemental") }
	act("Horde of Notions", 3, func(gs *pgs, p *pperm) bool {
		return bestCardBy(gs.Seats[p.Controller].Graveyard, func(c *pcard) bool { return elementalSpell(c) && !cardHasType(c, "land") }) != nil
	}, func(gs *pgs, p *pperm, _ pctx) {
		podFreeCastBest(gs, p.Controller, gs.Seats[p.Controller].Graveyard, "graveyard", "Horde of Notions", false, elementalSpell)
	})
	r.OnTriggerIf("Slithermuse", "permanent_ltb", func(gs *pgs, p *pperm, _ pctx) {
		most := 0
		for _, o := range gs.LivingOpponents(p.Controller) {
			if n := len(gs.Seats[o].Hand); n > most {
				most = n
			}
		}
		if d := most - len(gs.Seats[p.Controller].Hand); d > 0 {
			gameengine.DrawCards(gs, p.Controller, d, p)
		}
	}, podSelf)
	r.OnTriggerIf("Garruk's Uprising", "permanent_etb", func(gs *pgs, p *pperm, _ pctx) {
		gameengine.DrawCards(gs, p.Controller, 1, p)
	}, func(gs *pgs, p *pperm, ctx pctx) bool {
		e, _ := ctx["perm"].(*pperm)
		if e == p {
			for _, q := range gs.Seats[p.Controller].Battlefield {
				if q != nil && q.IsCreature() && !q.PhasedOut && gs.PowerOf(q) >= 4 {
					return true
				}
			}
			return false
		}
		return e != nil && e.Controller == p.Controller && e.IsCreature() && gs.PowerOf(e) >= 4
	})
	ownETB("Subterfuge", func(gs *pgs, p *pperm) {
		t := podBestCreature(gs, p.Controller, []int{p.Controller}, func(q *pperm) bool {
			return !q.Tapped && (!q.SummoningSick || gs.HasKeywordOf(q, "haste"))
		})
		if t == nil {
			t = p
		}
		grantKeywordUntilEOT(gs, t, "flying")
		t.Flags["subterfuge_draw_turn"] = gs.Turn
	})
	// The granted ability belongs to the other creature, so this listens for
	// its damage instead of Subterfuge's own.
	r.OnStateHook("Subterfuge", "combat_damage_player", func(gs *pgs, p *pperm, ctx pctx) {
		s, _ := ctx["source_perm"].(*pperm)
		n, _ := ctx["amount"].(int)
		if s != nil && s.Controller == p.Controller && gs.Turn > 0 && s.Flags["subterfuge_draw_turn"] == gs.Turn {
			gameengine.DrawCards(gs, p.Controller, n, p)
		}
	})
	r.OnTriggerIf("Ashling, the Limitless", "permanent_sacrificed", ashlingCopy, func(gs *pgs, p *pperm, ctx pctx) bool {
		s, _ := ctx["perm"].(*pperm)
		return s != nil && s != p && s.Controller == p.Controller && !s.IsToken() && podIsType(gs, s, "elemental")
	})

	// --- Nelly Borca ---
	ownETB("Hot Pursuit", func(gs *pgs, p *pperm) {
		if t := podBestCreature(gs, p.Controller, gs.LivingOpponents(p.Controller), nil); t != nil {
			gameengine.SuspectCreature(gs, t)
			gameengine.GoadIndefinitely(gs, p.Controller, t)
			t.Flags["hot_pursuit_source"] = p.Timestamp
		}
	})
	r.OnTriggerIf("Hot Pursuit", "permanent_ltb", func(gs *pgs, p *pperm, _ pctx) {
		for _, s := range gs.Seats {
			for _, q := range s.Battlefield {
				if q != nil && q.Flags["hot_pursuit_source"] == p.Timestamp && p.Timestamp != 0 {
					gameengine.EndIndefiniteGoad(gs, q)
				}
			}
		}
	}, podSelf)
	r.OnTriggerIf("Hot Pursuit", "combat_begin", func(gs *pgs, p *pperm, _ pctx) {
		var take []*pperm
		for _, s := range gs.Seats {
			for _, q := range s.Battlefield {
				if q != nil && q.Controller != p.Controller && q.IsCreature() && (gameengine.IsGoaded(q, gs.Turn) || gameengine.IsSuspected(q)) {
					take = append(take, q)
				}
			}
		}
		for _, q := range take {
			podSteal(gs, q, p.Controller, nil)
		}
	}, func(gs *pgs, p *pperm, _ pctx) bool {
		lost := 0
		for _, s := range gs.Seats {
			if s == nil || s.Lost || s.LeftGame {
				lost++
			}
		}
		return gs.Active == p.Controller && lost >= 2
	})
	act("Bloodthirsty Blade", 1, func(gs *pgs, p *pperm) bool {
		return p.AttachedTo == nil && podBestCreature(gs, p.Controller, gs.LivingOpponents(p.Controller), nil) != nil
	}, func(gs *pgs, p *pperm, _ pctx) {
		if t := podBestCreature(gs, p.Controller, gs.LivingOpponents(p.Controller), nil); t != nil {
			podAttach(gs, p, t)
			gameengine.GoadCreature(gs, p.Controller, t)
		}
	})
	// "Equipped creature is goaded" holds as long as the Blade is attached.
	r.OnStateHook("Bloodthirsty Blade", "upkeep_controller", func(gs *pgs, p *pperm, _ pctx) {
		if p.AttachedTo != nil && p.AttachedTo.Controller != p.Controller {
			gameengine.GoadCreature(gs, p.Controller, p.AttachedTo)
		}
	})
	tauntTarget := func(gs *pgs, p *pperm) *pperm {
		return podBestCreature(gs, p.Controller, gs.LivingOpponents(p.Controller), func(q *pperm) bool { return gs.PowerOf(q) >= 2 })
	}
	act("Brash Taunter", 2, func(gs *pgs, p *pperm) bool { return tauntTarget(gs, p) != nil }, func(gs *pgs, p *pperm, _ pctx) {
		if t := tauntTarget(gs, p); t != nil {
			gameengine.FightPermanents(gs, p, t, p)
		}
	})
	// "Whenever your commander enters or attacks": the parser took it for the
	// Tome's own arrival.
	page := func(gs *pgs, p *pperm, _ pctx) { podCounters(gs, p, "page", 1) }
	r.OnTriggerIf("Tome of Legends", "permanent_etb", page, func(gs *pgs, p *pperm, ctx pctx) bool {
		e, _ := ctx["perm"].(*pperm)
		return e != nil && e.Controller == p.Controller && gameengine.IsCommanderCard(gs, p.Controller, e.Card)
	})
	r.OnTriggerIf("Tome of Legends", "creature_attacks", page, func(gs *pgs, p *pperm, ctx pctx) bool {
		e, _ := ctx["attacker_perm"].(*pperm)
		return e != nil && e.Controller == p.Controller && gameengine.IsCommanderCard(gs, p.Controller, e.Card)
	})
	ownETB("Havoc Eater", func(gs *pgs, p *pperm) {
		x := 0
		for _, o := range gs.LivingOpponents(p.Controller) {
			if t := podBestCreature(gs, p.Controller, []int{o}, nil); t != nil {
				gameengine.GoadCreature(gs, p.Controller, t)
				x += gs.PowerOf(t)
			}
		}
		podCounters(gs, p, "+1/+1", x)
	})
	act("Myriad Landscape", 2, nil, func(gs *pgs, p *pperm, _ pctx) { myriadLandscape(gs, p.Controller) })
	r.OnTrigger("Rite of the Raging Storm", "upkeep_controller", func(gs *pgs, p *pperm, ctx pctx) {
		who, _ := ctx["active_seat"].(int)
		mintTokens(gs, who, 1, p, false, func() *pcard {
			return &pcard{Name: "Lightning Rager", BasePower: 5, BaseToughness: 1, Colors: []string{"R"},
				Types: []string{"token", "creature", "elemental", "trample", "haste"}}
		})
		for _, q := range gs.Seats[who].Battlefield {
			if q != nil && q.Card.DisplayName() == "Lightning Rager" && q.Flags["rager_set"] == 0 {
				q.Flags["rager_set"] = 1
				if who != p.Controller {
					q.Flags[gameengine.CantAttackSeatFlag(p.Controller)] = 1
				}
				podSacrificeAtEndStep(gs, q, "Lightning Rager")
			}
		}
	})
	r.OnTrigger("Duelist's Heritage", "creature_attacks", duelistsHeritage)
	ownETB("Stalking Leonin", func(gs *pgs, p *pperm) {
		if o := podBiggestOpponent(gs, p.Controller); o >= 0 {
			p.Flags["leonin_chosen"] = o + 1
		}
	})
	leoninTarget := func(gs *pgs, p *pperm) *pperm {
		if p.Flags["leonin_used"] > 0 || p.Flags["leonin_chosen"] == 0 {
			return nil
		}
		return podBestCreature(gs, p.Controller, []int{p.Flags["leonin_chosen"] - 1}, func(q *pperm) bool {
			d, ok := gameengine.AttackerDefender(q)
			return q.IsAttacking() && ok && d == p.Controller
		})
	}
	act("Stalking Leonin", 1, func(gs *pgs, p *pperm) bool { return leoninTarget(gs, p) != nil }, func(gs *pgs, p *pperm, _ pctx) {
		if t := leoninTarget(gs, p); t != nil {
			p.Flags["leonin_used"] = 1
			gameengine.ExilePermanent(gs, t, p)
		}
	})

	// --- Terra ---
	ownETB("Setzer, Wandering Gambler", func(gs *pgs, p *pperm) {
		mintTokens(gs, p.Controller, 1, p, false, func() *pcard {
			return &pcard{Name: "The Blackjack", BasePower: 3, BaseToughness: 3,
				Types: []string{"token", "legendary", "artifact", "vehicle"},
				AST: &gameast.CardAST{Name: "The Blackjack", Abilities: []gameast.Ability{
					&gameast.Keyword{Name: "flying"}, &gameast.Keyword{Name: "crew", Args: []interface{}{2}}}}}
		})
	})
	r.OnTriggerIf("Setzer, Wandering Gambler", "combat_damage_player", func(gs *pgs, p *pperm, _ pctx) {
		win := rngIntn(gs, 2) == 1
		gs.LogEvent(gameengine.Event{Kind: "coin_flip", Seat: p.Controller, Source: p.Card.DisplayName(), Details: pctx{"won": win}})
		if win {
			before := len(gs.Seats[p.Controller].Battlefield)
			gameengine.CreateTreasureToken(gs, p.Controller)
			gameengine.CreateTreasureToken(gs, p.Controller)
			for _, t := range gs.Seats[p.Controller].Battlefield[before:] {
				t.Tapped = true
			}
		}
	}, func(gs *pgs, p *pperm, ctx pctx) bool {
		s, _ := ctx["source_perm"].(*pperm)
		return s != nil && s.Controller == p.Controller && gameengine.IsVehicle(s)
	})
	act("Strago and Relm", 0, func(gs *pgs, p *pperm) bool {
		pool := gameengine.EnsureTypedPool(gs.Seats[p.Controller])
		return pool.Total() >= 3 && gameengine.CanSupplyColoredPipsForCost(pool, "{2}{R}")
	}, stragoAndRelm)
	r.OnTriggerIf("Flayer of the Hatebound", "permanent_etb", func(gs *pgs, p *pperm, ctx pctx) {
		e, _ := ctx["perm"].(*pperm)
		n := gs.PowerOf(e)
		if t := podBestCreature(gs, p.Controller, gs.LivingOpponents(p.Controller), func(q *pperm) bool {
			return gs.ToughnessOf(q)-q.MarkedDamage <= n && gs.PowerOf(q) >= 4 && !gs.HasKeywordOf(q, "indestructible")
		}); t != nil {
			gameengine.DealDamageByPermanent(gs, e, t, n)
		} else if o := highestLifeOpponent(gs, p.Controller); o >= 0 {
			podDamagePlayer(gs, o, n, e.Card.DisplayName())
		}
	}, func(gs *pgs, p *pperm, ctx pctx) bool {
		e, _ := ctx["perm"].(*pperm)
		from, _ := ctx["from_graveyard"].(bool)
		return e != nil && from && e.IsCreature() && e.Owner == p.Controller
	})
	ownETB("Combustible Gearhulk", func(gs *pgs, p *pperm) {
		o := highestLifeOpponent(gs, p.Controller)
		if o < 0 {
			return
		}
		// Three random cards deal about 8 damage: a player who can take that
		// denies the cards.
		if gs.Seats[o].Life <= 15 {
			gameengine.DrawCards(gs, p.Controller, 3, p)
			return
		}
		dmg := 0
		lib := gs.Seats[p.Controller].Library
		for i := 0; i < 3 && i < len(lib); i++ {
			dmg += cardCMC(lib[i])
		}
		gameengine.MillBatch(gs, []int{p.Controller}, 3, p)
		podDamagePlayer(gs, o, dmg, p.Card.DisplayName())
	})
	dies("Ruin Grinder", func(gs *pgs, p *pperm, _ pctx) {
		for _, i := range gs.LivingSeats() {
			limit := 4
			if i == p.Controller {
				limit = 6
			}
			if len(gs.Seats[i].Hand) <= limit && len(gs.Seats[i].Library) > 7 {
				podDiscardHand(gs, i)
				gameengine.DrawCards(gs, i, 7, p)
			}
		}
	})
	r.OnTriggerIf("Kefka, Dancing Mad", "end_step", kefkaEndStep, podMyTurn)
	kefkaShield := func(gs *pgs, p *pperm) {
		if gs.Active == p.Controller {
			grantKeywordUntilEOT(gs, p, "indestructible")
		}
	}
	r.OnETB("Kefka, Dancing Mad", kefkaShield)
	r.OnStateHook("Kefka, Dancing Mad", "upkeep_controller", func(gs *pgs, p *pperm, _ pctx) { kefkaShield(gs, p) })

	// --- Teval ---
	act("Conduit of Worlds", 1, func(gs *pgs, p *pperm) bool { return conduitCard(gs, p.Controller) != nil }, func(gs *pgs, p *pperm, _ pctx) {
		c := conduitCard(gs, p.Controller)
		if c == nil {
			return
		}
		g := gameengine.NewFreeCastFromExilePermission(p.Controller, p.Card.DisplayName())
		g.Zone, g.ManaCost = "graveyard", -1
		gameengine.RegisterZoneCastGrant(gs, c, g)
		if _, err := gameengine.CastFromZone(gs, p.Controller, c, "graveyard", g, nil); err != nil {
			gameengine.RemoveZoneCastGrant(gs, c)
		}
	})
	draw1 := func(gs *pgs, p *pperm, _ pctx) { gameengine.DrawCards(gs, p.Controller, 1, p) }
	r.OnTriggerIf("River Kelpie", "permanent_etb", draw1, func(gs *pgs, p *pperm, ctx pctx) bool {
		// A permanent spell cast from a graveyard enters from the stack.
		e, _ := ctx["perm"].(*pperm)
		return gameengine.EnteredFromGraveyard(e)
	})
	r.OnTriggerIf("River Kelpie", "spell_cast", draw1, func(gs *pgs, p *pperm, ctx pctx) bool { return ctx["cast_zone"] == "graveyard" })
	r.OnTriggerIf("Kotis, Sibsig Champion", "permanent_etb", func(gs *pgs, p *pperm, _ pctx) { podCounters(gs, p, "+1/+1", 2) },
		func(gs *pgs, p *pperm, ctx pctx) bool {
			e, _ := ctx["perm"].(*pperm)
			from, _ := ctx["from_graveyard"].(bool)
			return e != nil && from && e.IsCreature() && e.Controller == p.Controller
		})
	r.OnTriggerCollector("Teval's Judgment", "graveyard_leave", func(gs *pgs, p *pperm, ctx pctx) {
		if ctx["seat"] == p.Controller {
			gameengine.QueueGroupedPerCardTrigger(gs, p, "tevals_judgment", tevalsJudgment, ctx)
		}
	})

	// --- Cloud ---
	equipAll := func(gs *pgs, p *pperm, stealAttached bool) {
		for _, s := range gs.Seats {
			for _, q := range s.Battlefield {
				if q != nil && q.IsEquipment() && !q.PhasedOut && (q.AttachedTo == nil || stealAttached && q.AttachedTo.Controller != p.Controller) {
					podAttach(gs, q, p)
				}
			}
		}
	}
	ownETB("Armory Automaton", func(gs *pgs, p *pperm) { equipAll(gs, p, true) })
	r.OnTriggerIf("Armory Automaton", "creature_attacks", func(gs *pgs, p *pperm, _ pctx) { equipAll(gs, p, true) },
		func(_ *pgs, p *pperm, ctx pctx) bool { return ctx["attacker_perm"] == p })
	// The wearer has the ability, so its attack is not the Shuriken's own event.
	r.OnStateHook("Conformer Shuriken", "creature_attacks", func(gs *pgs, p *pperm, ctx pctx) {
		a, _ := ctx["attacker_perm"].(*pperm)
		if a == nil || a != p.AttachedTo {
			return
		}
		d, ok := gameengine.AttackerDefender(a)
		if !ok {
			return
		}
		if t := podBestCreature(gs, p.Controller, []int{d}, func(q *pperm) bool { return !q.Tapped }); t != nil {
			gameengine.TapPermanentByEffect(gs, t, p.Card.DisplayName())
			podCounters(gs, a, "+1/+1", gs.PowerOf(t)-gs.PowerOf(a))
		}
	})
	r.OnTriggerIf("Heidegger, Shinra Executive", "combat_begin", func(gs *pgs, p *pperm, _ pctx) {
		x := 0
		for _, q := range gs.Seats[p.Controller].Battlefield {
			if q != nil && !q.PhasedOut && podIsType(gs, q, "soldier") {
				x++
			}
		}
		t := podBestCreature(gs, p.Controller, []int{p.Controller}, func(q *pperm) bool {
			return !q.Tapped && (!q.SummoningSick || gs.HasKeywordOf(q, "haste"))
		})
		if t != nil {
			pumpUntilEOT(gs, t, x, 0)
		}
	}, podMyTurn)
	creatures := func(gs *pgs, seat int) (n int) {
		for _, q := range gs.Seats[seat].Battlefield {
			if q != nil && q.IsCreature() && !q.PhasedOut {
				n++
			}
		}
		return
	}
	r.OnTriggerIf("Heidegger, Shinra Executive", "end_step", func(gs *pgs, p *pperm, _ pctx) {
		n := 0
		for _, o := range gs.LivingOpponents(p.Controller) {
			if creatures(gs, o) > creatures(gs, p.Controller) {
				n++
			}
		}
		if n > 0 {
			mintTokens(gs, p.Controller, n, p, false, func() *pcard {
				return &pcard{Name: "Soldier", BasePower: 1, BaseToughness: 1, Colors: []string{"W"}, Types: []string{"token", "creature", "soldier"}}
			})
		}
	}, podMyTurn)
	act("Zack Fair", 1, func(gs *pgs, p *pperm) bool {
		// Only worth it to answer something: an opponent's spell is waiting.
		return len(gs.Stack) > 0 && gs.Stack[len(gs.Stack)-1].Controller != p.Controller
	}, func(gs *pgs, p *pperm, _ pctx) {
		if !gameengine.PayGenericCost(gs, gs.Seats[p.Controller], 1, "", "activated_ability", p.Card.DisplayName()) {
			return
		}
		t := podBestCreature(gs, p.Controller, []int{p.Controller}, func(q *pperm) bool { return q != p })
		if t == nil {
			return
		}
		grantKeywordUntilEOT(gs, t, "indestructible")
		for k, n := range p.Counters {
			if n > 0 {
				t.AddCounter(k, n)
			}
		}
		gs.InvalidateCharacteristicsCache()
		for _, q := range gs.Seats[p.Controller].Battlefield {
			if q != nil && q.IsEquipment() && (q.AttachedTo == p || q.AttachedTo == nil) {
				podAttach(gs, q, t)
				break
			}
		}
	})
	ownETB("Yuffie, Materia Hunter", func(gs *pgs, p *pperm) {
		var best *pperm
		for _, o := range gs.LivingOpponents(p.Controller) {
			for _, q := range gs.Seats[o].Battlefield {
				if q != nil && gs.HasTypeOf(q, "artifact") && !q.IsCreature() && podTargetable(gs, q, p.Controller) &&
					(best == nil || cardCMC(q.Card) > cardCMC(best.Card)) {
					best = q
				}
			}
		}
		podSteal(gs, best, p.Controller, p)
		for _, q := range gs.Seats[p.Controller].Battlefield {
			if q != nil && q.IsEquipment() && q.AttachedTo == nil {
				podAttach(gs, q, p)
				break
			}
		}
	})

	// --- Sauron ---
	r.OnTriggerIf("Shelob, Dread Weaver", "creature_dies", func(gs *pgs, p *pperm, ctx pctx) {
		c, _ := ctx["card"].(*pcard)
		if c == nil || !podHolds(gs.Seats[c.Owner].Graveyard, c) {
			return
		}
		gameengine.MoveCard(gs, c, c.Owner, "graveyard", "exile", "shelob")
		if !podHolds(p.ExiledWith, c) {
			p.ExiledWith = append(p.ExiledWith, c)
		}
	}, func(gs *pgs, p *pperm, ctx pctx) bool {
		d, _ := ctx["perm"].(*pperm)
		return d != nil && !d.IsToken() && d.Controller != p.Controller
	})
	shelobHas := func(gs *pgs, p *pperm) bool { return shelobCard(gs, p, 99) != nil }
	act("Shelob, Dread Weaver", 1, shelobHas, func(gs *pgs, p *pperm, _ pctx) {
		// The cheapest card is spent as the cost.
		var low *pcard
		for _, c := range gameengine.CardsExiledWith(gs, p) {
			if cardHasType(c, "creature") && (low == nil || cardCMC(c) < cardCMC(low)) {
				low = c
			}
		}
		if low == nil {
			return
		}
		gameengine.MoveCard(gs, low, low.Owner, "exile", "graveyard", "shelob")
		podCounters(gs, p, "+1/+1", 2)
		gameengine.DrawCards(gs, p.Controller, 1, p)
	})
	act("Shelob, Dread Weaver", 3, shelobHas, func(gs *pgs, p *pperm, ctx pctx) {
		x, _ := ctx["x"].(int)
		if c := shelobCard(gs, p, x); c != nil {
			enterBattlefieldWithETB(gs, p.Controller, c, true)
		}
	})
	dies("The Balrog of Moria", func(gs *pgs, p *pperm, _ pctx) {
		if !podHolds(gs.Seats[p.Card.Owner].Graveyard, p.Card) {
			return
		}
		gameengine.MoveCard(gs, p.Card, p.Card.Owner, "graveyard", "exile", "the_balrog_of_moria")
		for _, o := range gs.LivingOpponents(p.Controller) {
			if t := podBestCreature(gs, p.Controller, []int{o}, nil); t != nil {
				gameengine.ExilePermanent(gs, t, p)
			}
		}
	})
	ownETB("Goblin Dark-Dwellers", func(gs *pgs, p *pperm) {
		podFreeCastBest(gs, p.Controller, gs.Seats[p.Controller].Graveyard, "graveyard", "Goblin Dark-Dwellers", true,
			func(c *pcard) bool { return isInstantOrSorcery(c) && cardCMC(c) <= 3 })
	})
	ownETB("Grishnákh, Brash Instigator", func(gs *pgs, p *pperm) {
		army := gameengine.Amass(gs, p.Controller, 2, "orc")
		if army == nil {
			return
		}
		podSteal(gs, podBestCreature(gs, p.Controller, gs.LivingOpponents(p.Controller), func(q *pperm) bool {
			return !q.IsLegendary() && gs.PowerOf(q) <= gs.PowerOf(army)
		}), p.Controller, nil)
	})
	corsairTarget := func(gs *pgs, p *pperm) *pperm {
		if gs.Active != p.Controller || strings.Contains(gs.Phase, "postcombat") {
			return nil
		}
		return podBestCreature(gs, p.Controller, []int{p.Controller}, func(q *pperm) bool {
			return !q.Tapped && !q.SummoningSick && gs.PowerOf(q) >= 2 && !gs.HasKeywordOf(q, "unblockable") &&
				(podIsType(gs, q, "goblin") || podIsType(gs, q, "orc") || podIsType(gs, q, "pirate"))
		})
	}
	act("Corsairs of Umbar", 0, func(gs *pgs, p *pperm) bool { return corsairTarget(gs, p) != nil }, func(gs *pgs, p *pperm, _ pctx) {
		if t := corsairTarget(gs, p); t != nil {
			grantKeywordUntilEOT(gs, t, "unblockable")
		}
	})
	r.OnTriggerIf("Saruman, the White Hand", "noncreature_spell_cast", func(gs *pgs, p *pperm, ctx pctx) {
		c, _ := ctx["card"].(*pcard)
		if n := cardCMC(c); n > 0 {
			gameengine.Amass(gs, p.Controller, n, "orc")
		}
	}, func(_ *pgs, p *pperm, ctx pctx) bool { return ctx["caster_seat"] == p.Controller })
}

func podHolds(cards []*pcard, c *pcard) bool {
	for _, x := range cards {
		if x == c {
			return true
		}
	}
	return false
}

func risenReef(gs *pgs, p *pperm, _ pctx) {
	s := gs.Seats[p.Controller]
	if len(s.Library) == 0 {
		return
	}
	top := s.Library[0]
	if cardHasType(top, "land") {
		enterBattlefieldWithETB(gs, p.Controller, top, true)
		return
	}
	gameengine.MoveCard(gs, top, p.Controller, "library", "hand", "risen_reef")
}

func cavalierOfThornsEnters(gs *pgs, p *pperm) {
	s := gs.Seats[p.Controller]
	n := 5
	if len(s.Library) < n {
		n = len(s.Library)
	}
	five := append([]*pcard(nil), s.Library[:n]...)
	var land *pcard
	for _, c := range five {
		if cardHasType(c, "land") && (land == nil || cardIsBasic(land) && !cardIsBasic(c)) {
			land = c
		}
	}
	for _, c := range five {
		if c != land {
			gameengine.MoveCard(gs, c, p.Controller, "library", "graveyard", "cavalier_of_thorns")
		}
	}
	if land != nil {
		enterBattlefieldWithETB(gs, p.Controller, land, false)
	}
}

// podExileForGraveyardCard is "you may exile it. If you do, <move another card
// from your graveyard>" on a creature that just died.
func podExileForGraveyardCard(gs *pgs, p *pperm, dest string) {
	seat := p.Controller
	best := bestCardBy(gs.Seats[seat].Graveyard, func(c *pcard) bool { return c != p.Card })
	if best == nil || !podHolds(gs.Seats[p.Card.Owner].Graveyard, p.Card) {
		return
	}
	gameengine.MoveCard(gs, p.Card, p.Card.Owner, "graveyard", "exile", p.Card.DisplayName())
	gameengine.MoveCard(gs, best, seat, "graveyard", dest, p.Card.DisplayName())
}

func ashlingCopy(gs *pgs, p *pperm, ctx pctx) {
	s, _ := ctx["perm"].(*pperm)
	t := podTokenCopy(gs, s.Card, p.Controller)
	if t == nil {
		return
	}
	grantKeywordUntilEOT(gs, t, "haste")
	seat := p.Controller
	gs.RegisterDelayedTrigger(&gameengine.DelayedTrigger{
		TriggerAt: "your_next_end_step", ControllerSeat: seat, SourceCardName: "Ashling, the Limitless", OneShot: true,
		EffectFn: func(gs *pgs) {
			if gameengine.IsEffectivelyOnBattlefield(gs, t) &&
				!gameengine.FundAndPayManaCost(gs, gs.Seats[seat], "{W}{U}{B}{R}{G}", "ashling", "Ashling, the Limitless") {
				gameengine.SacrificePermanent(gs, t, "ashling")
			}
		},
	})
}

func myriadLandscape(gs *pgs, seat int) {
	types := []string{"plains", "island", "swamp", "mountain", "forest"}
	count := func(cards []*pcard, t string) (out []*pcard) {
		for _, c := range cards {
			if cardIsBasic(c) && cardHasType(c, "land") && cardHasType(c, t) {
				out = append(out, c)
			}
		}
		return
	}
	// The type with two basics left that the seat has fewest of in play.
	var pick []*pcard
	fewest := 1 << 30
	for _, t := range types {
		found := count(gs.Seats[seat].Library, t)
		if len(found) > 2 {
			found = found[:2]
		}
		have := 0
		for _, q := range gs.Seats[seat].Battlefield {
			if q != nil && q.IsLand() && gs.HasTypeOf(q, t) {
				have++
			}
		}
		if len(found) > len(pick) || len(found) == len(pick) && len(found) > 0 && have < fewest {
			pick, fewest = found, have
		}
	}
	for _, c := range pick {
		enterBattlefieldWithETB(gs, seat, c, true)
	}
	shuffleLibraryPerCard(gs, seat)
}

// duelistsHeritage runs once per attack declaration: the best attacker that is
// not coming at its controller gains double strike.
func duelistsHeritage(gs *pgs, p *pperm, ctx pctx) {
	stamp := gs.Turn*100 + gs.Flags["combat_phases_this_turn"] + 1
	if p.Flags["heritage_used"] == stamp {
		return
	}
	who, _ := ctx["attacker_seat"].(int)
	t := podBestCreature(gs, p.Controller, []int{who}, func(q *pperm) bool {
		d, ok := gameengine.AttackerDefender(q)
		return q.IsAttacking() && ok && d != p.Controller && !gs.HasKeywordOf(q, "double strike")
	})
	if t == nil {
		return
	}
	p.Flags["heritage_used"] = stamp
	grantKeywordUntilEOT(gs, t, "double strike")
}

func stragoAndRelm(gs *pgs, p *pperm, _ pctx) {
	o := podBiggestOpponent(gs, p.Controller)
	if o < 0 || !gameengine.PayGenericCost(gs, gs.Seats[p.Controller], 3, "", "activated_ability", p.Card.DisplayName()) {
		return
	}
	for len(gs.Seats[o].Library) > 0 {
		c := gs.Seats[o].Library[0]
		gameengine.MoveCard(gs, c, o, "library", "exile", "strago_and_relm")
		if !isInstantOrSorcery(c) && !cardHasType(c, "creature") {
			continue
		}
		if podFreeCast(gs, p.Controller, c, "exile", "Strago and Relm", false) && cardHasType(c, "creature") {
			for _, q := range gs.Seats[p.Controller].Battlefield {
				if q != nil && q.Card == c {
					grantKeywordUntilEOT(gs, q, "haste")
					podSacrificeAtEndStep(gs, q, "Strago and Relm")
				}
			}
		}
		return
	}
}

func kefkaEndStep(gs *pgs, p *pperm, _ pctx) {
	var cards []*pcard
	for _, o := range gs.LivingOpponents(p.Controller) {
		if gy := gs.Seats[o].Graveyard; len(gy) > 0 {
			c := gy[rngIntn(gs, len(gy))]
			gameengine.MoveCard(gs, c, o, "graveyard", "exile", "kefka_dancing_mad")
			cards = append(cards, c)
		}
	}
	for _, c := range cards {
		if cardHasType(c, "land") {
			continue
		}
		mv := cardCMC(c)
		if podFreeCast(gs, p.Controller, c, "exile", "Kefka, Dancing Mad", false) {
			gameengine.LoseLife(gs, c.Owner, mv, "Kefka, Dancing Mad")
		}
	}
}

// conduitCard is the best nonland permanent card in seat's graveyard it can
// pay for, if the seat has cast nothing this turn.
func conduitCard(gs *pgs, seat int) *pcard {
	s := gs.Seats[seat]
	if s.Turn.SpellsCast > 0 {
		return nil
	}
	pool := gameengine.EnsureTypedPool(s)
	return bestCardBy(s.Graveyard, func(c *pcard) bool {
		return isPermanentCard(c) && !cardHasType(c, "land") && gameengine.CalculateTotalCost(gs, c, seat) <= pool.Total() &&
			gameengine.CanSupplyColoredPips(pool, c)
	})
}

func tevalsJudgment(gs *pgs, p *pperm, _ pctx) {
	for i, f := range []func(){
		func() { gameengine.DrawCards(gs, p.Controller, 1, p) },
		func() {
			mintTokens(gs, p.Controller, 1, p, false, func() *pcard {
				return &pcard{Name: "Zombie Druid", BasePower: 2, BaseToughness: 2, Colors: []string{"B"}, Types: []string{"token", "creature", "zombie", "druid"}}
			})
		},
		func() { gameengine.CreateTreasureToken(gs, p.Controller) },
	} {
		key := "judgment_mode_" + string(rune('a'+i))
		if p.Flags[key] != gs.Turn || gs.Turn == 0 {
			p.Flags[key] = gs.Turn
			f()
			return
		}
	}
}

func shelobCard(gs *pgs, p *pperm, maxMV int) *pcard {
	return bestCardBy(gameengine.CardsExiledWith(gs, p), func(c *pcard) bool { return cardHasType(c, "creature") && cardCMC(c) <= maxMV })
}
