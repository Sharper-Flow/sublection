package ranking

import (
	"fmt"
	"maps"
	"math/big"
	"slices"

	"github.com/Sharper-Flow/sublection/catalog"
	"github.com/Sharper-Flow/sublection/schema"
)

type preparedInput struct {
	agents         []preparedAgent
	evaluationTime *schema.EvaluationTime
	indexVersion   string
}

type preparedAgent struct {
	id, role                 string
	profile                  schema.TaskTokenProfile
	scheduling               catalog.Scheduling
	weights                  []weightedEvaluation
	weightsDifferFromDefault bool
	routes                   []scoredRoute
}

type weightedEvaluation struct {
	id, version string
	weight      *big.Rat // share of the total in (0, 1]
}

type scoredRoute struct {
	candidateInput
	score              *big.Rat
	missingEvaluations []string
}

// prepare scores reachable routes and retains the profile and route terms
// needed to calculate cost on the same model and effort.
func prepare(data []byte) (preparedInput, error) {
	in, err := decodeInput(data)
	if err != nil {
		return preparedInput{}, err
	}
	roles, err := catalog.Default()
	if err != nil {
		return preparedInput{}, err
	}
	byID := make(map[string]catalog.Role, len(roles.Roles))
	for _, role := range roles.Roles {
		byID[role.ID] = role
	}

	out := preparedInput{evaluationTime: in.evaluationTime, indexVersion: in.points.indexVersion}
	for _, agent := range in.agents {
		role, found := byID[agent.role]
		if !found {
			return preparedInput{}, fmt.Errorf("agent %q: unknown role %q", agent.id, agent.role)
		}
		resolved := preparedAgent{
			id: agent.id, role: agent.role, profile: *agent.profile, scheduling: role.Scheduling,
		}
		if agent.scheduling != nil {
			resolved.scheduling = *agent.scheduling
		}
		resolved.weights, resolved.weightsDifferFromDefault, err = resolveWeights(role, agent.weights, in.points.evaluations)
		if err != nil {
			return preparedInput{}, fmt.Errorf("agent %q: %w", agent.id, err)
		}
		for _, id := range agent.candidateIDs {
			route, err := scoreRoute(in.candidates[id], resolved.weights, in.points.evaluations)
			if err != nil {
				return preparedInput{}, fmt.Errorf("agent %q, candidate %q: %w", agent.id, id, err)
			}
			resolved.routes = append(resolved.routes, route)
		}
		out.agents = append(out.agents, resolved)
	}
	return out, nil
}

func resolveWeights(role catalog.Role, override map[string]*big.Rat, evaluations map[string]*evaluation) ([]weightedEvaluation, bool, error) {
	defaults := make(map[string]*big.Rat, len(role.DefaultEvaluations))
	versions := make(map[string]string, len(role.DefaultEvaluations))
	for _, e := range role.DefaultEvaluations {
		defaults[e.EvaluationID] = big.NewRat(int64(e.WeightPercent), 100)
		versions[e.EvaluationID] = e.EvaluationVersion
	}
	effective := defaults
	if override != nil {
		total := new(big.Rat)
		for _, weight := range override {
			total.Add(total, weight)
		}
		if total.Sign() == 0 {
			return nil, false, fmt.Errorf("weights must have a positive total")
		}
		effective = make(map[string]*big.Rat, len(override))
		for id, weight := range override {
			if weight.Sign() > 0 {
				effective[id] = new(big.Rat).Quo(weight, total)
			}
		}
	}
	differs := !maps.EqualFunc(defaults, effective, func(a, b *big.Rat) bool { return a.Cmp(b) == 0 })

	weights := make([]weightedEvaluation, 0, len(effective))
	for _, id := range slices.Sorted(maps.Keys(effective)) {
		e := evaluations[id]
		version := ""
		if e != nil {
			version = e.version
		}
		if !differs {
			version = versions[id]
			if e != nil && (e.version != version || e.kind != "benchmark") {
				return nil, false, fmt.Errorf("default evaluation %q requires benchmark version %q; input has %s version %q",
					id, version, e.kind, e.version)
			}
		}
		weights = append(weights, weightedEvaluation{id, version, effective[id]})
	}
	return weights, differs, nil
}

func scoreRoute(candidate candidateInput, weights []weightedEvaluation, evaluations map[string]*evaluation) (scoredRoute, error) {
	result := scoredRoute{candidateInput: candidate}
	if candidate.identity.Status == "unmapped" {
		return result, nil
	}
	key := modelEffort{candidate.identity.AAModelID, candidate.identity.Effort}
	score := new(big.Rat)
	for _, weight := range weights {
		e := evaluations[weight.id]
		if e == nil || !e.points[key].candidate {
			result.missingEvaluations = append(result.missingEvaluations, weight.id)
			continue
		}
		if len(e.population) == 0 {
			return scoredRoute{}, fmt.Errorf("evaluation %q has a candidate score but no reference_population", weight.id)
		}
		percentile := e.percentile(e.points[key].score)
		score.Add(score, percentile.Mul(percentile, weight.weight))
	}
	if len(result.missingEvaluations) == 0 {
		result.score = score
	}
	return result, nil
}
