package ranking

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/Sharper-Flow/sublection/catalog"
)

func TestWeightedScoreUsesExactFixedPopulation(t *testing.T) {
	agent := fleetAgent("writer", object{"synthetic-index": 1, "latency": 2}, "first", "alias")
	q := indexPoint("model", "medium", "10.0000000000000001")
	qDuplicate := indexPoint("model", "medium", "10.00000000000000010")
	refs := []object{
		indexPoint("other-a", "medium", "10"), indexPoint("other-b", "medium", "10.00000000000000010"),
		indexPoint("other-b", "medium", "10.0000000000000001"), indexPoint("other-c", "medium", "11"),
		latencyPoint("other-a", "medium", "1"), latencyPoint("other-b", "medium", "2"),
		latencyPoint("other-c", "medium", "4"), latencyPoint("other-d", "medium", "5"),
		latencyPoint("other-d", "high", "5"),
	}
	routes := []object{
		candidate("first", "model", "medium"), candidate("alias", "model", "medium"),
		candidate("extra", "second-model", "medium"),
	}
	points := []object{
		q, qDuplicate, latencyPoint("model", "medium", "2"),
		indexPoint("second-model", "medium", "10"), latencyPoint("second-model", "medium", "4"),
	}
	fleet := payload(agent, routes, points, refs)

	out := prepareFixture(t, fleet).agents[0]
	if !out.weightsDifferFromDefault || out.scheduling != catalog.Background ||
		len(out.weights) != 2 || out.weights[0].id != "latency" || out.weights[0].version != "synthetic-latency-v1" ||
		out.weights[0].weight.RatString() != "2/3" || out.weights[1].id != "synthetic-index" ||
		out.weights[1].weight.RatString() != "1/3" {
		t.Fatalf("unexpected effective weights or scheduling: %+v", out)
	}
	// Composite: 1 worse and 1 tie out of 3 = 50.
	// Latency: 3 worse and 1 tie out of 5 = 70.
	assertScore(t, out.routes[0], "190/3")
	assertScore(t, out.routes[1], "190/3")
	if out.routes[0].id != "first" || out.routes[1].id != "alias" {
		t.Fatalf("route IDs collapsed: %+v", out.routes)
	}

	agent["candidate_ids"] = []string{"extra", "first"}
	out = prepareFixture(t, fleet).agents[0]
	// The extra route ties the lowest composite point and the middle latency point.
	assertScore(t, out.routes[0], "350/9")
	assertScore(t, out.routes[1], "190/3")
}

func TestCompositeOnlyDoesNotBorrowEffortOrSupportingEvidence(t *testing.T) {
	agent := fleetAgent("writer", object{"synthetic-index": json.Number("1e-400")}, "medium", "high", "none", "unmapped")
	agent["scheduling"] = "blocking"
	unmapped := candidate("unmapped", "", "")
	routes := []object{candidate("medium", "model", "medium"), candidate("high", "model", "high"),
		candidate("none", "model", ""), unmapped}
	point := indexPoint("model", "medium", "8")
	fleet := payload(agent, routes, []object{point}, []object{point, indexPoint("model", "high", "2")})
	fleet["evaluation_time"] = object{"as_of": "2026-04-01T00:00:00Z"}
	evidence := object{
		"benchmark_id": "synthetic-index", "provider": "synthetic", "provider_model_id": "model",
		"effort": effort("high"), "score": 99, "scale": object{"unit": "points"}, "higher_is_better": true,
		"test_runner": "synthetic lab", "runner_makes_model": false, "sample_size": 10, "source_url": "https://example.com/synthetic",
	}
	fleet["supporting_evidence"] = []object{evidence}

	result := prepareFixture(t, fleet)
	out := result.agents[0]
	if result.evaluationTime == nil || result.evaluationTime.AsOf != "2026-04-01T00:00:00Z" ||
		out.scheduling != catalog.Blocking || len(out.weights) != 1 || out.weights[0].weight.RatString() != "1" {
		t.Fatalf("evaluation_time, scheduling or single weight was not resolved: %+v", result)
	}
	assertScore(t, out.routes[0], "75")
	for _, route := range out.routes[1:3] {
		if route.score != nil || !slices.Equal(route.missingEvaluations, []string{"synthetic-index"}) {
			t.Fatalf("route %q should be missing the exact effort's score: %+v", route.id, route)
		}
	}
	route := out.routes[3]
	if route.identity.Status != "unmapped" || route.score != nil || len(route.missingEvaluations) != 0 {
		t.Fatalf("unmapped route was not distinguishable: %+v", route)
	}

	delete(evidence, "test_runner")
	requireInputError(t, marshalFixture(t, fleet), "supporting_evidence[0]", "test_runner")
}

func TestRoutesCannotDisagreeOnModelIdentity(t *testing.T) {
	agent := fleetAgent("writer", object{"synthetic-index": 1}, "first", "second")
	first := candidate("first", "model-a", "medium")
	points := []object{indexPoint("model-a", "medium", "8"), indexPoint("model-b", "medium", "2")}
	for _, tc := range []struct {
		name, aaModelID string
	}{
		{"different AA models", "model-b"},
		{"mapped and unmapped", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			second := candidate("second", tc.aaModelID, "medium")
			second["identity"].(object)["provider_model_id"] = "model-a"
			fleet := payload(agent, []object{first, second}, points, points)
			requireInputError(t, marshalFixture(t, fleet), "conflicting model identity", `"first"`, `"second"`,
				`"synthetic"`, `"model-a"`, `"medium"`)
		})
	}
}

func TestDefaultsAndEquivalentWeightRescaling(t *testing.T) {
	agent, _, fleet := singleRouteFleet()
	delete(agent, "weights")
	agent["role"] = "lead"
	brief := benchmarkPoint("aa-briefcase", "1.1", "model", "medium", "8", true)
	automation := benchmarkPoint("automationbench-aa", "1.5", "model", "medium", "3", true)
	ref := []object{brief, automation,
		benchmarkPoint("aa-briefcase", "1.1", "other", "medium", "2", true),
		benchmarkPoint("automationbench-aa", "1.5", "other", "medium", "6", true),
	}
	fleet["evaluation_points"], fleet["reference_population"] = []object{brief, automation}, ref

	check := func() {
		t.Helper()
		got := evaluateFixture(t, fleet)
		if got.WeightSet != "default" || got.WeightsDifferFromDefault || got.Scheduling != catalog.Blocking ||
			len(got.Weights) != 2 || got.Weights[0].EvaluationVersion != "1.1" || got.Weights[0].Weight.RatString() != "13/20" ||
			got.Weights[1].EvaluationVersion != "1.5" || got.Weights[1].Weight.RatString() != "7/20" {
			t.Fatalf("want catalog defaults, got %+v", got)
		}
		// 65% of 75 plus 35% of 25.
		if len(got.Ranked) != 1 || got.Ranked[0].WeightedScore.RatString() != "115/2" {
			t.Fatalf("want one route with score 57.5, got %+v", got)
		}
	}

	check()
	agent["weight_set"] = "default"
	check()
	agent["weights"] = object{"aa-briefcase": 130, "automationbench-aa": 70, "unused": 0}
	check()
	brief["evaluation_version"] = "1.2"
	ref[2]["evaluation_version"] = "1.2"
	requireInputError(t, marshalFixture(t, fleet), "default evaluation", "aa-briefcase", "1.1", "1.2")

	// An actual override can choose the supplied version, not just catalog versions.
	agent["weights"] = object{"aa-briefcase": 1}
	got := evaluateFixture(t, fleet)
	if got.WeightSet != "default" || !got.WeightsDifferFromDefault || len(got.Weights) != 1 || got.Weights[0].EvaluationVersion != "1.2" {
		t.Fatalf("override should use the supplied benchmark version: %+v", got)
	}
	if len(got.Ranked) != 1 || got.Ranked[0].WeightedScore.RatString() != "75" {
		t.Fatalf("want one route with score 75, got %+v", got)
	}
}

func TestFreeWeightEvidence(t *testing.T) {
	const composite = "artificial_analysis_intelligence_index"
	for _, tc := range []struct {
		name, evidenceID, kind, version, indexVersion string
		override                                      object
		differs                                       bool
		wantError                                     []string
	}{
		{"equivalent override", composite, "index", "5.1.1", "5.1.1", object{composite: 7, "unused": 0}, false, nil},
		{"wrong kind", composite, "benchmark", "5.1.1", "", nil, false, []string{"requires index version", "benchmark"}},
		{"wrong evaluation version", composite, "index", "5.1.2", "5.1.1", nil, false, []string{"requires index version", "5.1.1", "5.1.2"}},
		{"wrong full index version with equivalent override", composite, "index", "5.1.1", "5.1.2", object{composite: 7}, false, []string{"requires index_version", "5.1.1", "5.1.2"}},
		{"different custom evidence", "synthetic-index", "index", "synthetic-v2", "5.1.2", object{"synthetic-index": 7}, true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agent, _, fleet := singleRouteFleet()
			agent["weight_set"] = "free"
			delete(agent, "weights")
			if tc.override != nil {
				agent["weights"] = tc.override
			}
			point := benchmarkPoint(tc.evidenceID, tc.version, "model", "medium", "5", true)
			point["kind"] = tc.kind
			if tc.indexVersion != "" {
				point["index_version"] = tc.indexVersion
			}
			fleet["evaluation_points"], fleet["reference_population"] = []object{point}, []object{point}
			if tc.wantError != nil {
				requireInputError(t, marshalFixture(t, fleet), tc.wantError...)
				return
			}
			got := evaluateFixture(t, fleet)
			if got.WeightSet != "free" || got.WeightsDifferFromDefault != tc.differs ||
				len(got.Weights) != 1 || got.Weights[0].EvaluationID != tc.evidenceID ||
				got.Weights[0].EvaluationVersion != tc.version || got.Weights[0].Weight.RatString() != "1" ||
				len(got.Ranked) != 1 || got.Ranked[0].WeightedScore.RatString() != "50" {
				t.Fatalf("unexpected free ranking: %+v", got)
			}
		})
	}
}

func TestWeightSetIsPerAgentWithoutFallback(t *testing.T) {
	paid, _, fleet := singleRouteFleet()
	delete(paid, "weights")
	free := fleetAgent("free-writer", nil, "route")
	free["weight_set"] = "free"
	points := []object{
		benchmarkPoint("aa-briefcase", "1.1", "model", "medium", "5", true),
		benchmarkPoint("gdp-pdf", "1.1", "model", "medium", "5", true),
	}
	fleet["agents"] = []object{free, paid}
	fleet["evaluation_points"], fleet["reference_population"] = points, points
	got, err := Evaluate(marshalFixture(t, fleet))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Agents) != 2 || got.Agents[0].WeightSet != "free" || len(got.Agents[0].Ranked) != 0 ||
		len(got.Agents[0].Excluded) != 1 || got.Agents[0].Excluded[0].Reason != "missing-evaluations" ||
		!slices.Equal(got.Agents[0].Excluded[0].MissingEvaluations, []string{"artificial_analysis_intelligence_index"}) ||
		got.Agents[1].WeightSet != "default" || len(got.Agents[1].Ranked) != 1 {
		t.Fatalf("expected only the default agent to rank the route: %+v", got)
	}
}

func TestPointConflictsAcrossCandidateAndReferenceSets(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(object)
		want   []string
	}{
		{"mixed full index versions even across IDs", func(p object) {
			p["evaluation_id"], p["index_version"] = "unused-index", "5.1.2"
		}, []string{"reference_population[0]", "mixed index versions", "5.1.1", "5.1.2"}},
		{"abbreviated index version", func(p object) {
			p["index_version"] = "5.1"
		}, []string{"reference_population[0]", "index_version", "5.1"}},
		{"mixed evaluation versions", func(p object) {
			p["evaluation_version"] = "different-revision"
		}, []string{"mixed evaluation versions", "synthetic-index", "synthetic-index-v1", "different-revision"}},
		{"score direction", func(p object) {
			p["higher_is_better"] = false
		}, []string{"synthetic-index", "conflicting higher_is_better"}},
		{"score scale", func(p object) {
			p["scale"] = object{"unit": "points", "minimum": 1}
		}, []string{"synthetic-index", "conflicting score scales"}},
		{"duplicate score", func(p object) {
			p["aa_model_id"], p["score"] = "model", 12
		}, []string{"synthetic-index", "conflicting duplicate scores", "model", "medium"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agent := fleetAgent("writer", object{"synthetic-index": 1}, "route")
			ref := indexPoint("other", "medium", "11")
			tc.mutate(ref)
			fleet := payload(agent, []object{candidate("route", "model", "medium")},
				[]object{indexPoint("model", "medium", "10")}, []object{ref})
			requireInputError(t, marshalFixture(t, fleet), tc.want...)
		})
	}
}

func TestReferenceRequiredOnlyForAUsedCandidateScore(t *testing.T) {
	agent := fleetAgent("writer", object{"synthetic-index": 1, "latency": 1}, "route")
	route := candidate("route", "model", "medium")
	fleet := payload(agent, []object{route}, []object{indexPoint("model", "medium", "10")}, []object{})
	requireInputError(t, marshalFixture(t, fleet), "writer", "route", "synthetic-index", "no reference_population")

	fleet["evaluation_points"] = []object{indexPoint("model", "high", "10")}
	delete(fleet, "reference_population")
	got := prepareFixture(t, fleet).agents[0].routes[0]
	if got.score != nil || !slices.Equal(got.missingEvaluations, []string{"latency", "synthetic-index"}) {
		t.Fatalf("want both missing IDs and no score, got %+v", got)
	}
}

func TestRankingInputIsStrict(t *testing.T) {
	agent := fleetAgent("writer", nil, "route")
	routes := []object{candidate("route", "model", "medium")}
	base := marshalFixture(t, payload(agent, routes, []object{}, []object{}))
	for _, tc := range []struct {
		old, new, want string
	}{
		{`"agents":`, `"Agents":`, `unknown field "Agents"`},
		{`"agents":`, `"agents":[],"agents":`, `duplicate field "agents"`},
		{`"id":"writer"`, `"id":"writer","edit":true`, `unknown field "edit"`},
		{`"role":"prose"`, `"role":"invented"`, `unknown role "invented"`},
		{`"role":"prose"`, `"role":"prose","scheduling":"urgent"`, `invalid scheduling "urgent"`},
		{`"role":"prose"`, `"role":"prose","weight_set":"other"`, `weight_set: expected "default" or "free", got "other"`},
		{`"role":"prose"`, `"role":"prose","weight_set":""`, `weight_set: expected "default" or "free", got ""`},
		{`"role":"prose"`, `"role":"prose","weight_set":null`, `field "weight_set" cannot be null`},
		{`"role":"prose"`, `"role":"prose","weight_set":1`, `weight_set: json: cannot unmarshal number`},
		{`"role":"prose"`, `"role":"prose","weight_set":"default","weight_set":"free"`, `duplicate field "weight_set"`},
		{`"role":"prose"`, `"role":"prose","weights":null`, `field "weights" cannot be null`},
		{`"role":"prose"`, `"role":"prose","weights":{}`, `weights must have a positive total`},
		{`"role":"prose"`, `"role":"prose","weights":{"a":0}`, `weights must have a positive total`},
		{`"role":"prose"`, `"role":"prose","weights":{"a":-1}`, `weight must be a nonnegative number`},
		{`"role":"prose"`, `"role":"prose","weights":{"a":"1"}`, `weight must be a nonnegative number`},
		{`"role":"prose"`, `"role":"prose","weights":{"a":1,"a":2}`, `duplicate field "a"`},
		{`"role":"prose"`, `"role":"prose","weights":{"a":1e99999999}`, `weight exponent`},
		{`"agent_id":"writer"`, `"agent_id":"another"`, `task_profile.agent_id "another" does not match`},
		{`"candidate_ids":["route"]`, `"candidate_ids":["unknown"]`, `unknown candidate ID "unknown"`},
		{`"candidate_ids":["route"]`, `"candidate_ids":["route","route"]`, `duplicate reachable candidate ID "route"`},
		{`"provider":"synthetic"`, `"providers":"synthetic"`, `identity:`},
		{`"cost_type":"pay-per-token"`, `"cost_type":"pay-per-token","rate_card":{}`, `rate_card:`},
	} {
		t.Run(tc.want, func(t *testing.T) {
			if !bytes.Contains(base, []byte(tc.old)) {
				t.Fatalf("test input missing %q", tc.old)
			}
			requireInputError(t, bytes.Replace(base, []byte(tc.old), []byte(tc.new), 1), tc.want)
		})
	}
	requireInputError(t, append(bytes.Clone(base), []byte(" {}")...), "exactly one JSON object")
	requireInputError(t, []byte("null"), "expected a JSON object")
	fleet := payload(agent, append(routes, candidate("route", "other", "high")), []object{}, []object{})
	requireInputError(t, marshalFixture(t, fleet), `duplicate candidate ID "route"`)
	fleet = payload(agent, routes, []object{}, []object{})
	fleet["agents"] = []object{agent, agent}
	requireInputError(t, marshalFixture(t, fleet), `duplicate agent ID "writer"`)
}

type object = map[string]any

func fleetAgent(id string, weights object, candidateIDs ...string) object {
	a := object{
		"id": id, "role": "prose", "candidate_ids": candidateIDs,
		"task_profile": object{"profile_id": "synthetic:" + id, "agent_id": id, "request_groups": []object{{
			"count": 1, "input_tokens": 5, "cached_input_read_tokens": 0,
			"cache_write_tokens": 0, "output_tokens": 2, "reasoning_tokens": 0,
		}}},
	}
	if weights != nil {
		a["weights"] = weights
	}
	return a
}

func effort(level string) object {
	if level == "" {
		return object{"status": "not-applicable"}
	}
	return object{"status": "applicable", "level": level}
}

func candidate(id, model, level string) object {
	identity := object{"provider": "synthetic", "provider_model_id": "unmapped-model", "effort": effort(level), "status": "unmapped"}
	if model != "" {
		identity["status"], identity["aa_model_id"] = "mapped", model
		identity["provider_model_id"] = model
	}
	return object{"id": id, "identity": identity, "cost_type": "pay-per-token"}
}

func benchmarkPoint(id, version, model, level, score string, higher bool) object {
	return object{
		"aa_model_id": model, "effort": effort(level), "kind": "benchmark",
		"evaluation_id": id, "evaluation_version": version, "score": json.Number(score),
		"scale": object{"unit": "points"}, "higher_is_better": higher,
	}
}

func indexPoint(model, level, score string) object {
	p := benchmarkPoint("synthetic-index", "synthetic-index-v1", model, level, score, true)
	p["kind"], p["index_version"] = "index", "5.1.1"
	return p
}

func latencyPoint(model, level, score string) object {
	return benchmarkPoint("latency", "synthetic-latency-v1", model, level, score, false)
}

func payload(agent object, candidates, points, reference []object) object {
	return object{
		"agents": []object{agent}, "candidates": candidates, "evaluation_points": points, "reference_population": reference,
	}
}

func marshalFixture(t *testing.T, fleet object) []byte {
	t.Helper()
	b, err := json.Marshal(fleet)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func prepareFixture(t *testing.T, fleet object) preparedInput {
	t.Helper()
	got, err := prepare(marshalFixture(t, fleet))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func assertScore(t *testing.T, route scoredRoute, want string) {
	t.Helper()
	if route.score == nil || route.score.RatString() != want || len(route.missingEvaluations) != 0 {
		t.Fatalf("route %q: score = %v, missing = %v; want %s and no missing IDs", route.id, route.score, route.missingEvaluations, want)
	}
}

func requireInputError(t *testing.T, data []byte, substrings ...string) {
	t.Helper()
	got, err := Evaluate(data)
	if err == nil || len(got.Agents) != 0 {
		t.Fatalf("want no result and an input error, got %+v, %v", got, err)
	}
	for _, s := range substrings {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("error %q does not contain %q", err, s)
		}
	}
}
