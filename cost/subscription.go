package cost

import (
	"math/big"
	"time"

	"github.com/Sharper-Flow/sublection/internal/timestamp"
	"github.com/Sharper-Flow/sublection/schema"
)

func subscription(in Input, result *Result) {
	consumption := allowanceConsumption(in.Profile, in.Subscription.Allowance.Unit)
	result.Amount, result.FitsFullAllowance = subscriptionShare(in.Subscription, consumption)
	result.TasksRemaining, result.ResetsAt = subscriptionQuota(in, consumption)
}

func subscriptionShare(plan *schema.Subscription, consumption Value[big.Int]) (Value[Decimal], Value[bool]) {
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
	share := new(big.Rat).SetInt(consumption.Value)
	share.Quo(share, allowance)
	fits := known(share.Cmp(big.NewRat(1, 1)) <= 0)
	fee, ok := nonnegativeDecimal(string(plan.Fee.Amount))
	if !ok {
		return unknown[Decimal]("plan fee is invalid"), fits
	}
	return known(Decimal{share.Mul(share, fee)}), fits
}

func allowanceConsumption(profile schema.TaskTokenProfile, unit string) Value[big.Int] {
	switch unit {
	case "tokens":
		total := taskTotal(profile, func(g schema.RequestGroup) schema.Count {
			return g.InputTokens + g.CachedInputReadTokens + g.CacheWriteTokens + generatedTokens(g)
		})
		return known(*total)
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
			return unknown[big.Int]("task profile has no conversion for " + unit)
		}
		if *count <= 0 || *count > maxCount {
			return unknown[big.Int]("task profile conversion is invalid for " + unit)
		}
		return known(*big.NewInt(int64(*count)))
	case "unpublished":
		return unknown[big.Int]("plan allowance is unpublished")
	default:
		return unknown[big.Int]("plan allowance unit is invalid")
	}
}

func subscriptionQuota(in Input, consumption Value[big.Int]) (Value[big.Int], Value[time.Time]) {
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
		return consumption, reset
	}
	if consumption.Value.Sign() == 0 {
		return unknown[big.Int]("zero allowance consumption has no finite task count"), reset
	}
	ratio := remaining.Quo(remaining, new(big.Rat).SetInt(consumption.Value))
	return known(*new(big.Int).Quo(ratio.Num(), ratio.Denom())), reset
}
