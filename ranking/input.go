package ranking

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"reflect"
	"strconv"
	"strings"

	"github.com/Sharper-Flow/sublection/catalog"
	"github.com/Sharper-Flow/sublection/cost"
	"github.com/Sharper-Flow/sublection/schema"
)

const (
	defaultWeightSet = "default"
	freeWeightSet    = "free"
)

type agentInput struct {
	id               string
	role             string
	scheduling       *catalog.Scheduling
	weightSet        string
	weights          map[string]*big.Rat
	sharedProfile    *schema.TaskTokenProfile
	measuredProfiles map[providerModelEffort]*schema.TaskTokenProfile
	candidateIDs     []string
}

type providerModelEffort struct {
	provider, model string
	effort          schema.Effort
}

func identityKey(id *schema.ModelIdentityMapping) providerModelEffort {
	return providerModelEffort{id.Provider, id.ProviderModelID, id.Effort}
}

type candidateInput struct {
	id       string
	identity *schema.ModelIdentityMapping
	terms    cost.Input
}

type rankingInput struct {
	agents         []agentInput
	candidates     map[string]candidateInput
	points         *pointIndex
	evaluationTime *schema.EvaluationTime
}

func decodeInput(data []byte) (rankingInput, error) {
	var in rankingInput
	var agents, candidates, points, reference, supporting []json.RawMessage
	if err := decodeObject(data, map[string]decodeField{
		"agents":               jsonField(&agents),
		"candidates":           jsonField(&candidates),
		"evaluation_points":    jsonField(&points),
		"reference_population": jsonField(&reference),
		"supporting_evidence":  jsonField(&supporting),
		"evaluation_time":      retrievalField(&in.evaluationTime),
	}); err != nil {
		return rankingInput{}, fmt.Errorf("ranking input: %w", err)
	}
	if agents == nil || candidates == nil || points == nil {
		return rankingInput{}, fmt.Errorf("ranking input: agents, candidates, and evaluation_points arrays are required")
	}

	in.candidates = make(map[string]candidateInput, len(candidates))
	identityRoutes := make(map[providerModelEffort]string, len(candidates))
	for i, raw := range candidates {
		candidate, err := decodeCandidate(raw)
		if err != nil {
			return rankingInput{}, fmt.Errorf("candidates[%d]: %w", i, err)
		}
		if _, exists := in.candidates[candidate.id]; exists {
			return rankingInput{}, fmt.Errorf("duplicate candidate ID %q", candidate.id)
		}
		identity := candidate.identity
		key := identityKey(identity)
		if firstID, exists := identityRoutes[key]; exists {
			first := in.candidates[firstID].identity
			if first.Status != identity.Status || first.AAModelID != identity.AAModelID {
				return rankingInput{}, fmt.Errorf("conflicting model identity for provider %q model %q at effort %q: candidate %q is %s (AA model ID %q), candidate %q is %s (AA model ID %q)",
					key.provider, key.model, effortName(key.effort), firstID, first.Status, first.AAModelID,
					candidate.id, identity.Status, identity.AAModelID)
			}
		} else {
			identityRoutes[key] = candidate.id
		}
		in.candidates[candidate.id] = candidate
	}

	seen := make(map[string]bool, len(agents))
	profiles := make(map[string]*schema.TaskTokenProfile, len(agents))
	for i, raw := range agents {
		agent, err := decodeAgent(raw, in.candidates, profiles)
		if err != nil {
			return rankingInput{}, fmt.Errorf("agents[%d]: %w", i, err)
		}
		if seen[agent.id] {
			return rankingInput{}, fmt.Errorf("duplicate agent ID %q", agent.id)
		}
		seen[agent.id] = true
		in.agents = append(in.agents, agent)
	}

	for i, raw := range supporting {
		if _, err := schema.Decode[schema.SupportingEvidence](raw); err != nil {
			return rankingInput{}, fmt.Errorf("supporting_evidence[%d]: %w", i, err)
		}
	}
	index, err := indexPoints(points, reference)
	if err != nil {
		return rankingInput{}, err
	}
	in.points = index
	return in, nil
}

func decodeAgent(raw json.RawMessage, candidates map[string]candidateInput, profiles map[string]*schema.TaskTokenProfile) (agentInput, error) {
	agent := agentInput{weightSet: defaultWeightSet}
	var measured []json.RawMessage
	if err := decodeObject(raw, map[string]decodeField{
		"id":         jsonField(&agent.id),
		"role":       jsonField(&agent.role),
		"scheduling": jsonField(&agent.scheduling),
		"weight_set": jsonField(&agent.weightSet),
		"weights": func(raw json.RawMessage) error {
			var err error
			agent.weights, err = decodeWeights(raw)
			return err
		},
		"task_profile":  retrievalField(&agent.sharedProfile),
		"task_profiles": jsonField(&measured),
		"candidate_ids": jsonField(&agent.candidateIDs),
	}); err != nil {
		return agentInput{}, err
	}
	switch agent.weightSet {
	case defaultWeightSet, freeWeightSet:
	default:
		return agentInput{}, fmt.Errorf("weight_set: expected %q or %q, got %q", defaultWeightSet, freeWeightSet, agent.weightSet)
	}
	if strings.TrimSpace(agent.id) == "" || strings.TrimSpace(agent.role) == "" || agent.sharedProfile == nil || agent.candidateIDs == nil {
		return agentInput{}, fmt.Errorf("id, role, task_profile, and candidate_ids are required")
	}
	if agent.sharedProfile.AgentID != agent.id {
		return agentInput{}, fmt.Errorf("agent %q: task_profile.agent_id %q does not match", agent.id, agent.sharedProfile.AgentID)
	}
	if s := agent.scheduling; s != nil && *s != catalog.Blocking && *s != catalog.Background {
		return agentInput{}, fmt.Errorf("agent %q: invalid scheduling %q", agent.id, *s)
	}
	if err := registerTaskProfile(profiles, agent.sharedProfile); err != nil {
		return agentInput{}, err
	}
	reachable := make(map[string]bool, len(agent.candidateIDs))
	var reachableTuples map[providerModelEffort]bool
	if len(measured) > 0 {
		reachableTuples = make(map[providerModelEffort]bool, len(agent.candidateIDs))
		agent.measuredProfiles = make(map[providerModelEffort]*schema.TaskTokenProfile, len(measured))
	}
	for _, id := range agent.candidateIDs {
		candidate, exists := candidates[id]
		if !exists {
			return agentInput{}, fmt.Errorf("agent %q: unknown candidate ID %q", agent.id, id)
		}
		if reachable[id] {
			return agentInput{}, fmt.Errorf("agent %q: duplicate reachable candidate ID %q", agent.id, id)
		}
		reachable[id] = true
		if reachableTuples != nil {
			reachableTuples[identityKey(candidate.identity)] = true
		}
	}
	for i, raw := range measured {
		key, profile, err := decodeTaskProfileOverride(raw)
		if err != nil {
			return agentInput{}, fmt.Errorf("agent %q: task_profiles[%d]: %w", agent.id, i, err)
		}
		switch {
		case profile.AgentID != agent.id:
			return agentInput{}, fmt.Errorf("agent %q: task_profiles[%d]: task_profile.agent_id %q does not match", agent.id, i, profile.AgentID)
		case !reachableTuples[key]:
			return agentInput{}, fmt.Errorf("agent %q: task_profiles[%d]: no reachable candidate for provider %q model %q at effort %q",
				agent.id, i, key.provider, key.model, effortName(key.effort))
		case agent.measuredProfiles[key] != nil:
			return agentInput{}, fmt.Errorf("agent %q: task_profiles[%d]: duplicate selector for provider %q model %q at effort %q",
				agent.id, i, key.provider, key.model, effortName(key.effort))
		}
		if err := registerTaskProfile(profiles, profile); err != nil {
			return agentInput{}, fmt.Errorf("task_profiles[%d]: %w", i, err)
		}
		agent.measuredProfiles[key] = profile
	}
	return agent, nil
}

func registerTaskProfile(profiles map[string]*schema.TaskTokenProfile, profile *schema.TaskTokenProfile) error {
	if first, exists := profiles[profile.ProfileID]; exists {
		// The profile ID identifies the workload, not the agent using it.
		if !reflect.DeepEqual(first.RequestGroups, profile.RequestGroups) ||
			!reflect.DeepEqual(first.AllowanceConversion, profile.AllowanceConversion) {
			return fmt.Errorf("conflicting task_profile ID %q for agents %q and %q", profile.ProfileID, first.AgentID, profile.AgentID)
		}
	} else {
		profiles[profile.ProfileID] = profile
	}
	return nil
}

func decodeTaskProfileOverride(raw json.RawMessage) (providerModelEffort, *schema.TaskTokenProfile, error) {
	var provider, model, effort json.RawMessage
	var profile *schema.TaskTokenProfile
	if err := decodeObject(raw, map[string]decodeField{
		"provider":          jsonField(&provider),
		"provider_model_id": jsonField(&model),
		"effort":            jsonField(&effort),
		"task_profile":      retrievalField(&profile),
	}); err != nil {
		return providerModelEffort{}, nil, err
	}
	if provider == nil || model == nil || effort == nil || profile == nil {
		return providerModelEffort{}, nil, fmt.Errorf("provider, provider_model_id, effort, and task_profile are required")
	}
	// The identity contract owns provider, model and effort validation. An
	// unmapped identity lets us validate that tuple without supplying an AA ID.
	identity, err := schema.Decode[schema.ModelIdentityMapping](fmt.Appendf(nil,
		`{"provider":%s,"provider_model_id":%s,"effort":%s,"status":"unmapped"}`, provider, model, effort))
	if err != nil {
		return providerModelEffort{}, nil, err
	}
	return identityKey(&identity), profile, nil
}

func decodeCandidate(raw json.RawMessage) (candidateInput, error) {
	var route candidateInput
	if err := decodeObject(raw, map[string]decodeField{
		"id":            jsonField(&route.id),
		"identity":      retrievalField(&route.identity),
		"cost_type":     jsonField(&route.terms.CostType),
		"rate_card":     retrievalField(&route.terms.RateCard),
		"subscription":  retrievalField(&route.terms.Subscription),
		"deployment":    retrievalField(&route.terms.Deployment),
		"concurrency":   jsonField(&route.terms.Concurrency),
		"speed":         retrievalField(&route.terms.Speed),
		"current_usage": retrievalField(&route.terms.CurrentUsage),
	}); err != nil {
		return candidateInput{}, err
	}
	if strings.TrimSpace(route.id) == "" || route.identity == nil || strings.TrimSpace(string(route.terms.CostType)) == "" {
		return candidateInput{}, fmt.Errorf("id, identity, and cost_type are required")
	}
	switch route.terms.CostType {
	case cost.PayPerToken, cost.Subscription, cost.SelfHosted:
	default:
		return candidateInput{}, fmt.Errorf("candidate %q: unknown cost type %q", route.id, route.terms.CostType)
	}
	return route, nil
}

type decodeField func(json.RawMessage) error

func jsonField[T any](dst *T) decodeField {
	return func(raw json.RawMessage) error {
		return json.Unmarshal(raw, dst)
	}
}

func retrievalField[T schema.Payload](dst **T) decodeField {
	return func(raw json.RawMessage) error {
		value, err := schema.Decode[T](raw)
		if err != nil {
			return err
		}
		*dst = &value
		return nil
	}
}

func decodeObject(raw []byte, fields map[string]decodeField) error {
	return readObject(raw, func(key string, value json.RawMessage) error {
		decode, ok := fields[key]
		if !ok {
			return fmt.Errorf("unknown field %q", key)
		}
		if err := decode(value); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		return nil
	})
}

// The envelope owns its field names and presence rules. Retrieval objects stay
// opaque here so schema.Decode owns their validation and duplicate handling.
func readObject(raw []byte, member func(string, json.RawMessage) error) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	start, err := d.Token()
	if err != nil {
		return err
	}
	if start != json.Delim('{') {
		return fmt.Errorf("expected a JSON object")
	}
	seen := make(map[string]bool)
	for d.More() {
		token, err := d.Token()
		if err != nil {
			return err
		}
		key := token.(string)
		if seen[key] {
			return fmt.Errorf("duplicate field %q", key)
		}
		seen[key] = true

		var value json.RawMessage
		if err := d.Decode(&value); err != nil {
			return err
		}
		if bytes.Equal(value, []byte("null")) {
			return fmt.Errorf("field %q cannot be null", key)
		}
		if err := member(key, value); err != nil {
			return err
		}
	}
	if _, err := d.Token(); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return fmt.Errorf("expected exactly one JSON object")
	}
	return nil
}

func decodeWeights(raw []byte) (map[string]*big.Rat, error) {
	weights := make(map[string]*big.Rat)
	err := readObject(raw, func(id string, value json.RawMessage) error {
		if strings.TrimSpace(id) == "" {
			return fmt.Errorf("evaluation ID must not be blank")
		}
		literal := string(value)
		if value[0] != '-' && (value[0] < '0' || value[0] > '9') {
			return fmt.Errorf("evaluation %q: weight must be a nonnegative number", id)
		}
		// Bound decimal parsing before converting exponents to powers of ten.
		const limit = 1024
		if len(literal) > limit {
			return fmt.Errorf("evaluation %q: weight exceeds %d characters", id, limit)
		}
		if i := strings.IndexAny(literal, "eE"); i >= 0 {
			exponent, err := strconv.ParseInt(literal[i+1:], 10, 32)
			if err != nil || exponent < -limit || exponent > limit {
				return fmt.Errorf("evaluation %q: weight exponent must be between -%d and %d", id, limit, limit)
			}
		}
		weight, ok := new(big.Rat).SetString(literal)
		if !ok || weight.Sign() < 0 {
			return fmt.Errorf("evaluation %q: weight must be a nonnegative number", id)
		}
		weights[id] = weight
		return nil
	})
	return weights, err
}
