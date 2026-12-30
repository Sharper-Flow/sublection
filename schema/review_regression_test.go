package schema_test

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/Sharper-Flow/sublection/schema"
)

func TestDecodeDuplicateEffortUsesLastObject(t *testing.T) {
	data := bytes.Replace(example(t, "aa-evaluation-point"), []byte(`"effort":`),
		[]byte(`"effort":{"status":"applicable","level":"high"},"effort":`), 1)
	data = bytes.Replace(data, []byte(`"status": "applicable", "level": "medium"`), []byte(`"status": "not-applicable"`), 1)
	got := mustDecode[schema.AAEvaluationPoint](t, data)
	if got.Effort.Status != "not-applicable" || got.Effort.Level != "" {
		t.Fatalf("second effort object did not replace the first: %+v", got.Effort)
	}
}

func TestDecodeRequiresOneFullDocument(t *testing.T) {
	data := example(t, "evaluation-time")
	mustDecode[schema.EvaluationTime](t, append(bytes.Clone(data), ' ', '\t'))
	for _, suffix := range []string{" {}", " trailing-garbage"} {
		if err := decodeError[schema.EvaluationTime](append(bytes.Clone(data), suffix...)); err == nil {
			t.Errorf("accepted trailing input %q", suffix)
		}
	}
}

func TestExcessOnlyRequiresAllocationRule(t *testing.T) {
	data := variant(t, "model-rate-card", func(p object) {
		objectAt(p, "tiers")["applies_to"] = "excess-only"
	})
	requireWireError(t, decodeError[schema.ModelRateCard](data))
}

func TestExcessOnlyAllocationRule(t *testing.T) {
	const topic = "model-rate-card"
	rateCard := func(change func(tiers, rule object)) []byte {
		return variant(t, topic, func(p object) {
			prices := objectAt(p, "prices")
			prices["cached_input_read"], prices["cache_write"] = json.Number("0.14"), json.Number("0.8")
			prices["reasoning_billing"], prices["reasoning"] = "separate", json.Number("0.4")
			tiers := objectAt(p, "tiers")
			tiers["applies_to"] = "excess-only"
			tiers["bands"] = []object{
				{"above_prompt_tokens": 2, "prices": object{
					"input": json.Number("1.6"), "cached_input_read": json.Number("0.16"), "cache_write": json.Number("0.9"),
					"output": 7, "reasoning_billing": "separate", "reasoning": json.Number("0.45"),
				}},
				{"above_prompt_tokens": 6, "prices": object{
					"input": 2, "cached_input_read": json.Number("0.2"), "cache_write": 1,
					"output": 8, "reasoning_billing": "separate", "reasoning": json.Number("0.5"),
				}},
			}
			rule := object{
				"prompt_token_order": []string{"cached_input_read", "input", "cache_write"},
				"output_rate":        "highest-triggered-band",
				"reasoning_rate":     "base",
			}
			tiers["excess_only"] = rule
			if change != nil {
				change(tiers, rule)
			}
		})
	}
	task := mustDecode[schema.TaskTokenProfile](t, variant(t, "task-token-profile", func(p object) {
		p["request_groups"] = []object{{
			"count": 1, "input_tokens": 4, "cached_input_read_tokens": 3, "cache_write_tokens": 2,
			"output_tokens": 5, "reasoning_tokens": 1,
		}}
		delete(p, "allowance_conversion")
	}))
	got := mustDecode[schema.ModelRateCard](t, rateCard(nil))
	// For this request, base takes 2 cached reads; band 1 takes 1 cached read
	// and 3 input tokens; band 2 takes 1 input and 2 cache writes. All 5
	// output tokens use band 2; the separate reasoning token uses base.
	if len(task.RequestGroups) != 1 || task.RequestGroups[0] != (schema.RequestGroup{
		Count: 1, InputTokens: 4, CachedInputReadTokens: 3, CacheWriteTokens: 2,
		OutputTokens: 5, ReasoningTokens: 1,
	}) {
		t.Fatalf("mixed task workload changed: %+v", task)
	}
	if got.Tiers == nil || !got.Tiers.IncludeCachedTokens || got.Tiers.AppliesTo != "excess-only" ||
		len(got.Tiers.Bands) != 2 || got.Tiers.Bands[0].AbovePromptTokens != 2 || got.Tiers.Bands[1].AbovePromptTokens != 6 {
		t.Fatalf("mixed allocation thresholds changed: %+v", got.Tiers)
	}
	rule := got.Tiers.ExcessOnly
	if rule == nil || !slices.Equal(rule.PromptTokenOrder, []string{"cached_input_read", "input", "cache_write"}) ||
		rule.OutputRate != "highest-triggered-band" || rule.ReasoningRate != "base" {
		t.Fatalf("mixed allocation rule changed: %+v", rule)
	}

	// Excluded cache classes stay at base. Four counted input tokens
	// split 2 in base and 2 in band 1; band 2 does not trigger.
	got = mustDecode[schema.ModelRateCard](t, rateCard(func(tiers, rule object) {
		tiers["include_cached_tokens"] = false
		rule["prompt_token_order"] = []string{"input"}
	}))
	if got.Tiers.IncludeCachedTokens || !slices.Equal(got.Tiers.ExcessOnly.PromptTokenOrder, []string{"input"}) {
		t.Fatalf("input-only allocation changed: %+v", got.Tiers)
	}

	for _, tc := range []struct {
		name   string
		change func(tiers, rule object)
	}{
		{"duplicate class", func(_, rule object) { rule["prompt_token_order"] = []string{"input", "input", "cache_write"} }},
		{"omitted counted class", func(_, rule object) { rule["prompt_token_order"] = []string{"input", "cache_write"} }},
		{"excluded classes", func(tiers, _ object) { tiers["include_cached_tokens"] = false }},
		{"wrong single class", func(tiers, rule object) {
			tiers["include_cached_tokens"] = false
			rule["prompt_token_order"] = []string{"cache_write"}
		}},
		{"missing output rate", func(_, rule object) { delete(rule, "output_rate") }},
		{"missing reasoning rate", func(_, rule object) { delete(rule, "reasoning_rate") }},
		{"invalid reasoning rate", func(_, rule object) { rule["reasoning_rate"] = "first-band" }},
		{"rule on whole-request", func(tiers, _ object) { tiers["applies_to"] = "whole-request" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireWireError(t, decodeError[schema.ModelRateCard](rateCard(tc.change)))
		})
	}
}
func TestExactRetrievalNumbers(t *testing.T) {
	t.Run("positive allowance smaller than float64", func(t *testing.T) {
		data := variant(t, "subscription", func(p object) {
			objectAt(p, "allowance")["amount"] = json.Number("1e-400")
		})
		got := mustDecode[schema.Subscription](t, data)
		if got.Allowance.Amount == nil || *got.Allowance.Amount != "1e-400" {
			t.Fatalf("positive allowance did not survive decoding: %v", got.Allowance.Amount)
		}
	})
	t.Run("zero distinct from unknown", func(t *testing.T) {
		data := variant(t, "current-usage", func(p object) {
			objectAt(objectAt(p, "subscription"), "remaining")["amount"] = json.Number("0")
		})
		got := mustDecode[schema.CurrentUsage](t, data)
		if got.Subscription.Remaining.Amount == nil || *got.Subscription.Remaining.Amount != "0" {
			t.Fatalf("known zero balance did not survive decoding: %v", got.Subscription.Remaining.Amount)
		}
	})
	t.Run("large price", func(t *testing.T) {
		data := variant(t, "model-rate-card", func(p object) {
			objectAt(p, "prices")["input"] = json.Number("9007199254740993")
		})
		got := mustDecode[schema.ModelRateCard](t, data)
		if got.Prices.Input == nil || *got.Prices.Input != "9007199254740993" {
			t.Fatalf("large price did not survive decoding: %v", got.Prices.Input)
		}
	})
	t.Run("score below bound by less than float64 precision", func(t *testing.T) {
		data := variant(t, "aa-evaluation-point", func(p object) {
			p["score"] = json.Number("1")
			objectAt(p, "scale")["minimum"] = json.Number("1.0000000000000001")
		})
		requireError(t, decodeError[schema.AAEvaluationPoint](data), "score is outside the stated scale")
	})
}

func TestCountDecodesExactIntegers(t *testing.T) {
	var got schema.Count
	if err := json.Unmarshal([]byte("9.007199254740991e15"), &got); err != nil || got != 9007199254740991 {
		t.Fatalf("safe integer in exponent form = %v, error = %v", got, err)
	}
	if err := json.Unmarshal([]byte("1.0000000000000001"), &got); err == nil {
		t.Fatalf("fractional count rounded to %v", got)
	}
}

func TestDecodeBoundsDecimalLiterals(t *testing.T) {
	for _, tc := range []struct {
		name, number string
	}{
		{"enormous_positive_exponent", "1e+99999999999999999999"},
		{"enormous_negative_exponent", "1E-99999999999999999999"},
		{"positive_exponent_over_limit", "1e1025"},
		{"negative_exponent_over_limit", "1e-1025"},
		{"oversized_literal", strings.Repeat("1", 1025)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := tierInputPrice(t, tc.number)
			requireError(t, decodeError[schema.ModelRateCard](data), "read model-rate-card payload: JSON number exceeds")
		})
	}
}

func TestDecodePreservesBoundedDecimalLiterals(t *testing.T) {
	for _, literal := range []string{
		"1e-400", "1e400", "1e-1024", "1E+1024", strings.Repeat("1", 1024),
	} {
		got := mustDecode[schema.ModelRateCard](t, tierInputPrice(t, literal))
		price := got.Tiers.Bands[0].Prices.Input
		if price == nil || price.String() != literal {
			t.Fatalf("input price did not preserve literal with %d characters: %v", len(literal), price)
		}
	}
}

func tierInputPrice(t *testing.T, literal string) []byte {
	t.Helper()
	return variant(t, "model-rate-card", func(p object) {
		bands := objectAt(p, "tiers")["bands"].([]any)
		objectAt(bands[0].(object), "prices")["input"] = json.Number(literal)
	})
}

func TestExactWorkloadIdentityRequired(t *testing.T) {
	t.Run("task profile", func(t *testing.T) {
		data := variant(t, "task-token-profile", func(p object) { delete(p, "profile_id") })
		requireWireError(t, decodeError[schema.TaskTokenProfile](data))
		data = variant(t, "task-token-profile", func(p object) { p["profile_id"] = "review-v1" })
		requireWireError(t, decodeError[schema.TaskTokenProfile](data))
	})
	t.Run("task time", func(t *testing.T) {
		data := variant(t, "speed", func(p object) {
			delete(objectAt(p, "time_per_task_seconds"), "task_profile_id")
		})
		requireWireError(t, decodeError[schema.Speed](data))
		data = variant(t, "speed", func(p object) {
			objectAt(p, "time_per_task_seconds")["task_profile_id"] = "review-v1"
		})
		requireWireError(t, decodeError[schema.Speed](data))
	})
}

func TestSelfHostedDeploymentRequiresEachLevel(t *testing.T) {
	data := variant(t, "self-hosted-deployment", func(p object) {
		delete(objectAt(p, "total_output_tokens_per_second_by_concurrency"), "2")
	})
	requireError(t, decodeError[schema.SelfHostedDeployment](data), "every concurrency level")
}

func TestTimePerTaskDistinguishesWorkloadsOfOneAgent(t *testing.T) {
	const nextID = "synthetic-workloads:review-v2"
	first := mustDecode[schema.TaskTokenProfile](t, example(t, "task-token-profile"))
	second := mustDecode[schema.TaskTokenProfile](t, variant(t, "task-token-profile", func(p object) {
		p["profile_id"] = nextID
		p["request_groups"].([]any)[0].(object)["input_tokens"] = 2200
	}))
	speed := mustDecode[schema.Speed](t, example(t, "speed"))
	if first.AgentID != second.AgentID || first.ProfileID != "synthetic-workloads:review-v1" ||
		second.ProfileID != nextID || first.RequestGroups[0].InputTokens == second.RequestGroups[0].InputTokens {
		t.Fatalf("expected different workloads for one agent: %+v and %+v", first, second)
	}
	if speed.TimePerTaskSeconds == nil || speed.TimePerTaskSeconds.TaskProfileID != first.ProfileID ||
		speed.TimePerTaskSeconds.TaskProfileID == second.ProfileID ||
		speed.TimePerTaskSeconds.Source != "synthetic task stopwatch" ||
		speed.TimePerTaskSeconds.Value != "8.5" {
		t.Fatalf("time per task did not identify only the measured workload: %+v", speed.TimePerTaskSeconds)
	}
}
