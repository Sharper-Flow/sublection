package schema_test

import (
	"encoding/json"
	"testing"

	"github.com/Sharper-Flow/sublection/schema"
)

const supportingTopic = "supporting-evidence"

func TestSupportingEvidenceDecode(t *testing.T) {
	got := mustDecode[schema.SupportingEvidence](t, example(t, supportingTopic))
	if got.BenchmarkID != "synthetic-reasoning-suite-v2" || got.Provider != "synthetic-provider" ||
		got.ProviderModelID != "synthetic-model" || got.TestRunner != "Synthetic Test Lab" ||
		got.RunnerMakesModel || got.SampleSize != 24 || got.SourceURL != "https://benchmark.example/results/v2" ||
		got.Effort != (schema.Effort{Status: "applicable", Level: "medium"}) ||
		got.Score != "63.500000000000000001" || !got.HigherIsBetter ||
		got.Scale.Unit != "points" || got.Scale.Minimum == nil || *got.Scale.Minimum != "0" ||
		got.Scale.Maximum == nil || *got.Scale.Maximum != "100" {
		t.Fatalf("supporting evidence decoded incorrectly: %+v", got)
	}

	got = mustDecode[schema.SupportingEvidence](t, variant(t, supportingTopic, func(p object) {
		p["test_runner"] = p["provider"]
		p["runner_makes_model"] = true
		p["sample_size"] = json.Number("2.4e1")
		p["effort"] = object{"status": "not-applicable"}
		p["source_url"] = "HTTP://benchmark.example:8080/results?v=2#table"
		p["higher_is_better"] = false
	}))
	if !got.RunnerMakesModel || got.SampleSize != 24 ||
		got.Effort != (schema.Effort{Status: "not-applicable"}) || got.HigherIsBetter {
		t.Fatalf("model-maker evidence decoded incorrectly: %+v", got)
	}
}

func TestSupportingEvidenceRequiresProvenanceAndEffort(t *testing.T) {
	for _, field := range []string{"benchmark_id", "provider", "provider_model_id", "test_runner", "runner_makes_model", "sample_size", "source_url", "effort"} {
		t.Run(field, func(t *testing.T) {
			data := variant(t, supportingTopic, func(p object) { delete(p, field) })
			requireWireError(t, decodeError[schema.SupportingEvidence](data))
		})
	}
	for _, tc := range []struct {
		name   string
		effort object
	}{
		{"level without status", object{"level": "medium"}},
		{"applicable without level", object{"status": "applicable"}},
		{"applicable with unknown level", object{"status": "applicable", "level": "unknown"}},
		{"inapplicable with level", object{"status": "not-applicable", "level": "medium"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := variant(t, supportingTopic, func(p object) { p["effort"] = tc.effort })
			requireWireError(t, decodeError[schema.SupportingEvidence](data))
		})
	}
}

func TestSupportingEvidenceRejectsInvalidValues(t *testing.T) {
	for _, tc := range []struct {
		name  string
		field string
		value any
	}{
		{"blank runner", "test_runner", " \t"},
		{"numeric runner", "test_runner", 42},
		{"string model-maker flag", "runner_makes_model", "false"},
		{"null model-maker flag", "runner_makes_model", nil},
		{"string sample size", "sample_size", "24"},
		{"fractional sample size", "sample_size", 24.5},
		{"zero sample size", "sample_size", 0},
		{"out-of-range sample size", "sample_size", int64(9007199254740992)},
		{"string score", "score", "63.5"},
		{"missing scale unit", "scale", object{"minimum": 0, "maximum": 100}},
		{"string score direction", "higher_is_better", "true"},
		{"numeric effort level", "effort", object{"status": "applicable", "level": 1}},
		{"relative URL", "source_url", "/results"},
		{"non-HTTP URL", "source_url", "ftp://benchmark.example/results"},
		{"URL without a host", "source_url", "https:///results"},
		{"URL with userinfo but no host", "source_url", "https://user@/results"},
		{"URL with a malformed escape", "source_url", "https://benchmark.example/%ZZ"},
		{"URL with a malformed query escape", "source_url", "https://benchmark.example/results?q=%ZZ"},
		{"URL with a raw space", "source_url", "https://benchmark.example/bad path"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := variant(t, supportingTopic, func(p object) { p[tc.field] = tc.value })
			requireWireError(t, decodeError[schema.SupportingEvidence](data))
		})
	}
}

func TestSupportingEvidenceChecksScoreAgainstScaleExactly(t *testing.T) {
	aboveMaximum := variant(t, supportingTopic, func(p object) {
		objectAt(p, "scale")["maximum"] = json.Number("63.500000000000000000")
	})
	requireError(t, decodeError[schema.SupportingEvidence](aboveMaximum), "score is outside the stated scale")

	excessiveExponent := variant(t, supportingTopic, func(p object) { p["score"] = json.Number("1e1025") })
	requireError(t, decodeError[schema.SupportingEvidence](excessiveExponent), "JSON number exceeds")
}

func TestSupportingEvidenceAndAARejectSubstitution(t *testing.T) {
	requireWireError(t, decodeError[schema.AAEvaluationPoint](example(t, supportingTopic)))
	requireWireError(t, decodeError[schema.SupportingEvidence](example(t, "aa-evaluation-point")))
}
