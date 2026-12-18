package scheduler

import "sort"

type OwnerType string

const (
	Global    OwnerType = "global"
	Player    OwnerType = "player"
	Character OwnerType = "character"
	Tile      OwnerType = "tile"
	Battle    OwnerType = "battle"
	Trade     OwnerType = "trade"
)

type owner struct {
	kind OwnerType
	id   string
}

func (t Task) owner() owner { return owner{t.OwnerType, t.OwnerID} }
func (o owner) valid() bool {
	switch o.kind {
	case Global:
		return o.id == "" || valid(o.id)
	case Player, Character, Tile, Battle, Trade:
		return valid(o.id)
	}
	return false
}

func (s *Scheduler) GetTasksByOwner(kind OwnerType, id string) []Task {
	tasks := []Task{}
	for _, e := range s.owners[owner{kind, id}] {
		tasks = append(tasks, e.Task.copy())
	}
	sort.Slice(tasks, func(i, j int) bool { return tasks[i].ID < tasks[j].ID })
	return tasks
}
func (s *Scheduler) CancelByOwner(kind OwnerType, id string) int {
	items := s.owners[owner{kind, id}]
	n := len(items)
	for key := range items {
		s.Cancel(key)
	}
	return n
}
