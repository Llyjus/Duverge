package instance

import (
	"game/internal/diplomacy"
	"game/internal/player"
	"slices"
)

func (i *GameInstance) activePair(a, b string) bool {
	return a != b && i.gameplay[a].Status() == player.Active && i.gameplay[b].Status() == player.Active
}
func (i *GameInstance) canFight(a, b string) bool {
	return i.activePair(a, b) && i.private.Lineup.Partner(a) != b
}
func (i *GameInstance) canChat(a, b string) bool {
	_, ok := i.private.Contacts.Find(a, b)
	return ok && i.activePair(a, b) && i.acceptsInput()
}
func (i *GameInstance) CanChat(a, b string) bool {
	i.mu.RLock()
	defer i.mu.RUnlock()
	return i.canChat(a, b)
}

// ChatRoute checks the sender's live Gateway and resolves the recipient
// under one lock. Neither socket writes nor game commands run here.
func (i *GameInstance) ChatRoute(gateway, a, b string) (string, bool) {
	i.mu.RLock()
	defer i.mu.RUnlock()
	route := i.players[b].Gateway
	if gateway == "" || i.players[a].Gateway != gateway || route == "" || !i.canChat(a, b) {
		return "", false
	}
	return route, true
}
func (i *GameInstance) CanTrade(a, b string) bool {
	return i.CanTradeWithRule(a, b, nil)
}

// Rules must be pure and cannot re-enter the match. The eventual transfer
// must recheck these conditions inside its own transaction.
func (i *GameInstance) CanTradeWithRule(a, b string, rule diplomacy.TradeException) bool {
	i.mu.RLock()
	defer i.mu.RUnlock()
	return i.acceptsInput() && i.activePair(a, b) && i.private.Contacts.AllowsTrade(a, b, rule)
}
func (i *GameInstance) TradeRecipients(user string) []string {
	i.mu.RLock()
	defer i.mu.RUnlock()
	var out []string
	if i.acceptsInput() {
		for other := range i.players {
			if i.activePair(user, other) && i.private.Contacts.AllowsTrade(user, other, nil) {
				out = append(out, other)
			}
		}
	}
	slices.Sort(out)
	return out
}
