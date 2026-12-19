package character

import (
	_ "embed"
	"encoding/json"
	"fmt"
)

//go:embed catalog.json
var rosterJSON []byte

var roster = func() Catalog {
	var data struct {
		Version int `json:"version"`
		Items   []struct {
			ID         string     `json:"templateId"`
			Name       string     `json:"name"`
			Profession Profession `json:"profession"`
			Cost       int        `json:"cost"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rosterJSON, &data); err != nil {
		panic(err)
	}
	if data.Version != 1 || len(data.Items) == 0 {
		panic("invalid character catalog")
	}
	// Reuse the initial preset's exact power values, including non-linear costs.
	type key struct {
		profession Profession
		cost       int
	}
	bases := make(map[key]Points)
	for _, t := range DefaultTemplates() {
		if !t.Hero {
			bases[key{t.Profession, t.Cost}] = t.Base
		}
	}
	templates := make([]Template, 0, len(data.Items))
	for _, item := range data.Items {
		t := Template{ID: item.ID, Name: item.Name, Cost: item.Cost, Hero: item.Profession == "hero"}
		if !t.Hero {
			t.Profession = item.Profession
			t.Base = bases[key{t.Profession, t.Cost}]
		}
		templates = append(templates, t)
	}
	catalog, err := NewCatalog(templates)
	if err != nil {
		panic(fmt.Errorf("character catalog: %w", err))
	}
	return catalog
}()

// Roster returns the selectable templates. Saved presets retain their own values.
func Roster() Catalog { return roster }
