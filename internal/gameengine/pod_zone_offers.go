package gameengine

import (
	"strings"

	"github.com/hexdek/hexdek/internal/gameast"
)

// pod_zone_offers.go: static "you may cast ... from your graveyard / the top
// of your library" permissions. The parser recognises them but nothing turned
// them into something the turn driver can offer. RefreshStaticCastOffers
// recomputes them each time the driver lists its options, so a permission
// never outlives the condition it depends on.

const staticOfferPrefix = "static_offer:"

// PermanentCardTypes are the types Muldrotha hands out one use a turn for.
var PermanentCardTypes = []string{"creature", "artifact", "enchantment", "planeswalker", "battle"}

// RefreshStaticCastOffers drops seatIdx's previous static offers and registers
// the ones that hold now.
func RefreshStaticCastOffers(gs *GameState, seatIdx int) {
	if gs == nil || seatIdx < 0 || seatIdx >= len(gs.Seats) || gs.Seats[seatIdx] == nil {
		return
	}
	for c, g := range gs.ZoneCastGrants {
		if g != nil && g.RequireController == seatIdx && strings.HasPrefix(g.Keyword, staticOfferPrefix) {
			delete(gs.ZoneCastGrants, c)
		}
	}
	if gs.Active != seatIdx {
		return
	}
	seat := gs.Seats[seatIdx]
	offer := func(c *Card, src *Permanent, kind, zone string, add []*AdditionalCost) *ZoneCastPermission {
		if GetZoneCastGrant(gs, c) != nil {
			return nil
		}
		g := &ZoneCastPermission{
			Zone: zone, Keyword: staticOfferPrefix + kind, ManaCost: -1, AdditionalCosts: add,
			RequireController: seatIdx, Duration: "until_end_of_turn", GrantTurn: gs.Turn,
		}
		if src != nil {
			g.SourceName, g.SourceTimestamp, g.Duration = src.Card.DisplayName(), src.Timestamp, "while_source_on_bf"
		}
		RegisterZoneCastGrant(gs, c, g)
		return g
	}
	for _, p := range append([]*Permanent(nil), seat.Battlefield...) {
		if p == nil || p.Card == nil || p.Card.AST == nil || p.PhasedOut || gs.HasLostAllAbilities(p) {
			continue
		}
		for _, ab := range p.Card.AST.Abilities {
			st, ok := ab.(*gameast.Static)
			if !ok || st.Modification == nil {
				continue
			}
			raw := strings.ToLower(st.Raw)
			switch kind := st.Modification.ModKind; {
			case kind == "muldrotha":
				for _, c := range seat.Graveyard {
					for _, t := range PermanentCardTypes {
						if cardHasType(c, t) && !slotUsed(gs, p, t) {
							if g := offer(c, p, kind, ZoneGraveyard, nil); g != nil {
								g.OncePerTurnPerSource, g.UseSlot = true, t
							}
							break
						}
					}
				}
			case kind == "once_per_turn_may" && strings.Contains(raw, "cast a creature spell from your graveyard by exiling three other cards"):
				if len(seat.Graveyard) < 4 {
					continue
				}
				for _, c := range seat.Graveyard {
					if cardHasType(c, "creature") {
						if g := offer(c, p, "kotis", ZoneGraveyard, []*AdditionalCost{exileWorstFromGraveyard(3)}); g != nil {
							g.OncePerTurnPerSource = true
						}
					}
				}
			case kind == "parsed_tail" && strings.Contains(raw, "from among cards in your graveyard that were put there from anywhere other than the battlefield this turn"):
				for _, c := range seat.Graveyard {
					if cardHasType(c, "creature") && c.graveyardNotFromPlayTurn == gs.Turn+1 {
						if g := offer(c, p, "banon", ZoneGraveyard, nil); g != nil {
							g.OncePerTurnPerSource = true
						}
					}
				}
			case kind == "custom" && len(st.Modification.Args) > 0 && st.Modification.Args[0] == "realmwalker_cast_chosen_type_from_top":
				if len(seat.Library) > 0 && cardHasType(seat.Library[0], "creature") &&
					cardIsCreatureType(seat.Library[0]) && cardSharesType(seat.Library[0], realmwalkerType(gs, p)) {
					offer(seat.Library[0], p, "top_of_library", ZoneLibrary, nil)
				}
			}
		}
	}
	for _, c := range seat.Graveyard {
		if c == nil || c.AST == nil {
			continue
		}
		for _, ab := range c.AST.Abilities {
			st, ok := ab.(*gameast.Static)
			if ok && st.Modification != nil && st.Modification.ModKind == "cast_from_gy" &&
				strings.Contains(strings.ToLower(modArgString(st.Modification.Args, 0)), "as long as you control a zombie") &&
				controlsType(gs, seatIdx, "zombie") {
				offer(c, nil, "self", ZoneGraveyard, nil)
			}
		}
	}
}

func slotUsed(gs *GameState, p *Permanent, slot string) bool {
	return p.Flags != nil && p.Flags[permanentOncePerTurnCastFlag+slot] == gs.Turn && gs.Turn != 0
}

func controlsType(gs *GameState, seat int, t string) bool {
	for _, q := range gs.Seats[seat].Battlefield {
		if q != nil && !q.PhasedOut && gs.HasTypeOf(q, t) {
			return true
		}
	}
	return false
}

func cardSharesType(c *Card, t string) bool {
	return t != "" && (cardHasType(c, t) || cardHasKeywordAST(c, "changeling"))
}

func cardHasKeywordAST(c *Card, name string) bool {
	if c == nil || c.AST == nil {
		return false
	}
	for _, ab := range c.AST.Abilities {
		if k, ok := ab.(*gameast.Keyword); ok && strings.EqualFold(k.Name, name) {
			return true
		}
	}
	return false
}

// realmwalkerType is the creature type chosen as Realmwalker entered: the one
// most common among the owner's cards.
func realmwalkerType(gs *GameState, p *Permanent) string {
	if p.ChosenCreatureType == "" {
		p.ChosenCreatureType = ChooseCreatureTypeForSeat(gs, p.Controller)
	}
	return p.ChosenCreatureType
}

// exileWorstFromGraveyard is "by exiling N other cards from your graveyard":
// the spell being cast has already left the graveyard, lands go first, then
// the cheapest cards.
func exileWorstFromGraveyard(n int) *AdditionalCost {
	return &AdditionalCost{
		Kind: AddCostKindExile, Label: "exile other cards from your graveyard",
		CanPayFn: func(gs *GameState, seat int) bool { return len(gs.Seats[seat].Graveyard) >= n },
		PayFn: func(gs *GameState, seat int) bool {
			if len(gs.Seats[seat].Graveyard) < n {
				return false
			}
			ExileWorstGraveyardCards(gs, seat, n)
			return true
		},
	}
}

// ExileWorstGraveyardCards exiles the n least valuable cards of seat's
// graveyard: creatures are kept longest.
func ExileWorstGraveyardCards(gs *GameState, seat, n int) {
	for ; n > 0; n-- {
		worst := worstGraveyardCard(gs.Seats[seat])
		if worst == nil {
			return
		}
		MoveCard(gs, worst, seat, "graveyard", "exile", "cost")
	}
}

// GraveyardLandPermit returns the permanent that lets seat play a land from
// its graveyard now, and whether that use is limited to one a turn.
func GraveyardLandPermit(gs *GameState, seatIdx int) (src *Permanent, once bool) {
	for _, p := range gs.Seats[seatIdx].Battlefield {
		if p == nil || p.Card == nil || p.Card.AST == nil || p.PhasedOut || gs.HasLostAllAbilities(p) {
			continue
		}
		for _, ab := range p.Card.AST.Abilities {
			st, ok := ab.(*gameast.Static)
			if !ok || st.Modification == nil {
				continue
			}
			if st.Modification.ModKind == "play_lands_from_zone" && modArgString(st.Modification.Args, 0) == "graveyard" {
				return p, false
			}
			if st.Modification.ModKind == "muldrotha" && !slotUsed(gs, p, "land") {
				src, once = p, true
			}
		}
	}
	return src, once
}

// UseGraveyardLandPermit spends a once-a-turn land permission and reports the
// land leaving the graveyard.
func UseGraveyardLandPermit(gs *GameState, seatIdx int, src *Permanent, once bool, land *Card) {
	if once && src != nil {
		if src.Flags == nil {
			src.Flags = map[string]int{}
		}
		src.Flags[permanentOncePerTurnCastFlag+"land"] = gs.Turn
	}
	noteLeftGraveyard(gs, seatIdx, land, "battlefield", "play_land")
}

// noteLeftGraveyard fires the "leaves your graveyard" triggers for moves that
// don't go through MoveCard (casting, reanimating, undying, playing a land).
func noteLeftGraveyard(gs *GameState, ownerSeat int, card *Card, dest, reason string) {
	FireCardTrigger(gs, "graveyard_leave", map[string]interface{}{
		"card": card, "seat": ownerSeat, "from_zone": "graveyard", "to_zone": dest, "reason": reason,
	})
	fireLeaveGraveyardTriggers(gs, ownerSeat, card)
}

// EnteredFromGraveyard reports whether p was put onto the battlefield from a
// graveyard (cards cast from one carry their cast zone instead).
func EnteredFromGraveyard(p *Permanent) bool {
	return p != nil && p.Flags["entered_from_graveyard"] > 0
}

// ActivationUseful and CastUseful let a card's handler tell the turn driver
// that using it now would do nothing worthwhile. Nil entries mean "yes".
var (
	ActivationUseful = map[string]func(gs *GameState, p *Permanent, abilityIdx int) bool{}
	CastUseful       = map[string]func(gs *GameState, seat int, c *Card) bool{}
)

// ActivationIsUseful consults ActivationUseful for p.
func ActivationIsUseful(gs *GameState, p *Permanent, abilityIdx int) bool {
	if p.Card.AST != nil && abilityIdx >= 0 && abilityIdx < len(p.Card.AST.Abilities) {
		if act, ok := p.Card.AST.Abilities[abilityIdx].(*gameast.Activated); ok {
			raw := strings.ToLower(act.Raw)
			// "Return this card from your graveyard ..." works only there.
			if strings.Contains(raw, "return this card from your graveyard") {
				return false
			}
			mana := cmcFromManaCostString(activationManaString(act.Cost.Mana))
			// Mana spent in one's own upkeep is missing in the main phase.
			if mana > 0 && gs.Active == p.Controller && gs.Phase == "beginning" && len(gs.Stack) == 0 {
				return false
			}
			// "{3}: Untap Basalt Monolith" only turns its mana around.
			if strings.HasPrefix(raw, "{3}: untap this artifact") {
				return false
			}
			// A land becomes a creature to attack, with mana nothing else needs.
			if p.IsLand() && mana > 0 && strings.Contains(raw, "until end of turn") && strings.Contains(raw, "creature") {
				if gs.Active != p.Controller || gs.Step != "precombat_main" || p.IsCreature() || p.SummoningSick || hasCastableCard(gs, p.Controller) {
					return false
				}
			}
			if act.Cost.Sacrifice != nil && strings.Contains(raw, "creature:") && !strings.Contains(raw, "sacrifice this") {
				if !worthSacrificing(gs, p, act) {
					return false
				}
			}
		}
	}
	f := ActivationUseful[p.Card.DisplayName()]
	return f == nil || f(gs, p, abilityIdx)
}

// hasCastableCard reports whether seat holds a spell it could pay for.
func hasCastableCard(gs *GameState, seat int) bool {
	mana := AvailableManaEstimate(gs, gs.Seats[seat])
	for _, c := range append(append([]*Card(nil), gs.Seats[seat].Hand...), gs.Seats[seat].CommandZone...) {
		if c != nil && !cardHasType(c, "land") && CalculateTotalCost(gs, c, seat) <= mana {
			return true
		}
	}
	return false
}

// worthSacrificing keeps players from feeding their board to small effects:
// fodder is a cheap creature that can come back from the graveyard. An effect
// that grows with the creature's power (Jarad) may take a strong one.
func worthSacrificing(gs *GameState, src *Permanent, act *gameast.Activated) bool {
	for _, v := range FindSacrificeVictims(gs, src.Controller, src, act) {
		if v == nil || IsCommanderCard(gs, v.Owner, v.Card) {
			return false
		}
		if !v.IsToken() && manaCostOf(v.Card) <= 2 && strings.Contains(OracleTextLower(v.Card), "from your graveyard") {
			continue
		}
		if !strings.Contains(strings.ToLower(act.Raw), "sacrificed creature's power") {
			return false
		}
		n, kills := gs.PowerOf(v), false
		for _, o := range gs.LivingOpponents(src.Controller) {
			kills = kills || gs.Seats[o].Life <= n
		}
		if !kills && n < manaCostOf(v.Card)+2 {
			return false
		}
	}
	return true
}

// CastIsUseful consults CastUseful for c.
func CastIsUseful(gs *GameState, seat int, c *Card) bool {
	f := CastUseful[c.DisplayName()]
	return f == nil || f(gs, seat, c)
}

// GoadIndefinitely goads p for sourceSeat until EndIndefiniteGoad.
func GoadIndefinitely(gs *GameState, sourceSeat int, p *Permanent) {
	GoadCreature(gs, sourceSeat, p)
	if p == nil || p.Flags == nil || !IsGoaded(p, gs.Turn) {
		return
	}
	const never = 1 << 30
	p.Flags["goaded_until_turn"] = never
	p.Flags["goad_from_"+itoa(sourceSeat)] = never
}

// EndIndefiniteGoad removes the goads GoadIndefinitely put on p.
func EndIndefiniteGoad(gs *GameState, p *Permanent) {
	if p == nil || p.Flags == nil {
		return
	}
	for k := range p.Flags {
		if strings.HasPrefix(k, "goad_from_") || strings.HasPrefix(k, "goaded") {
			delete(p.Flags, k)
		}
	}
	gs.InvalidateCharacteristicsCache()
}

// ManaStringCMC is the mana value of a cost string such as "{1}{G}".
func ManaStringCMC(cost string) int { return cmcFromManaCostString(cost) }

// CantBlockSeatFlag marks a creature that can't block seat's creatures.
func CantBlockSeatFlag(seat int) string { return "cant_block_seat_" + itoa(seat) }

// TapPermanentByEffect taps p.
func TapPermanentByEffect(gs *GameState, p *Permanent, source string) {
	if p == nil || p.Tapped {
		return
	}
	p.Tapped = true
	gs.LogEvent(Event{Kind: "tap", Seat: p.Controller, Source: source, Details: map[string]interface{}{"target_card": p.Card.DisplayName()}})
}

// RegisterAddType gives p an extra creature type for as long as it stays.
func RegisterAddType(gs *GameState, p *Permanent, t string) {
	gs.RegisterContinuousEffect(&ContinuousEffect{
		Layer: LayerType, Timestamp: gs.NextTimestamp(), SourcePerm: p, SourceCardName: p.Card.DisplayName(),
		ControllerSeat: p.Controller, HandlerID: layerHandlerKey("add-type-"+t, p),
		Predicate: func(_ *GameState, q *Permanent) bool { return q == p },
		ApplyFn: func(_ *GameState, _ *Permanent, ch *Characteristics) {
			if !charsHaveType(ch.Subtypes, t) {
				ch.Subtypes = append(ch.Subtypes, t)
			}
		},
	})
}

// worstGraveyardCard is the card seat misses least: lands, then cheap
// noncreatures, creatures last. Ties go to the most recent card.
func worstGraveyardCard(seat *Seat) *Card {
	worth := func(c *Card) int {
		switch {
		case cardHasType(c, "land"):
			return 0
		case cardHasType(c, "creature"):
			return manaCostOf(c) + 20
		}
		return manaCostOf(c)
	}
	var worst *Card
	for _, c := range seat.Graveyard {
		if c != nil && (worst == nil || worth(c) <= worth(worst)) {
			worst = c
		}
	}
	return worst
}
