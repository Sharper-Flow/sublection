package schema

import (
	"encoding/json"
	"fmt"
	"math"
)

// Count is an exact nonnegative integer within the JSON safe integer range.
type Count int64

// UnmarshalJSON accepts equivalent JSON integer spellings such as 12 and 12.0.
func (c *Count) UnmarshalJSON(data []byte) error {
	var n *float64
	if err := json.Unmarshal(data, &n); err != nil {
		return err
	}
	if n == nil || *n < 0 || *n > 1<<53-1 || math.Trunc(*n) != *n {
		return fmt.Errorf("invalid token or request count: %s", data)
	}
	*c = Count(*n)
	return nil
}

type Subscription struct {
	SubscriptionID string       `json:"subscription_id"`
	Provider       string       `json:"provider"`
	Fee            Fee          `json:"fee"`
	BillingPeriod  Period       `json:"billing_period"`
	Allowance      Allowance    `json:"allowance"`
	ResetWindow    *ResetWindow `json:"reset_window"`
	CoveredModels  []string     `json:"covered_models"`
	Overage        Overage      `json:"overage"`
}

func (Subscription) topic() string { return "subscription" }

type Fee struct {
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency"`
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
	Unit   string   `json:"unit"`
	Amount *float64 `json:"amount"`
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
	Input            *float64 `json:"input"`
	CachedInputRead  *float64 `json:"cached_input_read"`
	CacheWrite       *float64 `json:"cache_write"`
	Output           *float64 `json:"output"`
	ReasoningBilling string   `json:"reasoning_billing"`
	Reasoning        *float64 `json:"reasoning"`
}

type PriceTiers struct {
	IncludeCachedTokens bool        `json:"include_cached_tokens"`
	AppliesTo           string      `json:"applies_to"`
	Bands               []PriceBand `json:"bands"`
}

type PriceBand struct {
	AbovePromptTokens Count       `json:"above_prompt_tokens"`
	Prices            TokenPrices `json:"prices"`
}

type AAEvaluationPoint struct {
	AAModelID         string     `json:"aa_model_id"`
	Effort            Effort     `json:"effort"`
	Kind              string     `json:"kind"`
	EvaluationID      string     `json:"evaluation_id"`
	EvaluationVersion string     `json:"evaluation_version"`
	IndexVersion      string     `json:"index_version,omitempty"`
	Score             float64    `json:"score"`
	Scale             ScoreScale `json:"scale"`
	HigherIsBetter    bool       `json:"higher_is_better"`
}

func (AAEvaluationPoint) topic() string { return "aa-evaluation-point" }

type ScoreScale struct {
	Unit    string   `json:"unit"`
	Minimum *float64 `json:"minimum,omitempty"`
	Maximum *float64 `json:"maximum,omitempty"`
}

type ModelIdentityMapping struct {
	Provider        string `json:"provider"`
	ProviderModelID string `json:"provider_model_id"`
	Effort          Effort `json:"effort"`
	Status          string `json:"status"`
	AAModelID       string `json:"aa_model_id,omitempty"`
}

func (ModelIdentityMapping) topic() string { return "model-identity-mapping" }

type TaskTokenProfile struct {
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
	Provider                string        `json:"provider"`
	ProviderModelID         string        `json:"provider_model_id"`
	Effort                  Effort        `json:"effort"`
	TimePerTaskSeconds      *SpeedMeasure `json:"time_per_task_seconds,omitempty"`
	OutputTokensPerSecond   *SpeedMeasure `json:"output_tokens_per_second,omitempty"`
	TimeToFirstTokenSeconds *SpeedMeasure `json:"time_to_first_token_seconds,omitempty"`
}

func (Speed) topic() string { return "speed" }

type SpeedMeasure struct {
	Value  float64 `json:"value"`
	Source string  `json:"source"`
}

type SelfHostedDeployment struct {
	DeploymentID                            string            `json:"deployment_id"`
	ProviderModelID                         string            `json:"provider_model_id"`
	Effort                                  Effort            `json:"effort"`
	ConcurrencyLimit                        Count             `json:"concurrency_limit"`
	ContextLimitTokens                      Count             `json:"context_limit_tokens"`
	TotalOutputTokensPerSecondByConcurrency map[Count]float64 `json:"total_output_tokens_per_second_by_concurrency"`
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
	AccountID string   `json:"account_id"`
	Currency  string   `json:"currency"`
	Spend     *float64 `json:"spend,omitempty"`
	Budget    *float64 `json:"budget,omitempty"`
}

type EvaluationTime struct {
	AsOf string `json:"as_of"` // RFC 3339 date-time
}

func (EvaluationTime) topic() string { return "evaluation-time" }
