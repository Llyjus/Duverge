package instance_test

import (
	"game/internal/team"
	"testing"
)

func TestLineup(t *testing.T) {
	users := []string{"a", "b", "c", "d"}
	for _, m := range []string{"solo", "duo"} {
		l, e := team.New(m, users)
		if e != nil || l.Team("x") != 0 || l.Partner("x") != "" {
			t.Fatal(l, e)
		}
		for j, u := range users {
			if m == "solo" && (l.Team(u) != j+1 || l.Partner(u) != "") || m == "duo" && (l.Team(u) != j/2+1 || l.Partner(u) != users[j^1]) {
				t.Fatal(l, u)
			}
		}
	}
	for _, v := range [][]string{users[:3], {"a", "a", "b", "c"}, {"", "b", "c", "d"}} {
		if _, e := team.New("duo", v); e == nil {
			t.Fatal(v)
		}
	}
}
func TestOnlyLastTeamWins(t *testing.T) {
	for _, mode := range []string{"solo", "duo"} {
		l, _ := team.New(mode, []string{"a", "b", "c", "d"})
		if l.Winner([]string{"b", "c"}) != 0 || l.Winner([]string{"b", "b", "c"}) != 0 || l.Winner([]string{"b", "c", "d"}) != 1 {
			t.Fatal(mode)
		}
		if (l.Winner([]string{"c", "d"}) == 1) != (mode == "duo") {
			t.Fatal(mode)
		}
	}
}

func TestShortSoloLineup(t *testing.T) {
	users := []string{"a", "b", "c"}
	for _, n := range []int{2, 3} {
		l, err := team.New("solo", users[:n])
		if err != nil || l.Len() != n || l.Team("") != 0 || l.Winner(users[:n-2]) != 0 || l.Winner(users[:n-1]) != n {
			t.Fatal(l, err)
		}
		if _, err = team.New("duo", users[:n]); err == nil {
			t.Fatal("short duo")
		}
	}
	for _, bad := range [][]string{nil, {"a"}, {"a", "a"}, {"a", "b", ""}, {"a", "", "b"}, {"a", " "}, {"a", "b", "c", "d", "e"}} {
		if _, err := team.New("solo", bad); err == nil {
			t.Fatal(bad)
		}
	}
}
