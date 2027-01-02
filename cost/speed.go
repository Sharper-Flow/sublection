package cost

import (
	"math/big"
	"slices"
	"strings"

	"github.com/Sharper-Flow/sublection/schema"
)

func remoteTime(in Input) Value[Decimal] {
	speed := in.Speed
	if speed == nil {
		return unknown[Decimal]("speed evidence was not supplied")
	}
	if !validEffort(speed.Effort) || strings.TrimSpace(speed.ProviderModelID) == "" {
		return unknown[Decimal]("speed evidence model or effort is invalid")
	}
	if rate := in.RateCard; rate != nil {
		if speed.Provider != rate.Provider || speed.ProviderModelID != rate.ProviderModelID || speed.Effort != rate.Effort {
			return unknown[Decimal]("speed evidence does not match rate card provider, model, and effort")
		}
	} else if plan := in.Subscription; plan != nil {
		if speed.Provider != plan.Provider || !slices.Contains(plan.CoveredModels, speed.ProviderModelID) {
			return unknown[Decimal]("speed evidence does not match the subscription provider and a covered model")
		}
		if in.ProviderModelID != "" && speed.ProviderModelID != in.ProviderModelID {
			return unknown[Decimal]("speed evidence does not match the selected subscription model")
		}
	}

	direct := speed.TimePerTaskSeconds
	if direct != nil && direct.TaskProfileID == in.Profile.ProfileID {
		value, ok := nonnegativeDecimal(string(direct.Value))
		if !ok {
			return unknown[Decimal]("direct task time is invalid")
		}
		return known(Decimal{value})
	}
	if speed.OutputTokensPerSecond == nil {
		if direct != nil {
			return unknown[Decimal]("direct task time is for a different task profile and there is no throughput measurement")
		}
		return unknown[Decimal]("output throughput is unavailable")
	}
	throughput, ok := nonnegativeDecimal(string(speed.OutputTokensPerSecond.Value))
	if !ok || throughput.Sign() == 0 {
		return unknown[Decimal]("output throughput is invalid")
	}

	// The speed contract says an unmeasured value does not denote zero.
	if speed.TimeToFirstTokenSeconds == nil {
		return unknown[Decimal]("time to first token is unavailable")
	}
	ttft, ok := nonnegativeDecimal(string(speed.TimeToFirstTokenSeconds.Value))
	if !ok {
		return unknown[Decimal]("time to first token is invalid")
	}

	seconds := new(big.Rat).SetInt(taskTotal(in.Profile, generatedTokens))
	seconds.Quo(seconds, throughput)
	requests := taskTotal(in.Profile, func(schema.RequestGroup) schema.Count { return 1 })
	seconds.Add(seconds, ttft.Mul(ttft, new(big.Rat).SetInt(requests)))
	return known(Decimal{seconds})
}

func selfHostedTime(in Input) Value[Decimal] {
	d := in.Deployment
	c := in.Concurrency
	if c <= 0 || c > maxCount || c > d.ConcurrencyLimit {
		return unknown[Decimal]("requested concurrency is outside deployment limits")
	}
	measure, present := d.TotalOutputTokensPerSecondByConcurrency[c]
	if !present {
		return unknown[Decimal]("no throughput measurement at the requested concurrency")
	}
	throughput, ok := nonnegativeDecimal(string(measure))
	if !ok || throughput.Sign() == 0 {
		return unknown[Decimal]("measured throughput is invalid")
	}
	seconds := new(big.Rat).SetInt(taskTotal(in.Profile, generatedTokens))
	seconds.Mul(seconds, big.NewRat(int64(c), 1)).Quo(seconds, throughput)
	return known(Decimal{seconds})
}
