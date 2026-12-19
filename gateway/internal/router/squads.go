package router

import (
	"encoding/json"
	"errors"
	"fmt"
	"gateway/internal/middleware"
	"gateway/internal/roster"
	"io"
	"math"
	"net/http"
	"strings"

	"github.com/redis/go-redis/v9"
)

type squadSlot struct {
	Name string `json:"name"`
	// Hero followed by five military, five production and five exploration templates.
	IDs []int `json:"ids"`
}
type squadBook struct {
	Active int         `json:"active"`
	Slots  []squadSlot `json:"slots"`
}
type squadSnapshot struct {
	Revision int64      `json:"revision"`
	Book     *squadBook `json:"book"`
}

func (b *squadBook) valid() bool {
	if b == nil || b.Active < 0 || b.Active >= len(b.Slots) || (len(b.Slots) != 10 && len(b.Slots) != 3) {
		return false
	}
	for i, s := range b.Slots {
		name := strings.TrimSpace(s.Name)
		if name == "" || !validProfileText(name, 8) {
			return false
		}
		if _, ok := roster.Templates(s.IDs); !ok {
			return false
		}
		b.Slots[i].Name = name
	}
	// Legacy clients stored three slots. Preserve all three and initialize the
	// additional slots with SoloDraft's default export.
	for len(b.Slots) < 10 {
		b.Slots = append(b.Slots, squadSlot{Name: fmt.Sprintf("编队%d", len(b.Slots)+1), IDs: []int{1, 0, 1, 2, 3, 5, 6, 7, 8, 9, 11, 12, 13, 15, 16, 17}})
	}
	return true
}

type squadPatch struct {
	Revision int64   `json:"revision"`
	Slot     *int    `json:"slot"`
	Name     *string `json:"name"`
	IDs      *[]int  `json:"ids"`
	Active   *int    `json:"active"`
}

func (p squadPatch) apply(b *squadBook) bool {
	edit := p.Name != nil || p.IDs != nil
	if b == nil || edit != (p.Slot != nil) || (!edit && p.Active == nil) {
		return false
	}
	if edit {
		if *p.Slot < 0 || *p.Slot >= len(b.Slots) {
			return false
		}
		slot := &b.Slots[*p.Slot]
		if p.Name != nil {
			slot.Name = *p.Name
		}
		if p.IDs != nil {
			slot.IDs = *p.IDs
		}
	}
	if p.Active != nil {
		b.Active = *p.Active
	}
	return b.valid()
}

func squads(db *redis.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		user, ok := middleware.UserIDFromContext(r.Context())
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		key := "profile:squads:v1:" + user
		if db == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		ctx := r.Context()
		var state squadSnapshot
		read := func(c redis.Cmdable) error {
			state = squadSnapshot{}
			raw, err := c.Get(ctx, key).Bytes()
			if errors.Is(err, redis.Nil) {
				return nil
			}
			if err != nil {
				return err
			}
			if json.Unmarshal(raw, &state) != nil || state.Revision <= 0 || !state.Book.valid() {
				return errors.New("invalid squad record")
			}
			return nil
		}
		var err error
		status := http.StatusOK
		switch r.Method {
		case http.MethodGet:
			err = read(db)
		case http.MethodPut, http.MethodPatch:
			var input squadSnapshot
			var patch squadPatch
			var target any = &input
			if r.Method == http.MethodPatch {
				target = &patch
			}
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384))
			dec.DisallowUnknownFields()
			if dec.Decode(target) != nil || dec.Decode(new(any)) != io.EOF || input.Revision < 0 || patch.Revision < 0 || (r.Method == http.MethodPut && !input.Book.valid()) {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if r.Method == http.MethodPatch {
				input.Revision = patch.Revision
			}
			err = db.Watch(ctx, func(tx *redis.Tx) error {
				if err := read(tx); err != nil {
					return err
				}
				if input.Revision != state.Revision {
					status = http.StatusConflict
					return nil
				}
				if input.Revision == math.MaxInt64 {
					return errors.New("squad revision exhausted")
				}
				if r.Method == http.MethodPatch {
					if !patch.apply(state.Book) {
						status = http.StatusBadRequest
						return nil
					}
					input.Book = state.Book
				}
				input.Revision++
				payload, err := json.Marshal(input)
				if err != nil {
					return err
				}
				_, err = tx.TxPipelined(ctx, func(p redis.Pipeliner) error {
					p.Set(ctx, key, payload, 0)
					return nil
				})
				if err == nil {
					state = input
				}
				return err
			}, key)
			if errors.Is(err, redis.TxFailedErr) {
				status = http.StatusConflict
				err = read(db)
			}
		default:
			w.Header().Set("Allow", "GET, PUT, PATCH")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if status == http.StatusBadRequest {
			w.WriteHeader(status)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(state)
	}
}
