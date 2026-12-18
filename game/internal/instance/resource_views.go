package instance

import (
	"encoding/json"
	"game/internal/economy"
)

type claimNotice struct {
	user              string
	session, revision uint64
	resource          economy.ID
}

// Rotate the queue only after successful persistence. Reconnecting clients
// receive the current inventory instead of replaying past notifications.
func (i *GameInstance) publishClaims(d *dispatch) {
	i.mu.Lock()
	queue := d.claims
	d.claims = nil
	i.mu.Unlock()
	for _, n := range queue {
		i.mu.RLock()
		session, ok := d.ready[n.user]
		gateway := i.players[n.user].Gateway
		valid := ok && session == n.session && i.acceptsInput()
		i.mu.RUnlock()
		if !valid {
			continue
		}
		name := [...]string{"tier1_core", "tier2_core", "tier3_core", "mana_stone"}[n.resource-economy.Tier1Core]
		data, _ := json.Marshal(map[string]any{"viewer_id": n.user, "revision": n.revision, "resource": name, "amount": 1})
		d.send(Delivery{gateway, i.id, n.user, "resourceClaimed", data})
	}
}
