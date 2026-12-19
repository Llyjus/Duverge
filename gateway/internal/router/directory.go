package router

import (
	"context"
	"encoding/json"
	"gateway/internal/client/userdata"
	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"io"
	"net/http"
	"regexp"
	"strings"
)

type directoryEntry struct {
	publicProfile
	PlayerID       string `json:"playerId"`
	Level          int32  `json:"level"`
	RankedPoints   int32  `json:"rankedPoints"`
	RankedPosition *int32 `json:"rankedPosition"`
}

var publicPlayerID = regexp.MustCompile(`^[1-9][0-9]{11}$`)

func readDirectoryEntry(ctx context.Context, users *userdata.Client, db *redis.Client, account, id string) (directoryEntry, error) {
	var entry directoryEntry
	if id == "" {
		var err error
		id, err = users.ResolvePlayerID(ctx, account)
		if err != nil {
			return entry, err
		}
	}
	p, err := users.GetPlayerProgress(ctx, id)
	if err != nil {
		return entry, err
	}
	values, err := db.MGet(ctx, themePrefix+account, portraitPrefix+account, bioPrefix+account).Result()
	if err != nil {
		return entry, err
	}
	entry.publicProfile = decodeProfiles(values)[0]
	entry.PlayerID = id
	entry.Level = p.Level
	entry.RankedPoints = p.RankedPoints
	entry.RankedPosition = p.RankedPosition
	return entry, nil
}

func playerDirectory(users *userdata.Client, db *redis.Client, search bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var input struct {
			PlayerID string `json:"playerId"`
			Query    string `json:"query"`
			Offset   int64  `json:"offset"`
			Limit    int64  `json:"limit"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		dec.DisallowUnknownFields()
		if dec.Decode(&input) != nil || dec.Decode(new(any)) != io.EOF {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		q := strings.TrimSpace(input.Query)
		if search {
			if input.PlayerID != "" || q == "" || !validProfileText(q, 12) || input.Offset < 0 || input.Offset > 1000000 || input.Limit < 0 || input.Limit > 20 {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if input.Limit == 0 {
				input.Limit = 10
			}
		} else if !publicPlayerID.MatchString(input.PlayerID) || q != "" || input.Offset != 0 || input.Limit != 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if users == nil || db == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		ctx := r.Context()
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		if !search {
			account, err := users.ResolveAccountID(ctx, input.PlayerID)
			if err != nil {
				playerError(w, err)
				return
			}
			entry, err := readDirectoryEntry(ctx, users, db, account, input.PlayerID)
			if err != nil {
				playerError(w, err)
				return
			}
			_ = json.NewEncoder(w).Encode(entry)
			return
		}
		entries := make([]directoryEntry, 0, input.Limit)
		offset := input.Offset
		exact := ""
		if publicPlayerID.MatchString(q) {
			account, err := users.ResolveAccountID(ctx, q)
			if err != nil && status.Code(err) != codes.NotFound {
				playerError(w, err)
				return
			}
			if err == nil {
				exact = account
				if offset > 0 {
					offset--
				} else {
					entry, err := readDirectoryEntry(ctx, users, db, account, q)
					if err != nil {
						playerError(w, err)
						return
					}
					entries = append(entries, entry)
				}
			}
		}
		// A 12-digit query can also be the entire nickname. Skip the ID hit
		// once, including when it falls before the current page.
		if exact != "" && offset > 0 {
			var err error
			offset, err = nicknameOffset(ctx, db, q, exact, offset)
			if err != nil {
				playerError(w, err)
				return
			}
		}
		accounts, err := searchAccounts(ctx, db, q, offset, input.Limit+2)
		if err != nil {
			playerError(w, err)
			return
		}
		hasMore := false
		for _, account := range accounts {
			if account == exact {
				continue
			}
			if int64(len(entries)) >= input.Limit {
				hasMore = true
				break
			}
			entry, err := readDirectoryEntry(ctx, users, db, account, "")
			if status.Code(err) == codes.NotFound {
				continue
			}
			if err != nil {
				playerError(w, err)
				return
			}
			if strings.Contains(strings.ToLower(entry.Nickname), strings.ToLower(q)) {
				entries = append(entries, entry)
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": entries, "hasMore": hasMore})
	}
}
