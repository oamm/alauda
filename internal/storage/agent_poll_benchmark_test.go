package storage

import (
	"fmt"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/google/uuid"
)

// BenchmarkAgentPollingBurst measures the persisted poll gate with an isolated
// SQLite database. It excludes TLS, snapshot construction and actual execution.
func BenchmarkAgentPollingBurst(b *testing.B) {
	for _, size := range []int{100, 1000, 2000} {
		b.Run(fmt.Sprintf("%d_agents", size), func(b *testing.B) {
			ctx := b.Context()
			db, err := NewDatabase(ctx, filepath.Join(b.TempDir(), "poll.db"))
			if err != nil {
				b.Fatal(err)
			}
			defer db.Close()
			if err := db.RunMigrations(ctx); err != nil {
				b.Fatal(err)
			}
			environment, err := NewEnvironmentRepository(db).Create(ctx, &v1.CreateEnvironmentRequest{Key: "benchmark", Name: "Benchmark"})
			if err != nil {
				b.Fatal(err)
			}
			type identity struct{ id, access string }
			agents := make([]identity, size)
			for i := range agents {
				a := identity{uuid.NewString(), uuid.NewString()}
				if _, err := db.Exec(ctx, `INSERT INTO monitoring_agents(id,name,environment_id,enrollment_expires,access_hash)
					VALUES (?,?,?,0,?)`, a.id, "Fixture Agent", environment.Id, a.access); err != nil {
					b.Fatal(err)
				}
				agents[i] = a
			}
			latencies := make([]time.Duration, size)
			var measured time.Duration
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				b.StopTimer()
				if _, err := db.Exec(ctx, "UPDATE monitoring_agents SET next_request_poll_ms=0"); err != nil {
					b.Fatal(err)
				}
				b.StartTimer()
				begin := time.Now()
				var workers sync.WaitGroup
				for worker := range 16 {
					workers.Go(func() {
						for i := worker; i < len(agents); i += 16 {
							started := time.Now()
							if err := db.AcquireAgentPoll(ctx, agents[i].id, agents[i].access, false); err != nil {
								b.Error(err)
							}
							latencies[i] = time.Since(started)
						}
					})
				}
				workers.Wait()
				measured += time.Since(begin)
			}
			b.StopTimer()
			slices.Sort(latencies)
			b.ReportMetric(float64(b.N*size)/measured.Seconds(), "polls/s")
			b.ReportMetric(float64(latencies[(size*95+99)/100-1])/float64(time.Millisecond), "p95_ms")
		})
	}
}
