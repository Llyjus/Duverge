package instance_test

import (
	"context"
	"encoding/json"
	"game/internal/instance"
	"game/internal/maptheme"
	"slices"
	"strings"
	"testing"
)

func TestDraftStateAndRecovery(t *testing.T) {
	t.Setenv("GAME_DRAFT_ENABLED", "true")
	cache, load := gameplayCache(t)
	m := load()
	users := []string{"private-account-z", "private-account-a"}
	match, err := m.CreateRoomMatch("i", "r", "custom", "solo", users)
	if err != nil {
		t.Fatal(err)
	}
	var theme maptheme.ID
	check := func(update instance.Update, seat int) {
		t.Helper()
		var state struct {
			Type     string      `json:"type"`
			Revision int         `json:"revision"`
			Phase    string      `json:"phase"`
			Theme    maptheme.ID `json:"map_theme"`
			Chinese  string      `json:"map_theme_zh"`
			Seat     *int        `json:"seat"`
			Turn     *int        `json:"turn"`
			Seats    int         `json:"seats"`
		}
		if err := json.Unmarshal(update.State, &state); err != nil {
			t.Fatal(err)
		}
		if state.Type != "draftState" || state.Revision != 1 || state.Phase != "heroes" || state.Seats != len(users) ||
			state.Seat == nil || *state.Seat != seat || state.Turn == nil || *state.Turn != 0 ||
			state.Chinese == "" || state.Theme.Chinese() != state.Chinese ||
			strings.Contains(string(update.State), "private-account-") {
			t.Fatalf("invalid draft snapshot for seat %d: %s", seat, update.State)
		}
		if theme == "" {
			theme = state.Theme
		}
		if state.Theme != theme {
			t.Fatalf("map changed from %s to %s", theme, state.Theme)
		}
	}
	verify := func(i *instance.GameInstance) {
		t.Helper()
		if !i.MatchesLineup("solo", users) || i.MatchesLineup("solo", []string{users[1], users[0]}) {
			t.Fatal("draft lost lineup order")
		}
		if _, err := i.Join("gateway", "r", "outsider"); err == nil {
			t.Fatal("unlisted player joined")
		}
		if _, err := i.Reconnect("gateway", "outsider"); err == nil {
			t.Fatal("unlisted player reconnected")
		}
		for _, user := range users {
			if _, ok := i.BasePosition(user); ok {
				t.Fatal("draft allocated base")
			}
			if _, ok := i.View(user, user); ok {
				t.Fatal("draft exposed gameplay")
			}
		}
	}
	verify(match)
	// Join in reverse order to ensure seat numbers come from the room lineup.
	for _, seat := range []int{1, 0} {
		update, err := match.Join("gateway", "r", users[seat])
		if err != nil {
			t.Fatal(err)
		}
		check(update, seat)
	}
	verify(match)
	for seat, user := range users {
		update, err := match.Reconnect("new", user)
		if err != nil {
			t.Fatal(err)
		}
		check(update, seat)
	}
	if err := m.StopAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !cache.Exists("game_match:i") {
		t.Fatal("missing Redis checkpoint")
	}
	restored, err := load().GetInstance("i")
	if err != nil {
		t.Fatal(err)
	}
	verify(restored)
	for seat, user := range users {
		update, err := restored.Reconnect("restored", user)
		if err != nil {
			t.Fatal(err)
		}
		check(update, seat)
	}
	verify(restored)
}

func TestDraftOffPreservesGameplay(t *testing.T) {
	t.Setenv("GAME_DRAFT_ENABLED", "")
	m := instance.NewManager()
	defer m.StopAll(context.Background())
	i, err := m.CreateRoomMatch("i", "r", "custom", "solo", []string{"a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	update, err := i.Join("gateway", "r", "a")
	if err != nil || strings.Contains(string(update.State), "draftState") {
		t.Fatalf("legacy join: %s %v", update.State, err)
	}
	if _, ok := i.BasePosition("a"); !ok {
		t.Fatal("legacy base missing")
	}
	if _, ok := i.View("a", "a"); !ok {
		t.Fatal("legacy view missing")
	}
}

func TestDraftThemePool(t *testing.T) {
	themes := maptheme.All()
	seen := map[maptheme.ID]bool{}
	for seed := int64(0); seed < 1024; seed++ {
		theme := maptheme.Pick(seed)
		if !slices.Contains(themes[:], theme) || theme.Chinese() == "" {
			t.Fatalf("invalid theme %q", theme)
		}
		seen[theme] = true
	}
	if len(seen) != 12 {
		t.Fatalf("expected 12 selectable themes, got %v", seen)
	}
}

func TestDraftHeroTurns(t *testing.T) {
	t.Setenv("GAME_DRAFT_ENABLED", "true")
	for _, tc := range []struct {
		name, mode string
		seats      int
	}{
		{"two", "solo", 2}, {"three", "solo", 3}, {"four", "solo", 4}, {"duo", "duo", 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, load := gameplayCache(t)
			m := load()
			users := []string{"private-account-z", "private-account-a", "private-account-c", "private-account-b"}[:tc.seats]
			i, err := m.CreateRoomMatch("i", "r", "custom", tc.mode, users)
			if err != nil {
				t.Fatal(err)
			}
			revision := uint64(1)
			turn := 0
			heroes := make([]string, tc.seats)
			seq := make([]uint64, tc.seats)
			check := func(update instance.Update) {
				t.Helper()
				var state struct {
					Revision  uint64   `json:"revision"`
					Turn      *int     `json:"turn"`
					Phase     string   `json:"phase"`
					Heroes    []string `json:"heroes"`
					Sequences []uint64 `json:"sequences"`
				}
				if err := json.Unmarshal(update.State, &state); err != nil {
					t.Fatal(err)
				}
				phase := "heroes"
				if turn == tc.seats {
					phase = "loadouts"
				}
				if state.Revision != revision || state.Turn == nil || *state.Turn != turn || state.Phase != phase ||
					!slices.Equal(state.Heroes, heroes) || !slices.Equal(state.Sequences, seq) ||
					strings.Contains(string(update.State), "private-account-") {
					t.Fatalf("want revision %d turn %d phase %s heroes %q seq %v, got %s", revision, turn, phase, heroes, seq, update.State)
				}
			}
			reject := func(gateway, user string, n uint64, action, body string) {
				t.Helper()
				if _, err := i.DraftAction(gateway, user, n, action, []byte(body)); err == nil {
					t.Fatalf("unexpected success: %s %s seq=%d %s %s", gateway, user, n, action, body)
				}
			}
			const first = `{"hero":"hero-1"}`
			gateway := "initial"
			reject(gateway, users[0], 1, "pickHero", first)
			for _, user := range users {
				update, err := i.Join(gateway, "r", user)
				if err != nil {
					t.Fatal(err)
				}
				check(update)
			}
			reject("wrong", users[0], 1, "pickHero", first)
			reject(gateway, "outsider", 1, "pickHero", first)
			reject(gateway, users[1], 1, "pickHero", first)
			reject(gateway, users[0], 1, "confirmHero", "{}")
			reject(gateway, users[0], 0, "pickHero", first)
			reject(gateway, users[0], 2, "pickHero", first)
			reject(gateway, users[0], 1, "unknown", first)
			for _, bad := range []string{`{"hero":"hero-7"}`, `{"hero":"unit-1"}`, `{"hero":"pioneer"}`, `{}`, `{`} {
				reject(gateway, users[0], 1, "pickHero", bad)
			}
			choices := []string{"hero-1", "hero-6", "hero-3", "hero-4"}
			for seat, user := range users {
				if seat > 0 {
					reject(gateway, user, 1, "pickHero", first)
				}
				pick := `{"hero":"` + choices[seat] + `"}`
				update, err := i.DraftAction(gateway, user, 1, "pickHero", []byte(pick))
				if err != nil {
					t.Fatal(err)
				}
				heroes[seat] = choices[seat]
				seq[seat] = 1
				revision++
				check(update)
				reject(gateway, user, 1, "pickHero", pick)
				reject(gateway, user, 3, "confirmHero", "{}")
				if seat == 1 {
					// Restore with one confirmed hero and a different unconfirmed selection.
					if err := m.StopAll(context.Background()); err != nil {
						t.Fatal(err)
					}
					i, err = load().GetInstance("i")
					if err != nil {
						t.Fatal(err)
					}
					gateway = "restored"
					for _, member := range users {
						u, err := i.Reconnect(gateway, member)
						if err != nil {
							t.Fatal(err)
						}
						check(u)
					}
					reject("initial", user, 2, "confirmHero", "{}")
					reject(gateway, user, 1, "pickHero", pick)
					reject(gateway, user, 2, "pickHero", first)
				}
				update, err = i.DraftAction(gateway, user, 2, "confirmHero", []byte("{}"))
				if err != nil {
					t.Fatal(err)
				}
				turn++
				seq[seat] = 2
				revision++
				check(update)
				reject(gateway, user, 2, "confirmHero", "{}")
				reject(gateway, user, 3, "pickHero", `{"hero":"hero-5"}`)
			}
			final, err := i.Reconnect("last", users[0])
			if err != nil {
				t.Fatal(err)
			}
			check(final)
		})
	}
}
