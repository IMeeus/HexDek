package gameengine

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/hexdek/hexdek/internal/gameast"
)

// pod_dynamic_pt.go: static "gets +N/+N for each ..." and "power is equal to
// ..." abilities the parser keeps in shapes no other layer code reads. Unknown
// wordings stay inert rather than guessed.

var forEachSelfBuffRE = regexp.MustCompile(`^(?:~|this creature) gets \+(\d+)/\+(\d+) for each (.+?)\.?$`)

func registerForEachSelfBuffs(gs *GameState, p *Permanent) {
	if gs == nil || p == nil || p.Card == nil || p.Card.AST == nil {
		return
	}
	for _, ab := range p.Card.AST.Abilities {
		st, ok := ab.(*gameast.Static)
		if !ok || st.Modification == nil {
			continue
		}
		mod := st.Modification
		switch mod.ModKind {
		case "parsed_tail":
			m := forEachSelfBuffRE.FindStringSubmatch(strings.ToLower(modArgString(mod.Args, 0)))
			if m == nil {
				continue
			}
			counts := forEachSelfCounts(m[3])
			if counts == nil {
				continue
			}
			pw, _ := strconv.Atoi(m[1])
			tg, _ := strconv.Atoi(m[2])
			registerScalingSelfPT(gs, p, "for-each-self", func(g *GameState) (int, int) {
				n := 0
				for _, c := range counts {
					n += c(g, p)
				}
				return pw * n, tg * n
			})
		case "buff_per_color_among":
			if modArgString(mod.Args, 0) != "this creature" || modArgString(mod.Args, 3) != "permanents you control" {
				continue
			}
			registerScalingSelfPT(gs, p, "color-among", func(g *GameState) (int, int) {
				n := len(ColorsAmongPermanents(g, p.Controller))
				return n, n
			})
		case "self_power_count_swamps":
			if strings.Contains(strings.ToLower(st.Raw), "power is equal to the number of artifacts you control") {
				registerSelfCalcPTStatic(gs, p, []interface{}{"~'s power is equal to the number of artifacts you control"})
			}
		case "life_gated_static":
			if st.Condition != nil && st.Condition.Kind == "life_vs_half_starting" && modArgString(mod.Args, 0) == "~ has indestructible" {
				registerKeywordGrant(gs, p, "indestructible", "life-gated-indestructible", func(g *GameState, t *Permanent) bool {
					return t == p && opponentsBelowHalfLife(g, p) > 0
				})
			}
		}
	}
	registerEquippedStatics(gs, p)
}

// registerEquippedStatics: what these Equipment do to their wearer; the parser
// keeps the text without anything carrying it out.
func registerEquippedStatics(gs *GameState, p *Permanent) {
	wearer := func(_ *GameState, t *Permanent) bool { return p.AttachedTo != nil && t == p.AttachedTo }
	effect := func(sub, disc string, apply func(*GameState, *Characteristics)) {
		gs.RegisterContinuousEffect(&ContinuousEffect{
			Layer: LayerPT, Sublayer: sub, Timestamp: p.Timestamp, SourcePerm: p, SourceCardName: p.Card.DisplayName(),
			ControllerSeat: p.Controller, HandlerID: layerHandlerKey(disc, p), Predicate: wearer,
			ApplyFn: func(g *GameState, _ *Permanent, ch *Characteristics) { apply(g, ch) },
		})
	}
	switch p.Card.DisplayName() {
	case "Bloodthirsty Blade": // the goad itself is kept up by the card's handler
		registerAnthemPT(gs, p, 2, 0, "equipped-goad", wearer)
	case "Colossus Hammer":
		registerAnthemPT(gs, p, 10, 10, "equipped-hammer", wearer)
	case "Conqueror's Flail":
		effect("c", "equipped-flail", func(g *GameState, ch *Characteristics) {
			n := len(ColorsAmongPermanents(g, p.Controller))
			ch.Power += n
			ch.Toughness += n
		})
	case "Wrecking Ball Arm":
		effect("b", "equipped-arm", func(_ *GameState, ch *Characteristics) { ch.Power, ch.Toughness = 7, 7 })
	}
}

// equipmentStopsBlock: evasion worn by the attacker.
func equipmentStopsBlock(gs *GameState, attacker, blocker *Permanent) bool {
	if gs == nil || attacker == nil || attacker.Controller < 0 || attacker.Controller >= len(gs.Seats) {
		return false
	}
	for _, e := range gs.Seats[attacker.Controller].Battlefield {
		if e == nil || e.AttachedTo != attacker || e.Card == nil {
			continue
		}
		switch e.Card.DisplayName() {
		case "Wrecking Ball Arm":
			if gs.PowerOf(blocker) <= 2 {
				return true
			}
		case "Trailblazer's Boots":
			for _, l := range gs.Seats[blocker.Controller].Battlefield {
				if l != nil && l.IsLand() && !cardHasType(l.Card, "basic") {
					return true
				}
			}
		}
	}
	return false
}

func registerScalingSelfPT(gs *GameState, p *Permanent, disc string, fn func(*GameState) (int, int)) {
	gs.RegisterContinuousEffect(&ContinuousEffect{
		Layer: LayerPT, Sublayer: "c",
		Timestamp:      p.Timestamp,
		SourcePerm:     p,
		SourceCardName: p.Card.DisplayName(),
		ControllerSeat: p.Controller,
		HandlerID:      layerHandlerKey(disc, p),
		Predicate:      func(_ *GameState, t *Permanent) bool { return t == p },
		ApplyFn: func(g *GameState, _ *Permanent, chars *Characteristics) {
			if !charsHaveType(chars.Types, "creature") {
				return
			}
			dp, dt := fn(g)
			chars.Power += dp
			chars.Toughness += dt
		},
	})
}

type selfCount func(*GameState, *Permanent) int

func forEachSelfCounts(what string) []selfCount {
	var out []selfCount
	for _, part := range strings.Split(what, " and each ") {
		switch part {
		case "land you control":
			out = append(out, func(g *GameState, p *Permanent) int {
				n := 0
				for _, q := range g.Seats[p.Controller].Battlefield {
					if q != nil && !q.PhasedOut && q.IsLand() {
						n++
					}
				}
				return n
			})
		case "land card in your graveyard":
			out = append(out, func(g *GameState, p *Permanent) int {
				return countGraveyardCards(g, p, false, false, "land")
			})
		case "opponent whose life total is less than half their starting life total":
			out = append(out, opponentsBelowHalfLife)
		default:
			return nil
		}
	}
	return out
}

func opponentsBelowHalfLife(g *GameState, p *Permanent) int {
	n := 0
	for _, o := range g.LivingOpponents(p.Controller) {
		if s := g.Seats[o]; s != nil && 2*s.Life < s.StartingLife {
			n++
		}
	}
	return n
}

// ColorsAmongPermanents lists the colours (W U B R G) among seat's permanents.
func ColorsAmongPermanents(g *GameState, seat int) []string {
	if g == nil || seat < 0 || seat >= len(g.Seats) || g.Seats[seat] == nil {
		return nil
	}
	var out []string
	for _, c := range []string{"W", "U", "B", "R", "G"} {
		for _, q := range g.Seats[seat].Battlefield {
			if q != nil && !q.PhasedOut && q.Card != nil && cardHasColor(q.Card, c) {
				out = append(out, c)
				break
			}
		}
	}
	return out
}
