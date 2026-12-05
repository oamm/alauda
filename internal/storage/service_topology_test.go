package storage

import (
	"context"
	"slices"
	"testing"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/discovery"
)

func runTopologyStorageContract(t *testing.T, ctx context.Context, db *Database) {
	t.Helper()
	envRepo, repo := NewEnvironmentRepository(db), NewServiceRepository(db)
	env := func(key string) *v1.Environment {
		env, err := envRepo.Create(ctx, &v1.CreateEnvironmentRequest{Key: key, Name: key})
		if err != nil {
			t.Fatal(err)
		}
		return env
	}
	stage, prod := env("topology-stage"), env("topology-prod")
	svc := func(name string, envs ...*v1.Environment) *v1.Service {
		service, err := repo.Create(ctx, &v1.CreateServiceRequest{Name: name, DisplayName: name})
		if err != nil {
			t.Fatal(err)
		}
		for _, environment := range envs {
			if _, err := NewDeploymentRepository(db).Create(ctx, &v1.CreateDeploymentRequest{ServiceId: service.Id, EnvironmentId: environment.Id}); err != nil {
				t.Fatal(err)
			}
		}
		return service
	}
	root, left, right, alternate := svc("topology-root", stage, prod), svc("topology-left", stage), svc("topology-right", stage), svc("topology-alt", stage)
	shared, leaf, hidden := svc("topology-shared", stage), svc("topology-leaf", stage), svc("topology-hidden", prod)
	now := time.Now().UTC().Truncate(time.Microsecond)
	var sequence int64
	observation := func(name, namespace string, target *v1.Service, environment *v1.Environment, at time.Time, count int64) {
		sequence++
		activity := discovery.Activity{Count: count, First: at.Add(-time.Hour), Last: at}
		if err := db.ApplyDiscoveryBatch(ctx, discovery.Batch{Writer: "topology-contract", Sequence: sequence, ConsumerLimits: discovery.DefaultConsumerOptions(),
			Updates: []discovery.Update{{Key: discovery.Key{ServiceID: target.Id, EnvironmentID: environment.Id}, Activity: activity,
				Consumers: []discovery.ConsumerActivity{{Consumer: discovery.Consumer{Name: name, Namespace: namespace}, Activity: activity}}}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	observation(left.Name, stage.Key, root, stage, now, 3)
	observation(root.Name, "", right, stage, now, 4)
	observation(root.Name, stage.Key, right, stage, now.Add(-48*time.Hour), 5)
	observation(root.Name, "", alternate, stage, now, 1)
	observation(right.Name, "", root, stage, now, 1)
	observation(right.Name, "", shared, stage, now, 1)
	observation(alternate.Name, "", shared, stage, now, 1)
	observation(shared.Name, "", leaf, stage, now, 1)
	observation(root.Name, "", root, stage, now, 1)
	observation("topology-external", "", root, stage, now, 1)
	observation("topology-external", "", root, prod, now, 1)
	observation(hidden.Name, prod.Key, shared, stage, now, 1)
	observation("external-private-namespace", prod.Key, shared, stage, now, 1)

	get := func(ctx context.Context, q TopologyQuery) ServiceTopology {
		t.Helper()
		graph, err := repo.ServiceTopology(ctx, root, q)
		if err != nil {
			t.Fatal(err)
		}
		ids := map[string]bool{}
		for _, node := range graph.Nodes {
			if ids[node.ID] {
				t.Fatalf("duplicate node %s", node.ID)
			}
			ids[node.ID] = true
		}
		edgeIDs := map[string]bool{}
		for _, edge := range graph.Edges {
			if !ids[edge.Source] || !ids[edge.Target] || edgeIDs[edge.ID] {
				t.Fatalf("invalid edge %+v", edge)
			}
			edgeIDs[edge.ID] = true
		}
		return graph
	}
	q := TopologyQuery{Direction: "both", Depth: 1, MaxDepth: 3, MaxNodes: 100, MaxEdges: 500, IncludeExternal: true, IncludeReportedHealth: true}
	find := func(graph ServiceTopology, id string) bool {
		return slices.ContainsFunc(graph.Nodes, func(node TopologyNode) bool { return node.ID == id })
	}
	one := get(ctx, q)
	if len(one.Nodes) != 6 || len(one.Edges) != 7 || one.RootNodeID != root.Id {
		t.Fatalf("depth 1: %+v", one)
	}
	for _, expected := range [][2]string{{left.Id, root.Id}, {root.Id, right.Id}, {right.Id, root.Id}, {root.Id, root.Id}} {
		if !slices.ContainsFunc(one.Edges, func(edge TopologyEdge) bool { return edge.Source == expected[0] && edge.Target == expected[1] }) {
			t.Fatalf("missing directed edge %v", expected)
		}
	}
	ext := 0
	for _, node := range one.Nodes {
		if node.Type == "EXTERNAL" {
			ext++
			if node.InstanceCount != nil || node.HealthStatus != "" || node.ServiceID != "" || node.CanExpand || node.Category != nil {
				t.Fatalf("external canonical metadata %+v", node)
			}
		} else if node.HealthStatus != "Unknown" || node.InstanceCount == nil || node.Category == nil || node.Category.ID != UncategorizedID {
			t.Fatalf("registered metadata %+v", node)
		}
	}
	if ext != 2 {
		t.Fatal("external observations crossed environment partitions")
	}
	out := q
	out.Direction, out.Since = "outgoing", now.Add(-24*time.Hour)
	outgoing := get(ctx, out)
	for _, edge := range outgoing.Edges {
		if edge.Source != root.Id {
			t.Fatalf("outgoing direction %+v", edge)
		}
		if edge.Target == right.Id && (edge.Count != "9" || !edge.First.Equal(now.Add(-49*time.Hour)) || !edge.Last.Equal(now) || edge.Trust != "SELF_REPORTED") {
			t.Fatalf("recency must retain the cumulative relationship: %+v", edge)
		}
	}
	if find(outgoing, left.Id) || len(outgoing.Nodes) != 3 {
		t.Fatalf("outgoing nodes %+v", outgoing.Nodes)
	}
	in := q
	in.Direction, in.IncludeExternal = "incoming", false
	incoming := get(ctx, in)
	if find(incoming, alternate.Id) || len(incoming.Nodes) != 3 {
		t.Fatalf("incoming nodes %+v", incoming.Nodes)
	}
	for _, edge := range incoming.Edges {
		if edge.Target != root.Id {
			t.Fatalf("incoming direction %+v", edge)
		}
	}
	for depth := 2; depth <= 3; depth++ {
		query := q
		query.Depth = depth
		graph := get(ctx, query)
		if !find(graph, shared.Id) || find(graph, leaf.Id) != (depth == 3) {
			t.Fatalf("depth %d %v", depth, graph)
		}
	}
	expanded := q
	expanded.Expand = []string{right.Id, shared.Id, hidden.Id}
	graph := get(ctx, expanded)
	if !find(graph, leaf.Id) || !find(graph, shared.Id) {
		t.Fatalf("expanded graph %+v", graph)
	}
	scoped := q
	scoped.Depth = 3
	graph = get(WithEnvironmentAccess(ctx, []string{stage.Id}), scoped)
	for _, node := range graph.Nodes {
		if node.Name == hidden.Name || node.Name == "external-private-namespace" || node.Namespace == prod.Key {
			t.Fatalf("scope leaked %+v", node)
		}
	}
	for _, edge := range graph.Edges {
		if edge.Environment != stage.Key {
			t.Fatalf("scope leaked edge %+v", edge)
		}
	}
	for _, limits := range [][2]int{{2, 500}, {100, 1}} {
		limited := q
		limited.MaxNodes, limited.MaxEdges = limits[0], limits[1]
		graph = get(ctx, limited)
		if !graph.Truncated || len(graph.Nodes) > limited.MaxNodes || len(graph.Edges) > limited.MaxEdges {
			t.Fatalf("limits %v not enforced: %+v", limits, graph)
		}
	}
	empty := q
	empty.Since = now.Add(time.Microsecond)
	graph = get(ctx, empty)
	if len(graph.Nodes) != 1 || len(graph.Edges) != 0 {
		t.Fatalf("empty graph %+v", graph)
	}
}
