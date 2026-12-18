//go:build unix

package instance

import (
	"fmt"
	"game/internal/character"
	"os"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func cpuTime() time.Duration {
	var r syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &r) != nil {
		return 0
	}
	return time.Duration(r.Utime.Nano() + r.Stime.Nano())
}

// Opt in to real-time load tests. Fixtures use in-memory matches with a
// discard sink, excluding network, Redis and the periodic manager loop.
func TestPhase5CLoad(t *testing.T) {
	if os.Getenv("DUVERGE_LOAD") != "1" {
		t.Skip("set DUVERGE_LOAD=1")
	}
	for _, size := range [][2]int{{32, 3}, {100, 3}, {500, 3}, {4, 100}, {4, 500}} {
		count, pop := size[0], size[1]
		t.Run(fmt.Sprintf("%dx4-pop%d", count, pop), func(t *testing.T) {
			const rounds = 20
			users := []string{"a", "b", "c", "d"}
			type client struct {
				i              *GameInstance
				u              string
				assign, recall []byte
			}
			var clients []client
			var sent atomic.Int64
			var tasks int
			for range count {
				i := eventMatch(t, users...)
				defer i.Stop()
				for _, u := range users {
					s := i.gameplay[u]
					for n := pop - 3; n > 0; n -= 100 {
						scoutOK(t, s.AddBatch(character.Production, 1, min(n, 100)))
					}
					i.gameplay[u] = s
					p := farm5(t, i, u)
					clients = append(clients, client{i, u, sitePayload(i, u, p, "2"), sitePayload(i, u, p, "")})
				}
				tasks += len(i.tasks.Snapshot())
				for _, u := range users {
					i.EnableViews(u, "g", func(d Delivery) {
						if d.Topic == "productionUpdate" {
							sent.Add(1)
						}
					})
				}
			}
			lat := make([]time.Duration, len(clients)*rounds)
			var startMem, endMem runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&startMem)
			cpu := cpuTime()
			start := time.Now()
			var wg sync.WaitGroup
			for j, c := range clients {
				wg.Go(func() {
					for n := range rounds {
						kind, b := "assignProduction", c.assign
						if n%2 == 1 {
							kind, b = "recallProduction", c.recall
						}
						at := time.Now()
						_, e := c.i.ProductionAction("g", c.u, uint64(n+1), kind, b)
						lat[j*rounds+n] = time.Since(at)
						if e != nil {
							t.Error(e)
							return
						}
					}
				})
			}
			wg.Wait()
			elapsed, used := time.Since(start), cpuTime()-cpu
			runtime.ReadMemStats(&endMem)
			slices.Sort(lat)
			t.Logf("ops=%d elapsed=%v ops/s=%.0f p95=%v p99=%v cpu=%v heapMiB=%.1f alloc/op=%d goroutines=%d initialTasks=%d productionFrames=%d", len(lat), elapsed, float64(len(lat))/elapsed.Seconds(), lat[len(lat)*95/100], lat[len(lat)*99/100], used, float64(endMem.HeapAlloc)/(1<<20), (endMem.TotalAlloc-startMem.TotalAlloc)/uint64(len(lat)), runtime.NumGoroutine(), tasks, sent.Load())
			start = time.Now()
			for _, c := range clients {
				_, err := c.i.Reconnect("g", c.u)
				scoutOK(t, err)
				c.i.EnableViews(c.u, "g", func(Delivery) {})
			}
			t.Logf("reconnect requests=%d elapsed=%v", len(clients), time.Since(start))
		})
	}
}
