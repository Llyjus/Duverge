package instance_test

import (
	"encoding/json"
	"game/internal/character"
	"game/internal/loadout"
	"game/internal/player"
	"reflect"
	"slices"
	"testing"
)

func TestMilitaryTransferCheckpoint(t *testing.T) {
	templates := character.DefaultTemplates()
	templates[1].ID = "foreign"
	templates[1].Base = 3200
	templates[1].PassiveIDs = []string{"shield"}
	preset, err := loadout.FromTemplates(templates)
	if err != nil {
		t.Fatal(err)
	}
	seller, err := player.New("a:b", preset)
	if err != nil {
		t.Fatal(err)
	}
	buyer, err := player.New("c", loadout.Default())
	if err != nil {
		t.Fatal(err)
	}
	if err := seller.AddBatchByID("foreign", 1); err != nil {
		t.Fatal(err)
	}
	if err := seller.SetModifier("a:b:1", 500); err != nil {
		t.Fatal(err)
	}
	prior := seller
	units, err := seller.ExportMilitary([]string{"a:b:1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := buyer.ImportMilitary(units); err != nil {
		t.Fatal(err)
	}
	units[0].Template.PassiveIDs[0] = "changed"
	if !slices.Contains(prior.GlobalPassives(), "shield") || len(seller.GlobalPassives()) != 0 || seller.Attributes().Power.Military.Base != 0 {
		t.Fatal("seller passives or power")
	}
	data, err := json.Marshal(buyer.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	var cp player.Snapshot
	if err := json.Unmarshal(data, &cp); err != nil {
		t.Fatal(err)
	}
	restored, err := player.Restore(cp)
	if err != nil {
		t.Fatal(err)
	}
	c := restored.Roster()[0]
	if c.ID != "c:1" || c.OwnerID != "c" || c.Modifier != 0 || !c.Template.Equal(templates[1]) || !slices.Contains(restored.GlobalPassives(), "shield") || restored.Attributes().Population.Military != 1 || restored.Attributes().Power.Military.Effective != 3200 || !reflect.DeepEqual(restored.Loadout(), loadout.Default()) {
		t.Fatal(c, restored.Attributes())
	}
	cp.Roster[0].Template.Base++
	if _, err := player.Restore(cp); err == nil {
		t.Fatal("accepted altered import")
	}
	recruited, err := restored.Add(character.Military, 1)
	if err != nil || recruited.ID != "c:2" || recruited.Template.ID != "military-1" {
		t.Fatal(recruited, err)
	}
}
