package main

import (
	"slices"
	"testing"
)

func TestGraphCommandJSON(t *testing.T) {
	type node struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Kind string `json:"kind"`
	}
	type edge struct {
		From string `json:"from"`
		To   string `json:"to"`
		Kind string `json:"kind"`
	}
	var graph struct {
		Nodes []node `json:"nodes"`
		Edges []edge `json:"edges"`
	}
	runJSONCommand(t, "graph", `spec: octo.dev/v1
components:
  web:
    depends_on: [api]
  api: {}
`, &graph)

	if len(graph.Nodes) != 2 || !slices.Contains(graph.Nodes, node{"component:web", "web", "component"}) ||
		!slices.Contains(graph.Nodes, node{"component:api", "api", "component"}) {
		t.Fatalf("expected web and api components, got %+v", graph.Nodes)
	}
	want := edge{"component:web", "component:api", "depends_on"}
	if len(graph.Edges) != 1 || graph.Edges[0] != want {
		t.Fatalf("expected dependency %+v, got %+v", want, graph.Edges)
	}
}
