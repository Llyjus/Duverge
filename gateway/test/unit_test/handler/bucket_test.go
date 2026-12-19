package handler

import (
	"testing"
	"time"
)

func TestRefillAndBurst(t *testing.T) {
	now := time.Now()
	b := bucket{2, now}
	if !b.allow(now, 1, 2) || !b.allow(now, 1, 2) || b.allow(now, 1, 2) {
		t.Fatal("burst")
	}
	if b.allow(now.Add(time.Millisecond*500), 1, 2) || !b.allow(now.Add(time.Second), 1, 2) {
		t.Fatal("refill")
	}
	now = now.Add(time.Hour)
	if !b.allow(now, 1, 2) || !b.allow(now, 1, 2) || b.allow(now, 1, 2) {
		t.Fatal("cap")
	}
}
