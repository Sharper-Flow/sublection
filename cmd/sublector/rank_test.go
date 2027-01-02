package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestRankBinary(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "sublector")
	if out, err := exec.Command("go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build sublector: %v\n%s", err, out)
	}
	fixture := filepath.Join("..", "..", "ranking", "testdata", "fleet.json")
	payload, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	expected, err := os.ReadFile(filepath.Join(filepath.Dir(fixture), "fleet.expected.json"))
	if err != nil {
		t.Fatal(err)
	}

	run := func(input []byte, args ...string) ([]byte, string, int) {
		t.Helper()
		cmd := exec.Command(binary, args...)
		cmd.Stdin = bytes.NewReader(input)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		stdout, err := cmd.Output()
		if err == nil {
			return stdout, stderr.String(), 0
		}
		if exit, ok := err.(*exec.ExitError); ok {
			return stdout, stderr.String(), exit.ExitCode()
		}
		t.Fatalf("run sublector: %v", err)
		return nil, "", 0
	}
	success := func(t *testing.T, input []byte, args ...string) []byte {
		t.Helper()
		out, stderr, code := run(input, args...)
		if stderr != "" || code != 0 {
			t.Fatalf("sublector %v: exit %d, stderr %q", args, code, stderr)
		}
		return out
	}
	t.Run("free", func(t *testing.T) {
		const composite = "artificial_analysis_intelligence_index"
		type object = map[string]any
		var fleet object
		if err := json.Unmarshal(payload, &fleet); err != nil {
			t.Fatal(err)
		}
		agent := fleet["agents"].([]any)[0].(object)
		agent["weight_set"] = "free"
		delete(agent, "weights")
		agent["candidate_ids"] = []string{"local", "missing", "api"}
		fleet["agents"] = []object{agent}
		for _, set := range []string{"evaluation_points", "reference_population"} {
			for _, raw := range fleet[set].([]any) {
				point := raw.(object)
				point["evaluation_id"] = composite
				point["evaluation_version"] = "5.1.1"
			}
		}
		for _, raw := range fleet["candidates"].([]any) {
			route := raw.(object)
			if route["id"] == "high" {
				route["id"] = "missing"
				identity := route["identity"].(object)
				identity["provider_model_id"], identity["aa_model_id"] = "fir", "fir"
			}
		}
		fleet["evaluation_points"] = append(fleet["evaluation_points"].([]any), object{
			"aa_model_id": "fir", "effort": object{"status": "applicable", "level": "medium"},
			"kind": "index", "evaluation_id": composite, "evaluation_version": "5.1.1", "index_version": "5.1.1",
			"score": 9, "scale": object{"unit": "points"}, "higher_is_better": true,
		})
		input, err := json.Marshal(fleet)
		if err != nil {
			t.Fatal(err)
		}
		first := success(t, input, "rank", "-")
		if second := success(t, input, "rank", "-"); !bytes.Equal(second, first) {
			t.Fatalf("repeated free run changed bytes:\n%s\n%s", first, second)
		}
		var result struct {
			IndexVersion string `json:"index_version"`
			Agents       []struct {
				WeightSet                string `json:"weight_set"`
				WeightsDifferFromDefault bool   `json:"weights_differ_from_default"`
				Weights                  []struct {
					EvaluationID      string      `json:"evaluation_id"`
					EvaluationVersion string      `json:"evaluation_version"`
					Weight            json.Number `json:"weight"`
				}
				Ranked []struct {
					ModelID       string      `json:"provider_model_id"`
					WeightedScore json.Number `json:"weighted_score"`
				}
				Excluded []struct {
					ModelID            string   `json:"provider_model_id"`
					Reason             string   `json:"reason"`
					MissingEvaluations []string `json:"missing_evaluations"`
				}
			}
		}
		if err := json.Unmarshal(first, &result); err != nil {
			t.Fatal(err)
		}
		if result.IndexVersion != "5.1.1" || len(result.Agents) != 1 {
			t.Fatalf("unexpected free result: %s", first)
		}
		got := result.Agents[0]
		if got.WeightSet != "free" || got.WeightsDifferFromDefault || len(got.Weights) != 1 ||
			got.Weights[0].EvaluationID != composite || got.Weights[0].EvaluationVersion != "5.1.1" ||
			got.Weights[0].Weight != "1" {
			t.Fatalf("unexpected free weights: %s", first)
		}
		// Against [2,4,6,8], Cedar's 7 beats three and Pine's 5 beats two.
		if len(got.Ranked) != 2 || got.Ranked[0].ModelID != "cedar" || got.Ranked[0].WeightedScore != "75" ||
			got.Ranked[1].ModelID != "pine" || got.Ranked[1].WeightedScore != "50" {
			t.Fatalf("unexpected free ranking: %s", first)
		}
		if len(got.Excluded) != 1 || got.Excluded[0].ModelID != "fir" || got.Excluded[0].Reason != "missing-evaluations" ||
			!reflect.DeepEqual(got.Excluded[0].MissingEvaluations, []string{composite}) {
			t.Fatalf("unexpected free exclusions: %s", first)
		}
	})
	t.Run("default", func(t *testing.T) {
		first := success(t, nil, "rank", fixture)
		// Reference [2,4,6,8]: Cedar's 7 beats three scores (75), Pine's
		// 5 beats two (50). The API charges $1/$2 per input/output token.
		// The plan charges $16 for 16 tokens and has 14 remaining. The local
		// deployment measures 4 output tokens/s across two slots.
		readJSON := func(data []byte) any {
			t.Helper()
			if !json.Valid(data) {
				t.Fatalf("want one valid JSON document, got %s", data)
			}
			d := json.NewDecoder(bytes.NewReader(data))
			d.UseNumber()
			var value any
			if err := d.Decode(&value); err != nil {
				t.Fatal(err)
			}
			return value
		}
		if !reflect.DeepEqual(readJSON(first), readJSON(expected)) {
			t.Fatalf("sublector rank produced\n%s\nwant\n%s", first, expected)
		}
		if second := success(t, nil, "rank", fixture); !bytes.Equal(second, first) {
			t.Fatalf("repeated run changed bytes:\n%s\n%s", first, second)
		}
		if stdin := success(t, payload, "rank", "-"); !bytes.Equal(stdin, first) {
			t.Fatalf("stdin and file differ:\n%s\n%s", stdin, first)
		}
		if help := success(t, nil, "rank", "--help"); !bytes.Contains(help, []byte("Usage: sublector rank FILE")) ||
			!bytes.Contains(help, []byte("sublector rank -")) || !bytes.Contains(help, []byte("weight_set")) {
			t.Fatalf("rank help = %q", help)
		}
		if help := success(t, nil, "help"); !bytes.Contains(help, []byte("rank")) {
			t.Fatalf("rank missing from command list: %q", help)
		}
	})
	for _, tc := range []struct {
		name string
		args []string
		in   string
		code int
		want string
	}{
		{"missing input", []string{"rank"}, "", 2, "expected one local JSON file or - for stdin"},
		{"extra argument", []string{"rank", "-", "extra"}, "", 2, "expected one local JSON file"},
		{"unknown flag", []string{"rank", "--threshold"}, "", 2, "run sublector rank --help"},
		{"unreadable file", []string{"rank", filepath.Join(t.TempDir(), "absent.json")}, "", 1, "absent.json"},
		{"invalid stdin", []string{"rank", "-"}, `{"agents":[]}`, 1, "invalid ranking payload"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, stderr, code := run([]byte(tc.in), tc.args...)
			if len(out) != 0 || code != tc.code || !strings.Contains(stderr, tc.want) {
				t.Fatalf("got exit %d, stdout %q, stderr %q; want exit %d with %q only on stderr", code, out, stderr, tc.code, tc.want)
			}
		})
	}
}

func TestRankCommandWeightedSubscription(t *testing.T) {
	fixture := filepath.Join("..", "..", "ranking", "testdata", "fleet.json")
	payload, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	type object = map[string]any
	for _, tc := range []struct {
		name, unit, balanceUnit, allowance, balance  string
		rates                                        object
		consumed, fee, fit, tasks, exclusion, detail string
	}{
		{
			name: "exact full and remaining fit", unit: "usage_dollars", balanceUnit: "usage_dollars",
			allowance: "0.25", balance: "0.25", rates: object{"input": 20_000, "output": 75_000},
			consumed: "0.25", fee: "16", fit: "true", tasks: "1",
		},
		{
			name: "remaining just short", unit: "usage_dollars", balanceUnit: "usage_dollars",
			allowance: "0.25", balance: "0.24999999999999999999", rates: object{"input": 20_000, "output": 75_000},
			consumed: "0.25", fee: "16", fit: "true", tasks: "0",
			exclusion: "subscription-allowance", detail: "remaining allowance",
		},
		{
			name: "full allowance just short despite sufficient balance", unit: "credits", balanceUnit: "credits",
			allowance: "0.24999999999999999999", balance: "0.25", rates: object{"input": 20_000, "output": 75_000},
			consumed: "0.25", fit: "false", tasks: "1",
			exclusion: "subscription-allowance", detail: "full plan allowance",
		},
		{
			name: "missing used rate cannot borrow another model's rate", unit: "credits", balanceUnit: "credits",
			allowance: "0.25", balance: "0.25", rates: object{"input": 20_000},
			consumed: "null", fee: "null", fit: "null", tasks: "null", exclusion: "unknown-cost", detail: "output",
		},
		{
			name: "unpublished plan limit", unit: "unpublished", balanceUnit: "unpublished",
			consumed: "null", fee: "null", fit: "null", tasks: "null", exclusion: "unknown-cost", detail: "unpublished",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var fleet object
			if err := json.Unmarshal(payload, &fleet); err != nil {
				t.Fatal(err)
			}
			agent := fleet["agents"].([]any)[0].(object)
			agent["candidate_ids"] = []string{"plan"}
			fleet["agents"] = []object{agent}
			route := fleet["candidates"].([]any)[0].(object)
			fleet["candidates"] = []object{route}
			plan := route["subscription"].(object)
			plan["fee"].(object)["currency"] = "EUR"
			plan["allowance"] = object{"unit": tc.unit, "amount": nil}
			snapshot := route["current_usage"].(object)["subscription"].(object)
			snapshot["remaining"] = object{"unit": tc.balanceUnit, "amount": nil}
			if tc.rates != nil {
				plan["allowance"].(object)["amount"] = json.Number(tc.allowance)
				snapshot["remaining"].(object)["amount"] = json.Number(tc.balance)
				plan["covered_models"] = []string{"pine", "cedar"}
				plan["allowance_rates_per_million"] = object{
					"pine":  object{"input": 100_000, "output": 100_000},
					"cedar": tc.rates,
				}
			}
			input, err := json.Marshal(fleet)
			if err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			if code := run([]string{"rank", writeCostFixture(t, string(input))}, &stdout, &stderr); code != 0 || stderr.Len() != 0 {
				t.Fatalf("exit = %d, stderr = %q", code, &stderr)
			}
			type value struct {
				Value json.RawMessage
				Unit  string
			}
			type routeResult struct {
				Reason, Detail string
				Cost           struct {
					Currency    string
					Amount      value
					Consumption value `json:"allowance_consumption"`
					Fit         value `json:"fits_full_allowance"`
					Tasks       value `json:"tasks_remaining"`
				}
			}
			var got struct {
				Agents []struct {
					Ranked, Excluded []routeResult
				}
			}
			if err := json.Unmarshal(stdout.Bytes(), &got); err != nil || len(got.Agents) != 1 {
				t.Fatalf("unexpected result: %s (%v)", &stdout, err)
			}
			ranked, excluded := got.Agents[0].Ranked, got.Agents[0].Excluded
			var result routeResult
			if tc.exclusion == "" && len(ranked) == 1 && len(excluded) == 0 {
				result = ranked[0]
			} else if tc.exclusion != "" && len(ranked) == 0 && len(excluded) == 1 {
				result = excluded[0]
			} else {
				t.Fatalf("unexpected route eligibility: %s", &stdout)
			}
			// The writer uses 5 input and 2 output tokens: 0.1 + 0.15 units.
			c := result.Cost
			if result.Reason != tc.exclusion || !strings.Contains(result.Detail, tc.detail) ||
				c.Currency != "EUR" || c.Consumption.Unit != tc.unit ||
				string(c.Consumption.Value) != tc.consumed || string(c.Fit.Value) != tc.fit ||
				string(c.Tasks.Value) != tc.tasks || (tc.fee != "" && string(c.Amount.Value) != tc.fee) {
				t.Fatalf("unexpected route cost: %s", &stdout)
			}
		})
	}
}
