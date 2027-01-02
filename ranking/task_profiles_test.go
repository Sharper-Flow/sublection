package ranking

import (
	"encoding/json"
	"testing"

	"github.com/Sharper-Flow/sublection/cost"
)

func TestEvaluateSelectsTaskProfiles(t *testing.T) {
	agent := fleetAgent("writer", object{"synthetic-index": 1}, "medium", "high", "high-twin", "unmeasured-effort", "unmeasured-model")
	routes := []object{
		candidate("medium", "cedar", "medium"),
		candidate("high", "cedar", "high"),
		candidate("high-twin", "cedar", "high"),
		candidate("unmeasured-effort", "cedar", "low"),
		candidate("unmeasured-model", "pine", "medium"),
	}
	for _, route := range routes {
		id := route["identity"].(object)
		model, level := id["provider_model_id"].(string), id["effort"].(object)["level"].(string)
		rates := rateCard(model, level, "USD", "1000000")
		rates["prices"].(object)["output"] = 2_000_000
		route["rate_card"] = rates
	}
	routes[2]["rate_card"].(object)["prices"].(object)["input"] = 2_000_000
	routes[1]["speed"] = directSpeed("cedar", "high", "writer:high", "6")
	routes[2]["speed"] = directSpeed("cedar", "high", "writer:high", "5")
	points := []object{
		indexPoint("cedar", "medium", "7"), indexPoint("cedar", "high", "9"),
		indexPoint("cedar", "low", "5"), indexPoint("pine", "medium", "3"),
	}
	ref := []object{
		indexPoint("a", "medium", "2"), indexPoint("b", "medium", "4"),
		indexPoint("c", "medium", "6"), indexPoint("d", "medium", "8"),
	}
	fleet := payload(agent, routes, points, ref)
	legacy := evaluateFixture(t, fleet)
	if len(legacy.Ranked) != 5 || legacy.Ranked[0].RouteID != "high" ||
		taskProfileDecimal(legacy.Ranked[0].Cost.Amount.Value) != "9" {
		t.Fatalf("unexpected legacy ranking: %+v", legacy)
	}
	medium := legacy.Ranked[2]
	if medium.RouteID != "medium" || taskProfileDecimal(medium.Cost.Amount.Value) != "9" || medium.DominatingRouteID != "high" {
		t.Fatalf("shared workload makes high dominate medium at $9: %+v", medium)
	}

	agent["task_profiles"] = []object{taskProfileOverride("cedar", "high", "writer:high", 6)}
	got := evaluateFixture(t, fleet)
	if len(got.Ranked) != 5 || len(got.Excluded) != 0 {
		t.Fatalf("want five ranked routes: %+v", got)
	}
	for i, want := range []struct{ id, score, amount, profile, source, duration, dominator string }{
		{"high", "100", "17", "writer:high", "measured", "6", ""},
		{"high-twin", "100", "22", "writer:high", "measured", "5", "high"},
		{"medium", "75", "9", "synthetic:writer", "shared-estimate", "", ""},
		{"unmeasured-effort", "50", "9", "synthetic:writer", "shared-estimate", "", "medium"},
		{"unmeasured-model", "25", "9", "synthetic:writer", "shared-estimate", "", "medium"},
	} {
		r := got.Ranked[i]
		if r.RouteID != want.id || r.WeightedScore.RatString() != want.score || r.Cost.Currency != "USD" ||
			taskProfileDecimal(r.Cost.Amount.Value) != want.amount || taskProfileDecimal(r.Cost.TimePerTaskSeconds.Value) != want.duration ||
			r.Dominated != (want.dominator != "") || r.DominatingRouteID != want.dominator {
			t.Fatalf("route %d: want %+v, got %+v", i, want, r)
		}
		assertTaskProfile(t, r.Route, want.profile, want.source)
	}
	assertTaskProfile(t, medium.Route, "synthetic:writer", "shared-estimate")
}

func TestEvaluateTaskProfileControlsQuotaAndContext(t *testing.T) {
	agent, plan, fleet := singleRouteFleet()
	agent["candidate_ids"] = []string{"route", "local"}
	agent["task_profiles"] = []object{taskProfileOverride("model", "medium", "writer:measured", 6)}
	useSubscription(plan, "model")
	plan["speed"] = directSpeed("model", "medium", "writer:measured", "6")
	plan["current_usage"] = subscriptionUsage("plan", "tokens", "10", resetsAt)
	fleet["evaluation_time"] = object{"as_of": evaluatedAt}

	local := candidate("local", "model", "medium")
	useDeployment(local, "model", "medium")
	local["deployment"].(object)["context_limit_tokens"] = 10
	fleet["candidates"] = []object{plan, local}
	got := evaluateFixture(t, fleet)
	if len(got.Ranked) != 0 || len(got.Excluded) != 2 ||
		got.Excluded[0].RouteID != "local" || got.Excluded[0].Reason != "deployment-context" ||
		got.Excluded[1].RouteID != "route" || got.Excluded[1].Reason != "subscription-allowance" {
		t.Fatalf("11 measured tokens should exceed both 10-token limits: %+v", got)
	}
	for _, r := range got.Excluded {
		assertTaskProfile(t, r.Route, "writer:measured", "measured")
	}
	quota := got.Excluded[1].Cost
	if quota == nil || quota.FitsFullAllowance.Value == nil || *quota.FitsFullAllowance.Value ||
		taskProfileDecimal(quota.AllowanceConsumption.Value.Value) != "11" ||
		quota.TasksRemaining.Value == nil || quota.TasksRemaining.Value.Sign() != 0 ||
		taskProfileDecimal(quota.TimePerTaskSeconds.Value) != "6" {
		t.Fatalf("want measured consumption, duration and quota on excluded plan: %+v", quota)
	}

	local["deployment"].(object)["context_limit_tokens"] = 11
	plan["subscription"].(object)["allowance"] = object{"unit": "tokens", "amount": 22}
	got = evaluateFixture(t, fleet)
	if len(got.Ranked) != 1 || got.Ranked[0].RouteID != "local" || len(got.Excluded) != 1 ||
		got.Excluded[0].RouteID != "route" || got.Excluded[0].Reason != "subscription-allowance" ||
		got.Excluded[0].Detail != "remaining allowance cannot cover one task" {
		t.Fatalf("full allowance fits, but 10 remaining tokens should still exclude the plan: %+v", got)
	}
	plan["current_usage"] = subscriptionUsage("plan", "tokens", "22", resetsAt)
	got = evaluateFixture(t, fleet)
	if len(got.Ranked) != 2 || len(got.Excluded) != 0 {
		t.Fatalf("11 measured tokens should fit both raised limits: %+v", got)
	}
	// Two occupied slots at 4 output tokens/s give each slot 2 tokens/s.
	if r := got.Ranked[0]; r.RouteID != "local" || taskProfileDecimal(r.Cost.TimePerTaskSeconds.Value) != "3" {
		t.Fatalf("want measured throughput duration: %+v", r)
	}
	if r := got.Ranked[1]; r.RouteID != "route" || r.Cost.FitsFullAllowance.Value == nil || !*r.Cost.FitsFullAllowance.Value ||
		r.Cost.TasksRemaining.Value == nil || r.Cost.TasksRemaining.Value.String() != "2" || taskProfileDecimal(r.Cost.Amount.Value) != "1/2" {
		t.Fatalf("want two measured tasks left and half the $1 fee per task: %+v", r)
	}
}

func TestEvaluateRejectsInvalidTaskProfiles(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(object, object, object, object)
		want   []string
	}{
		{"duplicate selector", func(agent, _, _, measured object) {
			agent["task_profiles"] = []object{measured, measured}
		}, []string{"task_profiles[1]", "duplicate", "model", "medium"}},
		{"conflicting shared ID", func(_, _, _, measured object) {
			measured["task_profile"].(object)["profile_id"] = "synthetic:writer"
		}, []string{"conflicting task_profile", "synthetic:writer"}},
		{"conflicting measured ID across agents", func(_, _, fleet, _ object) {
			next := fleetAgent("other", object{"synthetic-index": 1}, "route")
			second := taskProfileOverride("model", "medium", "writer:measured", 7)
			second["task_profile"].(object)["agent_id"] = "other"
			next["task_profiles"] = []object{second}
			fleet["agents"] = append(fleet["agents"].([]object), next)
		}, []string{"conflicting task_profile", "writer:measured", "other"}},
		{"defined but unreachable", func(_, _, fleet, measured object) {
			fleet["candidates"] = append(fleet["candidates"].([]object), candidate("high", "model", "high"))
			measured["effort"] = effort("high")
		}, []string{"task_profiles[0]", "no reachable candidate", "high"}},
		{"AA alias is not provider model", func(_, route, _, measured object) {
			route["identity"].(object)["provider_model_id"] = "provider-model"
			measured["provider_model_id"] = "model"
		}, []string{"task_profiles[0]", "no reachable candidate", "model"}},
		{"provider must match", func(_, _, _, measured object) {
			measured["provider"] = "other"
		}, []string{"task_profiles[0]", "no reachable candidate", "other"}},
		{"partial effort", func(_, _, _, measured object) {
			measured["effort"] = object{"status": "applicable"}
		}, []string{"task_profiles[0]", "effort", "level"}},
		{"unexpected effort level", func(_, _, _, measured object) {
			measured["effort"] = object{"status": "not-applicable", "level": "medium"}
		}, []string{"task_profiles[0]", "effort"}},
		{"unknown selector field", func(_, _, _, measured object) {
			measured["aa_model_id"] = "model"
		}, []string{"task_profiles[0]", `unknown field "aa_model_id"`}},
		{"wrong agent", func(_, _, _, measured object) {
			measured["task_profile"].(object)["agent_id"] = "other"
		}, []string{"task_profiles[0]", `task_profile.agent_id "other" does not match`}},
		{"missing fallback", func(agent, _, _, _ object) {
			delete(agent, "task_profile")
		}, []string{"task_profile", "required"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agent, route, fleet := singleRouteFleet()
			measured := taskProfileOverride("model", "medium", "writer:measured", 6)
			agent["task_profiles"] = []object{measured}
			tc.change(agent, route, fleet, measured)
			requireInputError(t, marshalFixture(t, fleet), tc.want...)
		})
	}
}

func TestEvaluateIdenticalTaskProfileIDCanBeReused(t *testing.T) {
	agent, route, fleet := singleRouteFleet()
	// One workload ID may back multiple selectors and multiple agents. The
	// output source describes how this agent selected the workload.
	second := fleetAgent("other", object{"synthetic-index": 1}, "route")
	second["task_profile"].(object)["profile_id"] = "synthetic:writer"
	agent["task_profiles"] = []object{
		taskProfileOverride("model", "medium", "synthetic:writer", 2),
		taskProfileOverride("other-model", "", "synthetic:writer", 2),
	}
	agent["candidate_ids"] = []string{"route", "no-effort"}
	fleet["candidates"] = []object{route, candidate("no-effort", "other-model", "")}
	fleet["agents"] = []object{agent, second}
	got, err := Evaluate(marshalFixture(t, fleet))
	if err != nil {
		t.Fatal(err)
	}
	first, other := got.Agents[0], got.Agents[1]
	assertTaskProfile(t, first.Ranked[0].Route, "synthetic:writer", "measured")
	if len(first.Excluded) != 1 || first.Excluded[0].Reason != "missing-evaluations" || first.Excluded[0].Cost != nil {
		t.Fatalf("want an exclusion before cost calculation: %+v", first.Excluded)
	}
	assertTaskProfile(t, first.Excluded[0].Route, "synthetic:writer", "measured")
	assertTaskProfile(t, other.Ranked[0].Route, "synthetic:writer", "shared-estimate")
}

func taskProfileOverride(model, level, id string, outputTokens int) object {
	profile := fleetAgent("writer", nil)["task_profile"].(object)
	profile["profile_id"] = id
	profile["request_groups"].([]object)[0]["output_tokens"] = outputTokens
	return object{"provider": "synthetic", "provider_model_id": model, "effort": effort(level), "task_profile": profile}
}

func assertTaskProfile(t *testing.T, route Route, id, source string) {
	t.Helper()
	var fields struct {
		ID     string `json:"task_profile_id"`
		Source string `json:"task_profile_source"`
	}
	data, err := json.Marshal(route)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	if fields.ID != id || fields.Source != source {
		t.Fatalf("route %q: want profile %q (%s), got %+v", route.RouteID, id, source, fields)
	}
}
func taskProfileDecimal(value *cost.Decimal) string {
	if value == nil {
		return ""
	}
	return value.RatString()
}
