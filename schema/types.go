package schema

import (
	"encoding/json"
	"fmt"
	"math/big"
)

// Count is an exact nonnegative integer within the JSON safe integer range.
type Count int64

// UnmarshalJSON accepts equivalent JSON integer spellings such as 12 and 12.0.
// The same decimal length and exponent limits apply as in Decode.
func (c *Count) UnmarshalJSON(data []byte) error {
	var n json.RawMessage
	if err := json.Unmarshal(data, &n); err != nil {
		return err
	}
	// Check the JSON token before interpreting an exact rational.
	if n[0] != '-' && (n[0] < '0' || n[0] > '9') {
		return fmt.Errorf("invalid count: %s", data)
	}
	literal := string(n)
	if !decimalWithinLimits(literal) {
		return errNumberLimit
	}
	r, ok := new(big.Rat).SetString(literal)
	if !ok || !r.IsInt() || r.Sign() < 0 || r.Num().BitLen() > 53 {
		return fmt.Errorf("invalid count: %s", data)
	}
	*c = Count(r.Num().Int64())
	return nil
}

type Subscription struct {
	SubscriptionID           string                    `json:"subscription_id"`
	Provider                 string                    `json:"provider"`
	Fee                      Fee                       `json:"fee"`
	BillingPeriod            Period                    `json:"billing_period"`
	Allowance                Allowance                 `json:"allowance"`
	ResetWindow              *ResetWindow              `json:"reset_window"`
	CoveredModels            []string                  `json:"covered_models"`
	AllowanceRatesPerMillion map[string]AllowanceRates `json:"allowance_rates_per_million,omitempty"`
	Overage                  Overage                   `json:"overage"`
}

func (Subscription) topic() string { return "subscription" }

// AllowanceRates measures plan units per million tokens. Nil means unpublished.
type AllowanceRates struct {
	Input           *json.Number `json:"input,omitempty"`
	CachedInputRead *json.Number `json:"cached_input_read,omitempty"`
	CacheWrite      *json.Number `json:"cache_write,omitempty"`
	Output          *json.Number `json:"output,omitempty"`
	Reasoning       *json.Number `json:"reasoning,omitempty"`
}

type Fee struct {
	Amount   json.Number `json:"amount"`
	Currency string      `json:"currency"`
}

type Period struct {
	Count Count  `json:"count"`
	Unit  string `json:"unit"`
}

type ResetWindow struct {
	Kind string `json:"kind"`
	Period
}

// Allowance retains the provider's unit. A nil amount is not a zero allowance.
type Allowance struct {
	Unit   string       `json:"unit"`
	Amount *json.Number `json:"amount"`
}

type Overage struct {
	Mode  string `json:"mode"`
	Terms string `json:"terms,omitempty"`
}

// Effort identifies a source-reported reasoning level or states that effort
// does not apply. It never represents an unknown level.
type Effort struct {
	Status string `json:"status"`
	Level  string `json:"level,omitempty"`
}

type ModelRateCard struct {
	Provider        string      `json:"provider"`
	ProviderModelID string      `json:"provider_model_id"`
	Effort          Effort      `json:"effort"`
	Currency        string      `json:"currency"`
	Prices          TokenPrices `json:"prices"`
	Tiers           *PriceTiers `json:"tiers,omitempty"`
}

func (ModelRateCard) topic() string { return "model-rate-card" }

// TokenPrices holds prices per million tokens. Nil prices are unavailable or,
// for reasoning included in output, not applicable.
type TokenPrices struct {
	Input            *json.Number `json:"input"`
	CachedInputRead  *json.Number `json:"cached_input_read"`
	CacheWrite       *json.Number `json:"cache_write"`
	Output           *json.Number `json:"output"`
	ReasoningBilling string       `json:"reasoning_billing"`
	Reasoning        *json.Number `json:"reasoning"`
}

type PriceTiers struct {
	IncludeCachedTokens bool                  `json:"include_cached_tokens"`
	AppliesTo           string                `json:"applies_to"`
	Bands               []PriceBand           `json:"bands"`
	ExcessOnly          *ExcessOnlyAllocation `json:"excess_only,omitempty"`
}

// ExcessOnlyAllocation records the provider's ordering of counted prompt classes
// from the base band upward, and which rate to use for output and separate reasoning.
type ExcessOnlyAllocation struct {
	PromptTokenOrder []string `json:"prompt_token_order"`
	OutputRate       string   `json:"output_rate"`
	ReasoningRate    string   `json:"reasoning_rate"`
}

type PriceBand struct {
	AbovePromptTokens Count       `json:"above_prompt_tokens"`
	Prices            TokenPrices `json:"prices"`
}

type AAEvaluationPoint struct {
	AAModelID         string      `json:"aa_model_id"`
	Effort            Effort      `json:"effort"`
	Kind              string      `json:"kind"`
	EvaluationID      string      `json:"evaluation_id"`
	EvaluationVersion string      `json:"evaluation_version"`
	IndexVersion      string      `json:"index_version,omitempty"`
	Score             json.Number `json:"score"`
	Scale             ScoreScale  `json:"scale"`
	HigherIsBetter    bool        `json:"higher_is_better"`
}

func (AAEvaluationPoint) topic() string { return "aa-evaluation-point" }

// SupportingEvidence records a non-Artificial Analysis benchmark result.
// It neither substitutes for an AAEvaluationPoint nor affects rankings.
type SupportingEvidence struct {
	BenchmarkID      string      `json:"benchmark_id"`
	Provider         string      `json:"provider"`
	ProviderModelID  string      `json:"provider_model_id"`
	Effort           Effort      `json:"effort"`
	Score            json.Number `json:"score"`
	Scale            ScoreScale  `json:"scale"`
	HigherIsBetter   bool        `json:"higher_is_better"`
	TestRunner       string      `json:"test_runner"`
	RunnerMakesModel bool        `json:"runner_makes_model"`
	SampleSize       Count       `json:"sample_size"`
	SourceURL        string      `json:"source_url"`
}

func (SupportingEvidence) topic() string { return "supporting-evidence" }

type ScoreScale struct {
	Unit    string       `json:"unit"`
	Minimum *json.Number `json:"minimum,omitempty"`
	Maximum *json.Number `json:"maximum,omitempty"`
}

type ModelIdentityMapping struct {
	Provider        string `json:"provider"`
	ProviderModelID string `json:"provider_model_id"`
	Effort          Effort `json:"effort"`
	Status          string `json:"status"`
	AAModelID       string `json:"aa_model_id,omitempty"`
}

func (ModelIdentityMapping) topic() string { return "model-identity-mapping" }

// TaskTokenProfile identifies one workload. Keep ProfileID stable for an
// unchanged workload and issue a distinct namespaced ID when the workload changes.
type TaskTokenProfile struct {
	ProfileID           string               `json:"profile_id"`
	AgentID             string               `json:"agent_id"`
	RequestGroups       []RequestGroup       `json:"request_groups"`
	AllowanceConversion *AllowanceConversion `json:"allowance_conversion,omitempty"`
}

func (TaskTokenProfile) topic() string { return "task-token-profile" }

// RequestGroup represents Count requests with identical per-request token counts.
// Prompt size is the sum of InputTokens, CachedInputReadTokens and CacheWriteTokens.
type RequestGroup struct {
	Count                 Count `json:"count"`
	InputTokens           Count `json:"input_tokens"`
	CachedInputReadTokens Count `json:"cached_input_read_tokens"`
	CacheWriteTokens      Count `json:"cache_write_tokens"`
	OutputTokens          Count `json:"output_tokens"`
	ReasoningTokens       Count `json:"reasoning_tokens"`
}

type AllowanceConversion struct {
	RequestsPerTask *Count `json:"requests_per_task,omitempty"`
	MessagesPerTask *Count `json:"messages_per_task,omitempty"`
}

type Speed struct {
	Provider                string           `json:"provider"`
	ProviderModelID         string           `json:"provider_model_id"`
	Effort                  Effort           `json:"effort"`
	TimePerTaskSeconds      *TaskTimeMeasure `json:"time_per_task_seconds,omitempty"`
	OutputTokensPerSecond   *SpeedMeasure    `json:"output_tokens_per_second,omitempty"`
	TimeToFirstTokenSeconds *SpeedMeasure    `json:"time_to_first_token_seconds,omitempty"`
}

func (Speed) topic() string { return "speed" }

// TaskTimeMeasure applies only to the workload identified by TaskProfileID.
// Ranking must match it to the exact TaskTokenProfile.ProfileID, not AgentID.
type TaskTimeMeasure struct {
	SpeedMeasure
	TaskProfileID string `json:"task_profile_id"`
}

type SpeedMeasure struct {
	Value  json.Number `json:"value"`
	Source string      `json:"source"`
}

// SelfHostedDeployment carries total throughput for every concurrency level
// from 1 through ConcurrencyLimit, not per-request throughput.
type SelfHostedDeployment struct {
	DeploymentID                            string                `json:"deployment_id"`
	ProviderModelID                         string                `json:"provider_model_id"`
	Effort                                  Effort                `json:"effort"`
	ConcurrencyLimit                        Count                 `json:"concurrency_limit"`
	ContextLimitTokens                      Count                 `json:"context_limit_tokens"`
	TotalOutputTokensPerSecondByConcurrency map[Count]json.Number `json:"total_output_tokens_per_second_by_concurrency"`
}

func (SelfHostedDeployment) topic() string { return "self-hosted-deployment" }

type CurrentUsage struct {
	ObservedAt   string             `json:"observed_at"` // RFC 3339 date-time
	Subscription *SubscriptionUsage `json:"subscription,omitempty"`
	Paygo        *PaygoUsage        `json:"paygo,omitempty"`
}

func (CurrentUsage) topic() string { return "current-usage" }

type SubscriptionUsage struct {
	SubscriptionID string    `json:"subscription_id"`
	Remaining      Allowance `json:"remaining"`
	ResetsAt       *string   `json:"resets_at"` // RFC 3339 date-time; nil when unknown
}

type PaygoUsage struct {
	AccountID string       `json:"account_id"`
	Currency  string       `json:"currency"`
	Spend     *json.Number `json:"spend,omitempty"`
	Budget    *json.Number `json:"budget,omitempty"`
}

type EvaluationTime struct {
	AsOf string `json:"as_of"` // RFC 3339 date-time
}

func (EvaluationTime) topic() string { return "evaluation-time" }
