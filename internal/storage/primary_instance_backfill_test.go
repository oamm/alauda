package storage

import (
	"path/filepath"
	"slices"
	"testing"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
)

const primaryInstanceBackfillMigration = "061_backfill_primary_instances.sql"

func TestPrimaryInstanceBackfillMigration(t *testing.T) {
	for _, engine := range []string{"sqlite", "postgres"} {
		t.Run(engine, func(t *testing.T) {
			ctx := t.Context()
			var db *Database
			if engine == "postgres" {
				db = openPostgresContractDB(t, ctx)
			} else {
				var err error
				db, err = NewDatabase(ctx, filepath.Join(t.TempDir(), "backfill.db"))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { db.Close() })
			}
			if err := runMigrationsBefore(ctx, db, primaryInstanceBackfillMigration); err != nil {
				t.Fatal(err)
			}

			environments := NewEnvironmentRepository(db)
			environmentIDs := make(map[string]string)
			for _, key := range []string{"stage", "prod"} {
				environment, err := environments.Create(ctx, &v1.CreateEnvironmentRequest{Key: key, Name: key})
				if err != nil {
					t.Fatal(err)
				}
				environmentIDs[key] = environment.Id
			}
			services, instances := NewServiceRepository(db), NewInstanceRepository(db)
			serviceIDs := make(map[string]string)
			create := func(service, name string, keys []string, enabled bool) string {
				t.Helper()
				if serviceIDs[service] == "" {
					item, err := services.Create(ctx, &v1.CreateServiceRequest{Name: service})
					if err != nil {
						t.Fatal(err)
					}
					serviceIDs[service] = item.Id
				}
				var memberships []string
				for _, key := range keys {
					memberships = append(memberships, environmentIDs[key])
				}
				instance, err := instances.Create(ctx, &v1.CreateInstanceRequest{
					ServiceId: serviceIDs[service], EnvironmentIds: memberships,
					Name: name, Address: "fixture.example", Enabled: enabled,
				})
				if err != nil {
					t.Fatal(err)
				}
				if len(instance.GetPrimaryEnvironmentIds()) != 0 {
					t.Fatalf("creation assigned a primary for %s/%s", service, name)
				}
				return instance.Id
			}
			setPrimary := func(id, environment string, enabled bool) {
				t.Helper()
				if _, err := instances.Update(ctx, &v1.UpdateInstanceRequest{
					Id: id, Primary: &v1.InstancePrimary{EnvironmentId: environmentIDs[environment], Enabled: enabled},
				}); err != nil {
					t.Fatal(err)
				}
			}
			assertPrimary := func(label, id string, keys ...string) {
				t.Helper()
				got, err := primaryEnvironmentIDs(ctx, db.Query, id)
				var want []string
				for _, key := range keys {
					want = append(want, environmentIDs[key])
				}
				slices.Sort(want)
				if err != nil || !slices.Equal(got, want) {
					t.Errorf("%s: assignments = %v, want %v (%v)", label, got, want, err)
				}
			}

			stage, both := []string{"stage"}, []string{"stage", "prod"}
			fixtures := []struct {
				service, name string
				environments  []string
				disabled      bool
				deregistered  bool
				priorPrimary  bool
				expected      []string
				id            string
			}{
				{service: "single", name: "custom", environments: stage, expected: stage},
				{service: "multiple", name: "first", environments: stage},
				{service: "multiple", name: "default", environments: stage},
				{service: "shared", name: "single-shared", environments: both, expected: both},
				{service: "mixed", name: "shared", environments: both, expected: stage},
				{service: "mixed", name: "prod-only", environments: []string{"prod"}},
				{service: "existing", name: "explicit", environments: stage, priorPrimary: true, expected: stage},
				{service: "existing", name: "peer", environments: stage},
				{service: "disabled", name: "solo-disabled", environments: stage, disabled: true},
				{service: "enabled-and-disabled", name: "enabled", environments: stage},
				{service: "enabled-and-disabled", name: "disabled", environments: stage, disabled: true},
				{service: "deregistered", name: "gone", environments: stage, deregistered: true},
				{service: "deregistered-peer", name: "gone", environments: stage, deregistered: true},
				{service: "deregistered-peer", name: "remaining", environments: stage, expected: stage},
				{service: "disabled-primary", name: "explicit-disabled", environments: stage, disabled: true, priorPrimary: true, expected: stage},
				{service: "deregistered-primary", name: "explicit-gone", environments: stage, deregistered: true, priorPrimary: true, expected: stage},
				{service: "deregistered-primary", name: "remaining", environments: stage},
			}
			for index := range fixtures {
				item := &fixtures[index]
				item.id = create(item.service, item.name, item.environments, !item.disabled)
				if item.priorPrimary {
					setPrimary(item.id, "stage", true)
				}
				if item.deregistered {
					if err := instances.Delete(ctx, item.id); err != nil {
						t.Fatal(err)
					}
				}
			}
			verify := func() {
				t.Helper()
				for _, item := range fixtures {
					assertPrimary(item.service+"/"+item.name, item.id, item.expected...)
				}
			}

			if err := db.RunMigrations(ctx); err != nil {
				t.Fatal(err)
			}
			verify()

			// Replay the statement against the same registrations, independently of the migration journal.
			stmt, err := migrations.ReadFile("migrations/" + primaryInstanceBackfillMigration)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(ctx, string(stmt)); err != nil {
				t.Fatal(err)
			}
			verify()

			// The index must still reject a second assignment to the same service and environment.
			slot := environmentIDs["stage"]
			var primary, peer string
			for _, item := range fixtures {
				if item.service != "existing" {
					continue
				}
				if item.priorPrimary {
					primary = item.id
				} else {
					peer = item.id
				}
			}
			if _, err := db.Exec(ctx, `
				UPDATE instance_environments
				SET primary_deployment_id = (
					SELECT primary_deployment_id FROM instance_environments
					WHERE instance_id = ? AND environment_id = ?
				)
				WHERE instance_id = ? AND environment_id = ?
			`, primary, slot, peer, slot); err == nil {
				t.Fatal("the database accepted a conflicting primary assignment")
			}
			verify()

			fresh := create("after-migration", "fresh", stage, true)
			original := fixtures[0].id
			setPrimary(original, "stage", false)
			if err := db.RunMigrations(ctx); err != nil {
				t.Fatal(err)
			}
			assertPrimary("new singleton after migration", fresh)
			assertPrimary("explicitly cleared singleton after restart", original)
		})
	}
}
