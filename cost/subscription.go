package cost

import (
	"encoding/json"
	"math/big"
	"time"

	"github.com/Sharper-Flow/sublection/internal/timestamp"
	"github.com/Sharper-Flow/sublection/schema"
)

func subscription(in Input, result *Result) {
	consumption := allowanceConsumption(in)
	result.AllowanceConsumption = &AllowanceConsumption{Unit: in.Subscription.Allowance.Unit, Value: consumption}
	result.Amount, result.FitsFullAllowance = subscriptionShare(in.Subscription, consumption)
	result.TasksRemaining, result.ResetsAt = subscriptionQuota(in, consumption)
}

func subscriptionShare(plan *schema.Subscription, consumption Value[Decimal]) (Value[Decimal], Value[bool]) {
	unknownShare := func(reason string) (Value[Decimal], Value[bool]) {
		return unknown[Decimal](reason), unknown[bool](reason)
	}
	if consumption.Value == nil {
		return unknownShare(consumption.UnknownReason)
	}
	if plan.Allowance.Amount == nil {
		return unknownShare("plan allowance amount is unavailable")
	}
	allowance, ok := nonnegativeDecimal(string(*plan.Allowance.Amount))
	if !ok || allowance.Sign() == 0 {
		return unknownShare("plan allowance amount is invalid")
	}
	share := new(big.Rat).Quo(consumption.Value.Rat, allowance)
	fits := known(share.Cmp(big.NewRat(1, 1)) <= 0)
	fee, ok := nonnegativeDecimal(string(plan.Fee.Amount))
	if !ok {
		return unknown[Decimal]("plan fee is invalid"), fits
	}
	return known(Decimal{share.Mul(share, fee)}), fits
}

func allowanceConsumption(in Input) Value[Decimal] {
	profile, unit := in.Profile, in.Subscription.Allowance.Unit
	switch unit {
	case "tokens":
		total := taskTotal(profile, func(g schema.RequestGroup) schema.Count {
			return g.InputTokens + g.CachedInputReadTokens + g.CacheWriteTokens + generatedTokens(g)
		})
		return known(Decimal{new(big.Rat).SetInt(total)})
	case "requests", "messages":
		var count *schema.Count
		if conversion := profile.AllowanceConversion; conversion != nil {
			if unit == "requests" {
				count = conversion.RequestsPerTask
			} else {
				count = conversion.MessagesPerTask
			}
		}
		if count == nil {
			return unknown[Decimal]("task profile has no conversion for " + unit)
		}
		if *count <= 0 || *count > maxCount {
			return unknown[Decimal]("task profile conversion is invalid for " + unit)
		}
		return known(Decimal{big.NewRat(int64(*count), 1)})
	case "credits", "usage_dollars":
		model := in.ProviderModelID
		if model == "" && in.RateCard != nil {
			model = in.RateCard.ProviderModelID
		}
		if model == "" {
			return unknown[Decimal]("no model was selected for the subscription allowance rates")
		}
		rates, found := in.Subscription.AllowanceRatesPerMillion[model]
		if !found {
			return unknown[Decimal]("subscription allowance rates are unavailable for the selected model")
		}
		return weightedAllowanceConsumption(profile, rates)
	case "unpublished":
		return unknown[Decimal]("plan allowance is unpublished")
	default:
		return unknown[Decimal]("plan allowance unit is invalid")
	}
}

func weightedAllowanceConsumption(profile schema.TaskTokenProfile, rates schema.AllowanceRates) Value[Decimal] {
	total := new(big.Rat)
	for _, class := range [...]struct {
		name  string
		rate  *json.Number
		count func(schema.RequestGroup) schema.Count
	}{
		{"input", rates.Input, func(g schema.RequestGroup) schema.Count { return g.InputTokens }},
		{"cached_input_read", rates.CachedInputRead, func(g schema.RequestGroup) schema.Count { return g.CachedInputReadTokens }},
		{"cache_write", rates.CacheWrite, func(g schema.RequestGroup) schema.Count { return g.CacheWriteTokens }},
		{"output", rates.Output, func(g schema.RequestGroup) schema.Count { return g.OutputTokens }},
		{"reasoning", rates.Reasoning, func(g schema.RequestGroup) schema.Count { return g.ReasoningTokens }},
	} {
		tokens := taskTotal(profile, class.count)
		if tokens.Sign() == 0 {
			continue
		}
		if class.rate == nil {
			return unknown[Decimal]("subscription allowance rate is unavailable for " + class.name)
		}
		rate, ok := nonnegativeDecimal(class.rate.String())
		if !ok {
			return unknown[Decimal]("subscription allowance rate is invalid for " + class.name)
		}
		total.Add(total, rate.Mul(rate, new(big.Rat).SetInt(tokens)))
	}
	return known(Decimal{total.Quo(total, big.NewRat(1_000_000, 1))})
}

func subscriptionQuota(in Input, consumption Value[Decimal]) (Value[big.Int], Value[time.Time]) {
	unknownQuota := func(reason string) (Value[big.Int], Value[time.Time]) {
		return unknown[big.Int](reason), unknown[time.Time](reason)
	}
	if in.CurrentUsage == nil {
		return unknownQuota("current subscription usage was not supplied")
	}
	if in.EvaluationTime == nil {
		return unknownQuota("evaluation time was not supplied")
	}
	usage := in.CurrentUsage.Subscription
	if usage.SubscriptionID != in.Subscription.SubscriptionID {
		return unknownQuota("usage subscription ID does not match the plan")
	}
	asOf, asOfOK := timestamp.Parse(in.EvaluationTime.AsOf)
	observed, observedOK := timestamp.Parse(in.CurrentUsage.ObservedAt)
	if !asOfOK || !observedOK {
		return unknownQuota("evaluation or observation timestamp is invalid or unsupported")
	}
	if observed.After(asOf) {
		return unknownQuota("usage observation is after evaluation time")
	}

	reset := unknown[time.Time]("usage reset time is unavailable")
	if usage.ResetsAt != nil {
		t, ok := timestamp.Parse(*usage.ResetsAt)
		if !ok {
			return unknownQuota("usage reset timestamp is invalid or unsupported")
		}
		if !t.After(asOf) {
			return unknownQuota("usage reset is at or before evaluation time")
		}
		reset = known(t)
	} else if observed.Before(asOf) {
		return unknown[big.Int]("usage freshness is unknown: observation predates evaluation and no reset time was supplied"), reset
	}

	if usage.Remaining.Unit != in.Subscription.Allowance.Unit {
		return unknown[big.Int]("usage allowance unit does not match the plan"), reset
	}
	if usage.Remaining.Amount == nil {
		return unknown[big.Int]("remaining allowance amount is unavailable"), reset
	}
	remaining, ok := nonnegativeDecimal(string(*usage.Remaining.Amount))
	if !ok {
		return unknown[big.Int]("remaining allowance amount is invalid"), reset
	}
	if consumption.Value == nil {
		return unknown[big.Int](consumption.UnknownReason), reset
	}
	if consumption.Value.Sign() == 0 {
		return unknown[big.Int]("zero allowance consumption has no finite task count"), reset
	}
	ratio := remaining.Quo(remaining, consumption.Value.Rat)
	return known(*new(big.Int).Quo(ratio.Num(), ratio.Denom())), reset
}
