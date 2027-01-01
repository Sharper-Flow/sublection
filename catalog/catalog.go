// Package catalog provides Sublector's shipped role types and benchmark defaults.
package catalog

import "fmt"

const methodologyURL = "https://artificialanalysis.ai/methodology/intelligence-benchmarking"

// Catalog describes the shipped role weight sets for one Artificial Analysis Intelligence Index version.
type Catalog struct {
	Version        string            `json:"version"`
	AAIndexVersion string            `json:"aa_index_version"`
	WeightSets     map[string]string `json:"weight_sets"`
	Roles          []Role            `json:"roles"`
}

// Scheduling says whether another agent waits for the role's result by default.
type Scheduling string

const (
	Blocking   Scheduling = "blocking"
	Background Scheduling = "background"
)

// Role describes a stable role type. Callers can override scheduling and weights.
type Role struct {
	ID                  string               `json:"id"`
	Description         string               `json:"description"`
	Scheduling          Scheduling           `json:"scheduling"`
	DefaultEvaluations  []WeightedEvaluation `json:"default_evaluations"`
	FreeEvaluations     []WeightedEvaluation `json:"free_evaluations"`
	FreeWeightRationale string               `json:"free_weight_rationale"`
}

// WeightedEvaluation identifies a benchmark proxy and its share of the role's
// weight set. The shares in each set for a role sum to 100.
type WeightedEvaluation struct {
	EvaluationID      string `json:"evaluation_id"`
	EvaluationVersion string `json:"evaluation_version"`
	EvaluationName    string `json:"evaluation_name"`
	SourceURL         string `json:"source_url"`
	WeightPercent     int    `json:"weight_percent"`
}

type indexedEvaluation struct {
	name    string
	version string
}

type capability string

const (
	longHorizon       capability = "long-horizon work"
	toolWorkflow      capability = "tool workflow execution"
	documentGrounding capability = "document grounding"
	codeChanges       capability = "code changes"
	terminalExecution capability = "terminal execution"
	factualAccuracy   capability = "factual calibration"
)

type capabilityShare struct {
	capability capability
	percent    int
}

type roleDefinition struct {
	id                  string
	description         string
	scheduling          Scheduling
	shares              []capabilityShare
	freeWeightRationale string
}

// Default returns a fresh catalog or an error if the shipped defaults cannot be resolved.
func Default() (Catalog, error) {
	const version = "2"
	const aaIndexVersion = "5.1.1"

	freeEvaluation := WeightedEvaluation{
		EvaluationID:      "artificial_analysis_intelligence_index",
		EvaluationVersion: aaIndexVersion,
		EvaluationName:    "Artificial Analysis Intelligence Index",
		SourceURL:         methodologyURL,
		WeightPercent:     100,
	}

	// This subset of the AA index defines membership independently of the
	// capability mappings. Keep evaluation IDs stable across version updates.
	index := map[string]indexedEvaluation{
		"aa-briefcase":       {name: "AA-Briefcase", version: "1.1"},
		"automationbench-aa": {name: "AutomationBench-AA", version: "1.5"},
		"gdp-pdf":            {name: "GDP.pdf", version: "1.1"},
		"frontiercode-aa":    {name: "FrontierCode-AA", version: "2.0"},
		"terminal-bench":     {name: "Terminal-Bench", version: "4.1"},
		"aa-omniscience":     {name: "AA-Omniscience", version: "1.1"},
	}

	// One indexed proxy per capability keeps each role's percentage explicit.
	mappings := map[capability]string{
		longHorizon:       "aa-briefcase",
		toolWorkflow:      "automationbench-aa",
		documentGrounding: "gdp-pdf",
		codeChanges:       "frontiercode-aa",
		terminalExecution: "terminal-bench",
		factualAccuracy:   "aa-omniscience",
	}

	definitions := []roleDefinition{
		{"lead", "Coordinates agents through a long-running delivery.", Blocking,
			[]capabilityShare{{longHorizon, 65}, {toolWorkflow, 35}},
			"Sublector uses the composite as a proxy for linked planning and tool workflows."},
		{"product-planning", "Refines, prioritizes, and maintains the product backlog.", Blocking,
			[]capabilityShare{{longHorizon, 55}, {documentGrounding, 45}},
			"Long-context knowledge work is a proxy for planning, not a direct measure of backlog prioritization."},
		{"architecture", "Makes technical design choices and writes an implementation plan.", Blocking,
			[]capabilityShare{{longHorizon, 50}, {codeChanges, 30}, {documentGrounding, 20}},
			"Technical reasoning and coding are proxies, not direct measures of technical design."},
		{"advisor", "Gives an independent second opinion on a decision.", Blocking,
			[]capabilityShare{{documentGrounding, 55}, {factualAccuracy, 45}},
			"General reasoning and factual calibration are proxies, not direct measures of independent judgment."},
		{"implement-heavy", "Handles complex changes that require substantial reasoning or investigation.", Background,
			[]capabilityShare{{codeChanges, 60}, {terminalExecution, 20}, {longHorizon, 20}},
			"Sublector uses coding, terminal work, and multi-step reasoning as proxies for complex changes."},
		{"implement-normal", "Builds or fixes a typical bounded feature.", Background,
			[]capabilityShare{{codeChanges, 65}, {terminalExecution, 35}},
			"Sublector uses coding and terminal work as proxies for bounded implementation."},
		{"implement-light", "Makes a small mechanical change, such as reformatting a CSV.", Blocking,
			[]capabilityShare{{toolWorkflow, 60}, {terminalExecution, 40}},
			"The composite is a broad workflow proxy, not a direct measure of mechanical correctness."},
		{"review", "Checks a change against requirements and may repair findings when authorized.", Blocking,
			[]capabilityShare{{codeChanges, 55}, {documentGrounding, 45}},
			"Coding and reasoning are proxies, not direct measures of review quality."},
		{"verify", "Runs named checks and reports what passed or failed.", Blocking,
			[]capabilityShare{{terminalExecution, 65}, {toolWorkflow, 35}},
			"Terminal tasks are a proxy, not a direct measure of running and reporting the exact requested checks."},
		{"repository-exploration", "Finds and traces code in a repository.", Blocking,
			[]capabilityShare{{terminalExecution, 55}, {codeChanges, 45}},
			"Terminal work and coding are proxies, not direct measures of repository lookup speed."},
		{"documentation-lookup", "Answers a specific question about a library or tool from its documentation.", Blocking,
			[]capabilityShare{{documentGrounding, 70}, {factualAccuracy, 30}},
			"Context handling and factual grounding are proxies, not direct measures of documentation retrieval."},
		{"external-research", "Compares external evidence, prior solutions, or libraries.", Background,
			[]capabilityShare{{factualAccuracy, 40}, {documentGrounding, 35}, {longHorizon, 25}},
			"Knowledge work and factual calibration are proxies, not direct measures of source comparison."},
		{"prose", "Drafts reader-facing documentation or other copy.", Background,
			[]capabilityShare{{longHorizon, 60}, {documentGrounding, 40}},
			"Knowledge work is a proxy, not a direct measure of writing quality."},
		{"ui-design", "Designs interfaces, interactions, and visual layouts.", Background,
			[]capabilityShare{{longHorizon, 75}, {documentGrounding, 25}},
			"Sublector uses general reasoning as a proxy; the composite does not evaluate visual design."},
	}

	result := Catalog{
		Version:        version,
		AAIndexVersion: aaIndexVersion,
		WeightSets: map[string]string{
			"default": "The default set uses paid individual benchmark scores.",
			"free": "Opt in to the free-tier Artificial Analysis Intelligence Index score. Every role has identical free score weights. " +
				"Missing weighted scores exclude a model; neither set falls back to the other. " +
				"Supply a verified full index version; the API's 5.1 alone does not verify " + aaIndexVersion + ".",
		},
		Roles: make([]Role, 0, len(definitions)),
	}
	seen := make(map[string]bool, len(definitions))
	for _, definition := range definitions {
		if definition.id == "" || seen[definition.id] {
			return Catalog{}, fmt.Errorf("missing or duplicate role ID %q", definition.id)
		}
		if definition.description == "" || (definition.scheduling != Blocking && definition.scheduling != Background) {
			return Catalog{}, fmt.Errorf("role %q: missing description or invalid scheduling", definition.id)
		}
		evaluations, err := resolve(definition.shares, mappings, index)
		if err != nil {
			return Catalog{}, fmt.Errorf("role %q (AA index %s): %w", definition.id, aaIndexVersion, err)
		}
		result.Roles = append(result.Roles, Role{
			ID: definition.id, Description: definition.description, Scheduling: definition.scheduling,
			DefaultEvaluations:  evaluations,
			FreeEvaluations:     []WeightedEvaluation{freeEvaluation},
			FreeWeightRationale: definition.freeWeightRationale,
		})
		seen[definition.id] = true
	}
	return result, nil
}

func resolve(shares []capabilityShare, mappings map[capability]string, index map[string]indexedEvaluation) ([]WeightedEvaluation, error) {
	result := make([]WeightedEvaluation, 0, len(shares))
	seen := make(map[string]bool, len(shares))
	total := 0
	for _, share := range shares {
		id, ok := mappings[share.capability]
		if !ok {
			return nil, fmt.Errorf("unknown capability %q", share.capability)
		}
		if id == "" {
			return nil, fmt.Errorf("capability %q has no evaluation mapping", share.capability)
		}
		evaluation, ok := index[id]
		if !ok {
			return nil, fmt.Errorf("capability %q maps to evaluation %q outside the index", share.capability, id)
		}
		if seen[id] || evaluation.name == "" || evaluation.version == "" {
			return nil, fmt.Errorf("duplicate or incomplete evaluation %q", id)
		}
		if share.percent <= 0 || share.percent > 100-total {
			return nil, fmt.Errorf("evaluation %q: weight must be positive and role weights cannot exceed 100", id)
		}
		result = append(result, WeightedEvaluation{
			EvaluationID: id, EvaluationVersion: evaluation.version, EvaluationName: evaluation.name,
			SourceURL: methodologyURL, WeightPercent: share.percent,
		})
		seen[id] = true
		total += share.percent
	}
	if total != 100 {
		return nil, fmt.Errorf("role evaluation weights sum to %d, want 100", total)
	}
	return result, nil
}
