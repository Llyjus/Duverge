package instance_test

import (
	"game/internal/diplomacy"
	"testing"
)

type onlyBounty struct{}

func (onlyBounty) AllowUncontactedTrade(a, b string) bool { return a == "a" && b == "b" }
func TestTradeExceptionIsDirectional(t *testing.T) {
	var c diplomacy.Contacts
	if c.AllowsTrade("a", "b", nil) || !c.AllowsTrade("a", "b", onlyBounty{}) || c.AllowsTrade("b", "a", onlyBounty{}) || c.AllowsTrade("a", "a", onlyBounty{}) {
		t.Fatal("permission mismatch")
	}
	if _, ok := c.Find("a", "b"); ok {
		t.Fatal("exception linked players")
	}
}
