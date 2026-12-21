package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"testing"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/testutil"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestEventStreamDurableCursor(t *testing.T) {
	for _, engine := range []string{"sqlite", "postgres"} {
		t.Run(engine, func(t *testing.T) {
			ctx := t.Context()
			db, writer := eventTestDatabases(t, engine)
			repository := NewEventRepository(db)
			remote := NewEventRepository(writer)
			at := timestamppb.Now()
			environments := NewEnvironmentRepository(db)
			create := func(key string) string {
				t.Helper()
				env, err := environments.Create(ctx, &v1.CreateEnvironmentRequest{Name: key, Key: key})
				if err != nil {
					t.Fatal(err)
				}
				return env.Id
			}
			environment, foreign := create("first"), create("second")
			write := func(repo *EventRepository, env string) string {
				t.Helper()
				item, err := repo.Create(ctx, &v1.Event{Type: "test event", EnvironmentId: env, Timestamp: at})
				if err != nil {
					t.Fatal(err)
				}
				return item.Id
			}
			first := write(repository, environment)
			outside := write(remote, foreign)
			next := write(remote, environment)
			restricted := WithEnvironmentAccess(ctx, []string{environment})
			filters := EventFilters{EnvironmentID: environment}
			start, err := repository.StreamPosition(restricted, filters, first)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := repository.StreamPosition(restricted, EventFilters{}, outside); !errors.Is(err, sql.ErrNoRows) {
				t.Fatalf("out-of-scope cursor was visible: %v", err)
			}
			restarted := NewEventRepository(writer)
			replay, err := restarted.StreamAfter(restricted, filters, start, 0)
			if err != nil || len(replay) != 1 || replay[0].Event.Id != next {
				t.Fatalf("cross-connection replay returned %+v, %v", replay, err)
			}
			tail, err := restarted.StreamTail(ctx)
			if err != nil || tail != replay[0].Position {
				t.Fatalf("committed position did not match tail: %d, %v", tail, err)
			}
		})
	}
}

func TestEventCursorMigrationPreservesHistory(t *testing.T) {
	for _, engine := range []string{"sqlite", "postgres"} {
		t.Run(engine, func(t *testing.T) {
			ctx := t.Context()
			var db *Database
			if engine == "postgres" {
				db = openPostgresContractDB(t, ctx)
			} else {
				var err error
				db, err = NewDatabase(ctx, testutil.DatabasePath(t))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = db.Close() })
			}
			if err := runMigrationsBefore(ctx, db, "062_event_stream_position.sql"); err != nil {
				t.Fatal(err)
			}
			repo := NewEventRepository(db)
			at := timestamppb.Now()
			for _, id := range []string{"b", "a"} {
				if _, err := repo.Create(ctx, &v1.Event{Id: id, Type: "legacy", Timestamp: at}); err != nil {
					t.Fatal(err)
				}
			}
			if err := db.RunMigrations(ctx); err != nil {
				t.Fatal(err)
			}
			head, err := repo.StreamTail(ctx)
			if err != nil || head != 2 {
				t.Fatalf("backfilled stream tail = %d, %v", head, err)
			}
			rows, err := repo.StreamAfter(ctx, EventFilters{}, 0, 0)
			if err != nil || len(rows) != 2 || rows[0].Event.Id != "a" || rows[1].Event.Id != "b" {
				t.Fatalf("unexpected backfilled stream order: %+v, %v", rows, err)
			}
		})
	}
}

func eventTestDatabases(t *testing.T, engine string) (*Database, *Database) {
	t.Helper()
	ctx := t.Context()
	open := func(ctx context.Context, dsn string) *Database {
		db, err := NewStorage(ctx, engine, dsn)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	if engine == "postgres" {
		db := postgresContractDB(t, ctx)
		var schema string
		if err := db.QueryRow(ctx, "SELECT current_schema()").Scan(&schema); err != nil {
			t.Fatal(err)
		}
		dsn, err := url.Parse(os.Getenv("ALAUDA_TEST_POSTGRES_URL"))
		if err != nil {
			t.Fatal(err)
		}
		options := dsn.Query()
		options.Set("search_path", schema)
		dsn.RawQuery = options.Encode()
		return db, open(ctx, dsn.String())
	}
	path := testutil.DatabasePath(t)
	db := open(ctx, path)
	if err := db.RunMigrations(ctx); err != nil {
		t.Fatal(err)
	}
	return db, open(ctx, path)
}

func TestHealthScheduleLookaheadAndLease(t *testing.T) {
	for _, engine := range []string{"sqlite", "postgres"} {
		t.Run(engine, func(t *testing.T) {
			db := performanceTestDB(t, engine)
			ctx := t.Context()
			repository := NewHealthRepository(db)
			instance := createTestHealthInstance(t, ctx, db)
			observed := time.Now().UTC().Add(-5 * time.Second).Truncate(time.Millisecond)
			for _, interval := range []int32{10, 15, 30, 60} {
				check, err := repository.CreateHealthCheck(ctx, &v1.CreateHealthCheckRequest{
					InstanceId: instance.Id, Name: fmt.Sprintf("check-%d", interval),
					Type: v1.HealthCheckType_HEALTH_CHECK_TYPE_HTTP, Enabled: true,
					IntervalSeconds: interval, TimeoutSeconds: 3, FailuresBeforeUnhealthy: 2, SuccessesBeforeHealthy: 2,
				})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := db.Exec(ctx, "INSERT INTO health_results(id,health_check_id,instance_id,timestamp,success) VALUES(?,?,?,?,TRUE)",
					uuid.NewString(), check.Id, instance.Id, observed.Format(time.RFC3339Nano)); err != nil {
					t.Fatal(err)
				}
				due := observed.Add(time.Duration(interval) * time.Second)
				hasCheck := func(through time.Time) (bool, time.Time) {
					t.Helper()
					items, err := repository.ListHealthCheckSchedule(ctx, through, 100)
					if err != nil {
						t.Fatal(err)
					}
					i := slices.IndexFunc(items, func(item HealthCheckTarget) bool { return item.Check.Id == check.Id })
					if i < 0 {
						return false, time.Time{}
					}
					return true, items[i].DueAt
				}
				if found, _ := hasCheck(due.Add(-time.Millisecond)); found {
					t.Fatalf("%d second check became due early", interval)
				}
				if found, when := hasCheck(due.Add(time.Millisecond)); !found || !when.Equal(due) {
					t.Fatalf("%d second check due at %v, got %v (found %t)", interval, due, when, found)
				}
				if _, ok, err := repository.ClaimHealthCheck(ctx, check, true); err != nil || ok {
					t.Fatalf("lookahead bypassed the execution lease: %t, %v", ok, err)
				}
			}
		})
	}
}

func performanceTestDB(t *testing.T, engine string) *Database {
	t.Helper()
	if engine == "postgres" {
		return postgresContractDB(t, t.Context())
	}
	db := newTestDatabase(t)
	t.Cleanup(func() { _ = db.Close() })
	return db
}
