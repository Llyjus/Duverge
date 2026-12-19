package settlement

import (
	"game/internal/character"
	"game/internal/economy"
)

func Damage(attack, defense character.Points, hp int) int {
	if hp <= 0 || attack <= defense {
		return 0
	}
	// The positive difference can exceed MaxInt64 when defense is negative.
	diff := uint64(attack) - uint64(defense)
	return int(min(diff/uint64(character.One), uint64(hp)))
}

func Loot(stock economy.Inventory, damage int, destroyed bool) economy.Inventory {
	if destroyed {
		return stock
	}
	var loot economy.Inventory
	tenths := int64(min(max(damage, 0), 5))
	for id := economy.Food; id <= economy.CrystalOre; id++ {
		v := stock[id-1]
		// Split before multiplying to keep the product within int64.
		loot[id-1] = v/10*tenths + v%10*tenths/10
	}
	return loot
}
