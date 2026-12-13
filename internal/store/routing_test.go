package store

import "testing"

func TestOrderRoutesByUpstreamCostThenPriority(t *testing.T) {
	cheap := 1.0
	pricey := 5.0
	routes := []Route{
		{ID: 1, Priority: 1, UpstreamCost: &pricey, ProviderName: "expensive"},
		{ID: 2, Priority: 50, UpstreamCost: &cheap, ProviderName: "cheap"},
		{ID: 3, Priority: 10, ProviderName: "unknown-late"},
		{ID: 4, Priority: 2, ProviderName: "unknown-early"},
	}
	if got := OrderRoutes(routes, "throughput"); got != "price" {
		t.Fatal(got)
	}
	if routes[0].ProviderName != "cheap" || routes[1].ProviderName != "expensive" {
		t.Fatalf("cost order %#v", names(routes))
	}
	if routes[2].ProviderName != "unknown-early" || routes[3].ProviderName != "unknown-late" {
		t.Fatalf("priority order %#v", names(routes))
	}
	same := 2.0
	tied := []Route{
		{ID: 8, Priority: 20, UpstreamCost: &same},
		{ID: 7, Priority: 20, UpstreamCost: &same},
		{ID: 6, Priority: 5, UpstreamCost: &same},
	}
	OrderRoutes(tied, "latency")
	if tied[0].ID != 6 || tied[1].ID != 7 || tied[2].ID != 8 {
		t.Fatalf("tie %#v", tied)
	}
}

func names(routes []Route) []string {
	out := make([]string, len(routes))
	for i := range routes {
		out[i] = routes[i].ProviderName
	}
	return out
}

func TestMergePolicyUserEmptyDoesNotInherit(t *testing.T) {
	model := int64(9)
	global := PolicyRecord{Has: true, Sort: strPtr("price"), ModelID: &model, UpdatedBy: "admin"}
	project := PolicyRecord{Has: true, Sort: strPtr("price"), UpdatedBy: "user"}
	_, source, id, modelSource := MergePolicy(project, global)
	if source != "project" || modelSource != "project" || id != nil {
		t.Fatalf("%s %s %v", source, modelSource, id)
	}
	adminRow := PolicyRecord{Has: true, UpdatedBy: "admin"}
	_, sortSource, id, modelSource := MergePolicy(adminRow, global)
	if sortSource != "global" || modelSource != "global" || id == nil || *id != 9 {
		t.Fatalf("inherit %s %s %v", sortSource, modelSource, id)
	}
}

func strPtr(s string) *string { return &s }
