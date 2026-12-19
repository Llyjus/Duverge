package event

import (
	"strings"
	"unicode/utf8"
)

// Hidden discoveries are not ordinary wallet resources. ID identifies the
// candidate item, not an instruction to grant it.
type DiscoveryKind string

const (
	HiddenDeposit  DiscoveryKind = "deposit"
	HiddenMaterial DiscoveryKind = "material"
	HiddenCatalyst DiscoveryKind = "catalyst"
)

type HiddenResource struct {
	Kind DiscoveryKind
	ID   string
}

// DiscoveryProvider describes a future exploration rule. It must not write
// inventory, modify fog or publish a discovery.
type DiscoveryProvider interface {
	Discover(Context) (HiddenResource, bool)
}

func PreviewDiscovery(p DiscoveryProvider, c Context) (HiddenResource, bool) {
	if p == nil || c.Trigger != Exploration || c.User == "" || c.At.IsZero() || c.Position.X < 0 || c.Position.Y < 0 {
		return HiddenResource{}, false
	}
	item, ok := p.Discover(c)
	if !ok || item.ID == "" || len(item.ID) > 128 || strings.TrimSpace(item.ID) != item.ID || !utf8.ValidString(item.ID) {
		return HiddenResource{}, false
	}
	switch item.Kind {
	case HiddenDeposit, HiddenMaterial, HiddenCatalyst:
		return item, true
	default:
		return HiddenResource{}, false
	}
}
