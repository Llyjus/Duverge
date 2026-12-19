// Package maptheme selects the public theme independently of terrain generation.
package maptheme

import "math/rand/v2"

type ID string

const (
	GlacialReverie      ID = "Glacial Reverie"
	HansDesert          ID = "Hans Desert"
	RaucousJungle       ID = "Raucous Jungle"
	PaddyWaterlands     ID = "Paddy Waterlands"
	FrontierIsle        ID = "Frontier Isle"
	EmberfallRange      ID = "Emberfall Range"
	StarfallAbyss       ID = "Starfall Abyss"
	TwilightCourt       ID = "Twilight Court"
	HollowLabyrinth     ID = "Hollow Labyrinth"
	CelestialReach      ID = "Celestial Reach"
	EverstillNecropolis ID = "Everstill Necropolis"
	PrismaticGrove      ID = "Prismatic Grove"
)

func All() [12]ID {
	return [...]ID{GlacialReverie, HansDesert, RaucousJungle, PaddyWaterlands, FrontierIsle,
		EmberfallRange, StarfallAbyss, TwilightCourt, HollowLabyrinth, CelestialReach, EverstillNecropolis, PrismaticGrove,
	}
}
func Pick(seed int64) ID {
	ids := All()
	return ids[rand.New(rand.NewPCG(uint64(seed), 1)).IntN(len(ids))]
}
func (id ID) Chinese() string {
	switch id {
	case GlacialReverie:
		return "冰河旅梦"
	case HansDesert:
		return "汉斯沙漠"
	case RaucousJungle:
		return "喧闹丛林"
	case PaddyWaterlands:
		return "稻中水乡"
	case FrontierIsle:
		return "极境孤岛"
	case EmberfallRange:
		return "烬火山脉"
	case StarfallAbyss:
		return "沉星海渊"
	case TwilightCourt:
		return "暮光王庭"
	case HollowLabyrinth:
		return "幽邃迷窟"
	case CelestialReach:
		return "云上天境"
	case EverstillNecropolis:
		return "永寂陵园"
	case PrismaticGrove:
		return "幻彩菌林"
	}
	return ""
}

// AllowsHero is the theme restriction hook. All current themes allow any hero.
func (id ID) AllowsHero(heroID string) bool { return id.Chinese() != "" && heroID != "" }
