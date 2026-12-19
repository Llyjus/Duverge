package instance

import (
	"game/internal/diplomacy"
	"game/internal/fog"
	"game/internal/player"
	"game/internal/tile"
	"time"
)

// FirstContact is for trusted logic. Client projections use viewer-relative coordinates.
func (i *GameInstance) FirstContact(a, b string) (diplomacy.Record, bool) {
	i.mu.RLock()
	defer i.mu.RUnlock()
	return i.private.Contacts.Find(a, b)
}
func (i *GameInstance) HasContact(a, b string) bool { _, ok := i.FirstContact(a, b); return ok }
func (i *GameInstance) IsTeammate(a, b string) bool {
	i.mu.RLock()
	defer i.mu.RUnlock()
	return b != "" && i.private.Lineup.Partner(a) == b
}

// EstablishContact is the server-only hook for future scouting abilities.
func (i *GameInstance) EstablishContact(user, other string, pos tile.Position) error {
	return i.privateEdit(user, func(at time.Time) error {
		return i.contact(user, other, "ability", pos, at)
	})
}

func (i *GameInstance) contact(user, other, cause string, pos tile.Position, at time.Time) error {
	if _, ok := i.board.At(pos); !ok || user == other || i.gameplay[user].Status() != player.Active || i.gameplay[other].Status() != player.Active {
		return ErrInvalidState
	}
	records, err := i.private.Contacts.Add(diplomacy.Record{Discoverer: user, Other: other, Cause: cause, Position: pos, At: at.UTC()})
	if err != nil {
		return err
	}
	i.private.Contacts = records
	return nil
}

// Use personal fog only. Shared tiles never introduce a third player.
func (i *GameInstance) contactOnScout(user string, pos tile.Position, at time.Time) error {
	if other := i.baseOwner(pos); other != "" && other != user && i.gameplay[other].Status() == player.Active {
		return i.contact(user, other, "base", pos, at)
	}
	return i.contactOnWork(i.cell(pos), at)
}
func (i *GameInstance) contactOnWork(n int, at time.Time) error {
	owner := i.private.Events.Sites[n].OwnerID
	if owner == "" || i.gameplay[owner].Status() != player.Active || !i.siteWorking(owner, n) {
		return nil
	}
	pos := i.position(n)
	for user, k := range i.knowledge {
		if user != owner && i.gameplay[user].Status() == player.Active && k.Fog.Knowledge(pos) == fog.Scouted {
			if err := i.contact(user, owner, "production", pos, at); err != nil {
				return err
			}
		}
	}
	return nil
}

// Older checkpoints only tracked which teams had unlocked shared vision.
func (i *GameInstance) restoreContacts() error {
	p := &i.private
	if !p.Contacts.Valid() {
		return ErrInvalidState
	}
	for _, r := range p.Contacts {
		if _, ok := i.players[r.Discoverer]; !ok {
			return ErrInvalidState
		}
		if _, ok := i.players[r.Other]; !ok {
			return ErrInvalidState
		}
		teammate := p.Lineup.Partner(r.Discoverer) == r.Other
		if r.Cause == "legacy" {
			if !teammate {
				return ErrInvalidState
			}
			continue
		}
		if _, ok := i.board.At(r.Position); !ok || r.At.UnixMilli() <= 0 ||
			r.Cause == "base" && i.baseOwner(r.Position) != r.Other ||
			r.Cause == "contest" && teammate {
			return ErrInvalidState
		}
	}
	for j, linked := range p.Linked {
		if !linked {
			continue
		}
		u := p.Lineup.Users
		records, err := p.Contacts.Add(diplomacy.Record{Discoverer: u[2*j], Other: u[2*j+1], Cause: "legacy"})
		if err != nil {
			return ErrInvalidState
		}
		p.Contacts = records
	}
	p.Linked = [2]bool{}
	return nil
}
