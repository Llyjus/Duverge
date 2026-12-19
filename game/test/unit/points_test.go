package instance_test

import (
	"encoding/json"
	"testing"

	"game/internal/character"
	"game/internal/recruitment"
)

func TestStartingRecruitmentPoints(t *testing.T) {
	for _, p := range character.Professions() {
		a := recruitment.NewStarting()
		before := a
		if err := a.SpendFor(p, 4); err != recruitment.ErrInsufficient || a != before {
			t.Fatalf("%s failed spend changed account or error: %+v %v", p, a, err)
		}
		if err := a.SpendFor(p, 1); err != nil || a.Balance != 2 || !a.Valid() {
			t.Fatalf("%s dedicated spend: %+v %v", p, a, err)
		}
		if err := a.SpendFor(p, 2); err != nil || a.Balance != 0 || !a.Valid() {
			t.Fatalf("%s free spend: %+v %v", p, a, err)
		}
		if err := a.SpendFor(p, 1); err != recruitment.ErrInsufficient {
			t.Fatalf("%s used another profession's credit: %v", p, err)
		}
		for _, other := range character.Professions() {
			if other != p {
				if err := a.SpendFor(other, 1); err != nil {
					t.Fatal(other, err)
				}
			}
		}
		a.Amount = 1
		if err := a.Credit(2); err != nil || a.Balance != 2 || a.Dedicated != (recruitment.Dedicated{}) || !a.Valid() {
			t.Fatalf("periodic credits: %+v %v", a, err)
		}
	}
}

func TestRecruitmentPointsRestore(t *testing.T) {
	var legacy recruitment.Account
	if err := json.Unmarshal([]byte(`{"balance":1,"total_earned":2,"total_spent":1,"amount":1}`), &legacy); err != nil || !legacy.Valid() || legacy.SpendFor(character.Military, 2) != recruitment.ErrInsufficient {
		t.Fatalf("legacy: %+v %v", legacy, err)
	}
	a := recruitment.NewStarting()
	if err := a.SpendFor(character.Production, 3); err != nil || a.Balance != 0 || !a.Valid() {
		t.Fatalf("mixed spend: %+v %v", a, err)
	}
	data, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	var restored recruitment.Account
	if err := json.Unmarshal(data, &restored); err != nil || restored != a {
		t.Fatalf("restore: %+v %v", restored, err)
	}
	before := restored
	if restored.SpendFor("unknown", 1) != recruitment.ErrInvalid || restored.SpendFor(character.Military, 0) != recruitment.ErrInvalid || restored != before {
		t.Fatal("invalid request accepted or mutated account")
	}
	restored.Dedicated.Military = 2
	if restored.Valid() || restored.SpendFor(character.Military, 1) != recruitment.ErrInvalid {
		t.Fatal("invalid dedicated balance accepted")
	}
}
