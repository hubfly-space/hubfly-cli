package cli

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

func TestNormalizeProjectSupportsFlatRegionFields(t *testing.T) {
	got := normalizeProject(project{
		RegionID:       "region-1",
		RegionName:     "Europe",
		RegionLocation: "eu-1",
	})

	if got.Region.ID != "region-1" || got.Region.Name != "Europe" || got.Region.Location != "eu-1" {
		t.Fatalf("normalized region = %#v", got.Region)
	}
}

func TestNormalizeProjectPreservesLegacyNestedRegion(t *testing.T) {
	got := normalizeProject(project{
		Region:         region{ID: "legacy", Name: "Legacy", Location: "old-1"},
		RegionID:       "flat",
		RegionName:     "Flat",
		RegionLocation: "new-1",
	})

	if got.Region.ID != "legacy" || got.Region.Name != "Legacy" || got.Region.Location != "old-1" {
		t.Fatalf("legacy region was overwritten: %#v", got.Region)
	}
}

func TestRegionProductsRepresentCellDeployAvailability(t *testing.T) {
	var item region
	item.Products = &struct {
		Cell bool `json:"cell"`
	}{Cell: true}
	item = normalizeRegion(item)

	if !item.Available {
		t.Fatal("cell-capable region should be deployable")
	}
}

func TestCreateProjectForDeployCreatesGlobalProject(t *testing.T) {
	env := setupRealtimeTest(t)
	env.dash.ok("POST", "/api/v1/global-projects/create", map[string]any{
		"id": "gpj_demo", "kind": "global", "name": "demo",
	})
	env.dash.ok("POST", "/api/v1/global-projects/gpj_demo/children/ensure", map[string]any{
		"projectId": "child-1", "type": "cell", "regionId": "region-1", "created": true,
	})

	created, err := createProjectForDeploy("token", "demo", "region-1", "org-1")
	if err != nil {
		t.Fatal(err)
	}
	if created.ID != "child-1" || created.GlobalProjectID != "gpj_demo" || created.Name != "demo" || created.Region.ID != "region-1" || created.Type != "cell" {
		t.Fatalf("created project = %#v", created)
	}
	creates := env.dash.find("POST", "/api/v1/global-projects/create")
	if len(creates) != 1 || creates[0].Body["name"] != "demo" || creates[0].Body["organizationId"] != "org-1" {
		t.Fatalf("global create requests = %+v", creates)
	}
	ensures := env.dash.find("POST", "/api/v1/global-projects/gpj_demo/children/ensure")
	if len(ensures) != 1 || ensures[0].Body["type"] != "cell" || ensures[0].Body["regionId"] != "region-1" {
		t.Fatalf("ensure requests = %+v", ensures)
	}
	if legacy := env.dash.find("POST", "/api/v1/projects/create"); len(legacy) != 0 {
		t.Fatalf("legacy create requests = %+v", legacy)
	}
}

func TestCreateProjectForDeployFallsBackWithoutGlobalProjects(t *testing.T) {
	env := setupRealtimeTest(t)
	env.dash.on("POST", "/api/v1/global-projects/create", func(rtRecorded) (int, any) {
		return http.StatusNotFound, map[string]any{"ok": false, "error": map[string]any{"code": "GLOBAL_PROJECTS_UNAVAILABLE", "message": "Global projects are not available."}}
	})
	env.dash.ok("POST", "/api/v1/projects/create", map[string]any{"id": "project-1", "name": "demo", "type": "cell", "regionId": "region-1"})

	created, err := createProjectForDeploy("token", "demo", "region-1", "")
	if err != nil {
		t.Fatal(err)
	}
	if created.ID != "project-1" || created.GlobalProjectID != "" || created.Region.ID != "region-1" {
		t.Fatalf("created project = %#v", created)
	}
	legacy := env.dash.find("POST", "/api/v1/projects/create")
	if len(legacy) != 1 || legacy[0].Body["type"] != "cell" || legacy[0].Body["regionId"] != "region-1" {
		t.Fatalf("legacy create requests = %+v", legacy)
	}
}

func TestCreateGlobalProjectRefusesScopedToken(t *testing.T) {
	env := setupRealtimeTest(t)
	env.dash.on("POST", "/api/v1/global-projects/create", func(rtRecorded) (int, any) {
		return http.StatusForbidden, map[string]any{"ok": false, "error": map[string]any{"code": "GLOBAL_PROJECT_SCOPED_TOKEN", "message": "Global projects need a browser session or a full-access token."}}
	})

	_, err := createStorageProject("token", "assets", "r-st", "")
	if err == nil || !strings.Contains(err.Error(), "full account token") {
		t.Fatalf("error = %v", err)
	}
	if legacy := env.dash.find("POST", "/api/v1/projects/create"); len(legacy) != 0 {
		t.Fatalf("a scoped token must not fall back to a legacy project: %+v", legacy)
	}
}

func TestCreateGlobalProjectDeletesItWhenTheChildFails(t *testing.T) {
	env := setupRealtimeTest(t)
	env.dash.ok("POST", "/api/v1/global-projects/create", map[string]any{"id": "gpj_db", "kind": "global", "name": "orders"})
	env.dash.on("POST", "/api/v1/global-projects/gpj_db/children/ensure", func(rtRecorded) (int, any) {
		return http.StatusServiceUnavailable, map[string]any{"ok": false, "error": map[string]any{"code": "MANAGED_UNAVAILABLE", "message": "No managed capacity"}}
	})
	env.dash.ok("DELETE", "/api/v1/global-projects/gpj_db/delete", map[string]any{"success": true})

	_, err := createManagedProjectFor("token", "orders", managedServiceDatabase)
	if err == nil || !strings.Contains(err.Error(), "No managed capacity") {
		t.Fatalf("error = %v", err)
	}
	ensures := env.dash.find("POST", "/api/v1/global-projects/gpj_db/children/ensure")
	if len(ensures) != 1 || ensures[0].Body["type"] != "managed" || ensures[0].Body["managedService"] != "database" {
		t.Fatalf("ensure requests = %+v", ensures)
	}
	if deletes := env.dash.find("DELETE", "/api/v1/global-projects/gpj_db/delete"); len(deletes) != 1 {
		t.Fatalf("empty global project deletes = %d", len(deletes))
	}
}

func TestFetchProjectsRequestsLargePagesAndKeepsOrder(t *testing.T) {
	env := setupRealtimeTest(t)
	const pageCount = 5
	env.dash.on("GET", "/api/v1/projects", func(r rtRecorded) (int, any) {
		page, _ := strconv.Atoi(r.Query.Get("page"))
		return http.StatusOK, map[string]any{
			"items": []map[string]any{
				{"id": fmt.Sprintf("p-%d", page), "name": "cell", "type": "cell"},
				{"id": fmt.Sprintf("b-%d", page), "name": "box", "type": "box"},
			},
			"page": page, "pageCount": pageCount,
		}
	})

	projects, err := fetchProjectsWithOrg("token", "")
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(projects))
	for _, p := range projects {
		got = append(got, p.ID)
	}
	if want := "p-1 p-2 p-3 p-4 p-5"; strings.Join(got, " ") != want {
		t.Fatalf("projects = %v, want %s", got, want)
	}
	requests := env.dash.find("GET", "/api/v1/projects")
	if len(requests) != pageCount {
		t.Fatalf("requests = %d, want %d", len(requests), pageCount)
	}
	for _, r := range requests {
		if r.Query.Get("pageSize") != strconv.Itoa(projectsPageSize) {
			t.Fatalf("pageSize = %q, want %d", r.Query.Get("pageSize"), projectsPageSize)
		}
	}
}

func TestFetchProjectsFailsWhenAnyPageFails(t *testing.T) {
	env := setupRealtimeTest(t)
	env.dash.on("GET", "/api/v1/projects", func(r rtRecorded) (int, any) {
		if r.Query.Get("page") == "3" {
			return http.StatusBadRequest, map[string]any{"error": map[string]any{"code": "BAD", "message": "boom"}}
		}
		return http.StatusOK, map[string]any{"items": []any{}, "page": 1, "pageCount": 4}
	})
	if _, err := fetchProjectsWithOrg("token", ""); err == nil {
		t.Fatal("expected an error when a page fails")
	}
}
