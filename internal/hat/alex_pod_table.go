package hat

import (
	"sort"
	"strings"

	"github.com/hexdek/hexdek/internal/gameengine"
)

// TableRules are the habits of the user's Commander pod, followed by every
// seat that has them. A nil *TableRules on the hat is the default AI.
//
//   - Nobody is knocked out by attacks before round NoKnockoutBefore, unless
//     that wins the whole game on the spot.
//   - From then on, knock a player out if the return attacks aren't deadly.
//   - Otherwise attack the big threat, else the player with the most life,
//     with every creature for which that is a sensible attack.
type TableRules struct {
	NoKnockoutBefore int
	// ThreatFactor: a player whose threat score is this many times the next
	// one's is the big threat.
	ThreatFactor float64
}

func PodTableRules() *TableRules { return &TableRules{NoKnockoutBefore: 8, ThreatFactor: 1.5} }

type (
	pgs   = gameengine.GameState
	pperm = gameengine.Permanent
)

// podRound is how many turns the players have had, this one included.
func podRound(gs *pgs) int { return gs.Flags["table_round"] }

func hasDoubleStrike(gs *pgs, p *pperm) bool { return gs.HasKeywordOf(p, "double strike") }

func podHit(gs *pgs, p *pperm) int {
	n := gs.PowerOf(p)
	if n < 0 {
		n = 0
	}
	if hasDoubleStrike(gs, p) {
		n *= 2
	}
	return n
}

func podWorth(gs *pgs, p *pperm) int {
	n := 2*gs.PowerOf(p) + gs.ToughnessOf(p)
	if p.IsToken() {
		return n
	}
	n += 3 * gameengine.ManaCostOf(p.Card)
	if gameengine.IsCommanderCard(gs, p.Owner, p.Card) {
		n += 6
	}
	return n
}

func podCreatures(gs *pgs, seat int, keep func(*pperm) bool) (out []*pperm) {
	for _, p := range gs.Seats[seat].Battlefield {
		if p != nil && p.IsCreature() && !p.PhasedOut && (keep == nil || keep(p)) {
			out = append(out, p)
		}
	}
	return
}

func podUntapped(gs *pgs, seat int) []*pperm {
	return podCreatures(gs, seat, func(p *pperm) bool { return !p.Tapped })
}

// podThrough is the damage attackers deal to a player who blocks the hardest
// hitters first, and which attackers got through.
func podThrough(gs *pgs, attackers, blockers []*pperm) (dmg int, free []*pperm) {
	as := append([]*pperm(nil), attackers...)
	sort.SliceStable(as, func(i, j int) bool { return podHit(gs, as[i]) > podHit(gs, as[j]) })
	used := map[*pperm]bool{}
	for _, a := range as {
		need := 1
		if gs.HasKeywordOf(a, "menace") {
			need = 2
		}
		var bs []*pperm
		for _, b := range blockers {
			if !used[b] && len(bs) < need && gameengine.CanBlockGS(gs, a, b) {
				bs = append(bs, b)
			}
		}
		if len(bs) < need {
			dmg += podHit(gs, a)
			free = append(free, a)
			continue
		}
		over := gs.PowerOf(a)
		for _, b := range bs {
			used[b] = true
			over -= gs.ToughnessOf(b) - b.MarkedDamage
		}
		if over > 0 && gs.HasKeywordOf(a, "trample") {
			dmg += over
		}
	}
	return
}

// podKills reports whether attackers would knock the seat out through its
// blocks: by life, or by 21 damage from one commander.
func podKills(gs *pgs, attackers []*pperm, seat int, blockers []*pperm) bool {
	dmg, free := podThrough(gs, attackers, blockers)
	if dmg >= gs.Seats[seat].Life {
		return true
	}
	for _, a := range free {
		if podCommanderLethal(gs, a, seat) {
			return true
		}
	}
	return false
}

func podCommanderLethal(gs *pgs, a *pperm, seat int) bool {
	return podCommanderDamage(gs, a, seat, 1) >= 21
}

// podCommanderDamage is the commander damage the seat would have taken from a
// after hits more hits; 0 if a is no commander.
func podCommanderDamage(gs *pgs, a *pperm, seat, hits int) int {
	if !gs.CommanderFormat || !gameengine.IsCommanderCard(gs, a.Owner, a.Card) {
		return 0
	}
	n := hits * podHit(gs, a)
	if by := gs.Seats[seat].CommanderDamage[a.Owner]; by != nil {
		n += by[a.Card.DisplayName()]
	}
	return n
}

// podLethalSet is the smallest hard-hitting group of attackers that knocks the
// seat out, or nil.
func podLethalSet(gs *pgs, pool []*pperm, seat int) []*pperm {
	var able []*pperm
	for _, p := range pool {
		if podMayAttack(gs, p, seat) {
			able = append(able, p)
		}
	}
	sort.SliceStable(able, func(i, j int) bool { return podHit(gs, able[i]) > podHit(gs, able[j]) })
	blockers := podUntapped(gs, seat)
	for n := 1; n <= len(able); n++ {
		if podKills(gs, able[:n], seat, blockers) {
			return able[:n]
		}
	}
	return nil
}

func podMayAttack(gs *pgs, p *pperm, seat int) bool {
	return p.Flags[gameengine.CantAttackSeatFlag(seat)] == 0 && !gameengine.IsGoadedBy(p, seat, gs.Turn)
}

// podReturnAttack is every creature the seat could send at `at` next turn.
func podReturnAttack(gs *pgs, seat, at int) []*pperm {
	return podCreatures(gs, seat, func(p *pperm) bool {
		return gs.PowerOf(p) > 0 && podMayAttack(gs, p, at) && !gs.HasKeywordOf(p, "defender")
	})
}

// podSurvives reports whether seat lives through the attacks of the given
// opponents until its next turn, once `out` are tapped from attacking.
// all: they all come at once; otherwise any single one of them.
func podSurvives(gs *pgs, seat int, out map[*pperm]int, opps []int, all bool) bool {
	home := podCreatures(gs, seat, func(p *pperm) bool {
		_, gone := out[p]
		return !p.Tapped && (!gone || gs.HasKeywordOf(p, "vigilance"))
	})
	var together []*pperm
	for _, o := range opps {
		in := podReturnAttack(gs, o, seat)
		if !all && podKills(gs, in, seat, home) {
			return false
		}
		together = append(together, in...)
	}
	return !all || !podKills(gs, together, seat, home)
}

// podThreatScore weighs a player's board, hand and mana.
func podThreatScore(gs *pgs, seat int) float64 {
	n := float64(len(gs.Seats[seat].Hand))
	for _, p := range gs.Seats[seat].Battlefield {
		switch {
		case p == nil || p.Card == nil || p.PhasedOut:
		case p.IsCreature():
			n += float64(gs.PowerOf(p))
		case p.IsLand():
			n += 0.5
		default:
			n += float64(gameengine.ManaCostOf(p.Card))
		}
	}
	return n
}

// bigThreat is the opponent everyone should be attacking, or -1: one who could
// kill a player on their next turn, or who is clearly ahead.
func (t *TableRules) bigThreat(gs *pgs, seat int, opps []int) int {
	best, score, next := -1, 0.0, 0.0
	for _, o := range opps {
		switch s := podThreatScore(gs, o); {
		case s > score:
			best, score, next = o, s, score
		case s > next:
			next = s
		}
	}
	killer := -1
	for _, o := range opps {
		if killer >= 0 && podThreatScore(gs, o) <= podThreatScore(gs, killer) {
			continue
		}
		for _, v := range gs.LivingOpponents(o) {
			if podKills(gs, podReturnAttack(gs, o, v), v, podCreatures(gs, v, nil)) {
				killer = o
				break
			}
		}
	}
	if killer >= 0 {
		return killer
	}
	if len(opps) > 1 && score >= 12 && score >= t.ThreatFactor*next {
		return best
	}
	return -1
}

// targetOrder lists the opponents in the order they should be attacked.
func (t *TableRules) targetOrder(gs *pgs, seat int, opps []int) []int {
	threat := t.bigThreat(gs, seat, opps)
	out := append([]int(nil), opps...)
	n := len(gs.Seats)
	turn := func(o int) int { return (o + gs.Turn) % n } // equal life: no fixed victim
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if (a == threat) != (b == threat) {
			return a == threat
		}
		if la, lb := gs.Seats[a].Life, gs.Seats[b].Life; la != lb {
			return la > lb
		}
		return turn(a) < turn(b)
	})
	return out
}

// sensible reports whether a can attack a player with these blockers without
// being thrown away: no single blocker kills it at a profit.
func (h *YggdrasilHat) sensible(gs *pgs, a *pperm, blockers []*pperm) bool {
	precious := h.isValueEngineKey(a.Card) || h.isComboRelevant(a.Card)
	for _, b := range blockers {
		if !gameengine.CanBlockGS(gs, a, b) {
			continue
		}
		dies, kills := simulateBlockerTrade(gs, a, b)
		if dies && (precious || !kills || podWorth(gs, b)*5 < podWorth(gs, a)*4) {
			return false
		}
	}
	return true
}

// planAttack decides who attacks whom this combat.
func (h *YggdrasilHat) planAttack(gs *pgs, seat int, legal []*pperm) map[*pperm]int {
	t := h.Table
	plan := map[*pperm]int{}
	opps := gs.LivingOpponents(seat)
	if len(opps) == 0 {
		return plan
	}
	var pool []*pperm
	for _, p := range legal {
		if p != nil && gs.PowerOf(p) > 0 {
			pool = append(pool, p)
		}
	}
	take := func(set []*pperm, at int) {
		for _, p := range set {
			plan[p] = at
		}
	}
	left := func() (out []*pperm) {
		for _, p := range pool {
			if _, used := plan[p]; !used {
				out = append(out, p)
			}
		}
		return
	}
	order := t.targetOrder(gs, seat, opps)

	// Win the whole game now, weakest player first.
	byLife := append([]int(nil), opps...)
	sort.SliceStable(byLife, func(i, j int) bool { return gs.Seats[byLife[i]].Life < gs.Seats[byLife[j]].Life })
	won := true
	for _, o := range byLife {
		set := podLethalSet(gs, left(), o)
		if set == nil {
			won = false
			break
		}
		take(set, o)
	}
	if won {
		for _, p := range left() {
			if podMayAttack(gs, p, byLife[0]) {
				plan[p] = byLife[0]
			}
		}
		h.logf("%s TABLE seat=%d attacks to win the game", roundTag(gs, seat), seat)
		return plan
	}
	clear(plan)

	allowed := podRound(gs) >= t.NoKnockoutBefore
	dead := map[int]bool{}
	if allowed {
		for _, o := range order {
			set := podLethalSet(gs, left(), o)
			if set == nil {
				continue
			}
			take(set, o)
			var rest []int
			for _, q := range opps {
				if q != o && !dead[q] {
					rest = append(rest, q)
				}
			}
			if podSurvives(gs, seat, plan, rest, true) {
				dead[o] = true
				h.logf("%s TABLE seat=%d knocks out seat %d", roundTag(gs, seat), seat, o)
				continue
			}
			for _, p := range set {
				delete(plan, p)
			}
		}
	}

	// Sensible attacks, in order of target.
	room := map[int]int{} // damage a player may still be dealt this combat
	tax := map[int]int{}
	mana := gameengine.AvailableManaEstimate(gs, gs.Seats[seat])
	for _, o := range opps {
		// Half their life: pump effects and double strike come on top.
		room[o] = gs.Seats[o].Life / 2
		if allowed || len(opps) == 1 {
			room[o] = 1 << 30
		}
		tax[o] = gameengine.AttackTax(gs, o)
	}
	fits := func(p *pperm, o int) bool {
		if room[o] < podHit(gs, p) || room[o] < 1<<20 && podCommanderDamage(gs, p, o, 2) >= 21 {
			return false
		}
		if gs.HasKeywordOf(p, "myriad") { // its copies hit everyone else
			for _, q := range opps {
				if q != o && room[q] < podHit(gs, p) {
					return false
				}
			}
		}
		return tax[o] <= mana
	}
	send := func(p *pperm, o int) {
		plan[p] = o
		room[o] -= podHit(gs, p)
		mana -= tax[o]
		if gs.HasKeywordOf(p, "myriad") {
			for _, q := range opps {
				if q != o {
					room[q] -= podHit(gs, p)
				}
			}
		}
	}
	forced := map[*pperm]bool{}
	for _, p := range legal {
		if p != nil && gameengine.MustAttackIfAble(gs, p) {
			forced[p] = true
			if _, used := plan[p]; used {
				continue
			}
			for _, o := range order {
				if !dead[o] && podMayAttack(gs, p, o) && fits(p, o) {
					send(p, o)
					break
				}
			}
		}
	}
	var chosen []*pperm
	for _, o := range order {
		if dead[o] {
			continue
		}
		blockers := podUntapped(gs, o)
		var able, risky []*pperm
		for _, p := range left() {
			if !podMayAttack(gs, p, o) || forced[p] {
				continue
			}
			if h.sensible(gs, p, blockers) || h.Plan != nil && h.Plan.SafeAttack(h, gs, seat, p, o) {
				able = append(able, p)
			} else if !h.isValueEngineKey(p.Card) && !h.isComboRelevant(p.Card) {
				risky = append(risky, p)
			}
		}
		// Outnumbering the blockers two to one is worth a few losses.
		if len(able)+len(risky) > 2*len(blockers) {
			able = append(able, risky...)
		}
		for _, p := range able {
			if fits(p, o) {
				send(p, o)
				chosen = append(chosen, p)
			}
		}
	}

	// Keep blockers home if the attack would get us killed. Nobody attacks for
	// the kill before the knockout round, so there is no need until then.
	if podRound(gs)+1 >= t.NoKnockoutBefore {
		all := h.Plan != nil && h.Plan.WaryOfAll()
		var rest []int
		for _, o := range opps {
			if !dead[o] {
				rest = append(rest, o)
			}
		}
		if !podSurvives(gs, seat, plan, rest, all) {
			sort.SliceStable(chosen, func(i, j int) bool { return podHit(gs, chosen[i]) < podHit(gs, chosen[j]) })
			back := map[*pperm]int{}
			for _, p := range chosen {
				if gs.HasKeywordOf(p, "vigilance") {
					continue
				}
				back[p] = plan[p]
				delete(plan, p)
				if podSurvives(gs, seat, plan, rest, all) {
					clear(back)
					break
				}
			}
			for p, o := range back { // staying home doesn't save us either
				plan[p] = o
			}
		}
	}
	h.logf("%s TABLE seat=%d order=%v attackers=%d/%d", roundTag(gs, seat), seat, order, len(plan), len(legal))
	return plan
}

func (h *YggdrasilHat) tableAttackers(gs *pgs, seat int, legal []*pperm) (out []*pperm) {
	h.attackPlan = h.planAttack(gs, seat, legal)
	for _, p := range legal {
		if _, ok := h.attackPlan[p]; ok {
			out = append(out, p)
		}
	}
	return
}

// tableTarget is the planned defender; a creature the plan left out (forced to
// attack by an effect) goes where it can't knock anyone out, if possible.
func (h *YggdrasilHat) tableTarget(gs *pgs, seat int, a *pperm, legal []int) int {
	want, planned := h.attackPlan[a]
	order := h.Table.targetOrder(gs, seat, legal)
	for _, o := range order {
		if planned && o == want {
			return o
		}
	}
	for _, o := range order {
		if gs.Seats[o].Life > podHit(gs, a) && podMayAttack(gs, a, o) {
			return o
		}
	}
	return order[0]
}

// saveBoardResponse answers an opponent's mass removal with a card that
// shields the whole board.
func saveBoardResponse(gs *pgs, seat int, top *gameengine.StackItem) *gameengine.StackItem {
	if top.Card == nil || top.Controller == seat {
		return nil
	}
	text := gameengine.OracleTextLower(top.Card)
	destroys := strings.Contains(text, "destroy all") || strings.Contains(text, "destroy each") || strings.Contains(text, "damage to each creature")
	if !destroys && !strings.Contains(text, "exile all") && !strings.Contains(text, "all creatures get -") && !strings.Contains(text, "each creature gets -") {
		return nil
	}
	if len(podCreatures(gs, seat, nil)) == 0 {
		return nil
	}
	mana := gameengine.AvailableResponseManaEstimate(gs, gs.Seats[seat])
	for _, c := range gs.Seats[seat].Hand {
		if c == nil {
			continue
		}
		n := c.DisplayName()
		if (n == "Clever Concealment" || n == "Ultimate Magic: Holy" && destroys) && gameengine.CanPayColoredCost(mana, c) {
			return &gameengine.StackItem{Card: c, Controller: seat}
		}
	}
	return nil
}
