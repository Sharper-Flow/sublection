package ranking

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestEvaluateExclusions(t *testing.T) {
	for _, tc := range []struct {
		name, reason, detail string
		mutate               func(agent, route, fleet object)
	}{
		{"unmapped", "missing-identity-mapping", "", func(_, route, _ object) {
			route["identity"] = candidate("route", "", "medium")["identity"]
		}},
		{"missing exact effort despite supporting evidence", "missing-evaluations", "", func(_, route, fleet object) {
			route["identity"].(object)["effort"] = effort("high")
			fleet["supporting_evidence"] = []object{{
				"benchmark_id": "synthetic-index", "provider": "synthetic", "provider_model_id": "model",
				"effort": effort("high"), "score": 99, "scale": object{"unit": "points"}, "higher_is_better": true,
				"test_runner": "synthetic lab", "runner_makes_model": false, "sample_size": 10, "source_url": "https://example.com/synthetic",
			}}
		}},
		{"missing rate card", "unknown-cost", "rate card was not supplied", func(_, route, _ object) {
			delete(route, "rate_card")
		}},
		{"unknown price", "unknown-cost", "output price is unavailable", func(_, route, _ object) {
			route["rate_card"].(object)["prices"].(object)["output"] = nil
		}},
		{"rate card at another effort", "unknown-cost", "rate card does not match", func(_, route, _ object) {
			route["rate_card"].(object)["effort"] = effort("high")
		}},
		{"missing subscription terms", "unknown-cost", "subscription terms were not supplied", func(_, route, _ object) {
			useSubscription(route, "model")
			delete(route, "subscription")
		}},
		{"uncovered subscription", "subscription-not-covered", "", func(_, route, _ object) {
			useSubscription(route, "other")
		}},
		{"subscription wrong provider", "subscription-not-covered", "", func(_, route, _ object) {
			useSubscription(route, "model")
			route["subscription"].(object)["provider"] = "other"
		}},
		{"missing deployment", "unknown-cost", "deployment was not supplied", func(_, route, _ object) {
			useDeployment(route, "model", "medium")
			delete(route, "deployment")
		}},
		{"deployment at another effort", "deployment-mismatch", "", func(_, route, _ object) {
			useDeployment(route, "model", "high")
		}},
		{"deployment for another model", "deployment-mismatch", "", func(_, route, _ object) {
			useDeployment(route, "other", "medium")
		}},
		{"deployment concurrency exceeded", "deployment-concurrency", "", func(_, route, _ object) {
			useDeployment(route, "model", "medium")
			route["concurrency"] = 3
		}},
		{"deployment concurrency not stated", "deployment-concurrency", "", func(_, route, _ object) {
			useDeployment(route, "model", "medium")
			delete(route, "concurrency")
		}},
		{"deployment context exceeded including cache writes", "deployment-context", "", func(agent, route, _ object) {
			useDeployment(route, "model", "medium")
			group := agent["task_profile"].(object)["request_groups"].([]object)[0]
			group["cache_write_tokens"] = 1
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agent, route, fleet := singleRouteFleet()
			tc.mutate(agent, route, fleet)
			got := evaluateFixture(t, fleet)
			if len(got.Ranked) != 0 || len(got.Excluded) != 1 {
				t.Fatalf("want one exclusion: %+v", got)
			}
			skip := got.Excluded[0]
			if skip.RouteID != "route" || skip.Reason != tc.reason || !strings.Contains(skip.Detail, tc.detail) {
				t.Fatalf("want %s (%s), got %+v", tc.reason, tc.detail, skip)
			}
			if tc.reason == "missing-evaluations" && !slices.Equal(skip.MissingEvaluations, []string{"synthetic-index"}) {
				t.Fatalf("missing evaluation IDs = %v", skip.MissingEvaluations)
			}
		})
	}
}

func TestEvaluateRejectsInvalidPayload(t *testing.T) {
	for _, tc := range []struct {
		name   string
		want   string
		mutate func(route, fleet object)
	}{
		{"unknown cost type", `unknown cost type "numeric"`, func(route, _ object) {
			route["cost_type"] = "numeric"
		}},
		{"rate card schema violation", "rate_card", func(route, _ object) {
			route["rate_card"] = object{}
		}},
		{"contradictory route terms", "requires only a rate card", func(route, _ object) {
			route["concurrency"] = 2
		}},
		{"different budget currency", `usage currency "EUR" does not match`, func(route, _ object) {
			route["current_usage"] = object{"observed_at": observedAt, "paygo": object{"account_id": "usage", "currency": "EUR"}}
		}},
		{"missing scored reference", "no reference_population", func(_, fleet object) {
			delete(fleet, "reference_population")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, route, fleet := singleRouteFleet()
			tc.mutate(route, fleet)
			got, err := Evaluate(marshalFixture(t, fleet))
			if err == nil || !strings.Contains(err.Error(), "invalid ranking payload:") || !strings.Contains(err.Error(), tc.want) || len(got.Agents) != 0 {
				t.Fatalf("want invalid input error containing %q, got %+v, %v", tc.want, got, err)
			}
		})
	}
}

func TestEvaluateRejectsConflictingTaskProfile(t *testing.T) {
	_, route, fleet := singleRouteFleet()
	route["speed"] = directSpeed("model", "medium", "synthetic:writer", "3")
	second := fleetAgent("other-writer", object{"synthetic-index": 1}, "route")
	profile := second["task_profile"].(object)
	profile["profile_id"] = "synthetic:writer"
	fleet["agents"] = append(fleet["agents"].([]object), second)

	shared, err := Evaluate(marshalFixture(t, fleet))
	if err != nil || len(shared.Agents) != 2 || len(shared.Agents[1].Ranked) != 1 {
		t.Fatalf("matching workloads may share a profile ID: %+v, %v", shared, err)
	}
	time := shared.Agents[1].Ranked[0].Cost.TimePerTaskSeconds
	if time.Value == nil || time.Value.RatString() != "3" {
		t.Fatalf("want shared measurement for matching workloads, got %+v", time)
	}

	profile["request_groups"].([]object)[0]["output_tokens"] = 50
	got, err := Evaluate(marshalFixture(t, fleet))
	if err == nil || !strings.Contains(err.Error(), "conflicting task_profile") ||
		!strings.Contains(err.Error(), "synthetic:writer") || len(got.Agents) != 0 {
		t.Fatalf("want named profile conflict and no ranking, got %+v, %v", got, err)
	}
}

func TestEvaluateSubscriptionExcludesTaskLargerThanFullAllowance(t *testing.T) {
	_, route, fleet := singleRouteFleet() // Five input tokens and two output tokens.
	useSubscription(route, "model")
	route["subscription"].(object)["allowance"] = object{"unit": "tokens", "amount": 6}

	got := evaluateFixture(t, fleet)
	if len(got.Ranked) != 0 || len(got.Excluded) != 1 {
		t.Fatalf("want seven-token task excluded on a six-token plan without usage, got %d ranked and %d excluded", len(got.Ranked), len(got.Excluded))
	}
	skip := got.Excluded[0]
	if skip.RouteID != "route" || skip.Reason != "subscription-allowance" ||
		skip.Detail != "full plan allowance cannot cover one task" || skip.SourceUsage != nil || skip.Cost == nil {
		t.Fatalf("want full allowance exclusion without a usage snapshot: %+v", skip)
	}
	fit, quota := skip.Cost.FitsFullAllowance, skip.Cost.TasksRemaining
	if fit.Value == nil || *fit.Value || quota.Value != nil || quota.UnknownReason != "current subscription usage was not supplied" {
		t.Fatalf("want known false fit and unknown current quota, got fit %+v, quota %+v", fit, quota)
	}
}

func TestEvaluateSubscriptionReportsUnknownFit(t *testing.T) {
	_, route, fleet := singleRouteFleet()
	useSubscription(route, "model")
	route["subscription"].(object)["allowance"] = object{"unit": "unpublished", "amount": nil}

	got := evaluateFixture(t, fleet)
	if len(got.Ranked) != 0 || len(got.Excluded) != 1 {
		t.Fatalf("want one unknown-cost exclusion, got %d ranked and %d excluded", len(got.Ranked), len(got.Excluded))
	}
	skip := got.Excluded[0]
	if skip.RouteID != "route" || skip.Reason != "unknown-cost" ||
		skip.Detail != "plan allowance is unpublished" || skip.Cost == nil {
		t.Fatalf("want unknown cost, not an allowance rejection: %+v", skip)
	}
	fit := skip.Cost.FitsFullAllowance
	if fit.Value != nil || fit.UnknownReason != "plan allowance is unpublished" {
		t.Fatalf("want unknown fit for unpublished allowance: %+v", fit)
	}
}

func TestEvaluateSubscriptionIgnoresUnrelatedRateCard(t *testing.T) {
	_, route, fleet := singleRouteFleet()
	useSubscription(route, "model")
	route["rate_card"] = rateCard("model", "high", "EUR", "100")
	route["speed"] = directSpeed("model", "medium", "synthetic:writer", "3")

	got := evaluateFixture(t, fleet)
	if len(got.Ranked) != 1 || len(got.Excluded) != 0 {
		t.Fatalf("an unrelated per-token rate card must not make a covered subscription unavailable: %+v", got)
	}
	cost := got.Ranked[0].Cost
	if cost.Currency != "USD" || cost.Amount.Value == nil || cost.Amount.Value.RatString() != "7/10" ||
		cost.TimePerTaskSeconds.Value == nil || cost.TimePerTaskSeconds.Value.RatString() != "3" {
		t.Fatalf("want the USD plan fee share and the measurement for the routed workload and effort, got %+v", cost)
	}
}

func TestEvaluateSubscriptionQuota(t *testing.T) {
	for _, tc := range []struct {
		name, remaining, subscription, unit, reset, wantQuota string
	}{
		{"below one task", "6.999", "plan", "tokens", resetsAt, "0"},
		{"exactly one task", "7", "plan", "tokens", resetsAt, "1"},
		{"unknown amount", "", "plan", "tokens", resetsAt, ""},
		{"no usage", "", "", "", "", ""},
		{"stale snapshot", "0", "plan", "tokens", evaluatedAt, ""},
		{"mismatched plan", "0", "other", "tokens", resetsAt, ""},
		{"mismatched unit", "0", "plan", "requests", resetsAt, ""},
		{"no reset after observation", "0", "plan", "tokens", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, route, fleet := singleRouteFleet()
			useSubscription(route, "model")
			fleet["evaluation_time"] = object{"as_of": evaluatedAt}
			if tc.subscription != "" {
				route["current_usage"] = subscriptionUsage(tc.subscription, tc.unit, tc.remaining, tc.reset)
			}
			got := evaluateFixture(t, fleet)
			var source Route
			var quota string
			if tc.wantQuota == "0" {
				if len(got.Excluded) != 1 || len(got.Ranked) != 0 {
					t.Fatalf("want allowance exclusion: %+v", got)
				}
				skip := got.Excluded[0]
				if skip.Reason != "subscription-allowance" || skip.Cost == nil || skip.Cost.ResetsAt.Value == nil ||
					skip.Cost.ResetsAt.Value.Format("2006-01-02T15:04:05Z07:00") != resetsAt {
					t.Fatalf("want exclusion with known reset: %+v", skip)
				}
				source, quota = skip.Route, skip.Cost.TasksRemaining.Value.String()
			} else {
				if len(got.Ranked) != 1 || len(got.Excluded) != 0 {
					t.Fatalf("want usable route: %+v", got)
				}
				ranked := got.Ranked[0]
				source = ranked.Route
				if fit := ranked.Cost.FitsFullAllowance; fit.Value == nil || !*fit.Value {
					t.Fatalf("want known full allowance fit, got %+v", fit)
				}
				if value := ranked.Cost.TasksRemaining.Value; value != nil {
					quota = value.String()
				} else if ranked.Cost.TasksRemaining.UnknownReason == "" {
					t.Fatal("missing unknown quota reason")
				}
			}
			if quota != tc.wantQuota {
				t.Fatalf("quota = %q; want %q", quota, tc.wantQuota)
			}
			if tc.subscription == "" {
				if source.SourceUsage != nil {
					t.Fatalf("unexpected source usage: %+v", source.SourceUsage)
				}
			} else {
				if source.SourceUsage == nil || source.SourceUsage.ObservedAt != observedAt || source.SourceUsage.Subscription == nil {
					t.Fatalf("missing source usage: %+v", source.SourceUsage)
				}
				snapshot := source.SourceUsage.Subscription
				if snapshot.SubscriptionID != tc.subscription || snapshot.Remaining.Unit != tc.unit ||
					(tc.remaining != "" && (snapshot.Remaining.Amount == nil || snapshot.Remaining.Amount.String() != tc.remaining)) {
					t.Fatalf("source snapshot changed: %+v", snapshot)
				}
			}
		})
	}
}

func TestEvaluatePaygoBudget(t *testing.T) {
	for _, tc := range []struct {
		name, spend, budget, status string
	}{
		{"below even though another task costs more", "0.999999999999999999999999999999999999999", "1", "below-budget"},
		{"exactly reached", "100e-2", "1.0", "reached"},
		{"over", "1.000000000000000000000000000000000000001", "1", "reached"},
		{"zero budget", "0", "0", "reached"},
		{"unknown spend", "", "1", "unknown"},
		{"unknown budget", "0", "", "unknown"},
		{"no observation", "", "", "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, route, fleet := singleRouteFleet()
			if tc.spend != "" || tc.budget != "" {
				usage := object{"account_id": "usage", "currency": "USD"}
				if tc.spend != "" {
					usage["spend"] = json.Number(tc.spend)
				}
				if tc.budget != "" {
					usage["budget"] = json.Number(tc.budget)
				}
				route["current_usage"] = object{"observed_at": observedAt, "paygo": usage}
			}
			got := evaluateFixture(t, fleet)
			if tc.status == "reached" {
				if len(got.Ranked) != 0 || len(got.Excluded) != 1 || got.Excluded[0].Reason != "paygo-budget-reached" ||
					got.Excluded[0].Cost == nil || got.Excluded[0].Cost.ResetsAt.Value != nil {
					t.Fatalf("want budget exclusion without reset: %+v", got)
				}
			} else if len(got.Ranked) != 1 || len(got.Excluded) != 0 || got.Ranked[0].PaygoBudgetStatus != tc.status {
				t.Fatalf("want a usable route with budget status %s: %+v", tc.status, got)
			}
		})
	}
}

func TestEvaluatePaygoBudgetObservationTime(t *testing.T) {
	for _, tc := range []struct {
		name, observed, asOf string
		reached              bool
	}{
		{"before evaluation", "2026-04-01t01:30:00+01:00", evaluatedAt, true},
		{"at evaluation", "2026-04-01t01:00:00z", evaluatedAt, true},
		{"after evaluation", "2026-04-01T01:00:01Z", evaluatedAt, false},
		{"subnanosecond after evaluation", "2026-04-01T01:00:00.0000000001Z", evaluatedAt, false},
		{"evaluation has unsupported precision", observedAt, "2026-04-01T01:00:00.0000000001Z", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agent, route, fleet := singleRouteFleet()
			other := candidate("a", "model", "medium")
			other["rate_card"] = route["rate_card"]
			agent["candidate_ids"] = []string{"route", "a"}
			fleet["candidates"] = []object{route, other}
			fleet["evaluation_time"] = object{"as_of": tc.asOf}
			route["current_usage"] = object{
				"observed_at": tc.observed,
				"paygo":       object{"account_id": "usage", "currency": "USD", "spend": 1, "budget": 1},
			}
			got := evaluateFixture(t, fleet)
			if tc.reached {
				if len(got.Ranked) != 1 || got.Ranked[0].RouteID != "a" || len(got.Excluded) != 1 ||
					got.Excluded[0].RouteID != "route" || got.Excluded[0].Reason != "paygo-budget-reached" {
					t.Fatalf("want only the observed spent route excluded, got %+v", got)
				}
			} else if len(got.Excluded) != 0 || len(got.Ranked) != 2 ||
				got.Ranked[0].RouteID != "a" || got.Ranked[1].RouteID != "route" ||
				got.Ranked[1].PaygoBudgetStatus != "unknown" || got.Ranked[1].SourceUsage == nil ||
				got.Ranked[1].SourceUsage.ObservedAt != tc.observed {
				t.Fatalf("want both routes in route ID order and unknown budget status with the source snapshot, got %+v", got)
			}
		})
	}
}

func TestEvaluateTimeBinding(t *testing.T) {
	for _, tc := range []struct {
		name, speedModel, speedEffort, profile, want string
		subscription, deployment                     bool
	}{
		{"known zero", "model", "medium", "synthetic:writer", "0", false, false},
		{"paygo different model", "other", "medium", "synthetic:writer", "", false, false},
		{"paygo different effort", "model", "high", "synthetic:writer", "", false, false},
		{"cardless plan other covered model", "other", "medium", "synthetic:writer", "", true, false},
		{"cardless plan different effort", "model", "high", "synthetic:writer", "", true, false},
		{"cardless plan matching", "model", "medium", "synthetic:writer", "0", true, false},
		{"obsolete profile measurement", "model", "medium", "synthetic:older", "", false, false},
		{"missing speed", "", "", "", "", false, false},
		{"self-hosted at exact limits", "", "", "", "1", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, route, fleet := singleRouteFleet()
			if tc.subscription {
				useSubscription(route, "model", "other")
			}
			if tc.deployment {
				useDeployment(route, "model", "medium")
			}
			if tc.speedModel != "" {
				route["speed"] = directSpeed(tc.speedModel, tc.speedEffort, tc.profile, "0")
			}
			got := evaluateFixture(t, fleet)
			if len(got.Ranked) != 1 || len(got.Excluded) != 0 {
				t.Fatalf("time must not exclude a route: %+v", got)
			}
			time := got.Ranked[0].Cost.TimePerTaskSeconds
			if tc.want == "" {
				if time.Value != nil || time.UnknownReason == "" {
					t.Fatalf("want unknown time, got %+v", time)
				}
			} else if time.Value == nil || time.Value.RatString() != tc.want {
				t.Fatalf("want time %s, got %+v", tc.want, time)
			}
		})
	}
}

func TestEvaluateDominanceAndStableOrder(t *testing.T) {
	// The leading model's two routes have the same score and price, but
	// different times. Only strict score or price improvements dominate.
	var ids []string
	var routes, points []object
	for _, tc := range []struct {
		id, model, score, currency, price, time string
	}{
		{"z-usd", "low", "1", "USD", "1", "9"},
		{"b-twin", "high", "9", "USD", "1", "4"},
		{"a-first", "high", "9", "USD", "1", "5"},
		{"c-eur", "low", "1", "EUR", "1", "4"},
		{"d-free", "mid", "5", "JPY", "0", "8"},
		{"e-no-time", "low", "1", "USD", "1", ""},
		{"f-cheap", "high", "9", "USD", "2", "7"},
		{"g-foreign", "high", "9", "EUR", "1", "2"},
	} {
		ids = append(ids, tc.id)
		route := candidate(tc.id, tc.model, "medium")
		route["rate_card"] = rateCard(tc.model, "medium", tc.currency, tc.price)
		if tc.time != "" {
			route["speed"] = directSpeed(tc.model, "medium", "synthetic:writer", tc.time)
		}
		routes, points = append(routes, route), append(points, indexPoint(tc.model, "medium", tc.score))
	}
	agent := fleetAgent("writer", object{"synthetic-index": 1}, ids...)
	fleet := payload(agent, routes, points, []object{indexPoint("ref-a", "medium", "3"), indexPoint("ref-b", "medium", "7")})
	got := evaluateFixture(t, fleet)
	if len(got.Ranked) != len(routes) || len(got.Excluded) != 0 {
		t.Fatalf("expected all routes ranked: %+v", got)
	}
	for i, want := range []struct{ id, dominator, delta string }{
		{"a-first", "", ""}, {"b-twin", "", ""}, {"f-cheap", "a-first", "2"}, {"g-foreign", "", ""},
		{"d-free", "", ""}, {"c-eur", "g-foreign", "2"}, {"e-no-time", "a-first", ""}, {"z-usd", "a-first", "4"},
	} {
		entry := got.Ranked[i]
		var delta string
		if entry.TimeDifferenceSeconds != nil {
			delta = entry.TimeDifferenceSeconds.RatString()
		}
		if entry.RouteID != want.id || entry.Dominated != (want.dominator != "") || entry.DominatingRouteID != want.dominator || delta != want.delta {
			t.Fatalf("position %d: want %+v, got %s / %s / %s", i, want, entry.RouteID, entry.DominatingRouteID, delta)
		}
	}
	// Without a higher scoring comparable-currency route, a free route in
	// another currency can still dominate. This difference is negative.
	agent["candidate_ids"] = []string{"c-eur", "d-free"}
	got = evaluateFixture(t, fleet)
	entry := got.Ranked[1]
	if !entry.Dominated || entry.DominatingRouteID != "d-free" || entry.TimeDifferenceSeconds == nil || entry.TimeDifferenceSeconds.RatString() != "-4" {
		t.Fatalf("want currency-neutral dominance by a slower zero-cost route: %+v", entry)
	}
}

func TestEvaluateDoesNotCompareRoundedValues(t *testing.T) {
	agent := fleetAgent("writer", object{"synthetic-index": 1, "latency": json.Number("1e-50")}, "a", "z", "zz")
	routes := []object{candidate("a", "lower", "medium"), candidate("z", "higher", "medium"), candidate("zz", "higher", "medium")}
	for _, route := range routes {
		useSubscription(route, route["identity"].(object)["provider_model_id"].(string))
		route["subscription"].(object)["allowance"] = object{"unit": "tokens", "amount": 9}
	}
	routes[2]["subscription"].(object)["fee"] = object{"amount": json.Number("1.0000000000000000000000000000000000000001"), "currency": "USD"}
	points := []object{
		indexPoint("lower", "medium", "3"), indexPoint("higher", "medium", "3"),
		latencyPoint("lower", "medium", "10"), latencyPoint("higher", "medium", "1"),
	}
	ref := []object{
		indexPoint("ref-a", "medium", "2"), indexPoint("ref-b", "medium", "4"), indexPoint("ref-c", "medium", "6"),
		latencyPoint("ref-a", "medium", "5"),
	}
	got := evaluateFixture(t, payload(agent, routes, points, ref))
	if len(got.Ranked) != 3 {
		t.Fatalf("want three ranked routes: %+v", got)
	}
	first, second, third := got.Ranked[0], got.Ranked[1], got.Ranked[2]
	if first.RouteID != "z" || second.RouteID != "zz" || third.RouteID != "a" || first.Dominated ||
		second.DominatingRouteID != "z" || third.DominatingRouteID != "z" {
		t.Fatalf("ranking and dominance must use exact values, got %+v", got.Ranked)
	}
}

func TestEvaluateReportDefaultsWithoutPreferringAllowance(t *testing.T) {
	agent := fleetAgent("leader", nil, "b", "a")
	agent["role"] = "lead"
	points := []object{
		benchmarkPoint("aa-briefcase", "1.1", "model", "medium", "8", true),
		benchmarkPoint("automationbench-aa", "1.5", "model", "medium", "3", true),
	}
	routes := []object{candidate("b", "model", "medium"), candidate("a", "model", "medium")}
	for _, route := range routes {
		useSubscription(route, "model")
	}
	fleet := payload(agent, routes, points, points)
	fleet["evaluation_time"] = object{"as_of": evaluatedAt}
	for i, route := range routes {
		route["current_usage"] = subscriptionUsage("plan", "tokens", "7", "2026-04-01T01:00:01Z")
		delete(routes[1-i], "current_usage")
		got := evaluateFixture(t, fleet)
		if got.WeightsDifferFromDefault || len(got.Weights) != 2 ||
			got.Weights[0].EvaluationID != "aa-briefcase" || got.Weights[0].EvaluationVersion != "1.1" || got.Weights[0].Weight.RatString() != "13/20" ||
			got.Weights[1].EvaluationID != "automationbench-aa" || got.Weights[1].EvaluationVersion != "1.5" || got.Weights[1].Weight.RatString() != "7/20" {
			t.Fatalf("want actual catalog defaults: %+v", got.Weights)
		}
		if len(got.Ranked) != 2 || got.Ranked[0].RouteID != "a" || got.Ranked[1].RouteID != "b" ||
			got.Ranked[0].Dominated || got.Ranked[1].Dominated {
			t.Fatalf("allowance on route %q must not break score and price ties: %+v", route["id"], got.Ranked)
		}
	}
}

const (
	observedAt  = "2026-04-01T00:00:00Z"
	evaluatedAt = "2026-04-01T01:00:00Z"
	resetsAt    = "2026-04-01T02:00:00Z"
)

func singleRouteFleet() (object, object, object) {
	agent := fleetAgent("writer", object{"synthetic-index": 1}, "route")
	route := candidate("route", "model", "medium")
	route["rate_card"] = rateCard("model", "medium", "USD", "1")
	points := []object{indexPoint("model", "medium", "5")}
	return agent, route, payload(agent, []object{route}, points, points)
}

func evaluateFixture(t *testing.T, fleet object) AgentResult {
	t.Helper()
	got, err := Evaluate(marshalFixture(t, fleet))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Agents) != 1 {
		t.Fatalf("want one agent, got %+v", got)
	}
	return got.Agents[0]
}

func rateCard(model, level, currency, rate string) object {
	return object{
		"provider": "synthetic", "provider_model_id": model, "effort": effort(level),
		"currency": currency, "prices": object{
			"input": json.Number(rate), "output": json.Number(rate), "cached_input_read": nil,
			"cache_write": nil, "reasoning_billing": "included-in-output", "reasoning": nil,
		},
	}
}

func useSubscription(route object, models ...string) {
	delete(route, "rate_card")
	route["cost_type"] = "subscription"
	route["subscription"] = object{
		"subscription_id": "plan", "provider": "synthetic", "covered_models": models,
		"fee": object{"amount": 1, "currency": "USD"}, "billing_period": object{"unit": "month", "count": 1},
		"allowance": object{"unit": "tokens", "amount": 10}, "reset_window": nil, "overage": object{"mode": "blocked"},
	}
}

func useDeployment(route object, model, level string) {
	delete(route, "rate_card")
	route["cost_type"], route["concurrency"] = "self-hosted", 2
	route["deployment"] = object{
		"deployment_id": "local", "provider_model_id": model, "effort": effort(level), "concurrency_limit": 2,
		"context_limit_tokens": 7, "total_output_tokens_per_second_by_concurrency": object{"1": 2, "2": 4},
	}
}

func directSpeed(model, level, profile, seconds string) object {
	return object{
		"provider": "synthetic", "provider_model_id": model, "effort": effort(level),
		"time_per_task_seconds": object{"value": json.Number(seconds), "source": "synthetic measurement", "task_profile_id": profile},
	}
}

func subscriptionUsage(plan, unit, remaining, reset string) object {
	var amount, nextReset any
	if remaining != "" {
		amount = json.Number(remaining)
	}
	if reset != "" {
		nextReset = reset
	}
	return object{
		"observed_at": observedAt, "subscription": object{
			"subscription_id": plan, "remaining": object{"unit": unit, "amount": amount}, "resets_at": nextReset,
		},
	}
}
