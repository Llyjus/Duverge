package instance_test

import (
	"testing"
	"time"

	"game/internal/character"
	"game/internal/economy"
	"game/internal/production"
)

func TestPhase5AWorkersAndInventory(t *testing.T) {
	var ledger production.Ledger
	rates := production.Defaults()
	for _, tpl := range character.DefaultTemplates() {
		if tpl.Profession != character.Production {
			continue
		}
		worker := character.Instance{ID: tpl.ID, OwnerID: "player", Template: tpl, Status: character.Working}
		if err := worker.Validate(); err != nil {
			t.Fatal(err)
		}
		if err := ledger.Add(worker.Template.Cost, economy.Food, rates.Food, 10*time.Second, 10*time.Second); err != nil {
			t.Fatal(err)
		}
	}
	yields, err := ledger.Settle(nil)
	if err != nil || len(yields) != 5 {
		t.Fatal(yields, err)
	}
	inventory := economy.New()
	for cell, id := range ledger.Cells() {
		if yields[cell] != 15 {
			t.Fatalf("cost %d yielded %d", cell, yields[cell])
		}
		if err := inventory.Add(id, yields[cell]); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := inventory.Get(economy.Food); err != nil || got != 375 {
		t.Fatal(got, err)
	}
}
