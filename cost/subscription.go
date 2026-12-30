package cost

import (
	"math/big"
	"regexp"
	"strings"
	"time"

	"github.com/Sharper-Flow/sublection/schema"
)

func subscription(in Input) (Value[Decimal], Value[big.Int], Value[time.Time]) {
	consumption := allowanceConsumption(in.Profile, in.Subscription.Allowance.Unit)
	amount := feeShare(in.Subscription, consumption)
	tasks, reset := subscriptionQuota(in, consumption)
	return amount, tasks, reset
}

func feeShare(plan *schema.Subscription, consumption Value[big.Int]) Value[Decimal] {
	if consumption.Value == nil {
		return unknown[Decimal](consumption.UnknownReason)
	}
	if plan.Allowance.Amount == nil {
		return unknown[Decimal]("plan allowance amount is unavailable")
	}
	allowance, ok := nonnegativeDecimal(string(*plan.Allowance.Amount))
	if !ok || allowance.Sign() == 0 {
		return unknown[Decimal]("plan allowance amount is invalid")
	}
	fee, ok := nonnegativeDecimal(string(plan.Fee.Amount))
	if !ok {
		return unknown[Decimal]("plan fee is invalid")
	}
	share := new(big.Rat).SetInt(consumption.Value)
	share.Quo(share, allowance).Mul(share, fee)
	return known(Decimal{share})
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
	asOf, asOfOK := parseTimestamp(in.EvaluationTime.AsOf)
	observed, observedOK := parseTimestamp(in.CurrentUsage.ObservedAt)
	if !asOfOK || !observedOK {
		return unknownQuota("evaluation or observation timestamp is invalid or unsupported")
	}
	if observed.After(asOf) {
		return unknownQuota("usage observation is after evaluation time")
	}

	reset := unknown[time.Time]("usage reset time is unavailable")
	if usage.ResetsAt != nil {
		t, ok := parseTimestamp(*usage.ResetsAt)
		if !ok {
			return unknownQuota("usage reset timestamp is invalid or unsupported")
		}
		if !t.After(asOf) {
			return unknownQuota("usage reset is at or before evaluation time")
		}
		reset = known(t)
	} else if resetWindowMayHaveElapsed(in.Subscription.ResetWindow, observed, asOf) {
		return unknown[big.Int]("usage observation may predate a reset based on the published reset window; no reset time was supplied"), reset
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

// resetWindowMayHaveElapsed checks the earliest full-window boundary without
// assuming the provider's reset calendar.
func resetWindowMayHaveElapsed(window *schema.ResetWindow, observed, asOf time.Time) bool {
	// Timestamps have four-digit years, so no longer window can elapse. The
	// bound also keeps the calendar arithmetic below from overflowing.
	const maxHours = 10_000 * 366 * 24
	if window == nil || window.Count <= 0 || window.Count > maxHours {
		return false
	}
	count := int(window.Count)
	var end time.Time
	switch window.Unit {
	case "hour":
		end = observed.AddDate(0, 0, count/24).Add(time.Duration(count%24) * time.Hour)
	case "day":
		end = observed.AddDate(0, 0, count)
	case "week":
		end = observed.AddDate(0, 0, 7*count)
	case "month":
		end = addCalendarWindow(observed, 0, count)
	case "year":
		end = addCalendarWindow(observed, count, 0)
	default:
		return false
	}
	return !end.After(asOf)
}

func addCalendarWindow(observed time.Time, years, months int) time.Time {
	end := observed.AddDate(years, months, 0)
	if end.Day() != observed.Day() {
		// AddDate overflowed into the following month. Use the last day
		// of the target month as the earlier possible boundary.
		return end.AddDate(0, 0, -end.Day())
	}
	return end
}

// The retrieval contracts accept lowercase t and z. Go's parser requires
// uppercase but accepts other forms that are not RFC 3339.
var timestampLiteral = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}[Tt][0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]+)?([Zz]|[+-]([01][0-9]|2[0-3]):[0-5][0-9])$`)

// time.Time cannot represent leap seconds or fractions finer than a
// nanosecond. Do not infer freshness from a silently truncated timestamp.
func parseTimestamp(s string) (time.Time, bool) {
	if !timestampLiteral.MatchString(s) {
		return time.Time{}, false
	}
	t, err := time.ParseInLocation(time.RFC3339Nano, strings.ToUpper(s), time.UTC)
	if err != nil {
		return time.Time{}, false
	}
	if dot := strings.IndexByte(s, '.'); dot >= 0 {
		for i := dot + 10; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
			if s[i] != '0' {
				return time.Time{}, false
			}
		}
	}
	return t, true
}
