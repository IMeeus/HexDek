package hat

import (
	"github.com/hexdek/hexdek/internal/gameengine"
)

// DeckPlan is how a player pilots one particular deck. It is opt-in: a hat
// without one plays by the default AI. Embed NoPlan and override what differs.
type DeckPlan interface {
	// SafeAttack allows an attack the general check calls unwise.
	SafeAttack(h *YggdrasilHat, gs *pgs, seat int, p *pperm, defender int) bool
	// WaryOfAll keeps enough blockers for every opponent attacking at once.
	WaryOfAll() bool
	// HoldCard keeps a card out of the main phase (and the discard pile).
	HoldCard(gs *pgs, seat int, c *gameengine.Card) bool
	// FirstCard picks a card to cast before anything else, or nil.
	FirstCard(gs *pgs, seat int, castable []*gameengine.Card) *gameengine.Card
	// HoldAbility keeps an activated ability for later.
	HoldAbility(gs *pgs, seat int, a gameengine.Activation) bool
	// FirstActivation is an ability to pay for before anything else in the
	// main phase, or nil.
	FirstActivation(gs *pgs, seat int) *gameengine.Activation
	// CombatStep may cast instants; it runs as each combat step gives priority.
	CombatStep(h *YggdrasilHat, gs *pgs, seat int)
	// Unblocked lists attackers this seat deliberately lets through.
	Unblocked(gs *pgs, a *pperm) bool
	// SuspectTarget picks Nelly Borca's target (nil: the engine's choice).
	SuspectTarget(gs *pgs, seat int, nelly *pperm) *pperm
}

type NoPlan struct{}

func (NoPlan) SafeAttack(*YggdrasilHat, *pgs, int, *pperm, int) bool    { return false }
func (NoPlan) WaryOfAll() bool                                          { return false }
func (NoPlan) HoldCard(*pgs, int, *gameengine.Card) bool                { return false }
func (NoPlan) FirstCard(*pgs, int, []*gameengine.Card) *gameengine.Card { return nil }
func (NoPlan) HoldAbility(*pgs, int, gameengine.Activation) bool        { return false }
func (NoPlan) FirstActivation(*pgs, int) *gameengine.Activation         { return nil }
func (NoPlan) CombatStep(*YggdrasilHat, *pgs, int)                      {}
func (NoPlan) Unblocked(*pgs, *pperm) bool                              { return false }
func (NoPlan) SuspectTarget(*pgs, int, *pperm) *pperm                   { return nil }

// PlanFor returns a fresh plan for the deck with this commander, or nil.
func PlanFor(commander string) DeckPlan {
	switch commander {
	case "Nelly Borca, Impulsive Accuser":
		return &nellyPlan{}
	}
	return nil
}

// InstallCombatPlans gives planned seats their say in every combat step.
func InstallCombatPlans(gs *pgs) {
	for _, s := range gs.Seats {
		if h, ok := s.Hat.(*YggdrasilHat); ok && h.Plan != nil {
			prev := gs.StepHook
			gs.StepHook = func(gs *pgs) {
				if prev != nil {
					prev(gs)
				}
				for i, s := range gs.Seats {
					if h, ok := s.Hat.(*YggdrasilHat); ok && h.Plan != nil && !s.Lost && !s.LeftGame {
						h.Plan.CombatStep(h, gs, i)
					}
				}
			}
			return
		}
	}
}

// ChooseSuspectTarget lets the plan aim Nelly Borca's suspect ability.
func (h *YggdrasilHat) ChooseSuspectTarget(gs *pgs, seat int, nelly *pperm) *pperm {
	if h.Plan == nil {
		return nil
	}
	return h.Plan.SuspectTarget(gs, seat, nelly)
}

// FirstActivation is the plan's ability to use before casting spells.
func (h *YggdrasilHat) FirstActivation(gs *pgs, seat int) *gameengine.Activation {
	if h.Plan == nil {
		return nil
	}
	return h.Plan.FirstActivation(gs, seat)
}

func (h *YggdrasilHat) planCastable(gs *pgs, seat int, cards []*gameengine.Card) []*gameengine.Card {
	out := make([]*gameengine.Card, 0, len(cards))
	for _, c := range cards {
		if c != nil && !h.Plan.HoldCard(gs, seat, c) {
			out = append(out, c)
		}
	}
	return out
}
