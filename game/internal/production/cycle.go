package production

import (
	"maps"
	"time"
)

// A false entry is a latched interruption, even at the opening instant.
// Cycle values share immutable maps until a site is edited.
type Cycle struct {
	Start time.Time
	Sites map[int]bool
}

func (c *Cycle) Begin(n int, at time.Time) {
	if !at.Equal(c.Start) || c.Start.IsZero() {
		return
	}
	if _, seen := c.Sites[n]; seen {
		return
	}
	c.Sites = maps.Clone(c.Sites)
	if c.Sites == nil {
		c.Sites = map[int]bool{}
	}
	c.Sites[n] = true
}
func (c *Cycle) Interrupt(n int) {
	if active, seen := c.Sites[n]; seen && !active {
		return
	}
	c.Sites = maps.Clone(c.Sites)
	if c.Sites == nil {
		c.Sites = map[int]bool{}
	}
	c.Sites[n] = false
}
