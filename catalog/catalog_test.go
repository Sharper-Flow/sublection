package catalog_test

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/Sharper-Flow/sublection/catalog"
)

func TestShippedCatalog(t *testing.T) {
	shipped := shippedCatalog(t)
	if shipped.Version != "1" || shipped.AAIndexVersion != "5.1.1" {
		t.Fatalf("versions = catalog %q, AA index %q; want 1 and 5.1.1", shipped.Version, shipped.AAIndexVersion)
	}

	wantScheduling := map[string]catalog.Scheduling{
		"lead":                   catalog.Blocking,
		"product-planning":       catalog.Blocking,
		"architecture":           catalog.Blocking,
		"advisor":                catalog.Blocking,
		"implement-heavy":        catalog.Background,
		"implement-normal":       catalog.Background,
		"implement-light":        catalog.Blocking,
		"review":                 catalog.Blocking,
		"verify":                 catalog.Blocking,
		"repository-exploration": catalog.Blocking,
		"documentation-lookup":   catalog.Blocking,
		"external-research":      catalog.Background,
		"prose":                  catalog.Background,
		"ui-design":              catalog.Background,
	}
	wantEvaluations := map[string]struct{ name, version string }{
		"aa-briefcase":       {"AA-Briefcase", "1.1"},
		"automationbench-aa": {"AutomationBench-AA", "1.5"},
		"gdp-pdf":            {"GDP.pdf", "1.1"},
		"frontiercode-aa":    {"FrontierCode-AA", "2.0"},
		"terminal-bench":     {"Terminal-Bench", "4.1"},
		"aa-omniscience":     {"AA-Omniscience", "1.1"},
	}
	for _, role := range shipped.Roles {
		want, ok := wantScheduling[role.ID]
		if !ok {
			t.Errorf("unexpected or duplicate role %q", role.ID)
		} else if role.Scheduling != want {
			t.Errorf("%s scheduling = %q, want %q", role.ID, role.Scheduling, want)
		}
		delete(wantScheduling, role.ID)
		if role.Description == "" {
			t.Errorf("%s has no description", role.ID)
		}

		total := 0
		seen := make(map[string]bool)
		for _, evaluation := range role.DefaultEvaluations {
			id := evaluation.EvaluationID
			want, ok := wantEvaluations[id]
			if !ok || evaluation.EvaluationName != want.name || evaluation.EvaluationVersion != want.version {
				t.Errorf("%s has an unexpected evaluation: %+v", role.ID, evaluation)
			}
			if evaluation.SourceURL != "https://artificialanalysis.ai/methodology/intelligence-benchmarking" {
				t.Errorf("%s evaluation %q has unexpected source URL %q", role.ID, id, evaluation.SourceURL)
			}
			if seen[id] || evaluation.WeightPercent <= 0 {
				t.Errorf("%s has a repeated or nonpositive evaluation: %+v", role.ID, evaluation)
			}
			seen[id] = true
			total += evaluation.WeightPercent
		}
		if total != 100 {
			t.Errorf("%s evaluation weights add up to %d, want 100", role.ID, total)
		}
	}
	for id := range wantScheduling {
		t.Errorf("missing role %q", id)
	}
}

func TestDefaultReturnsIndependentRoles(t *testing.T) {
	first, second := shippedCatalog(t), shippedCatalog(t)
	// Both levels of slices must tolerate caller overrides.
	first.Roles[0].Scheduling = "changed"
	first.Roles[0].DefaultEvaluations[0].WeightPercent = -1
	if second.Roles[0].Scheduling == "changed" || second.Roles[0].DefaultEvaluations[0].WeightPercent == -1 {
		t.Fatal("overriding one catalog changed an independent catalog")
	}
}

func TestReferenceFleetCoversShippedRoles(t *testing.T) {
	data, err := os.ReadFile("testdata/reference-fleet.json")
	if err != nil {
		t.Fatal(err)
	}
	var agents []struct {
		Description string `json:"description"`
		RoleID      string `json:"role_id"`
	}
	if err := json.Unmarshal(data, &agents); err != nil {
		t.Fatal(err)
	}
	roles := map[string]bool{}
	for _, role := range shippedCatalog(t).Roles {
		roles[role.ID] = false
	}
	for _, agent := range agents {
		if _, ok := roles[agent.RoleID]; !ok {
			t.Errorf("fixture description %q maps to unknown role %q", agent.Description, agent.RoleID)
			continue
		}
		if agent.Description == "" {
			t.Errorf("fixture role %q has no agent description", agent.RoleID)
		}
		roles[agent.RoleID] = true
	}
	for id, covered := range roles {
		if !covered {
			t.Errorf("reference fleet does not cover %q", id)
		}
	}
}

func shippedCatalog(t *testing.T) catalog.Catalog {
	t.Helper()
	shipped, err := catalog.Default()
	if err != nil {
		t.Fatalf("resolve shipped catalog: %v", err)
	}
	return shipped
}
