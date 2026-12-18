// Package maptheme selects the public theme independently of terrain generation.
package maptheme

import "math/rand/v2"

type ID string

const (
	GlacialReverie  ID = "Glacial Reverie"
	HansDesert      ID = "Hans Desert"
	RaucousJungle   ID = "Raucous Jungle"
	PaddyWaterlands ID = "Paddy Waterlands"
	FrontierIsle    ID = "Frontier Isle"
)

func All() [5]ID {
	return [...]ID{GlacialReverie, HansDesert, RaucousJungle, PaddyWaterlands, FrontierIsle}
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
	}
	return ""
}

// AllowsHero is the theme restriction hook. All current themes allow any hero.
func (id ID) AllowsHero(heroID string) bool { return id.Chinese() != "" && heroID != "" }
