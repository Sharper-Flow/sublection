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
	scheduling               catalog.Scheduling
	weightSet                string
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
	taskProfileSource  string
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
			id: agent.id, role: agent.role, scheduling: role.Scheduling, weightSet: agent.weightSet,
		}
		if agent.scheduling != nil {
			resolved.scheduling = *agent.scheduling
		}
		resolved.weights, resolved.weightsDifferFromDefault, err = resolveWeights(role, agent, roles.AAIndexVersion, in.points)
		if err != nil {
			return preparedInput{}, fmt.Errorf("agent %q: %w", agent.id, err)
		}
		for _, id := range agent.candidateIDs {
			route, err := scoreRoute(in.candidates[id], resolved.weights, in.points.evaluations)
			if err != nil {
				return preparedInput{}, fmt.Errorf("agent %q, candidate %q: %w", agent.id, id, err)
			}
			profile := agent.measuredProfiles[identityKey(route.identity)]
			route.taskProfileSource = "measured"
			if profile == nil {
				profile = agent.sharedProfile
				route.taskProfileSource = "shared-estimate"
			}
			route.terms.Profile = *profile
			resolved.routes = append(resolved.routes, route)
		}
		out.agents = append(out.agents, resolved)
	}
	return out, nil
}

func resolveWeights(role catalog.Role, agent agentInput, catalogIndexVersion string, points *pointIndex) ([]weightedEvaluation, bool, error) {
	builtIn, kind := role.DefaultEvaluations, "benchmark"
	if agent.weightSet == freeWeightSet {
		builtIn, kind = role.FreeEvaluations, "index"
	}
	baseline := make(map[string]*big.Rat, len(builtIn))
	versions := make(map[string]string, len(builtIn))
	for _, e := range builtIn {
		baseline[e.EvaluationID] = big.NewRat(int64(e.WeightPercent), 100)
		versions[e.EvaluationID] = e.EvaluationVersion
	}
	effective := baseline
	if override := agent.weights; override != nil {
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
	differs := !maps.EqualFunc(baseline, effective, func(a, b *big.Rat) bool { return a.Cmp(b) == 0 })

	weights := make([]weightedEvaluation, 0, len(effective))
	for _, id := range slices.Sorted(maps.Keys(effective)) {
		e := points.evaluations[id]
		version := ""
		if e != nil {
			version = e.version
		}
		if !differs {
			version = versions[id]
			if e != nil {
				if e.version != version || e.kind != kind {
					return nil, false, fmt.Errorf("%s evaluation %q requires %s version %q; input has %s version %q",
						agent.weightSet, id, kind, version, e.kind, e.version)
				}
				if agent.weightSet == freeWeightSet && points.indexVersion != catalogIndexVersion {
					return nil, false, fmt.Errorf("free evaluation %q requires index_version %q; input has %q",
						id, catalogIndexVersion, points.indexVersion)
				}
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
