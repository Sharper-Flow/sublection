package cost_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Sharper-Flow/sublection/cost"
	"github.com/Sharper-Flow/sublection/schema"
)

func remoteSpeed() *schema.Speed {
	return &schema.Speed{
		Provider: "provider", ProviderModelID: "example-model", Effort: effort,
		OutputTokensPerSecond:   &schema.SpeedMeasure{Value: "4", Source: "synthetic"},
		TimeToFirstTokenSeconds: &schema.SpeedMeasure{Value: "0.25", Source: "synthetic"},
		TimePerTaskSeconds: &schema.TaskTimeMeasure{
			SpeedMeasure: schema.SpeedMeasure{Value: "12", Source: "synthetic"}, TaskProfileID: "test:task",
		},
	}
}

func TestRemoteSpeedUsesExactProfileThenThroughput(t *testing.T) {
	in := paygo(workload(), schema.TokenPrices{})
	in.Speed = remoteSpeed()
	assertDecimal(t, result(t, in).TimePerTaskSeconds, "12")
	in.Speed.TimePerTaskSeconds.TaskProfileID = "test:other-task"
	// Two requests generate 28 output tokens total and each has first-token latency.
	assertDecimal(t, result(t, in).TimePerTaskSeconds, "7.5")
	in.Speed.TimeToFirstTokenSeconds = &schema.SpeedMeasure{Value: "0", Source: "synthetic"}
	assertDecimal(t, result(t, in).TimePerTaskSeconds, "7")
	in.Speed.TimeToFirstTokenSeconds = nil // Unmeasured latency is not zero.
	assertUnknown(t, result(t, in).TimePerTaskSeconds, "time to first token")
	in.Speed.OutputTokensPerSecond = nil
	assertUnknown(t, result(t, in).TimePerTaskSeconds, "different task profile")
	in.Speed.TimePerTaskSeconds = nil
	assertUnknown(t, result(t, in).TimePerTaskSeconds, "throughput")
}

func TestRemoteSpeedEvidenceMatchesThePricedModel(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*schema.Speed)
	}{
		{"provider", func(s *schema.Speed) { s.Provider = "other" }},
		{"model", func(s *schema.Speed) { s.ProviderModelID = "other" }},
		{"effort", func(s *schema.Speed) { s.Effort.Level = "other" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := paygo(workload(), schema.TokenPrices{})
			in.Speed = remoteSpeed()
			tc.change(in.Speed)
			assertUnknown(t, result(t, in).TimePerTaskSeconds, "does not match")
		})
	}
	in := planInput("tokens", "124", "3")
	in.Speed = remoteSpeed()
	in.Speed.Effort.Level = "caller-selected"
	assertDecimal(t, result(t, in).TimePerTaskSeconds, "12")
	in.Speed.ProviderModelID = "uncovered-model"
	assertUnknown(t, result(t, in).TimePerTaskSeconds, "covered model")
	in.Speed.ProviderModelID = "example-model"
	in.Speed.Provider = "other-provider"
	assertUnknown(t, result(t, in).TimePerTaskSeconds, "does not match")
}

func TestSelfHostedTimeUsesMeasuredConcurrencyAndFeeStaysZero(t *testing.T) {
	in := cost.Input{
		CostType: cost.SelfHosted, Profile: workload(), Concurrency: 2,
		Deployment: &schema.SelfHostedDeployment{
			DeploymentID: "self", ProviderModelID: "example-model", Effort: effort, ConcurrencyLimit: 3, ContextLimitTokens: 100,
			TotalOutputTokensPerSecondByConcurrency: map[schema.Count]json.Number{1: "7", 2: "8"},
		},
	}
	got := result(t, in)
	assertDecimal(t, got.Amount, "0")
	assertDecimal(t, got.TimePerTaskSeconds, "7")
	assertUnknown(t, got.TasksRemaining, "not-applicable")
	assertUnknown(t, got.ResetsAt, "not-applicable")
	wire, err := json.Marshal(got)
	if err != nil || string(wire) != `{"cost_type":"self-hosted","amount":{"value":0},"time_per_task_seconds":{"value":7},"fits_full_allowance":{"value":null,"unknown_reason":"not-applicable"},"tasks_remaining":{"value":null,"unknown_reason":"not-applicable"},"resets_at":{"value":null,"unknown_reason":"not-applicable"}}` {
		t.Fatalf("unexpected self-hosted JSON %s: %v", wire, err)
	}

	in.Concurrency = 1
	assertDecimal(t, result(t, in).TimePerTaskSeconds, "4")
	for _, c := range []schema.Count{-1, 0, 3, 4} {
		in.Concurrency = c
		got = result(t, in)
		assertDecimal(t, got.Amount, "0")
		assertUnknown(t, got.TimePerTaskSeconds, "concurrency")
	}
}

func TestRouteValidationRejectsConflictingTypedInputs(t *testing.T) {
	for _, tc := range []struct {
		name          string
		change        func(*cost.Input)
		errorContains string
	}{
		{"unknown route", func(in *cost.Input) { in.CostType = "other" }, "unknown cost type"},
		{"missing card", func(in *cost.Input) { in.RateCard = nil }, "requires only"},
		{"both terms", func(in *cost.Input) { in.Subscription = &schema.Subscription{} }, "requires only"},
		{"remote concurrency", func(in *cost.Input) { in.Concurrency = 1 }, "no concurrency"},
		{"wrong usage", func(in *cost.Input) {
			in.CurrentUsage = &schema.CurrentUsage{Subscription: &schema.SubscriptionUsage{}}
		}, "paygo current usage"},
		{"both usage kinds", func(in *cost.Input) {
			in.CurrentUsage = &schema.CurrentUsage{Subscription: &schema.SubscriptionUsage{}, Paygo: &schema.PaygoUsage{Currency: "USD"}}
		}, "paygo current usage"},
		{"different currency", func(in *cost.Input) {
			in.CurrentUsage = &schema.CurrentUsage{Paygo: &schema.PaygoUsage{Currency: "EUR"}}
		}, "does not match rate card currency"},
		{"negative token count", func(in *cost.Input) { in.Profile.RequestGroups[0].InputTokens = -1 }, "invalid token count"},
		{"invalid tier order", func(in *cost.Input) {
			in.RateCard.Tiers = &schema.PriceTiers{AppliesTo: "whole-request", Bands: []schema.PriceBand{
				{AbovePromptTokens: 10}, {AbovePromptTokens: 9},
			}}
		}, "non-increasing"},
		{"invalid excess allocation", func(in *cost.Input) {
			in.RateCard.Tiers = &schema.PriceTiers{AppliesTo: "excess-only", Bands: []schema.PriceBand{{AbovePromptTokens: 10}}}
		}, "allocation rule"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := paygo(workload(), schema.TokenPrices{})
			tc.change(&in)
			_, err := cost.Calculate(in)
			if err == nil || !strings.Contains(err.Error(), tc.errorContains) {
				t.Fatalf("got %v, want an error containing %q", err, tc.errorContains)
			}
		})
	}
	in := planInput("tokens", "124", "3")
	in.CurrentUsage = &schema.CurrentUsage{Paygo: &schema.PaygoUsage{Currency: "EUR"}}
	if _, err := cost.Calculate(in); err == nil {
		t.Fatal("subscription accepted paygo usage")
	}
}

func TestPaygoUsageDoesNotSetATaskBudget(t *testing.T) {
	in := paygo(profile(schema.RequestGroup{Count: 1, InputTokens: 1_000_000}), schema.TokenPrices{Input: number("7")})
	in.CurrentUsage = &schema.CurrentUsage{ObservedAt: observation, Paygo: &schema.PaygoUsage{
		AccountID: "account", Currency: "USD", Spend: number("100"), Budget: number("100"),
	}}
	in.EvaluationTime = &schema.EvaluationTime{AsOf: asOf}
	got := result(t, in)
	assertDecimal(t, got.Amount, "7")
	assertUnknown(t, got.TasksRemaining, "not-applicable")
	assertUnknown(t, got.ResetsAt, "not-applicable")
}
