package roster

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/redis/go-redis/v9"
	"io"
)

var errLoadout = errors.New("invalid or outdated loadout")

// ResolveLoadout reads only the authenticated player's saved slot. Both
// forms are validated against the authoritative catalog by game.
func ResolveLoadout(ctx context.Context, store *redis.Client, user string, raw []byte) ([]byte, error) {
	var req struct {
		Slot     *int     `json:"slot"`
		Revision *int64   `json:"revision"`
		IDs      []string `json:"templateIds"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if user == "" || len(raw) > 4096 || dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF {
		return nil, errLoadout
	}
	if req.Slot == nil {
		if req.Revision != nil || len(req.IDs) != 16 {
			return nil, errLoadout
		}
	} else {
		if store == nil || *req.Slot < 0 || *req.Slot >= 10 || req.IDs != nil {
			return nil, errLoadout
		}
		var snapshot struct {
			Revision int64
			Book     struct{ Slots []struct{ IDs []int } }
		}
		data, err := store.Get(ctx, "profile:squads:v1:"+user).Bytes()
		if err != nil || json.Unmarshal(data, &snapshot) != nil || snapshot.Revision <= 0 || (req.Revision != nil && snapshot.Revision != *req.Revision) || *req.Slot >= len(snapshot.Book.Slots) {
			return nil, errLoadout
		}
		var ok bool
		req.IDs, ok = Templates(snapshot.Book.Slots[*req.Slot].IDs)
		if !ok {
			return nil, errLoadout
		}
	}
	return json.Marshal(map[string][]string{"templateIds": req.IDs})
}
