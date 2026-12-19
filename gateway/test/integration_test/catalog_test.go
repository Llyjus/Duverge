package integrationtest

import (
	"encoding/json"
	"gateway/internal/roster"
	"gateway/internal/router"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestRosterContract(t *testing.T) {
	canonical, err := os.ReadFile("../../../game/internal/character/catalog.json")
	if err != nil || string(canonical) != roster.JSON() {
		t.Fatalf("regenerate gateway roster: %v", err)
	}
	jwt := testJWTService(t)
	token, err := jwt.Issue("account")
	if err != nil {
		t.Fatal(err)
	}
	h := router.NewHTTPRouter(nil, nil, nil, time.Second, jwt, nil, nil)
	r := httptest.NewRequest("POST", "/characters/catalog", strings.NewReader("{}"))
	r.Header.Set("Authorization", "Bearer "+token.Value)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var got struct {
		Version int
		Items   []struct {
			TemplateID string
			Name       string
			ArtID      int
			Profession string
			Cost       int
		}
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Version != 1 || len(got.Items) != 34 {
		t.Fatal(w.Body.String())
	}
	counts := map[string]int{}
	seen := map[string]bool{}
	for _, v := range got.Items {
		if seen[v.TemplateID] || v.Name == "" || v.Cost > 5 || v.Cost < 0 || (v.Cost == 0) != (v.Profession == "hero") {
			t.Fatal(v)
		}
		seen[v.TemplateID] = true
		counts[v.Profession]++
	}
	if counts["hero"] != 6 || counts["military"] != 10 || counts["production"] != 12 || counts["exploration"] != 6 {
		t.Fatal(counts)
	}
	ids := []int{6, 0, 1, 2, 3, 18, 6, 7, 8, 9, 27, 12, 13, 14, 15, 17}
	if v, ok := roster.Templates(ids); !ok || v[0] != "hero-6" || v[10] != "unit-27" {
		t.Fatal(v)
	}
	for _, id := range []int{-1, 1, 12, 28} {
		ids[1] = id
		if _, ok := roster.Templates(ids); ok {
			t.Fatal(id)
		}
	}
}
