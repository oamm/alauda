package storage

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
)

func TestPrimaryInstanceMigrationPreservesRegistrations(t *testing.T) {
	for _, engine := range []string{"sqlite", "postgres"} {
		t.Run(engine, func(t *testing.T) {
			ctx := t.Context()
			var db *Database
			if engine == "postgres" {
				db = openPostgresContractDB(t, ctx)
			} else {
				var err error
				db, err = NewDatabase(ctx, filepath.Join(t.TempDir(), "registry.db"))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { db.Close() })
			}
			if err := runMigrationsBefore(ctx, db, "060_primary_instances.sql"); err != nil {
				t.Fatal(err)
			}
			fixture := []string{
				`INSERT INTO environments(id,key,name,created_at,updated_at)
					VALUES('fixture-env','fixture','Fixture','2026-01-01','2026-01-01')`,
				`INSERT INTO services(id,name,display_name,tags,metadata,created_at,updated_at)
					VALUES('fixture-service','fixture','Fixture','{}','{}','2026-01-01','2026-01-01')`,
				`INSERT INTO service_deployments(id,service_id,environment_id,created_at,updated_at)
					VALUES('fixture-deployment','fixture-service','fixture-env','2026-01-01','2026-01-01')`,
				`INSERT INTO service_instances(id,deployment_id,name,address,created_at,updated_at)
					VALUES('fixture-instance','fixture-deployment','default','fixture.example','2026-01-01','2026-01-01')`,
				`INSERT INTO instance_environments(instance_id,environment_id) VALUES('fixture-instance','fixture-env')`,
			}
			for _, query := range fixture {
				if _, err := db.Exec(ctx, query); err != nil {
					t.Fatal(err)
				}
			}
			if err := runMigrationsBefore(ctx, db, primaryInstanceBackfillMigration); err != nil {
				t.Fatal(err)
			}
			instance, err := NewInstanceRepository(db).Get(ctx, "fixture-instance")
			if err != nil || instance.GetName() != "default" || len(instance.GetPrimaryEnvironmentIds()) != 0 ||
				!slices.Equal(instance.GetEnvironmentIds(), []string{"fixture-env"}) {
				t.Fatalf("migration changed the existing registration: %v (%v)", instance, err)
			}
		})
	}
}

func runPrimaryInstanceContract(t *testing.T, ctx context.Context, db *Database) {
	t.Helper()
	service, err := NewServiceRepository(db).Create(ctx, &v1.CreateServiceRequest{Name: "primary-fixture"})
	if err != nil {
		t.Fatal(err)
	}
	environment := func(name string) string {
		t.Helper()
		item, err := NewEnvironmentRepository(db).Create(ctx, &v1.CreateEnvironmentRequest{Key: name, Name: name})
		if err != nil {
			t.Fatal(err)
		}
		return item.Id
	}
	stage, prod := environment("primary-stage"), environment("primary-prod")
	repo := NewInstanceRepository(db)
	create := func(name string, ids ...string) string {
		t.Helper()
		instance, err := repo.Create(ctx, &v1.CreateInstanceRequest{
			ServiceId: service.Id, EnvironmentIds: ids, Name: name, Address: "example.test", Enabled: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(instance.PrimaryEnvironmentIds) != 0 {
			t.Fatal("creation inferred a primary from the name")
		}
		return instance.Id
	}
	shared := create("shared", stage, prod)
	other := create("default", stage)
	promote := func(ctx context.Context, id, environment string) error {
		_, err := repo.Update(ctx, &v1.UpdateInstanceRequest{Id: id, Primary: &v1.InstancePrimary{EnvironmentId: environment, Enabled: true}})
		return err
	}
	if err := promote(ctx, shared, prod); err != nil {
		t.Fatal(err)
	}
	if err := promote(WithEnvironmentAccess(ctx, []string{stage}), shared, stage); !errors.Is(err, ErrAdminPermission) {
		t.Fatalf("scoped mutation of shared instance = %v", err)
	}
	writes := make(chan error, 8)
	for i := range cap(writes) {
		go func() { writes <- promote(ctx, []string{shared, other}[i%2], stage) }()
	}
	for range cap(writes) {
		if err := <-writes; err != nil {
			t.Fatal(err)
		}
	}
	rows, _, err := repo.ListScoped(ctx, "", stage, 50, "")
	if err != nil {
		t.Fatal(err)
	}
	var primaries []string
	for _, instance := range rows {
		if instance.ServiceId != service.Id {
			continue
		}
		if instance.Address != "example.test" || !instance.Enabled {
			t.Fatalf("primary-only update changed registration: %v", instance)
		}
		if slices.Contains(instance.PrimaryEnvironmentIds, stage) {
			primaries = append(primaries, instance.Id)
		}
	}
	if len(primaries) != 1 {
		t.Fatalf("concurrent writes left %d primaries", len(primaries))
	}
	got, err := repo.Get(WithEnvironmentAccess(ctx, []string{prod}), shared)
	if err != nil || !slices.Equal(got.GetPrimaryEnvironmentIds(), []string{prod}) {
		t.Fatalf("other assignment changed or scope leaked: %v %v", got, err)
	}
	runAllEnvironmentPrimaryContract(t, ctx, db, service.Id, stage, prod, shared, other)
}

func runAllEnvironmentPrimaryContract(t *testing.T, ctx context.Context, db *Database, service, stage, prod, shared, stagePeer string) {
	t.Helper()
	repo := NewInstanceRepository(db)
	qa, err := NewEnvironmentRepository(db).Create(ctx, &v1.CreateEnvironmentRequest{Key: "primary-qa", Name: "QA"})
	if err != nil {
		t.Fatal(err)
	}
	peer, err := repo.Create(ctx, &v1.CreateInstanceRequest{
		ServiceId: service, EnvironmentIds: []string{stage, prod, qa.Id}, Name: "peer", Address: "peer.example", Enabled: true,
		Primary: &v1.InstancePrimary{AllEnvironments: true, Enabled: true},
	})
	if err != nil || len(peer.GetPrimaryEnvironmentIds()) != 3 {
		t.Fatalf("multi-environment create: %v (%v)", peer, err)
	}
	update := func(req *v1.UpdateInstanceRequest) {
		t.Helper()
		if _, err := repo.Update(ctx, req); err != nil {
			t.Fatal(err)
		}
	}
	read := func(id string) *v1.ServiceInstance {
		t.Helper()
		got, err := repo.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	update(&v1.UpdateInstanceRequest{Id: shared, Primary: &v1.InstancePrimary{EnvironmentId: prod, Enabled: true}})
	newName := "renamed-shared"
	update(&v1.UpdateInstanceRequest{Id: shared, Name: &newName})
	if got := read(shared); !slices.Equal(got.PrimaryEnvironmentIds, []string{prod}) ||
		got.Name != newName || got.Id != shared || got.Address != "example.test" || !got.Enabled {
		t.Fatalf("rename changed identity, mixed assignments, or settings: %v", got)
	}
	collision := read(stagePeer).Name
	if _, err := repo.Update(ctx, &v1.UpdateInstanceRequest{
		Id: shared, Name: &collision, Primary: &v1.InstancePrimary{AllEnvironments: true, Enabled: true},
	}); !errors.Is(err, ErrAdminConflict) {
		t.Fatalf("rename collision in a membership = %v", err)
	}
	if _, err := repo.Update(ctx, &v1.UpdateInstanceRequest{
		Id: shared, Environments: &v1.InstanceEnvironments{EnvironmentIds: []string{prod, qa.Id}},
		Primary: &v1.InstancePrimary{AllEnvironments: true, EnvironmentId: prod, Enabled: true},
	}); !errors.Is(err, ErrAdminInvalid) {
		t.Fatalf("invalid primary after membership changes = %v", err)
	}
	if got := read(shared); got.Name != newName || len(got.EnvironmentIds) != 2 ||
		!slices.Contains(got.EnvironmentIds, stage) || !slices.Equal(got.PrimaryEnvironmentIds, []string{prod}) {
		t.Fatalf("rejected update changed name, membership, or primary: %v", got)
	}
	if _, err := repo.Update(WithEnvironmentAccess(ctx, []string{prod}), &v1.UpdateInstanceRequest{
		Id: shared, Primary: &v1.InstancePrimary{AllEnvironments: true, Enabled: true},
	}); !errors.Is(err, ErrAdminPermission) {
		t.Fatalf("partial-scope primary mutation = %v", err)
	}
	writes := make(chan error, 8)
	for i := range cap(writes) {
		go func() {
			_, err := repo.Update(ctx, &v1.UpdateInstanceRequest{
				Id: []string{shared, peer.Id}[i%2], Primary: &v1.InstancePrimary{AllEnvironments: true, Enabled: true},
			})
			writes <- err
		}()
	}
	for range cap(writes) {
		if err := <-writes; err != nil {
			t.Fatal(err)
		}
	}
	gotShared, gotPeer := read(shared), read(peer.Id)
	if !slices.Contains(gotPeer.PrimaryEnvironmentIds, qa.Id) ||
		!(len(gotShared.PrimaryEnvironmentIds) == 2 && len(gotPeer.PrimaryEnvironmentIds) == 1 ||
			len(gotShared.PrimaryEnvironmentIds) == 0 && len(gotPeer.PrimaryEnvironmentIds) == 3) {
		t.Fatalf("concurrent assignments split the shared scope: shared=%v peer=%v", gotShared.PrimaryEnvironmentIds, gotPeer.PrimaryEnvironmentIds)
	}
	update(&v1.UpdateInstanceRequest{Id: peer.Id, Primary: &v1.InstancePrimary{EnvironmentId: prod, Enabled: true}})
	update(&v1.UpdateInstanceRequest{
		Id: shared, Environments: &v1.InstanceEnvironments{EnvironmentIds: []string{stage, qa.Id}},
		Primary: &v1.InstancePrimary{AllEnvironments: true, Enabled: true}, Name: &newName,
	})
	if got := read(shared); len(got.PrimaryEnvironmentIds) != 2 ||
		!slices.Contains(got.PrimaryEnvironmentIds, stage) || !slices.Contains(got.PrimaryEnvironmentIds, qa.Id) {
		t.Fatalf("assignment did not apply to final memberships: %v", got)
	}
	update(&v1.UpdateInstanceRequest{Id: shared, Primary: &v1.InstancePrimary{AllEnvironments: true}})
	if len(read(shared).PrimaryEnvironmentIds) != 0 || !slices.Equal(read(peer.Id).PrimaryEnvironmentIds, []string{prod}) {
		t.Fatal("clear altered another instance's primary assignment")
	}
	runInstanceEndpointTransactionContract(t, ctx, db, shared, peer.Id)

}

func runInstanceEndpointTransactionContract(t *testing.T, ctx context.Context, db *Database, instanceID, otherID string) {
	t.Helper()
	instances, endpoints := NewInstanceRepository(db), NewEndpointRepository(db)
	create := func(name string) *v1.InstanceEndpointChange {
		return &v1.InstanceEndpointChange{Change: &v1.InstanceEndpointChange_Create{
			Create: &v1.CreateEndpointRequest{Name: name, Kind: v1.EndpointKind_ENDPOINT_KIND_TCP, Port: 443, Enabled: true},
		}}
	}
	other, err := endpoints.Create(ctx, &v1.CreateEndpointRequest{
		InstanceId: otherID, Name: "outside", Kind: v1.EndpointKind_ENDPOINT_KIND_TCP, Port: 443,
	})
	if err != nil {
		t.Fatal(err)
	}
	foreign := &v1.InstanceEndpointChange{Change: &v1.InstanceEndpointChange_Remove{Remove: &v1.DeleteEndpointRequest{Id: other.Id}}}
	_, err = instances.Update(ctx, &v1.UpdateInstanceRequest{Id: instanceID, EndpointChanges: []*v1.InstanceEndpointChange{create("rolled-back"), foreign}})
	if !errors.Is(err, ErrAdminInvalid) {
		t.Fatalf("cross-instance endpoint change = %v", err)
	}
	if current, _, err := endpoints.List(ctx, instanceID, 50, ""); err != nil || len(current) != 0 {
		t.Fatalf("failed save persisted an endpoint: %v (%v)", current, err)
	}
	if _, err := endpoints.Get(ctx, other.Id); err != nil {
		t.Fatalf("rejected save affected outside endpoint: %v", err)
	}
	if _, err := instances.Update(ctx, &v1.UpdateInstanceRequest{Id: instanceID, EndpointChanges: []*v1.InstanceEndpointChange{create("committed")}}); err != nil {
		t.Fatal(err)
	}
	if current, _, err := endpoints.List(ctx, instanceID, 50, ""); err != nil || len(current) != 1 || current[0].GetName() != "committed" {
		t.Fatalf("valid endpoint change did not commit: %v (%v)", current, err)
	}
}
