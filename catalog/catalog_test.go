package catalog_test

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Sharper-Flow/sublection/catalog"
)

func TestShippedCatalog(t *testing.T) {
	shipped := shippedCatalog(t)
	if shipped.Version != "2" || shipped.AAIndexVersion != "5.1.1" {
		t.Fatalf("versions = catalog %q, AA index %q; want 2 and 5.1.1", shipped.Version, shipped.AAIndexVersion)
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

func TestShippedDefaultWeightAssignments(t *testing.T) {
	type weight struct {
		id      string
		percent int
	}
	want := []struct {
		role    string
		weights []weight
	}{
		{"lead", []weight{{"aa-briefcase", 65}, {"automationbench-aa", 35}}},
		{"product-planning", []weight{{"aa-briefcase", 55}, {"gdp-pdf", 45}}},
		{"architecture", []weight{{"aa-briefcase", 50}, {"frontiercode-aa", 30}, {"gdp-pdf", 20}}},
		{"advisor", []weight{{"gdp-pdf", 55}, {"aa-omniscience", 45}}},
		{"implement-heavy", []weight{{"frontiercode-aa", 60}, {"terminal-bench", 20}, {"aa-briefcase", 20}}},
		{"implement-normal", []weight{{"frontiercode-aa", 65}, {"terminal-bench", 35}}},
		{"implement-light", []weight{{"automationbench-aa", 60}, {"terminal-bench", 40}}},
		{"review", []weight{{"frontiercode-aa", 55}, {"gdp-pdf", 45}}},
		{"verify", []weight{{"terminal-bench", 65}, {"automationbench-aa", 35}}},
		{"repository-exploration", []weight{{"terminal-bench", 55}, {"frontiercode-aa", 45}}},
		{"documentation-lookup", []weight{{"gdp-pdf", 70}, {"aa-omniscience", 30}}},
		{"external-research", []weight{{"aa-omniscience", 40}, {"gdp-pdf", 35}, {"aa-briefcase", 25}}},
		{"prose", []weight{{"aa-briefcase", 60}, {"gdp-pdf", 40}}},
		{"ui-design", []weight{{"aa-briefcase", 75}, {"gdp-pdf", 25}}},
	}
	roles := shippedCatalog(t).Roles
	if len(roles) != len(want) {
		t.Fatalf("catalog has %d roles, want %d", len(roles), len(want))
	}
	for i, role := range roles {
		if role.ID != want[i].role {
			t.Errorf("role %d = %q, want %q", i, role.ID, want[i].role)
		}
		var got []weight
		for _, evaluation := range role.DefaultEvaluations {
			got = append(got, weight{evaluation.EvaluationID, evaluation.WeightPercent})
		}
		if !slices.Equal(got, want[i].weights) {
			t.Errorf("%s ordered default weights = %v, want %v", role.ID, got, want[i].weights)
		}
	}
}

func TestShippedFreeWeightsUseOnlyThePublishedIntelligenceIndex(t *testing.T) {
	want := []catalog.WeightedEvaluation{{
		EvaluationID:      "artificial_analysis_intelligence_index",
		EvaluationVersion: "5.1.1",
		EvaluationName:    "Artificial Analysis Intelligence Index",
		SourceURL:         "https://artificialanalysis.ai/methodology/intelligence-benchmarking",
		WeightPercent:     100,
	}}
	for _, role := range shippedCatalog(t).Roles {
		if !slices.Equal(role.FreeEvaluations, want) {
			t.Errorf("%s free weights = %+v, want %+v", role.ID, role.FreeEvaluations, want)
		}
		if strings.TrimSpace(role.FreeWeightRationale) == "" {
			t.Errorf("%s has no free weight rationale", role.ID)
		}
	}
}

func TestDefaultReturnsIndependentRoles(t *testing.T) {
	first, second := shippedCatalog(t), shippedCatalog(t)
	first.Roles[0].Scheduling = "changed"
	first.Roles[0].DefaultEvaluations[0].WeightPercent = -1
	first.WeightSets["free"] = "changed"
	if second.Roles[0].Scheduling == "changed" || second.Roles[0].DefaultEvaluations[0].WeightPercent == -1 ||
		second.WeightSets["free"] == "changed" {
		t.Fatal("overriding one catalog changed an independent catalog")
	}

	// Distinct overrides expose aliasing between any pair of roles.
	for i, role := range first.Roles {
		role.FreeEvaluations[0].WeightPercent = -(i + 2)
	}
	for i, role := range first.Roles {
		if role.FreeEvaluations[0].WeightPercent != -(i+2) || second.Roles[i].FreeEvaluations[0].WeightPercent != 100 {
			t.Errorf("%s free weight override changed another role or catalog", role.ID)
		}
		for _, evaluation := range role.DefaultEvaluations {
			if evaluation.WeightPercent < -1 {
				t.Errorf("%s free weight override changed default evaluation %q", role.ID, evaluation.EvaluationID)
			}
		}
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
