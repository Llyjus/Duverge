package scheduler

import "sort"

type Snapshot []Task

func (s *Scheduler) Snapshot() Snapshot {
	tasks := make(Snapshot, 0, len(s.byID))
	for _, e := range s.byID {
		tasks = append(tasks, e.Task.copy())
	}
	sort.Slice(tasks, func(i, j int) bool { return tasks[i].ID < tasks[j].ID })
	return tasks
}
func Restore(tasks Snapshot) (*Scheduler, error) {
	s := New()
	for _, t := range tasks {
		t.Due = t.Due.UTC()
		if err := s.insert(t); err != nil {
			return nil, err
		}
	}
	return s, nil
}
