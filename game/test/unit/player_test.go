package instance_test

import (
	"game/internal/character"
	"game/internal/loadout"
	"game/internal/player"
	"reflect"
	"slices"
	"testing"
)

func playerWithEachProfession(t *testing.T) player.State {
	t.Helper()
	s, err := player.New("a", loadout.Default())
	if err != nil {
		t.Fatal(err)
	}
	for _, prof := range character.Professions() {
		if _, err := s.Add(prof, 1); err != nil {
			t.Fatal(err)
		}
	}
	return s
}
func TestPhase2Player(t *testing.T) {
	t.Run("empty roster and first recruit", func(t *testing.T) {
		s, err := player.New("a", loadout.Default())
		if err != nil || s.OwnerID() != "a" || s.Status() != player.Active || s.BaseHP() != 10 || len(s.Roster()) != 0 || s.Snapshot().Serial != 0 || s.Attributes() != (player.Attributes{}) {
			t.Fatal(s, err)
		}
		restored, err := player.Restore(s.Snapshot())
		if err != nil {
			t.Fatal(err)
		}
		c, err := restored.Add(character.Exploration, 5)
		if err != nil || c.ID != "a:1" || c.OwnerID != "a" || c.Status != character.Idle || c.Template.Profession != character.Exploration || c.Template.Cost != 5 {
			t.Fatal(c, err)
		}
	})
	t.Run("empty owner", func(t *testing.T) {
		if _, err := player.New("", loadout.Default()); err == nil {
			t.Fatal("accepted")
		}
	})
	t.Run("zero preset", func(t *testing.T) {
		if _, err := player.New("a", loadout.Locked{}); err == nil {
			t.Fatal("accepted")
		}
	})
	t.Run("independent duplicates", func(t *testing.T) {
		s := playerWithEachProfession(t)
		c, err := s.Add(character.Military, 1)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.SetStatus(c.ID, character.Working); err != nil {
			t.Fatal(err)
		}
		a := s.Roster()
		if c.ID == a[0].ID || a[0].Status != character.Idle || a[3].Status != character.Working || s.Attributes().Power.Military.Base != 2000 {
			t.Fatal(a)
		}
	})
	t.Run("passives until last source removed", func(t *testing.T) {
		v := character.DefaultTemplates()
		v[0].PassiveIDs = []string{"a"}
		v[1].PassiveIDs = []string{"a", "b"}
		l, err := loadout.FromTemplates(v)
		if err != nil {
			t.Fatal(err)
		}
		s, err := player.New("a", l)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Add(character.Military, 1); err != nil {
			t.Fatal(err)
		}
		c, err := s.Add(character.Military, 1)
		if err != nil {
			t.Fatal(err)
		}
		c.Template.PassiveIDs[1] = "x"
		s.Roster()[0].Template.PassiveIDs[1] = "y"
		s.Snapshot().Roster[0].Template.PassiveIDs[1] = "z"
		if !slices.Equal(s.GlobalPassives(), []string{"a", "b"}) {
			t.Fatal(s.GlobalPassives())
		}
		if err := s.Remove(c.ID); err != nil || !slices.Equal(s.GlobalPassives(), []string{"a", "b"}) {
			t.Fatal(err, s.GlobalPassives())
		}
		if err := s.Remove(s.Roster()[0].ID); err != nil || !slices.Equal(s.GlobalPassives(), []string{"a"}) {
			t.Fatal(err, s.GlobalPassives())
		}
	})
	t.Run("copy on write", func(t *testing.T) {
		s := playerWithEachProfession(t)
		before := s.Snapshot()
		other := s
		other.Roster()[0].Template.Profession = character.Production
		if err := other.Remove(before.Roster[0].ID); err != nil || !reflect.DeepEqual(before, s.Snapshot()) {
			t.Fatal(err, s)
		}
	})
	t.Run("removed ID stays retired", func(t *testing.T) {
		s := playerWithEachProfession(t)
		id := s.Roster()[2].ID
		if err := s.Remove(id); err != nil {
			t.Fatal(err)
		}
		restored, err := player.Restore(s.Snapshot())
		if err != nil {
			t.Fatal(err)
		}
		c, err := restored.Add(character.Exploration, 1)
		if err != nil || c.ID == id {
			t.Fatal(err, c)
		}
	})
	for name, edit := range map[string]func(*player.State) error{
		"unknown ID":         func(s *player.State) error { return s.Remove("x") },
		"illegal profession": func(s *player.State) error { _, err := s.Add("other", 1); return err },
		"illegal cost":       func(s *player.State) error { _, err := s.Add(character.Military, -1); return err },
		"illegal status":     func(s *player.State) error { return s.SetStatus(s.Roster()[0].ID, "x") },
		"negative effective": func(s *player.State) error { return s.SetModifier(s.Roster()[0].ID, -1001) },
	} {
		t.Run(name, func(t *testing.T) {
			s := playerWithEachProfession(t)
			before := s.Snapshot()
			if edit(&s) == nil || !reflect.DeepEqual(before, s.Snapshot()) {
				t.Fatal("failed edit was not atomic")
			}
		})
	}
	for name, alter := range map[string]func(*player.Snapshot){
		"forged owner":     func(cp *player.Snapshot) { cp.Roster[0].OwnerID = "b" },
		"duplicate ID":     func(cp *player.Snapshot) { cp.Roster[0].ID = cp.Roster[1].ID },
		"forged power":     func(cp *player.Snapshot) { cp.Roster[0].Template.Base++ },
		"forged serial":    func(cp *player.Snapshot) { cp.Roster[0].ID = "a:4" },
		"missing template": func(cp *player.Snapshot) { cp.Templates = cp.Templates[1:] },
		"invalid HP":       func(cp *player.Snapshot) { cp.BaseHP = -1 },
	} {
		t.Run(name, func(t *testing.T) {
			cp := playerWithEachProfession(t).Snapshot()
			alter(&cp)
			if _, err := player.Restore(cp); err == nil {
				t.Fatal("corruption accepted")
			}
		})
	}
}

func TestPhase2Status(t *testing.T) {
	t.Run("eliminated freezes roster", func(t *testing.T) {
		s := playerWithEachProfession(t)
		id := s.Roster()[0].ID
		if err := s.Transition(player.Eliminated); err != nil {
			t.Fatal(err)
		}
		before := s.Snapshot()
		if _, err := s.Add(character.Military, 1); err == nil || s.Remove(id) == nil || s.SetModifier(id, 1) == nil || s.SetStatus(id, character.Working) == nil || !reflect.DeepEqual(before, s.Snapshot()) {
			t.Fatal("eliminated player mutated")
		}
		if s.Transition(player.Active) == nil || s.Transition(player.Finished) != nil {
			t.Fatal(s.Status())
		}
	})
	t.Run("finish directly", func(t *testing.T) {
		s := playerWithEachProfession(t)
		if s.Transition(player.Finished) != nil || s.Transition(player.Active) == nil || s.Remove(s.Roster()[0].ID) == nil {
			t.Fatal(s.Status())
		}
		restored, err := player.Restore(s.Snapshot())
		if err != nil || restored.Status() != player.Finished {
			t.Fatal(err)
		}
	})
	t.Run("no reinitialization", func(t *testing.T) {
		s := playerWithEachProfession(t)
		if s.Transition(player.Initializing) == nil || s.Transition(player.Active) == nil || s.Transition("bad") == nil || s.Status() != player.Active {
			t.Fatal(s.Status())
		}
	})
}
