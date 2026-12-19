package instance_test

import (
	"game/internal/maptheme"
	"testing"
)

func TestMapThemeNames(t *testing.T) {
	want := map[maptheme.ID]string{
		"Glacial Reverie":      "冰河旅梦",
		"Hans Desert":          "汉斯沙漠",
		"Raucous Jungle":       "喧闹丛林",
		"Paddy Waterlands":     "稻中水乡",
		"Frontier Isle":        "极境孤岛",
		"Emberfall Range":      "烬火山脉",
		"Starfall Abyss":       "沉星海渊",
		"Twilight Court":       "暮光王庭",
		"Hollow Labyrinth":     "幽邃迷窟",
		"Celestial Reach":      "云上天境",
		"Everstill Necropolis": "永寂陵园",
		"Prismatic Grove":      "幻彩菌林",
	}
	for _, id := range maptheme.All() {
		if want[id] == "" || id.Chinese() != want[id] {
			t.Fatalf("unexpected or duplicate theme %q (%q)", id, id.Chinese())
		}
		delete(want, id)
	}
	if len(want) != 0 {
		t.Fatalf("missing themes: %v", want)
	}
}
