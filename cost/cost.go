// Package cost calculates per-task cost, duration, and quota without external inputs.
package cost

import (
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Sharper-Flow/sublection/schema"
)

type CostType string

const (
	PayPerToken  CostType = "pay-per-token"
	Subscription CostType = "subscription"
	SelfHosted   CostType = "self-hosted"
)

// Input takes one cost route and its decoded terms. Concurrency applies only
// to SelfHosted. ProviderModelID selects the subscription meter's model. A
// subscription may take a rate card for model and effort identity only.
type Input struct {
	CostType        CostType
	Profile         schema.TaskTokenProfile
	RateCard        *schema.ModelRateCard
	Subscription    *schema.Subscription
	ProviderModelID string
	Deployment      *schema.SelfHostedDeployment
	Concurrency     schema.Count
	Speed           *schema.Speed
	CurrentUsage    *schema.CurrentUsage
	EvaluationTime  *schema.EvaluationTime
}

// Value distinguishes a known value from an unavailable or inapplicable result.
type Value[T any] struct {
	Value         *T     `json:"value"`
	UnknownReason string `json:"unknown_reason,omitempty"`
}

type Result struct {
	CostType             CostType              `json:"cost_type"`
	Amount               Value[Decimal]        `json:"amount"`
	Currency             string                `json:"currency,omitempty"`
	AllowanceConsumption *AllowanceConsumption `json:"allowance_consumption,omitempty"`
	TimePerTaskSeconds   Value[Decimal]        `json:"time_per_task_seconds"`
	// FitsFullAllowance compares task consumption with the published subscription
	// allowance, independently of remaining quota and overage policy.
	FitsFullAllowance Value[bool]      `json:"fits_full_allowance"`
	TasksRemaining    Value[big.Int]   `json:"tasks_remaining"`
	ResetsAt          Value[time.Time] `json:"resets_at"`
}

type AllowanceConsumption struct {
	Unit string `json:"unit"`
	Value[Decimal]
}

func known[T any](v T) Value[T] {
	return Value[T]{Value: &v}
}

func unknown[T any](reason string) Value[T] {
	return Value[T]{UnknownReason: reason}
}

const notApplicable = "not-applicable"

// Calculate evaluates one cost route. Missing evidence makes the dependent
// fields unknown without invalidating independent results.
func Calculate(in Input) (Result, error) {
	if err := validateRoute(in); err != nil {
		return Result{}, err
	}
	if err := validateProfile(in.Profile); err != nil {
		return Result{}, err
	}

	result := Result{
		CostType:          in.CostType,
		FitsFullAllowance: unknown[bool](notApplicable),
		TasksRemaining:    unknown[big.Int](notApplicable),
		ResetsAt:          unknown[time.Time](notApplicable),
	}
	switch in.CostType {
	case PayPerToken:
		result.Currency = in.RateCard.Currency
		result.Amount = payPerToken(in.Profile, in.RateCard)
		result.TimePerTaskSeconds = remoteTime(in)
	case Subscription:
		result.Currency = in.Subscription.Fee.Currency
		subscription(in, &result)
		result.TimePerTaskSeconds = remoteTime(in)
	case SelfHosted:
		result.Amount = known(Decimal{new(big.Rat)})
		result.TimePerTaskSeconds = selfHostedTime(in)
	}
	return result, nil
}

var currencyCode = regexp.MustCompile("^[A-Z]{3}$")
var profileID = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._-]*:[A-Za-z0-9][A-Za-z0-9._-]*$")

func validEffort(e schema.Effort) bool {
	switch e.Status {
	case "applicable":
		return strings.TrimSpace(e.Level) != "" && e.Level != "unknown" && e.Level != "not-applicable"
	case "not-applicable":
		return e.Level == ""
	default:
		return false
	}
}

func validateRoute(in Input) error {
	if in.ProviderModelID != "" && in.CostType != Subscription {
		return fmt.Errorf("explicit provider model requires a subscription")
	}
	switch in.CostType {
	case PayPerToken:
		rate := in.RateCard
		if rate == nil || in.Subscription != nil || in.Deployment != nil || in.Concurrency != 0 {
			return fmt.Errorf("pay-per-token requires only a rate card and no concurrency")
		}
		if strings.TrimSpace(rate.Provider) == "" || strings.TrimSpace(rate.ProviderModelID) == "" || !validEffort(rate.Effort) || !currencyCode.MatchString(rate.Currency) {
			return fmt.Errorf("invalid rate card identity or currency")
		}
		if err := validateTiers(rate.Tiers); err != nil {
			return err
		}
		if usage := in.CurrentUsage; usage != nil {
			if usage.Paygo == nil || usage.Subscription != nil {
				return fmt.Errorf("pay-per-token requires paygo current usage")
			}
			if usage.Paygo.Currency != rate.Currency {
				return fmt.Errorf("paygo usage currency %q does not match rate card currency %q", usage.Paygo.Currency, rate.Currency)
			}
		}
	case Subscription:
		plan := in.Subscription
		if plan == nil || in.Deployment != nil || in.Concurrency != 0 {
			return fmt.Errorf("subscription requires a plan and no deployment or concurrency")
		}
		if strings.TrimSpace(plan.Provider) == "" || strings.TrimSpace(plan.SubscriptionID) == "" || !currencyCode.MatchString(plan.Fee.Currency) {
			return fmt.Errorf("invalid subscription identity or currency")
		}
		if rate := in.RateCard; rate != nil {
			if strings.TrimSpace(rate.ProviderModelID) == "" || !validEffort(rate.Effort) {
				return fmt.Errorf("invalid rate card model or effort")
			}
			if rate.Provider != plan.Provider || !slices.Contains(plan.CoveredModels, rate.ProviderModelID) {
				return fmt.Errorf("rate card provider %q and model %q are not covered by the subscription", rate.Provider, rate.ProviderModelID)
			}
			if in.ProviderModelID != "" && in.ProviderModelID != rate.ProviderModelID {
				return fmt.Errorf("selected model %q does not match rate card model %q", in.ProviderModelID, rate.ProviderModelID)
			}
		}
		if in.ProviderModelID != "" && (strings.TrimSpace(in.ProviderModelID) == "" || !slices.Contains(plan.CoveredModels, in.ProviderModelID)) {
			return fmt.Errorf("selected model %q is not covered by the subscription", in.ProviderModelID)
		}
		if plan.AllowanceRatesPerMillion != nil && plan.Allowance.Unit != "credits" && plan.Allowance.Unit != "usage_dollars" {
			return fmt.Errorf("subscription allowance rates require credits or usage_dollars")
		}
		for model := range plan.AllowanceRatesPerMillion {
			if strings.TrimSpace(model) == "" || !slices.Contains(plan.CoveredModels, model) {
				return fmt.Errorf("subscription allowance rates contain a model not covered by the subscription")
			}
		}
		if usage := in.CurrentUsage; usage != nil && (usage.Subscription == nil || usage.Paygo != nil) {
			return fmt.Errorf("subscription requires subscription current usage")
		}
	case SelfHosted:
		if in.RateCard != nil || in.Subscription != nil || in.Deployment == nil || in.Speed != nil || in.CurrentUsage != nil {
			return fmt.Errorf("self-hosted requires only a deployment, without remote speed or current usage")
		}
	default:
		return fmt.Errorf("unknown cost type %q", in.CostType)
	}
	return nil
}

const maxCount = 1<<53 - 1

func validateProfile(p schema.TaskTokenProfile) error {
	if !profileID.MatchString(p.ProfileID) || len(p.RequestGroups) == 0 {
		return fmt.Errorf("invalid task profile ID or missing request groups")
	}
	for i, g := range p.RequestGroups {
		if g.Count <= 0 || g.Count > maxCount {
			return fmt.Errorf("invalid request count in group %d", i+1)
		}
		for _, count := range [...]schema.Count{g.InputTokens, g.CachedInputReadTokens, g.CacheWriteTokens, g.OutputTokens, g.ReasoningTokens} {
			if count < 0 || count > maxCount {
				return fmt.Errorf("invalid token count in group %d", i+1)
			}
		}
	}
	return nil
}

func generatedTokens(g schema.RequestGroup) schema.Count {
	return g.OutputTokens + g.ReasoningTokens
}

// Per-request sums of up to five schema counts fit in int64. Task totals may
// exceed int64 after multiplying by a group count.
func taskTotal(p schema.TaskTokenProfile, perRequest func(schema.RequestGroup) schema.Count) *big.Int {
	total := new(big.Int)
	for _, g := range p.RequestGroups {
		var weighted big.Int
		weighted.Mul(big.NewInt(int64(g.Count)), big.NewInt(int64(perRequest(g))))
		total.Add(total, &weighted)
	}
	return total
}
