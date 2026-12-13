package cli

import (
	"strings"
	"testing"
)

// installGlobalStorageFixtures adds a global project "assets" (gpj_assets)
// holding one Storage child st-g in Kigali, plus graph nodes passed in.
func installGlobalStorageFixtures(env rtTestEnv, extraChildren ...map[string]any) {
	summary := map[string]any{
		"id": "gpj_assets", "kind": "global", "name": "assets", "status": "active",
		"regions": []map[string]any{{"id": "r-st", "name": "Kigali", "location": "RW"}},
	}
	env.dash.ok("GET", "/api/v1/global-projects", map[string]any{"enabled": true, "items": []any{summary}})
	children := []map[string]any{{"projectId": "st-g", "type": "storage", "regionId": "r-st"}}
	children = append(children, extraChildren...)
	nodes := []map[string]any{}
	for _, child := range children {
		nodes = append(nodes, map[string]any{"id": "project:" + child["projectId"].(string)})
	}
	env.dash.ok("GET", "/api/v1/global-projects/gpj_assets/graph", map[string]any{"children": children, "nodes": nodes})
}

func TestRealtimeCreateInExistingGlobalProjectEnsuresManagedChild(t *testing.T) {
	env := setupRealtimeTest(t)
	installRealtimeCreateFixtures(env)
	env.dash.ok("GET", "/api/v1/global-projects/gpj_shop", map[string]any{"id": "gpj_shop", "kind": "global", "name": "shop"})
	ensurePath := "/api/v1/global-projects/gpj_shop/children/ensure"
	env.dash.ok("POST", ensurePath, map[string]any{"projectId": "p-man", "type": "managed", "regionId": "global", "created": false})

	if err := runErr("rt", "create", "chat2", "--project", "gpj_shop"); err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("confirmation error = %v", err)
	}
	if ensures := env.dash.find("POST", ensurePath); len(ensures) != 0 {
		t.Fatalf("child ensured before confirmation: %+v", ensures)
	}
	mustRun(t, "rt", "create", "chat2", "--project", "gpj_shop", "--yes", "--no-wait")
	ensures := env.dash.find("POST", ensurePath)
	if len(ensures) != 1 || ensures[0].Body["type"] != "managed" || ensures[0].Body["managedService"] != "realtime" {
		t.Fatalf("ensure requests = %+v", ensures)
	}
	if creates := env.dash.find("POST", "/api/v1/projects/p-man/managed/instances/create"); len(creates) != 1 {
		t.Fatalf("instance creates in the child = %d", len(creates))
	}
	if legacy := env.dash.find("POST", "/api/v1/projects/create"); len(legacy) != 0 {
		t.Fatalf("legacy project create requests = %+v", legacy)
	}
}

func TestStorageListIncludesGlobalStorageChildren(t *testing.T) {
	env := setupStorageTest(t)
	installGlobalStorageFixtures(env)

	mustRun(t, "storage", "list", "--json")
	if out := env.out.String(); !strings.Contains(out, "st-1") || !strings.Contains(out, "st-g") {
		t.Fatalf("storage list should show classic and global Storage:\n%s", out)
	}
	env.out.buf.Reset()
	// A gpj_ id selects the global project's Storage child.
	target, err := resolveStorageProject("token", "gpj_assets", false)
	if err != nil || target.ID != "st-g" || target.GlobalProjectID != "gpj_assets" || target.Region.Name != "Kigali" {
		t.Fatalf("resolve gpj_assets = %#v, %v", target, err)
	}
}

func TestStorageDeleteOfGlobalChildDeletesTheGlobalProject(t *testing.T) {
	env := setupStorageTest(t)
	installGlobalStorageFixtures(env)
	env.dash.ok("DELETE", "/api/v1/global-projects/gpj_assets/delete", map[string]any{"success": true})

	mustRun(t, "storage", "delete", "st-g", "--yes")
	if deletes := env.dash.find("DELETE", "/api/v1/global-projects/gpj_assets/delete"); len(deletes) != 1 {
		t.Fatalf("global project deletes = %d", len(deletes))
	}
	if classic := env.dash.find("DELETE", "/api/v1/projects/st-g/delete"); len(classic) != 0 {
		t.Fatalf("a global child must not get a classic delete: %+v", classic)
	}
}

func TestStorageDeleteOfGlobalChildRefusesWhenTheProjectHoldsMore(t *testing.T) {
	env := setupStorageTest(t)
	installGlobalStorageFixtures(env, map[string]any{"projectId": "cell-g", "type": "cell", "regionId": "r-st"})

	err := runErr("storage", "delete", "st-g", "--yes")
	if err == nil || !strings.Contains(err.Error(), "holds other resources") {
		t.Fatalf("error = %v", err)
	}
	if deletes := env.dash.find("DELETE", "/api/v1/global-projects/gpj_assets/delete"); len(deletes) != 0 {
		t.Fatalf("global project deleted with other resources: %d", len(deletes))
	}
}

func TestStorageDeleteOfClassicProjectStaysClassic(t *testing.T) {
	env := setupStorageTest(t)
	env.dash.ok("DELETE", "/api/v1/projects/st-1/delete", map[string]any{"success": true})

	mustRun(t, "storage", "delete", "st-1", "--yes")
	if classic := env.dash.find("DELETE", "/api/v1/projects/st-1/delete"); len(classic) != 1 {
		t.Fatalf("classic deletes = %d", len(classic))
	}
}
