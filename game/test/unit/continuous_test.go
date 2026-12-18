package instance_test

import (
	"encoding/json"
	"game/internal/production"
	"testing"
	"time"
)

func TestContinuousLatch(t *testing.T) {
	start := time.Now().UTC()
	c := production.Cycle{Start: start}
	c.Begin(1, start)
	c.Begin(2, start.Add(time.Nanosecond))
	old := c
	c.Interrupt(1)
	c.Begin(1, start)
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	var saved production.Cycle
	if err = json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	saved.Begin(1, start)
	if saved.Sites[1] || saved.Sites[2] || !old.Sites[1] {
		t.Fatal(saved, old)
	}
}
