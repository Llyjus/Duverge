package router

import (
	"encoding/json"
	"gateway/internal/client/userdata"
	"gateway/internal/middleware"
	"github.com/redis/go-redis/v9"
	"io"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf16"
)

// V1 allowed arbitrary selections. Only V2 selections passed the unlock check.
// Keep legacy keys untouched for audit and preserve the separate biography.
const themePrefix = "profile:theme:v2:"
const portraitPrefix = "profile:portrait:v2:"
const bioPrefix = "profile:bio:v1:"

// Public profile fields only. The writer is always taken from the authenticated session.
type themeIDs struct {
	Card int `json:"card"`
	Home int `json:"home"`
}

type portraitIDs struct {
	Portrait int `json:"portrait"`
	Frame    int `json:"frame"`
}
type publicBio struct {
	Nickname  string `json:"nickname"`
	Signature string `json:"signature"`
}
type publicProfile struct {
	themeIDs
	portraitIDs
	publicBio
	HasPortrait bool `json:"hasPortrait"`
	HasBio      bool `json:"hasBio"`
}

func validProfileText(text string, limit int) bool {
	for _, r := range text {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return false
		}
		limit -= utf16.RuneLen(r)
		if limit < 0 {
			return false
		}
	}
	return true
}

func themes(db *redis.Client, users *userdata.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		user, ok := middleware.UserIDFromContext(r.Context())
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var input struct {
			IDs  []string `json:"ids"`
			Save bool     `json:"save"`
			themeIDs
			portraitIDs
			publicBio
			SavePortrait bool `json:"savePortrait"`
			SaveBio      bool `json:"saveBio"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32768))
		dec.DisallowUnknownFields()
		if dec.Decode(&input) != nil || dec.Decode(new(any)) != io.EOF || len(input.IDs) > 100 ||
			input.Card < 0 || input.Card > 5 || input.Home < 0 || input.Home > 4 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		input.Nickname = strings.TrimSpace(input.Nickname)
		input.Signature = strings.TrimSpace(input.Signature)
		if input.SavePortrait && (input.Portrait < 0 || input.Portrait > 8 || input.Frame < 0 || input.Frame > 4) ||
			input.SaveBio && (input.Nickname == "" || !validProfileText(input.Nickname, 12) || !validProfileText(input.Signature, 32)) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		// Separate keys preserve newer fields when an older client changes just its theme.
		keys := make([]string, 0, 3*(1+len(input.IDs)))
		for _, id := range append([]string{user}, input.IDs...) {
			if strings.TrimSpace(id) == "" || len(id) > 128 {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			keys = append(keys, themePrefix+id, portraitPrefix+id, bioPrefix+id)
		}
		if db == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		// Check all requested changes before writing any profile field.
		if input.Save && (input.Card != 0 || input.Home != 0) || input.SavePortrait && (input.Portrait != 0 || input.Frame != 0) {
			owned, ok := ownedCosmetics(w, r, users)
			if !ok {
				return
			}
			if input.Save && (!owned.allows("card", input.Card) || !owned.allows("home", input.Home)) ||
				input.SavePortrait && (!owned.allows("portrait", input.Portrait) || !owned.allows("frame", input.Frame)) {
				http.Error(w, "Cosmetic locked", http.StatusForbidden)
				return
			}
		}
		writes := make(map[string]any)
		if input.Save {
			writes[themePrefix+user], _ = json.Marshal(input.themeIDs)
		}
		if input.SavePortrait {
			writes[portraitPrefix+user], _ = json.Marshal(input.portraitIDs)
		}
		if input.SaveBio {
			writes[bioPrefix+user], _ = json.Marshal(input.publicBio)
		}
		nickname := ""
		if input.SaveBio {
			nickname = input.Nickname
		}
		if len(writes) > 0 && saveProfile(r.Context(), db, user, writes, nickname) != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		values, err := db.MGet(r.Context(), keys...).Result()
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		result := decodeProfiles(values)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]any{"self": result[0], "items": result[1:]})
	}
}

func decodeProfiles(values []any) []publicProfile {
	result := make([]publicProfile, len(values)/3)
	decode := func(i int, dst any) bool {
		text, ok := values[i].(string)
		return ok && json.Unmarshal([]byte(text), dst) == nil
	}
	for i := range result {
		row := &result[i]
		decode(3*i, &row.themeIDs)
		row.HasPortrait = decode(3*i+1, &row.portraitIDs)
		row.HasBio = decode(3*i+2, &row.publicBio)
	}
	return result
}
