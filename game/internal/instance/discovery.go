package instance

import (
	"game/internal/event"
	"game/internal/fog"
	"game/internal/player"
	"game/internal/tile"
	"time"
)

// PreviewDiscovery is a read-only server hook. No provider is installed by
// default. Only personal scouting can supply an exploration context.
func (i *GameInstance) PreviewDiscovery(user string, pos tile.Position, p event.DiscoveryProvider) (event.HiddenResource, bool) {
	i.mu.RLock()
	k, ok := i.knowledge[user]
	allowed := ok && i.acceptsInput() && i.gameplay[user].Status() == player.Active && k.Fog.Knowledge(pos) == fog.Scouted
	i.mu.RUnlock()
	if !allowed {
		return event.HiddenResource{}, false
	}
	return event.PreviewDiscovery(p, event.Context{Trigger: event.Exploration, User: user, Position: pos, At: time.Now().UTC()})
}
