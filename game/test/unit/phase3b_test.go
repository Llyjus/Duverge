package instance_test

import (
	"encoding/json"
	"fmt"
	"game/internal/config"
	"game/internal/economy"
	"game/internal/recruitment"
	"game/internal/visibility"
	"math"
	"strings"
	"testing"
	"time"
)

func TestPhase3BEconomy(t *testing.T) {
	for j, name := range []string{"food", "originOre", "crystalOre", "tier1Core", "tier2Core", "tier3Core", "manaStone"} {
		id := economy.ID(j + 1)
		t.Run(name+"/initial", func(t *testing.T) {
			a := economy.New()
			n, err := a.Get(id)
			if err != nil || n != [7]int64{300}[j] {
				t.Fatal(n, err)
			}
		})
		t.Run(name+"/isolatedCredit", func(t *testing.T) {
			var a, want economy.Inventory
			want[j] = 7
			if a.Add(id, 7) != nil || a != want {
				t.Fatal(a)
			}
		})
		t.Run(name+"/spendExact", func(t *testing.T) {
			var a economy.Inventory
			a[j] = 10
			if a.Spend(id, 10) != nil || a != (economy.Inventory{}) {
				t.Fatal(a)
			}
		})
		t.Run(name+"/duplicateDebit", func(t *testing.T) {
			var a economy.Inventory
			a[j] = 5
			item := economy.Amount{Resource: id, Quantity: 3}
			if a.CanAfford(item, item) || a.SpendBatch(item, item) == nil || a[j] != 5 {
				t.Fatal(a)
			}
		})
		t.Run(name+"/overflow", func(t *testing.T) {
			var a economy.Inventory
			a[j] = math.MaxInt64
			if a.Add(id, 1) == nil || a[j] != math.MaxInt64 {
				t.Fatal(a)
			}
		})
	}
	for name, input := range map[string]string{
		"missing": "null", "short": "[1,2,3]", "long": "[0,0,0,0,0,0,0,0]", "negative": "[0,0,0,0,0,0,-1]", "fraction": "[0,1.1,0,0,0,0,0]", "nullElement": "[null,0,0,0,0,0,0]", "overflow": "[9223372036854775808,0,0,0,0,0,0]",
	} {
		t.Run("checkpoint/"+name, func(t *testing.T) {
			a := economy.New()
			if json.Unmarshal([]byte(input), &a) == nil || a != economy.New() {
				t.Fatal(a)
			}
		})
	}
	for name, item := range map[string]economy.Amount{
		"noID": {}, "unknown": {Resource: 8, Quantity: 5}, "negativeID": {Resource: -1, Quantity: 1}, "zero": {Resource: 1}, "negative": {Resource: 1, Quantity: -1}, "minInt": {Resource: 1, Quantity: math.MinInt64},
	} {
		t.Run("batch/"+name, func(t *testing.T) {
			a := economy.New()
			first := economy.Amount{Resource: 1, Quantity: 1}
			if a.AddBatch(first, item) == nil || a != economy.New() || a.SpendBatch(first, item) == nil || a != economy.New() {
				t.Fatal(a)
			}
		})
	}
	for name, row := range map[string][4]int64{
		"zero": {0, 99, 10, 0}, "free": {999, 0, 10, 0}, "belowHalf": {1, 49, 100, 0}, "tie": {1, 50, 100, 1}, "aboveHalf": {1, 51, 100, 1}, "oddDenominator": {8, 1, 3, 3}, "double": {8, 2, 1, 16}, "wideProduct": {math.MaxInt64, math.MaxInt64, math.MaxInt64, math.MaxInt64}, "negativeValue": {-1, 1, 1, -1}, "negativeNumerator": {1, -1, 1, -1}, "negativeDenominator": {1, 1, -1, -1}, "divideZero": {1, 1, 0, -1}, "signedOverflow": {math.MaxInt64, 2, 1, -1}, "wideOverflow": {math.MaxInt64, math.MaxInt64, 2, -1},
	} {
		t.Run("round/"+name, func(t *testing.T) {
			v, e := economy.Scale(row[0], row[1], row[2])
			if (e != nil) != (row[3] < 0) || e == nil && v != row[3] {
				t.Fatal(v, e)
			}
		})
	}
}
func TestPhase3BRecruitment(t *testing.T) {
	for name, data := range map[string]string{
		"negativeCost": `"cost":-1`, "largeCost": `"cost":6`, "zeroCost": `"cost":0`, "freeFraction": `"cost":0.1`, "fraction": `"quantity":1.1`, "negative": `"quantity":-1`, "empty": `"quantity":0`, "overLimit": `"quantity":101`, "huge": `"quantity":999999999999999999999999999`, "string": `"quantity":"1"`, "null": `"quantity":null`, "hero": `"profession":"hero"`, "unknown": `"profession":"thief"`, "templateInjection": `"template_id":"secret"`, "passiveInjection": `"passives":[]`, "long": strings.Repeat("x", 257),
	} {
		t.Run("reject/"+name, func(t *testing.T) {
			input := map[string]any{"profession": "production", "cost": 1, "quantity": 1}
			if name == "long" {
				if _, err := recruitment.Parse([]byte(data)); err == nil {
					t.Fatal(name)
				}
				return
			}
			if err := json.Unmarshal([]byte("{"+data+"}"), &input); err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(input)
			if _, err := recruitment.Parse(raw); err == nil {
				t.Fatal(string(raw))
			}
		})
	}
	for _, p := range []string{"military", "production", "exploration"} {
		for cost := 1; cost <= 5; cost++ {
			t.Run(fmt.Sprintf("%s/slot%d", p, cost), func(t *testing.T) {
				r, err := recruitment.Parse([]byte(fmt.Sprintf(`{"profession":%q,"cost":%d,"quantity":100}`, p, cost)))
				if err != nil || r.Cost != cost || string(r.Profession) != p || r.Quantity != 100 {
					t.Fatal(r, err)
				}
			})
		}
	}
	for name, row := range map[string]struct {
		amount, cycles, spend int64
		creditOK, spendOK     bool
	}{
		"zeroAmount": {0, 3, 1, true, false}, "invalidAmount": {-1, 1, 1, false, false}, "invalidCycles": {10, -1, 1, false, false}, "multiCycle": {3, 5, 7, true, true}, "spendAll": {4, 5, 20, true, true}, "overdraw": {1, 1, 2, true, false}, "refund": {1, 1, -1, true, false}, "zeroSpend": {1, 5, 0, true, false}, "overflow": {math.MaxInt64, 2, 1, false, false}, "maxSpend": {math.MaxInt64, 1, math.MaxInt64, true, true},
	} {
		t.Run("account/"+name, func(t *testing.T) {
			a := recruitment.Account{Amount: row.amount}
			before := a
			if (a.Credit(row.cycles) == nil) != row.creditOK || !row.creditOK && a != before {
				t.Fatal(a)
			}
			before = a
			if (a.Spend(row.spend) == nil) != row.spendOK || !row.spendOK && a != before || row.spendOK && (!a.Valid() || a.Balance != row.amount*row.cycles-row.spend) {
				t.Fatal(a)
			}
		})
	}
}
func TestPhase3BVisibility(t *testing.T) {
	now := time.Now()
	for _, kind := range []visibility.Kind{visibility.Hero, visibility.Character, visibility.Tech, visibility.Exploration, visibility.Diplomacy, visibility.Event, visibility.System} {
		t.Run(string(kind), func(t *testing.T) {
			g := visibility.Grant{Viewer: "A", Target: "B", Source: visibility.Source{Kind: kind, ID: "1"}, Fields: visibility.ManaStone, Expires: now}
			gs := visibility.Grants{g.Key(): g}
			if !g.Valid() || gs.Allowed("A", "B", now.Add(-1)) != visibility.ManaStone || gs.Allowed("A", "B", now) != 0 || gs.Allowed("B", "A", now.Add(-1)) != 0 || gs.Allowed("A", "A", now) != visibility.All {
				t.Fatal(g)
			}
		})
	}
}
func TestPhase3BConfig(t *testing.T) {
	for name, row := range map[string][2]string{"food": {"GAME_INITIAL_FOOD", "-1"}, "fraction": {"GAME_INITIAL_FOOD", "0.5"}, "negative": {"GAME_RECRUITMENT_AMOUNT", "-1"}, "overflow": {"GAME_RECRUITMENT_AMOUNT", "99999999999999999999"}, "emptyCycle": {"GAME_RECRUITMENT_INTERVAL", "0s"}, "badUnit": {"GAME_RECRUITMENT_INTERVAL", "1x"}} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(row[0], row[1])
			if _, err := config.Load("../../config/config.yaml"); err == nil || !strings.Contains(err.Error(), row[0]) {
				t.Fatal(err)
			}
		})
	}
}

func TestPhase3BWireKeys(t *testing.T) {
	for name, data := range map[string]string{
		"duplicate cost":  `{"profession":"military","cost":2,"cost":1,"quantity":1}`,
		"case alias":      `{"profession":"military","Cost":1,"quantity":1}`,
		"trailing object": `{"profession":"military","cost":1,"quantity":1}{}`,
		"missing count":   `{"profession":"military","cost":1}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := recruitment.Parse([]byte(data)); err == nil {
				t.Fatal(data)
			}
		})
	}
}
