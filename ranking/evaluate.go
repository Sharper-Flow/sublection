// Package ranking evaluates the reachable model routes for each agent offline.
package ranking

import (
	"fmt"
	"math/big"
	"slices"
	"strings"
	"time"

	"github.com/Sharper-Flow/sublection/catalog"
	"github.com/Sharper-Flow/sublection/cost"
	"github.com/Sharper-Flow/sublection/schema"
)

type Result struct {
	IndexVersion string        `json:"index_version,omitempty"`
	Agents       []AgentResult `json:"agents"`
}

type AgentResult struct {
	AgentID                  string             `json:"agent_id"`
	Role                     string             `json:"role"`
	Scheduling               catalog.Scheduling `json:"scheduling"`
	Weights                  []Weight           `json:"weights"`
	WeightsDifferFromDefault bool               `json:"weights_differ_from_default"`
	Ranked                   []RankedRoute      `json:"ranked"`
	Excluded                 []ExcludedRoute    `json:"excluded"`
}

type Weight struct {
	EvaluationID      string       `json:"evaluation_id"`
	EvaluationVersion string       `json:"evaluation_version,omitempty"`
	Weight            cost.Decimal `json:"weight"`
}

type Route struct {
	RouteID     string               `json:"route_id"`
	Provider    string               `json:"provider"`
	ModelID     string               `json:"provider_model_id"`
	Effort      schema.Effort        `json:"effort"`
	AAModelID   string               `json:"aa_model_id,omitempty"`
	CostType    cost.CostType        `json:"cost_type"`
	SourceUsage *schema.CurrentUsage `json:"source_usage,omitempty"` // as supplied, not a current quota claim
}

type RankedRoute struct {
	Route
	WeightedScore     cost.Decimal `json:"weighted_score"`
	Cost              cost.Result  `json:"cost"`
	PaygoBudgetStatus string       `json:"paygo_budget_status,omitempty"`
	Dominated         bool         `json:"dominated"`
	DominatingRouteID string       `json:"dominating_route_id,omitempty"`
	// Positive means this route takes longer than the dominating route.
	TimeDifferenceSeconds *cost.Decimal `json:"time_difference_seconds,omitempty"`
}

type ExcludedRoute struct {
	Route
	Reason             string       `json:"reason"`
	Detail             string       `json:"detail,omitempty"`
	MissingEvaluations []string     `json:"missing_evaluations,omitempty"`
	Cost               *cost.Result `json:"cost,omitempty"`
}

// Evaluate ranks each agent's reachable routes from one strict JSON payload.
// Invalid input returns an error rather than a partial ranking. Cost evidence
// and usage can be unknown without making the payload invalid.
func Evaluate(data []byte) (Result, error) {
	in, err := prepare(data)
	if err != nil {
		return Result{}, fmt.Errorf("invalid ranking payload: %w", err)
	}
	out := Result{IndexVersion: in.indexVersion, Agents: make([]AgentResult, 0, len(in.agents))}
	for _, agent := range in.agents {
		result := AgentResult{
			AgentID: agent.id, Role: agent.role, Scheduling: agent.scheduling,
			Weights: make([]Weight, 0, len(agent.weights)), WeightsDifferFromDefault: agent.weightsDifferFromDefault,
			Ranked: []RankedRoute{}, Excluded: []ExcludedRoute{},
		}
		for _, w := range agent.weights {
			result.Weights = append(result.Weights, Weight{w.id, w.version, cost.Decimal{Rat: w.weight}})
		}
		for _, candidate := range agent.routes {
			ranked, excluded, err := evaluateRoute(candidate, agent.profile, in.evaluationTime)
			if err != nil {
				return Result{}, fmt.Errorf("invalid ranking payload: agent %q, candidate %q: %w", agent.id, candidate.id, err)
			}
			if excluded != nil {
				result.Excluded = append(result.Excluded, *excluded)
			} else {
				result.Ranked = append(result.Ranked, ranked)
			}
		}
		slices.SortFunc(result.Ranked, func(a, b RankedRoute) int {
			if cmp := b.WeightedScore.Cmp(a.WeightedScore.Rat); cmp != 0 {
				return cmp
			}
			return strings.Compare(a.RouteID, b.RouteID)
		})
		slices.SortFunc(result.Excluded, func(a, b ExcludedRoute) int {
			return strings.Compare(a.RouteID, b.RouteID)
		})
		markDominance(result.Ranked)
		out.Agents = append(out.Agents, result)
	}
	return out, nil
}

func evaluateRoute(candidate scoredRoute, profile schema.TaskTokenProfile, asOf *schema.EvaluationTime) (RankedRoute, *ExcludedRoute, error) {
	id, terms := candidate.identity, candidate.terms
	route := Route{
		RouteID: candidate.id, Provider: id.Provider, ModelID: id.ProviderModelID, Effort: id.Effort,
		AAModelID: id.AAModelID, CostType: terms.CostType, SourceUsage: terms.CurrentUsage,
	}
	excluded := &ExcludedRoute{Route: route}
	exclude := func(reason, detail string) (RankedRoute, *ExcludedRoute, error) {
		excluded.Reason, excluded.Detail = reason, detail
		return RankedRoute{}, excluded, nil
	}
	if id.Status == "unmapped" {
		return exclude("missing-identity-mapping", "")
	}
	if candidate.score == nil {
		excluded.MissingEvaluations = candidate.missingEvaluations
		return exclude("missing-evaluations", "")
	}

	terms.Profile, terms.EvaluationTime = profile, asOf
	switch terms.CostType {
	case cost.PayPerToken:
		rate := terms.RateCard
		if rate == nil {
			return exclude("unknown-cost", "rate card was not supplied")
		}
		if rate.Provider != id.Provider || rate.ProviderModelID != id.ProviderModelID || rate.Effort != id.Effort {
			return exclude("unknown-cost", "rate card does not match the routed provider, model, and effort")
		}
	case cost.Subscription:
		plan := terms.Subscription
		if plan == nil {
			return exclude("unknown-cost", "subscription terms were not supplied")
		}
		if plan.Provider != id.Provider || !slices.Contains(plan.CoveredModels, id.ProviderModelID) {
			return exclude("subscription-not-covered", "subscription does not cover the routed provider and model")
		}
		// The plan determines the charge; the route identifies the model and
		// effort for speed evidence without a per-token rate card.
		terms.RateCard = nil
	case cost.SelfHosted:
		d := terms.Deployment
		if d == nil {
			return exclude("unknown-cost", "deployment was not supplied")
		}
		if d.ProviderModelID != id.ProviderModelID || d.Effort != id.Effort {
			return exclude("deployment-mismatch", "deployment does not match the routed model and effort")
		}
		if terms.Concurrency < 1 || terms.Concurrency > d.ConcurrencyLimit {
			return exclude("deployment-concurrency", "requested concurrency is outside deployment limits")
		}
		for _, g := range profile.RequestGroups {
			// Context covers the entire request, including cached prompt and generated tokens.
			if g.InputTokens+g.CachedInputReadTokens+g.CacheWriteTokens+g.OutputTokens+g.ReasoningTokens > d.ContextLimitTokens {
				return exclude("deployment-context", "a task request exceeds the deployment context limit")
			}
		}
	}

	// The cost calculator checks plan coverage, so bind subscription speed
	// evidence to the exact route here.
	speed := terms.Speed
	speedMismatch := terms.CostType == cost.Subscription && speed != nil &&
		(speed.Provider != id.Provider || speed.ProviderModelID != id.ProviderModelID || speed.Effort != id.Effort)
	if speedMismatch {
		terms.Speed = nil
	}
	calculated, err := cost.Calculate(terms)
	if err != nil {
		return RankedRoute{}, nil, err
	}
	if speedMismatch {
		calculated.TimePerTaskSeconds.UnknownReason = "speed evidence does not match the routed provider, model, and effort"
	}
	excluded.Cost = &calculated
	if fits := calculated.FitsFullAllowance.Value; fits != nil && !*fits {
		return exclude("subscription-allowance", "full plan allowance cannot cover one task")
	}
	if quota := calculated.TasksRemaining.Value; quota != nil && quota.Sign() == 0 {
		return exclude("subscription-allowance", "remaining allowance cannot cover one task")
	}
	var budgetStatus string
	if terms.CostType == cost.PayPerToken {
		budgetStatus = paygoBudgetStatus(terms.CurrentUsage, asOf)
		if budgetStatus == "reached" {
			return exclude("paygo-budget-reached", "known spend is at or above the budget")
		}
	}
	if calculated.Amount.Value == nil {
		return exclude("unknown-cost", calculated.Amount.UnknownReason)
	}
	return RankedRoute{
		Route: route, WeightedScore: cost.Decimal{Rat: candidate.score}, Cost: calculated, PaygoBudgetStatus: budgetStatus,
	}, nil, nil
}

func paygoBudgetStatus(usage *schema.CurrentUsage, asOf *schema.EvaluationTime) string {
	if usage == nil || usage.Paygo.Spend == nil || usage.Paygo.Budget == nil {
		return "unknown"
	}
	// Without an evaluation time, use the supplied snapshot as-is.
	if asOf != nil {
		observed, observedOK := parseBudgetTimestamp(usage.ObservedAt)
		evaluation, evaluationOK := parseBudgetTimestamp(asOf.AsOf)
		if !observedOK || !evaluationOK || observed.After(evaluation) {
			return "unknown"
		}
	}
	if exactNumber(*usage.Paygo.Spend).Cmp(exactNumber(*usage.Paygo.Budget)) >= 0 {
		return "reached"
	}
	return "below-budget"
}

// Schema decoding has already checked RFC 3339 syntax. Go needs uppercase
// separators and cannot compare leap seconds or subnanosecond instants safely.
func parseBudgetTimestamp(s string) (time.Time, bool) {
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

func markDominance(ranked []RankedRoute) {
	for i := range ranked {
		route := &ranked[i]
		for _, other := range ranked {
			scoreCmp := other.WeightedScore.Cmp(route.WeightedScore.Rat)
			if scoreCmp < 0 {
				break // no subsequent route can dominate this score
			}
			cmp, comparable := compareCosts(other.Cost, route.Cost)
			if comparable && cmp <= 0 && (cmp < 0 || scoreCmp > 0) {
				route.Dominated, route.DominatingRouteID = true, other.RouteID
				if t, d := route.Cost.TimePerTaskSeconds.Value, other.Cost.TimePerTaskSeconds.Value; t != nil && d != nil {
					route.TimeDifferenceSeconds = &cost.Decimal{Rat: new(big.Rat).Sub(t.Rat, d.Rat)}
				}
				break
			}
		}
	}
}

func compareCosts(a, b cost.Result) (int, bool) {
	x, y := a.Amount.Value, b.Amount.Value
	if a.Currency != b.Currency && x.Sign() != 0 && y.Sign() != 0 {
		return 0, false
	}
	return x.Cmp(y.Rat), true
}
