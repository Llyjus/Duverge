package instance_test

import (
	"encoding/json"
	"game/internal/survival"
	"game/internal/tile"
	"testing"
	"time"
)

func TestPhase4DWaterCycle(t *testing.T) {
	start := time.Unix(100, 0).UTC()
	s := survival.New(start)
	source, other := tile.Position{}, tile.Position{X: 1}
	deadline := start.Add(180 * time.Second)
	if s.Name() != "searching" || s.Assign("u:2") == nil || s.Hide(source, start) || s.Deadline != deadline {
		t.Fatal(s)
	}
	if !s.Scout(source) || s.Scout(other) || s.Name() != "awaiting_worker" || s.Source != source {
		t.Fatal(s)
	}
	if !s.Hide(source, start.Add(time.Minute)) || s.Deadline != deadline || s.Assign("u:2") == nil || !s.Scout(source) || s.Supplying() || s.Deadline != deadline {
		t.Fatal(s)
	}
	if s.Expire(deadline.Add(-1)) || !s.Expire(deadline) || s.Expire(deadline) || s.Name() != "dehydrated" || s.Permissions() != (survival.Permissions{}) || s.Validate() != nil {
		t.Fatal(s)
	}
	s.Shortages |= survival.FoodShortage
	if !s.Hide(source, deadline) || !s.Scout(source) || s.Shortages != survival.WaterShortage|survival.FoodShortage {
		t.Fatal(s)
	}
	if s.Assign("u:2") != nil || !s.Supplying() || s.Shortages != survival.FoodShortage || s.Permissions() != (survival.Permissions{}) || s.Validate() != nil {
		t.Fatal(s)
	}
	s.Shortages &^= survival.FoodShortage
	if s.Permissions() != (survival.Permissions{Attack: true, Defense: true, Contest: true}) || s.Assign("u:3") == nil || s.Hide(other, deadline) {
		t.Fatal(s)
	}
	old := s
	if !s.Hide(source, deadline) || s.Hide(source, deadline.Add(time.Second)) || s.Deadline != deadline.Add(180*time.Second) || s.Name() != "interrupted" || s.Validate() != nil {
		t.Fatal(s)
	}
	data, err := json.Marshal(s)
	var saved survival.State
	if err != nil || json.Unmarshal(data, &saved) != nil || saved != s || !saved.Expire(s.Deadline) || saved.Scout(other) || !saved.Scout(source) || saved != old {
		t.Fatal(saved)
	}
}

func TestPhase4DInvalidCheckpoints(t *testing.T) {
	for _, s := range []survival.State{
		{}, {Shortages: 4}, {WorkerID: "a:2"}, {Found: true, WorkerID: "x:02"},
		{Found: true, WorkerID: "x:1", Shortages: survival.WaterShortage},
		{Deadline: time.Unix(10, 0), Interrupted: true},
		{Deadline: time.Unix(10, 0), Shortages: survival.WaterShortage},
	} {
		if s.Validate() == nil {
			t.Fatal(s)
		}
	}
}

func TestPhase4DLocalCharacterID(t *testing.T) {
	for _, raw := range []string{`null`, `{}`, `{"character_id":2}`, `{"character_id":"0"}`, `{"character_id":"02"}`, `{"character_id":"-1"}`, `{"character_id":"+2"}`, `{"character_id":"b:2"}`, `{"character_id":"18446744073709551616"}`, `{"character_id":"2","character_id":"2"}`, `{"character_id":"2","owner":"b"}`, `{"Character_ID":"2"}`, `{"character_id":"2"}null`} {
		if _, err := survival.ParseAssignWater([]byte(raw), "a"); err == nil {
			t.Fatal(raw)
		}
	}
	if id, err := survival.ParseAssignWater([]byte(`{"character_id":"2"}`), "a:b"); err != nil || id != "a:b:2" {
		t.Fatal(id, err)
	}
}
