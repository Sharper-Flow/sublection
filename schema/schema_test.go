package schema_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Sharper-Flow/sublection/schema"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

func TestRequiredFields(t *testing.T) {
	for _, tc := range []struct {
		topic  string
		field  string
		decode func([]byte) error
	}{
		{"subscription", "billing_period", decodeError[schema.Subscription]},
		{"model-rate-card", "prices", decodeError[schema.ModelRateCard]},
		{"aa-evaluation-point", "evaluation_version", decodeError[schema.AAEvaluationPoint]},
		{"model-identity-mapping", "provider_model_id", decodeError[schema.ModelIdentityMapping]},
		{"task-token-profile", "request_groups", decodeError[schema.TaskTokenProfile]},
		{"speed", "effort", decodeError[schema.Speed]},
		{"self-hosted-deployment", "context_limit_tokens", decodeError[schema.SelfHostedDeployment]},
		{"current-usage", "observed_at", decodeError[schema.CurrentUsage]},
		{"evaluation-time", "as_of", decodeError[schema.EvaluationTime]},
	} {
		t.Run(tc.topic, func(t *testing.T) {
			if err := tc.decode(example(t, tc.topic)); err != nil {
				t.Fatalf("canonical example: %v", err)
			}
			withoutField := variant(t, tc.topic, func(p object) { delete(p, tc.field) })
			requireWireError(t, tc.decode(withoutField))
		})
	}
}

func TestSubscriptionAllowance(t *testing.T) {
	const topic = "subscription"
	known := mustDecode[schema.Subscription](t, example(t, topic))
	if known.Fee.Amount != "23" || known.Allowance.Unit != "messages" ||
		known.Allowance.Amount == nil || *known.Allowance.Amount != "420" ||
		known.ResetWindow == nil || known.ResetWindow.Kind != "rolling" || known.ResetWindow.Count != 6 ||
		known.Overage.Mode != "blocked" {
		t.Fatalf("published terms decoded incorrectly: %+v", known)
	}
	data := variant(t, topic, func(p object) {
		p["allowance"] = object{"unit": "unpublished", "amount": nil}
		p["reset_window"] = nil
	})
	got := mustDecode[schema.Subscription](t, data)
	if got.Allowance.Unit != "unpublished" || got.Allowance.Amount != nil || got.ResetWindow != nil {
		t.Fatalf("unpublished terms decoded incorrectly: %+v", got)
	}
	requireWireError(t, decodeError[schema.Subscription](variant(t, topic, func(p object) {
		p["allowance"] = object{"unit": "unpublished", "amount": 420}
	})))
}

func TestWeightedAllowanceExamples(t *testing.T) {
	t.Run("subscription", func(t *testing.T) {
		got := mustDecode[schema.Subscription](t, example(t, "subscription-weighted"))
		if got.Allowance.Unit != "credits" || got.Allowance.Amount == nil || *got.Allowance.Amount != "0.5" {
			t.Fatalf("unexpected allowance: %+v", got.Allowance)
		}
		rates := got.AllowanceRatesPerMillion["synthetic-model"]
		if len(got.AllowanceRatesPerMillion) != 2 || rates.CacheWrite == nil || *rates.CacheWrite != "0" {
			t.Fatalf("unexpected rates: %+v", got.AllowanceRatesPerMillion)
		}
		dollars := mustDecode[schema.Subscription](t, variant(t, "subscription-weighted", func(p object) {
			objectAt(p, "allowance")["unit"] = "usage_dollars"
			p["allowance_rates_per_million"] = object{"synthetic-model": object{"input": json.Number("0.01234567890123456789")}}
		}))
		rates = dollars.AllowanceRatesPerMillion["synthetic-model"]
		if dollars.Allowance.Unit != "usage_dollars" || rates.CachedInputRead != nil ||
			rates.Input == nil || *rates.Input != "0.01234567890123456789" {
			t.Fatalf("unexpected partial rates: %+v", dollars)
		}
	})
	t.Run("current usage", func(t *testing.T) {
		got := mustDecode[schema.CurrentUsage](t, example(t, "current-usage-weighted"))
		if got.Subscription == nil || got.Subscription.Remaining.Unit != "credits" ||
			got.Subscription.Remaining.Amount == nil || *got.Subscription.Remaining.Amount != "0.5" {
			t.Fatalf("unexpected usage: %+v", got.Subscription)
		}
		got = mustDecode[schema.CurrentUsage](t, variant(t, "current-usage-weighted", func(p object) {
			objectAt(objectAt(p, "subscription"), "remaining")["unit"] = "usage_dollars"
		}))
		if got.Subscription.Remaining.Unit != "usage_dollars" {
			t.Fatalf("unexpected usage: %+v", got.Subscription)
		}
	})
}

func TestWeightedAllowanceUnpublishedLimit(t *testing.T) {
	for _, unit := range []string{"credits", "usage_dollars"} {
		t.Run(unit, func(t *testing.T) {
			payload := func(amount any) []byte {
				return variant(t, "subscription-weighted", func(p object) {
					p["allowance"] = object{"unit": unit, "amount": amount}
				})
			}
			got := mustDecode[schema.Subscription](t, payload(nil))
			if got.Allowance.Unit != unit || got.Allowance.Amount != nil {
				t.Fatalf("unexpected unpublished limit: %+v", got.Allowance)
			}
			requireWireError(t, decodeError[schema.Subscription](payload(0)))
		})
	}

	for _, unit := range []string{"tokens", "requests", "messages"} {
		t.Run(unit, func(t *testing.T) {
			requireWireError(t, decodeError[schema.Subscription](variant(t, "subscription", func(p object) {
				p["allowance"] = object{"unit": unit, "amount": nil}
			})))
		})
	}
}

func TestWeightedAllowanceRejectsInvalidRates(t *testing.T) {
	requireWireError(t, decodeError[schema.Subscription](variant(t, "subscription-weighted", func(p object) {
		objectAt(p, "allowance")["unit"] = "tokens"
	})))
	for _, tc := range []struct {
		name   string
		change func(object)
	}{
		{"negative", func(row object) { row["input"] = -1 }},
		{"null", func(row object) { row["input"] = nil }},
		{"not numeric", func(row object) { row["input"] = "1" }},
		{"unknown token class", func(row object) { row["other"] = 1 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireWireError(t, decodeError[schema.Subscription](variant(t, "subscription-weighted", func(p object) {
				tc.change(objectAt(objectAt(p, "allowance_rates_per_million"), "synthetic-model"))
			})))
		})
	}
}

func TestRateCard(t *testing.T) {
	const topic = "model-rate-card"
	got := mustDecode[schema.ModelRateCard](t, example(t, topic))
	if got.Prices.CacheWrite != nil || got.Tiers == nil || !got.Tiers.IncludeCachedTokens ||
		got.Tiers.AppliesTo != "whole-request" || len(got.Tiers.Bands) != 1 ||
		got.Tiers.Bands[0].AbovePromptTokens != 20000 ||
		got.Tiers.Bands[0].Prices.Output == nil || *got.Tiers.Bands[0].Prices.Output != "11.2" {
		t.Fatalf("rate card decoded incorrectly: %+v", got)
	}
	got = mustDecode[schema.ModelRateCard](t, variant(t, topic, func(p object) {
		delete(p, "tiers")
		prices := objectAt(p, "prices")
		prices["cached_input_read"] = 0
		prices["reasoning_billing"] = "separate"
		prices["reasoning"] = 0.4
	}))
	if got.Tiers != nil || got.Prices.CachedInputRead == nil || *got.Prices.CachedInputRead != "0" ||
		got.Prices.Reasoning == nil || *got.Prices.Reasoning != "0.4" {
		t.Fatalf("untiered rates decoded incorrectly: %+v", got)
	}
	requireWireError(t, decodeError[schema.ModelRateCard](variant(t, topic, func(p object) {
		objectAt(p, "prices")["reasoning"] = 0.4
	})))
	err := decodeError[schema.ModelRateCard](variant(t, topic, func(p object) {
		tiers := objectAt(p, "tiers")
		bands := tiers["bands"].([]any)
		tiers["bands"] = append(bands, bands[0])
	}))
	requireError(t, err, "tier thresholds must strictly increase")
}

func TestAAEvaluationPoint(t *testing.T) {
	const topic = "aa-evaluation-point"
	got := mustDecode[schema.AAEvaluationPoint](t, example(t, topic))
	if got.Score != "63.5" || !got.HigherIsBetter || got.IndexVersion != "7.3.2" ||
		got.EvaluationVersion != "synthetic-revision-4" || got.AAModelID != "synthetic-aa-id" || got.Effort.Level != "medium" {
		t.Fatalf("index decoded incorrectly: %+v", got)
	}
	got = mustDecode[schema.AAEvaluationPoint](t, variant(t, topic, func(p object) {
		p["kind"] = "benchmark"
		p["effort"] = object{"status": "not-applicable"}
		delete(p, "index_version")
	}))
	if got.Kind != "benchmark" || got.IndexVersion != "" || got.Effort.Status != "not-applicable" || got.Effort.Level != "" {
		t.Fatalf("benchmark decoded incorrectly: %+v", got)
	}
	for _, tc := range []struct {
		name   string
		change func(object)
	}{
		{"index needs full version", func(p object) { delete(p, "index_version") }},
		{"major and minor alone are not full", func(p object) { p["index_version"] = "7.3" }},
		{"individual benchmark cannot claim an index version", func(p object) { p["kind"] = "benchmark" }},
		{"applicable effort needs a level", func(p object) { delete(objectAt(p, "effort"), "level") }},
		{"inapplicable effort has no level", func(p object) { objectAt(p, "effort")["status"] = "not-applicable" }},
		{"unknown effort is not a valid status", func(p object) { p["effort"] = object{"status": "unknown"} }},
		{"unknown is not a measured level", func(p object) { objectAt(p, "effort")["level"] = "unknown" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireWireError(t, decodeError[schema.AAEvaluationPoint](variant(t, topic, tc.change)))
		})
	}
	requireError(t, decodeError[schema.AAEvaluationPoint](variant(t, topic, func(p object) {
		objectAt(p, "scale")["maximum"] = -1
	})), "scale minimum must be less than maximum")
	requireError(t, decodeError[schema.AAEvaluationPoint](variant(t, topic, func(p object) {
		p["score"] = 120
	})), "score is outside the stated scale")
}

func TestUnmappedModel(t *testing.T) {
	const topic = "model-identity-mapping"
	got := mustDecode[schema.ModelIdentityMapping](t, variant(t, topic, func(p object) {
		p["status"] = "unmapped"
		delete(p, "aa_model_id")
	}))
	if got.Status != "unmapped" || got.AAModelID != "" || got.ProviderModelID != "synthetic-model" {
		t.Fatalf("unmapped model decoded incorrectly: %+v", got)
	}
	requireWireError(t, decodeError[schema.ModelIdentityMapping](variant(t, topic, func(p object) {
		delete(p, "aa_model_id")
	})))
	requireWireError(t, decodeError[schema.ModelIdentityMapping](variant(t, topic, func(p object) {
		p["status"] = "unmapped"
	})))
}

func TestTaskProfile(t *testing.T) {
	const topic = "task-token-profile"
	data := bytes.Replace(example(t, topic), []byte("18000"), []byte("1.8e4"), 1)
	got := mustDecode[schema.TaskTokenProfile](t, data)
	want := schema.RequestGroup{Count: 1, InputTokens: 18000, CachedInputReadTokens: 6000,
		OutputTokens: 350, ReasoningTokens: 75}
	if len(got.RequestGroups) != 2 || got.RequestGroups[1] != want ||
		got.AllowanceConversion == nil || got.AllowanceConversion.MessagesPerTask == nil ||
		*got.AllowanceConversion.MessagesPerTask != 5 {
		t.Fatalf("task profile decoded incorrectly: %+v", got)
	}
	got = mustDecode[schema.TaskTokenProfile](t, variant(t, topic, func(p object) {
		delete(p, "allowance_conversion")
	}))
	if got.AllowanceConversion != nil {
		t.Fatalf("unknown conversion decoded as %+v", got.AllowanceConversion)
	}
	requireWireError(t, decodeError[schema.TaskTokenProfile](variant(t, topic, func(p object) {
		delete(p["request_groups"].([]any)[0].(object), "reasoning_tokens")
	})))
}

func TestSpeedEvidence(t *testing.T) {
	const topic = "speed"
	got := mustDecode[schema.Speed](t, variant(t, topic, func(p object) {
		p["time_per_task_seconds"] = nil
		delete(p, "time_to_first_token_seconds")
	}))
	if got.TimePerTaskSeconds != nil || got.TimeToFirstTokenSeconds != nil || got.OutputTokensPerSecond == nil ||
		got.OutputTokensPerSecond.Value != "57" || got.OutputTokensPerSecond.Source != "synthetic output log" {
		t.Fatalf("partially measured speed decoded incorrectly: %+v", got)
	}
	requireWireError(t, decodeError[schema.Speed](variant(t, topic, func(p object) {
		delete(objectAt(p, "output_tokens_per_second"), "source")
	})))
	requireWireError(t, decodeError[schema.Speed](variant(t, topic, func(p object) {
		delete(objectAt(p, "effort"), "level")
	})))
}

func TestSelfHostedDeployment(t *testing.T) {
	const topic = "self-hosted-deployment"
	got := mustDecode[schema.SelfHostedDeployment](t, example(t, topic))
	if got.ConcurrencyLimit != 3 || got.ContextLimitTokens != 9000 ||
		got.TotalOutputTokensPerSecondByConcurrency[2] != "79" {
		t.Fatalf("self-hosted deployment decoded incorrectly: %+v", got)
	}
	requireWireError(t, decodeError[schema.SelfHostedDeployment](variant(t, topic, func(p object) {
		objectAt(p, "total_output_tokens_per_second_by_concurrency")["0"] = 60
	})))
	requireError(t, decodeError[schema.SelfHostedDeployment](variant(t, topic, func(p object) {
		p["concurrency_limit"] = 2
	})), "measured concurrency exceeds concurrency_limit")
}

func TestCurrentUsage(t *testing.T) {
	const topic = "current-usage"
	got := mustDecode[schema.CurrentUsage](t, variant(t, topic, func(p object) {
		objectAt(objectAt(p, "subscription"), "remaining")["amount"] = nil
		objectAt(p, "subscription")["resets_at"] = nil
	}))
	if got.Paygo != nil || got.Subscription == nil || got.Subscription.Remaining.Unit != "messages" ||
		got.Subscription.Remaining.Amount != nil || got.Subscription.ResetsAt != nil {
		t.Fatalf("unknown usage decoded incorrectly: %+v", got)
	}
	got = mustDecode[schema.CurrentUsage](t, variant(t, topic, func(p object) {
		objectAt(objectAt(p, "subscription"), "remaining")["amount"] = 0
	}))
	if got.Subscription.Remaining.Amount == nil || *got.Subscription.Remaining.Amount != "0" ||
		got.Subscription.ResetsAt == nil || *got.Subscription.ResetsAt != "2026-06-01T12:30:00Z" {
		t.Fatalf("known exhaustion decoded incorrectly: %+v", got.Subscription)
	}
	paygo := object{"account_id": "synthetic-account", "currency": "USD", "spend": 4.25, "budget": 6}
	got = mustDecode[schema.CurrentUsage](t, variant(t, topic, func(p object) {
		delete(p, "subscription")
		p["paygo"] = paygo
	}))
	if got.Subscription != nil || got.Paygo == nil || got.Paygo.Spend == nil || *got.Paygo.Spend != "4.25" ||
		got.Paygo.Budget == nil || *got.Paygo.Budget != "6" {
		t.Fatalf("paygo usage decoded incorrectly: %+v", got)
	}
	requireWireError(t, decodeError[schema.CurrentUsage](variant(t, topic, func(p object) {
		p["paygo"] = paygo
	})))
	requireWireError(t, decodeError[schema.CurrentUsage](variant(t, topic, func(p object) {
		delete(objectAt(objectAt(p, "subscription"), "remaining"), "amount")
	})))
	requireWireError(t, decodeError[schema.CurrentUsage](variant(t, topic, func(p object) {
		objectAt(p, "subscription")["resets_at"] = "2026-06-01"
	})))
}

func TestEvaluationTime(t *testing.T) {
	const topic = "evaluation-time"
	got := mustDecode[schema.EvaluationTime](t, example(t, topic))
	if got.AsOf != "2026-06-01T10:30:00Z" {
		t.Fatalf("evaluation time = %q", got.AsOf)
	}
	requireWireError(t, decodeError[schema.EvaluationTime]([]byte(`{"as_of":"2026-02-30T10:30:00Z"}`)))
}

func decodeError[T schema.Payload](data []byte) error {
	_, err := schema.Decode[T](data)
	return err
}

func mustDecode[T schema.Payload](t *testing.T, data []byte) T {
	t.Helper()
	got, err := schema.Decode[T](data)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func requireWireError(t *testing.T, err error) {
	t.Helper()
	var validation *jsonschema.ValidationError
	if !errors.As(err, &validation) {
		t.Fatalf("want JSON Schema validation error, got %v", err)
	}
}

func requireError(t *testing.T, err error, text string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), text) {
		t.Fatalf("want error containing %q, got %v", text, err)
	}
}

type object = map[string]any

func example(t *testing.T, topic string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", topic+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func variant(t *testing.T, topic string, mutate func(object)) []byte {
	t.Helper()
	var data object
	decoder := json.NewDecoder(bytes.NewReader(example(t, topic)))
	decoder.UseNumber()
	if err := decoder.Decode(&data); err != nil {
		t.Fatal(err)
	}
	mutate(data)
	out, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	return out
}
func objectAt(value object, key string) object { return value[key].(object) }
