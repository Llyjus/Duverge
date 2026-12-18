package instance_test

import (
	"testing"

	"game/internal/character"
	"game/internal/consumption"
	"game/internal/economy"
	"game/internal/population"
	"game/internal/production"
)

func TestPhase5BRosterFoodAndHarvest(t *testing.T) {
	var roster []character.Instance
	for _, tpl := range character.DefaultTemplates() {
		if tpl.Profession == character.Production {
			roster = append(roster, character.Instance{ID: tpl.ID, OwnerID: "player", Template: tpl, Status: character.Idle})
		}
	}
	if len(roster) != 5 || roster[0].Template.Cost == roster[4].Template.Cost {
		t.Fatal(roster)
	}
	var usage consumption.Ledger
	for _, group := range [][]character.Instance{roster[:3], roster} {
		if err := usage.Add(10, int64(population.Count(group).Total())*100, 1, 2); err != nil {
			t.Fatal(err)
		}
	}
	cost, err := usage.Amount()
	if err != nil || cost != 40 {
		t.Fatal(cost, err)
	}
	inventory := economy.Inventory{30}
	stock, err := inventory.Get(economy.Food)
	if err != nil {
		t.Fatal(err)
	}
	left, debt, err := consumption.Settle(stock, 0, cost)
	if err != nil || left != 0 || debt != 10 {
		t.Fatal(left, debt, err)
	}
	if err := inventory.Spend(economy.Food, stock-left); err != nil {
		t.Fatal(err)
	}
	var harvest production.Ledger
	if err := harvest.Add(1, economy.Food, production.Defaults().Food, 1, 1); err != nil {
		t.Fatal(err)
	}
	yields, err := harvest.Settle(nil)
	if err != nil {
		t.Fatal(err)
	}
	balance, debt, err := consumption.Credit(left, debt, yields[1])
	if err != nil || debt != 0 {
		t.Fatal(debt, err)
	}
	if err := inventory.Add(economy.Food, balance-left); err != nil {
		t.Fatal(err)
	}
	if got, err := inventory.Get(economy.Food); err != nil || got != 5 {
		t.Fatal(got, err)
	}
}
