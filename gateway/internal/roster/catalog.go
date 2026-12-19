// Package roster translates stable client art IDs at the gateway boundary.
package roster

import (
	_ "embed"
	"encoding/json"
)

//go:generate cp ../../../game/internal/character/catalog.json catalog.json
//go:embed catalog.json
var catalog string

type entry struct {
	Template   string `json:"templateId"`
	Art        int    `json:"artId"`
	Profession string `json:"profession"`
}

var templates = func() map[string]map[int]string {
	var data struct {
		Items []entry `json:"items"`
	}
	if err := json.Unmarshal([]byte(catalog), &data); err != nil {
		panic(err)
	}
	index := map[string]map[int]string{}
	for _, v := range data.Items {
		if index[v.Profession] == nil {
			index[v.Profession] = map[int]string{}
		}
		if v.Template == "" || index[v.Profession][v.Art] != "" {
			panic("invalid roster")
		}
		index[v.Profession][v.Art] = v.Template
	}
	return index
}()

func JSON() string { return catalog }

// Templates preserves the order of each row in SoloDraft.Export.
func Templates(ids []int) ([]string, bool) {
	if len(ids) != 16 {
		return nil, false
	}
	out := make([]string, 16)
	out[0] = templates["hero"][ids[0]]
	if out[0] == "" {
		return nil, false
	}
	seen := map[int]bool{}
	for i, id := range ids[1:] {
		role := [3]string{"military", "production", "exploration"}[i/5]
		out[i+1] = templates[role][id]
		if seen[id] || out[i+1] == "" {
			return nil, false
		}
		seen[id] = true
	}
	return out, true
}
