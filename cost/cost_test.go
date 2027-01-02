package cost_test

import (
	"encoding/json"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/Sharper-Flow/sublection/cost"
	"github.com/Sharper-Flow/sublection/schema"
)

var effort = schema.Effort{Status: "applicable", Level: "moderate"}

func number(s string) *json.Number {
	n := json.Number(s)
	return &n
}

func profile(groups ...schema.RequestGroup) schema.TaskTokenProfile {
	return schema.TaskTokenProfile{ProfileID: "test:task", AgentID: "agent", RequestGroups: groups}
}

func workload() schema.TaskTokenProfile {
	return profile(schema.RequestGroup{
		Count: 2, InputTokens: 10, CachedInputReadTokens: 3, CacheWriteTokens: 4, OutputTokens: 6, ReasoningTokens: 8,
	})
}

func paygo(p schema.TaskTokenProfile, prices schema.TokenPrices) cost.Input {
	return cost.Input{CostType: cost.PayPerToken, Profile: p, RateCard: &schema.ModelRateCard{
		Provider: "provider", ProviderModelID: "example-model", Effort: effort, Currency: "USD", Prices: prices,
	}}
}

func result(t *testing.T, in cost.Input) cost.Result {
	t.Helper()
	r, err := cost.Calculate(in)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func assertDecimal(t *testing.T, got cost.Value[cost.Decimal], want string) {
	t.Helper()
	r, ok := new(big.Rat).SetString(want)
	if !ok {
		t.Fatalf("invalid expected decimal %q", want)
	}
	if got.Value == nil || got.Value.Cmp(r) != 0 || got.UnknownReason != "" {
		t.Fatalf("got %+v, want exact %s", got, want)
	}
}

func assertUnknown[T any](t *testing.T, got cost.Value[T], reason string) {
	t.Helper()
	if got.Value != nil || got.UnknownReason == "" || !strings.Contains(got.UnknownReason, reason) {
		t.Fatalf("got %+v, want unknown with reason containing %q", got, reason)
	}
}

func assertFit(t *testing.T, got cost.Value[bool], want bool) {
	t.Helper()
	if got.Value == nil || *got.Value != want || got.UnknownReason != "" {
		t.Fatalf("fit = %+v, want %t", got, want)
	}
}

func TestPayPerTokenChargesDisjointClasses(t *testing.T) {
	in := paygo(workload(), schema.TokenPrices{
		Input: number("2"), CachedInputRead: number("3"), CacheWrite: number("5"),
		Output: number("7"), ReasoningBilling: "separate", Reasoning: number("11"),
	})
	got := result(t, in)
	assertDecimal(t, got.Amount, "0.000358")
	if got.CostType != cost.PayPerToken || got.Currency != "USD" {
		t.Fatalf("unexpected route or currency: %+v", got)
	}
	assertUnknown(t, got.TimePerTaskSeconds, "speed evidence")
	assertUnknown(t, got.TasksRemaining, "not-applicable")
	assertUnknown(t, got.ResetsAt, "not-applicable")
}

func TestMissingPriceDependsOnBilledTokens(t *testing.T) {
	in := paygo(profile(schema.RequestGroup{Count: 5}), schema.TokenPrices{ReasoningBilling: "unknown"})
	assertDecimal(t, result(t, in).Amount, "0")
	g := &in.Profile.RequestGroups[0]
	g.InputTokens = 1
	assertUnknown(t, result(t, in).Amount, "input price")
	g.InputTokens = 0
	g.ReasoningTokens = 1
	assertUnknown(t, result(t, in).Amount, "reasoning billing")
	in.RateCard.Prices.ReasoningBilling = "included-in-output"
	assertUnknown(t, result(t, in).Amount, "output price")
	in.RateCard.Prices.Output = number("0")
	assertDecimal(t, result(t, in).Amount, "0")
	in.RateCard.Prices.ReasoningBilling = "separate"
	assertUnknown(t, result(t, in).Amount, "reasoning price")
}

func TestWholeRequestTierExclusivePerRequest(t *testing.T) {
	in := paygo(profile(
		schema.RequestGroup{Count: 2, InputTokens: 10, CachedInputReadTokens: 5, OutputTokens: 3, ReasoningTokens: 2},
		schema.RequestGroup{Count: 1, InputTokens: 11, CachedInputReadTokens: 5, OutputTokens: 3, ReasoningTokens: 2},
	), schema.TokenPrices{Input: number("2"), CachedInputRead: number("3"), Output: number("7"), ReasoningBilling: "included-in-output"})
	in.RateCard.Tiers = &schema.PriceTiers{AppliesTo: "whole-request", Bands: []schema.PriceBand{
		{AbovePromptTokens: 10, Prices: schema.TokenPrices{
			Input: number("4"), CachedInputRead: number("6"), Output: number("11"), ReasoningBilling: "separate", Reasoning: number("13"),
		}},
		{AbovePromptTokens: 15, Prices: schema.TokenPrices{
			Input: number("20"), CachedInputRead: number("30"), Output: number("40"), ReasoningBilling: "included-in-output",
		}},
	}}
	// Ten input tokens are still base; eleven trigger the first band.
	assertDecimal(t, result(t, in).Amount, "0.000273")
	// Counting cache gives prompt sizes 15 and 16, at and above the second threshold.
	in.RateCard.Tiers.IncludeCachedTokens = true
	assertDecimal(t, result(t, in).Amount, "0.000828")
}

func TestExcessTierUsesProviderOrderAndIndependentRates(t *testing.T) {
	in := paygo(profile(schema.RequestGroup{
		Count: 1, InputTokens: 5, CachedInputReadTokens: 4, CacheWriteTokens: 3, OutputTokens: 5, ReasoningTokens: 2,
	}), schema.TokenPrices{CachedInputRead: number("3"), CacheWrite: number("2"), ReasoningBilling: "separate", Reasoning: number("23")})
	in.RateCard.Tiers = &schema.PriceTiers{
		AppliesTo: "excess-only", IncludeCachedTokens: true,
		ExcessOnly: &schema.ExcessOnlyAllocation{
			PromptTokenOrder: []string{"cache_write", "cached_input_read", "input"},
			OutputRate:       "highest-triggered-band", ReasoningRate: "base",
		},
		Bands: []schema.PriceBand{
			{AbovePromptTokens: 4, Prices: schema.TokenPrices{CachedInputRead: number("7"), Input: number("11"), ReasoningBilling: "unknown"}},
			{AbovePromptTokens: 9, Prices: schema.TokenPrices{Input: number("17"), Output: number("19"), ReasoningBilling: "separate"}},
		},
	}
	// Prompt charges are 9 base, 43 in the first band, and 51 in the second.
	// Output adds 95 from the highest band; reasoning adds 46 from base.
	assertDecimal(t, result(t, in).Amount, "0.000244")
	in.RateCard.Tiers.Bands[1].Prices.ReasoningBilling = "included-in-output"
	assertDecimal(t, result(t, in).Amount, "0.000236")
}

func TestExcessTierKeepsExcludedCacheAtBase(t *testing.T) {
	in := paygo(profile(schema.RequestGroup{
		Count: 1, InputTokens: 6, CachedInputReadTokens: 3, CacheWriteTokens: 2, OutputTokens: 2, ReasoningTokens: 1,
	}), schema.TokenPrices{
		Input: number("2"), CachedInputRead: number("3"), CacheWrite: number("5"), Output: number("7"), ReasoningBilling: "separate",
	})
	in.RateCard.Tiers = &schema.PriceTiers{
		AppliesTo: "excess-only", ExcessOnly: &schema.ExcessOnlyAllocation{
			PromptTokenOrder: []string{"input"}, OutputRate: "base", ReasoningRate: "highest-triggered-band",
		},
		Bands: []schema.PriceBand{{AbovePromptTokens: 4, Prices: schema.TokenPrices{
			Input: number("4"), Reasoning: number("13"), ReasoningBilling: "separate",
		}}},
	}
	assertDecimal(t, result(t, in).Amount, "0.000062")
	in.Profile.RequestGroups[0].InputTokens = 4
	assertUnknown(t, result(t, in).Amount, "reasoning price") // No band triggered, so the base price is required.
}

func planInput(unit, amount, fee string) cost.Input {
	in := cost.Input{CostType: cost.Subscription, Profile: workload(), Subscription: &schema.Subscription{
		SubscriptionID: "plan", Provider: "provider", Fee: schema.Fee{Amount: json.Number(fee), Currency: "EUR"},
		Allowance: schema.Allowance{Unit: unit}, CoveredModels: []string{"example-model"},
	}}
	if amount != "" {
		in.Subscription.Allowance.Amount = number(amount)
	}
	return in
}

const (
	asOf        = "2026-02-02T00:00:00Z"
	observation = "2026-02-01T12:00:00Z"
	nextReset   = "2026-02-03T00:00:00Z"
)

func attachQuota(in *cost.Input, amount string) {
	reset := nextReset
	in.CurrentUsage = &schema.CurrentUsage{ObservedAt: observation, Subscription: &schema.SubscriptionUsage{
		SubscriptionID: "plan", Remaining: schema.Allowance{Amount: number(amount), Unit: in.Subscription.Allowance.Unit},
		ResetsAt: &reset,
	}}
	in.EvaluationTime = &schema.EvaluationTime{AsOf: asOf}
}

func assertTasks(t *testing.T, got cost.Value[big.Int], want string) {
	t.Helper()
	if got.Value == nil || got.Value.String() != want || got.UnknownReason != "" {
		t.Fatalf("got %+v, want %s tasks", got, want)
	}
}

func assertReset(t *testing.T, got cost.Value[time.Time]) {
	t.Helper()
	if got.Value == nil || got.Value.Format(time.RFC3339) != nextReset || got.UnknownReason != "" {
		t.Fatalf("got %+v, want %s", got, nextReset)
	}
}

func TestSubscriptionTaskShareInAllowanceUnit(t *testing.T) {
	for _, tc := range []struct {
		unit, allowance, usage, consumed, amount, tasks string
	}{
		{"tokens", "124", "185.99999999999999999999", "62", "3/2", "2"},
		{"tokens", "124", "186", "62", "3/2", "3"},
		{"requests", "21", "20.999", "7", "1", "2"},
		{"messages", "9", "12", "3", "1", "4"},
	} {
		t.Run(tc.unit+"/"+tc.usage, func(t *testing.T) {
			in := planInput(tc.unit, tc.allowance, "3")
			requests, messages := schema.Count(7), schema.Count(3)
			in.Profile.AllowanceConversion = &schema.AllowanceConversion{RequestsPerTask: &requests, MessagesPerTask: &messages}
			attachQuota(&in, tc.usage)
			got := result(t, in)
			if got.AllowanceConsumption == nil || got.AllowanceConsumption.Unit != tc.unit {
				t.Fatalf("unexpected allowance consumption: %+v", got.AllowanceConsumption)
			}
			assertDecimal(t, got.AllowanceConsumption.Value, tc.consumed)
			assertDecimal(t, got.Amount, tc.amount)
			assertFit(t, got.FitsFullAllowance, true)
			assertTasks(t, got.TasksRemaining, tc.tasks)
			assertReset(t, got.ResetsAt)
			if got.Currency != "EUR" {
				t.Fatalf("currency = %q, want EUR", got.Currency)
			}
		})
	}
}

func TestWeightedAllowanceCacheAndOutputMixes(t *testing.T) {
	in := planInput("credits", "0.24", "12")
	in.ProviderModelID = "example-model"
	in.Subscription.AllowanceRatesPerMillion = map[string]schema.AllowanceRates{
		"example-model": {CachedInputRead: number("0.5"), Output: number("2.5")},
	}
	// Both tasks have two requests and 120,000 tokens total. One swaps
	// 30,000 cached reads per request for the same number of output tokens.
	// Totals are 0.12 and 0.24 credits; other token classes need no rates.
	for _, tc := range []struct {
		cache, output              schema.Count
		balance, units, fee, tasks string
	}{
		{45_000, 15_000, "0.3599999999999999999999", "0.12", "6", "2"},
		{15_000, 45_000, "0.48", "0.24", "12", "2"},
	} {
		in.Profile = profile(schema.RequestGroup{Count: 2, CachedInputReadTokens: tc.cache, OutputTokens: tc.output})
		attachQuota(&in, tc.balance)
		got := result(t, in)
		assertDecimal(t, got.AllowanceConsumption.Value, tc.units)
		assertDecimal(t, got.Amount, tc.fee)
		assertFit(t, got.FitsFullAllowance, true)
		assertTasks(t, got.TasksRemaining, tc.tasks)
	}
	in.Subscription.Allowance.Amount = number("0.2399999999999999999999")
	assertFit(t, result(t, in).FitsFullAllowance, false)
}

func TestWeightedAllowanceExplicitZero(t *testing.T) {
	in := planInput("usage_dollars", "10", "3")
	in.ProviderModelID = "example-model"
	in.Profile = profile(schema.RequestGroup{Count: 2, ReasoningTokens: 100})
	in.Subscription.AllowanceRatesPerMillion = map[string]schema.AllowanceRates{
		"example-model": {Reasoning: number("0")},
	}
	attachQuota(&in, "0")
	got := result(t, in)
	assertDecimal(t, got.AllowanceConsumption.Value, "0")
	assertDecimal(t, got.Amount, "0")
	assertFit(t, got.FitsFullAllowance, true)
	assertUnknown(t, got.TasksRemaining, "no finite task count")
	assertReset(t, got.ResetsAt)
}

func TestWeightedAllowanceRejectsUncoveredRateRow(t *testing.T) {
	in := planInput("credits", "10", "3")
	in.ProviderModelID = "example-model"
	in.Subscription.AllowanceRatesPerMillion = map[string]schema.AllowanceRates{
		"example-model": {},
		"uncovered":     {},
	}
	if _, err := cost.Calculate(in); err == nil || !strings.Contains(err.Error(), "rates contain a model not covered") {
		t.Fatalf("want uncovered rate row error, got %v", err)
	}
}

func TestSubscriptionFullAllowanceFit(t *testing.T) {
	t.Run("task exceeds allowance despite zero fee, paid overage and sufficient remaining usage", func(t *testing.T) {
		in := planInput("tokens", "61.99999999999999999999", "0")
		in.Subscription.Overage = schema.Overage{Mode: "paygo", Terms: "Synthetic paid overage"}
		attachQuota(&in, "124")
		got := result(t, in)
		assertFit(t, got.FitsFullAllowance, false)
		assertDecimal(t, got.Amount, "0")
		assertTasks(t, got.TasksRemaining, "2")
		assertReset(t, got.ResetsAt)
	})
	t.Run("task exactly fits despite invalid fee and insufficient remaining usage", func(t *testing.T) {
		in := planInput("tokens", "62", "-1")
		attachQuota(&in, "0")
		got := result(t, in)
		assertFit(t, got.FitsFullAllowance, true)
		assertUnknown(t, got.Amount, "plan fee is invalid")
		assertTasks(t, got.TasksRemaining, "0")
	})
}

func TestSubscriptionFullAllowanceFitUnknown(t *testing.T) {
	for _, tc := range []struct{ unit, allowance, reason string }{
		{"unpublished", "", "plan allowance is unpublished"},
		{"tokens", "", "plan allowance amount is unavailable"},
		{"tokens", "0", "plan allowance amount is invalid"},
		{"requests", "10", "task profile has no conversion for requests"},
		{"messages", "10", "task profile has no conversion for messages"},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			got := result(t, planInput(tc.unit, tc.allowance, "3"))
			if fit := got.FitsFullAllowance; fit.Value != nil || fit.UnknownReason != tc.reason {
				t.Fatalf("fit = %+v, want unknown: %s", fit, tc.reason)
			}
			assertUnknown(t, got.Amount, tc.reason)
		})
	}
}

func TestSubscriptionUnknownOrZeroConsumption(t *testing.T) {
	in := planInput("unpublished", "", "3")
	assertUnknown(t, result(t, in).Amount, "unpublished")
	in = planInput("requests", "10", "3")
	attachQuota(&in, "5")
	got := result(t, in)
	assertUnknown(t, got.Amount, "no conversion")
	assertUnknown(t, got.TasksRemaining, "no conversion")
	assertReset(t, got.ResetsAt)
	in = planInput("tokens", "10", "3")
	in.Profile = profile(schema.RequestGroup{Count: 1})
	attachQuota(&in, "5")
	got = result(t, in)
	assertDecimal(t, got.Amount, "0")
	assertFit(t, got.FitsFullAllowance, true)
	assertUnknown(t, got.TasksRemaining, "no finite task count")
	assertReset(t, got.ResetsAt)
}

func TestSubscriptionUsesRateCardOnlyForIdentity(t *testing.T) {
	in := planInput("tokens", "124", "3")
	in.RateCard = paygo(in.Profile, schema.TokenPrices{Input: number("100")}).RateCard
	in.Speed = remoteSpeed()
	in.Subscription.CoveredModels = append(in.Subscription.CoveredModels, "other-model")

	// The task uses 62 of 124 tokens. The plan charges EUR 3 for the allowance.
	got := result(t, in)
	assertDecimal(t, got.Amount, "1.5")
	assertDecimal(t, got.TimePerTaskSeconds, "12")
	if got.Currency != "EUR" {
		t.Fatalf("currency = %q, want EUR despite the USD rate card", got.Currency)
	}

	t.Run("different covered speed model", func(t *testing.T) {
		in.Speed.ProviderModelID = "other-model"
		assertUnknown(t, result(t, in).TimePerTaskSeconds, "does not match")
	})
	t.Run("different speed effort", func(t *testing.T) {
		in.Speed.ProviderModelID = in.RateCard.ProviderModelID
		in.Speed.Effort.Level = "other"
		assertUnknown(t, result(t, in).TimePerTaskSeconds, "does not match")
	})
	t.Run("uncovered rate card model", func(t *testing.T) {
		in.RateCard.ProviderModelID = "uncovered-model"
		_, err := cost.Calculate(in)
		if err == nil || !strings.Contains(err.Error(), "not covered") {
			t.Fatalf("error = %v, want rate card coverage error", err)
		}
	})
}

func TestSubscriptionSnapshotFreshness(t *testing.T) {
	for _, tc := range []struct {
		name, balanceReason string
		change              func(*cost.Input)
		resetKnown          bool
	}{
		{"no observation", "not supplied", func(in *cost.Input) { in.CurrentUsage = nil }, false},
		{"no evaluation time", "evaluation time", func(in *cost.Input) { in.EvaluationTime = nil }, false},
		{"different subscription", "ID does not match", func(in *cost.Input) { in.CurrentUsage.Subscription.SubscriptionID = "other" }, false},
		{"different unit", "unit does not match", func(in *cost.Input) { in.CurrentUsage.Subscription.Remaining.Unit = "messages" }, true},
		{"unknown amount", "amount is unavailable", func(in *cost.Input) { in.CurrentUsage.Subscription.Remaining.Amount = nil }, true},
		{"future observation", "after evaluation", func(in *cost.Input) { in.CurrentUsage.ObservedAt = nextReset }, false},
		{"reset at evaluation", "at or before", func(in *cost.Input) { in.EvaluationTime.AsOf = nextReset }, false},
		{"reset in the past", "at or before", func(in *cost.Input) { in.EvaluationTime.AsOf = "2026-02-04T00:00:00Z" }, false},
		{"malformed reset", "timestamp", func(in *cost.Input) { *in.CurrentUsage.Subscription.ResetsAt = "bad" }, false},
		{"invalid reset offset", "timestamp", func(in *cost.Input) { *in.CurrentUsage.Subscription.ResetsAt = "2026-02-04T00:00:00+24:00" }, false},
		{"comma in observation fraction", "timestamp", func(in *cost.Input) { in.CurrentUsage.ObservedAt = "2026-02-02T00:00:00,0000000001Z" }, false},
		{"subnanosecond future observation", "timestamp", func(in *cost.Input) { in.CurrentUsage.ObservedAt = "2026-02-02T00:00:00.0000000001Z" }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := planInput("tokens", "124", "3")
			attachQuota(&in, "0")
			tc.change(&in)
			got := result(t, in)
			assertDecimal(t, got.Amount, "1.5")
			assertUnknown(t, got.TasksRemaining, tc.balanceReason)
			if tc.resetKnown {
				assertReset(t, got.ResetsAt)
			} else {
				assertUnknown(t, got.ResetsAt, "")
			}
		})
	}
}

func TestSubscriptionSnapshotAtEvaluationWithoutReset(t *testing.T) {
	for _, tc := range []struct{ balance, tasks string }{
		{"186", "3"},
		{"0", "0"},
	} {
		t.Run(tc.balance, func(t *testing.T) {
			in := planInput("tokens", "124", "3")
			attachQuota(&in, tc.balance)
			in.CurrentUsage.ObservedAt = "2026-02-01T22:00:00-02:00"
			in.CurrentUsage.Subscription.ResetsAt = nil
			got := result(t, in)
			assertTasks(t, got.TasksRemaining, tc.tasks)
			assertUnknown(t, got.ResetsAt, "unavailable")
		})
	}
}

func TestSubscriptionOlderSnapshotWithoutReset(t *testing.T) {
	for _, tc := range []struct {
		name   string
		window *schema.ResetWindow
	}{
		{"unknown window", nil},
		{"published window longer than snapshot age", &schema.ResetWindow{Kind: "fixed", Period: schema.Period{Count: 1, Unit: "day"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := planInput("tokens", "124", "3")
			in.Subscription.ResetWindow = tc.window
			attachQuota(&in, "186")
			in.CurrentUsage.Subscription.ResetsAt = nil
			got := result(t, in)
			assertUnknown(t, got.TasksRemaining, "freshness")
			assertUnknown(t, got.ResetsAt, "unavailable")
			assertDecimal(t, got.Amount, "1.5")
			if got.Currency != "EUR" {
				t.Fatalf("currency = %q, want EUR", got.Currency)
			}
		})
	}
}

func TestSubscriptionOlderSnapshotWithFutureReset(t *testing.T) {
	in := planInput("tokens", "124", "3")
	in.Subscription.ResetWindow = &schema.ResetWindow{Kind: "fixed", Period: schema.Period{Count: 6, Unit: "hour"}}
	attachQuota(&in, "186")
	got := result(t, in)
	assertTasks(t, got.TasksRemaining, "3")
	assertReset(t, got.ResetsAt)
}

func TestSubscriptionSnapshotAcceptsRFC3339Lowercase(t *testing.T) {
	in := planInput("tokens", "124", "3")
	usage, err := schema.Decode[schema.CurrentUsage]([]byte(`{
		"observed_at":"2026-02-01t12:00:00z",
		"subscription":{"subscription_id":"plan","remaining":{"unit":"tokens","amount":186},"resets_at":"2026-02-03t00:00:00z"}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	evaluation, err := schema.Decode[schema.EvaluationTime]([]byte(`{"as_of":"2026-02-01t22:00:00-02:00"}`))
	if err != nil {
		t.Fatal(err)
	}
	in.CurrentUsage = &usage
	in.EvaluationTime = &evaluation
	got := result(t, in)
	assertDecimal(t, got.Amount, "1.5")
	assertTasks(t, got.TasksRemaining, "3")
	assertReset(t, got.ResetsAt)
}

func TestExactLargeCountsAndBalances(t *testing.T) {
	in := planInput("tokens", "81129638414606663681390495662081", "3")
	const max = 9007199254740991
	in.Profile = profile(schema.RequestGroup{Count: max, InputTokens: max})
	attachQuota(&in, "162259276829213327362780991324161")
	got := result(t, in)
	assertDecimal(t, got.Amount, "3")
	assertFit(t, got.FitsFullAllowance, true)
	assertTasks(t, got.TasksRemaining, "1")

	in.Profile = profile(schema.RequestGroup{Count: 1, InputTokens: 1})
	got = result(t, in)
	assertTasks(t, got.TasksRemaining, "162259276829213327362780991324161")
}

func TestDecimalJSONIsNumericAndKeepsTinyAmounts(t *testing.T) {
	for _, tc := range []struct{ allowance, fee, exact, wire string }{
		{"8", "1", "1/8", "0.125"},
		{"3", "1", "1/3", "3.333333333333333333333333333333333e-1"},
		{"3e300", "1", "1/3" + strings.Repeat("0", 300), "3.333333333333333333333333333333333e-301"},
		{"2", "1e-80", "5e-81", "0." + strings.Repeat("0", 80) + "5"},
	} {
		t.Run(tc.allowance+"/"+tc.fee, func(t *testing.T) {
			in := planInput("tokens", tc.allowance, tc.fee)
			in.Profile = profile(schema.RequestGroup{Count: 1, InputTokens: 1})
			got := result(t, in)
			assertDecimal(t, got.Amount, tc.exact)
			wire, err := json.Marshal(got.Amount)
			if err != nil || string(wire) != `{"value":`+tc.wire+`}` {
				t.Fatalf("JSON = %s, err = %v, want numeric %s", wire, err, tc.wire)
			}
		})
	}
}
