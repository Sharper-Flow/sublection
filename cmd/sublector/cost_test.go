package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func costFixture(topic string) string {
	return filepath.Join("..", "..", "schema", "testdata", topic+".json")
}

func writeCostFixture(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "input.json")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCostCommandRoutes(t *testing.T) {
	card := writeCostFixture(t, `{
		"provider":"synthetic-provider", "provider_model_id":"synthetic-model",
		"effort":{"status":"applicable","level":"medium"}, "currency":"USD",
		"prices":{
			"input":2, "cached_input_read":2, "cache_write":2, "output":2,
			"reasoning_billing":"included-in-output", "reasoning":null
		}
	}`)
	plan := writeCostFixture(t, `{
		"subscription_id":"synthetic-plan", "provider":"synthetic-provider",
		"fee":{"amount":23,"currency":"EUR"},
		"billing_period":{"count":1,"unit":"month"},
		"allowance":{"unit":"messages","amount":100},
		"reset_window":{"kind":"rolling","count":6,"unit":"hour"},
		"covered_models":["synthetic-model"], "overage":{"mode":"blocked"}
	}`)
	type field struct {
		Value         json.RawMessage
		UnknownReason string `json:"unknown_reason"`
	}
	for _, tc := range []struct {
		name, route, amount, currency, seconds, remaining, reset, fits, fitReason string
		options                                                                   []string
	}{
		{
			// The profile uses 27,475 billable tokens at USD 2 per million.
			name: "pay per token with known price", route: "pay-per-token", amount: "0.05495", currency: "USD", seconds: "8.5",
			fits: "null", fitReason: "not-applicable",
			options: []string{"--rate-card", card, "--speed", costFixture("speed")},
		},
		{
			name: "pay per token with missing price", route: "pay-per-token", amount: "null", currency: "USD", seconds: "8.5",
			fits: "null", fitReason: "not-applicable",
			options: []string{"--rate-card", costFixture("model-rate-card"), "--speed", costFixture("speed")},
		},
		{
			name: "subscription without card", route: "subscription", amount: "1.15", currency: "EUR", seconds: "null",
			fits:    "true",
			options: []string{"--subscription", plan},
		},
		{
			name: "subscription with card", route: "subscription", amount: "1.15", currency: "EUR", seconds: "8.5",
			remaining: "26", reset: `"2026-06-01T12:30:00Z"`, fits: "true",
			options: []string{
				"--rate-card", costFixture("model-rate-card"), "--subscription", plan, "--speed", costFixture("speed"),
				"--current-usage", costFixture("current-usage"), "--evaluation-time", costFixture("evaluation-time"),
			},
		},
		{
			name: "self-hosted", route: "self-hosted", amount: "0", seconds: "27.34375",
			fits: "null", fitReason: "not-applicable",
			options: []string{"--deployment", costFixture("self-hosted-deployment"), "--concurrency", "3"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"cost", "--profile", costFixture("task-token-profile")}, tc.options...)
			var stdout, stderr bytes.Buffer
			if code := run(args, &stdout, &stderr); code != 0 || stderr.Len() != 0 {
				t.Fatalf("exit = %d, stderr = %q", code, &stderr)
			}
			var got struct {
				Route     string `json:"cost_type"`
				Amount    field
				Currency  string
				Seconds   field `json:"time_per_task_seconds"`
				Fits      field `json:"fits_full_allowance"`
				Remaining field `json:"tasks_remaining"`
				Reset     field `json:"resets_at"`
			}
			if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
				t.Fatalf("stdout is not one JSON result: %v; %q", err, &stdout)
			}
			if got.Route != tc.route || string(got.Amount.Value) != tc.amount || got.Currency != tc.currency ||
				string(got.Seconds.Value) != tc.seconds {
				t.Fatalf("unexpected route, amount, currency or speed: %s", &stdout)
			}
			if tc.amount == "null" && !strings.Contains(got.Amount.UnknownReason, "cache_write") {
				t.Fatalf("missing reason for unknown cost: %s", &stdout)
			}
			if string(got.Fits.Value) != tc.fits || got.Fits.UnknownReason != tc.fitReason {
				t.Fatalf("unexpected full allowance fit: %s", &stdout)
			}
			if tc.remaining != "" && (string(got.Remaining.Value) != tc.remaining || string(got.Reset.Value) != tc.reset) {
				t.Fatalf("unexpected subscription quota: %s", &stdout)
			}
			var again bytes.Buffer
			if code := run(args, &again, &stderr); code != 0 || stderr.Len() != 0 || again.String() != stdout.String() {
				t.Fatalf("second invocation differs: exit = %d, stderr = %q, stdout = %q", code, &stderr, &again)
			}
		})
	}
}

func TestCostCommandOversizeSubscription(t *testing.T) {
	profile := writeCostFixture(t, `{
		"profile_id":"synthetic:oversize", "agent_id":"synthetic-agent",
		"request_groups":[{"count":1,"input_tokens":7,"cached_input_read_tokens":0,
			"cache_write_tokens":0,"output_tokens":0,"reasoning_tokens":0}]
	}`)
	plan := writeCostFixture(t, `{
		"subscription_id":"synthetic-plan", "provider":"synthetic-provider",
		"fee":{"amount":1,"currency":"USD"},
		"billing_period":{"count":1,"unit":"month"},
		"allowance":{"unit":"tokens","amount":6},
		"reset_window":{"kind":"rolling","count":6,"unit":"hour"},
		"covered_models":["synthetic-model"], "overage":{"mode":"blocked"}
	}`)
	args := []string{"cost", "--profile", profile, "--subscription", plan}
	var stdout, stderr bytes.Buffer
	if code := run(args, &stdout, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("exit = %d, stderr = %q", code, &stderr)
	}
	type field struct {
		Value         json.RawMessage
		UnknownReason string `json:"unknown_reason"`
	}
	var got struct {
		Fits      field `json:"fits_full_allowance"`
		Remaining field `json:"tasks_remaining"`
		Reset     field `json:"resets_at"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("stdout is not one JSON result: %v; %q", err, &stdout)
	}
	for _, quota := range []field{got.Remaining, got.Reset} {
		if string(quota.Value) != "null" || quota.UnknownReason != "current subscription usage was not supplied" {
			t.Fatalf("expected unknown quota without usage: %s", &stdout)
		}
	}
	if string(got.Fits.Value) != "false" || got.Fits.UnknownReason != "" {
		t.Fatalf("expected fits_full_allowance.value = false: %s", &stdout)
	}
}

func TestCostCommandUsageErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"missing profile", []string{"--rate-card", "r"}, "--profile"},
		{"missing terms", []string{"--profile", "p"}, "--rate-card, --subscription, or --deployment"},
		{"empty file", []string{"--profile", "p", "--rate-card="}, "file path"},
		{"mixed terms", []string{"--profile", "p", "--deployment", "d", "--subscription", "s", "--concurrency", "2"}, "cannot be combined"},
		{"mixed evidence", []string{"--profile", "p", "--deployment", "d", "--speed", "s", "--concurrency", "2"}, "cannot be combined"},
		{"missing concurrency", []string{"--profile", "p", "--deployment", "d"}, "positive --concurrency"},
		{"zero concurrency", []string{"--profile", "p", "--deployment", "d", "--concurrency", "0"}, "positive --concurrency"},
		{"negative concurrency", []string{"--profile", "p", "--deployment", "d", "--concurrency", "-1"}, "positive --concurrency"},
		{"remote concurrency", []string{"--profile", "p", "--rate-card", "r", "--concurrency", "0"}, "--concurrency requires --deployment"},
		{"evaluation without usage", []string{"--profile", "p", "--subscription", "s", "--evaluation-time", "e"}, "--evaluation-time requires"},
		{"evaluation for paygo", []string{"--profile", "p", "--rate-card", "r", "--current-usage", "u", "--evaluation-time", "e"}, "--evaluation-time requires"},
		{"stray argument", []string{"--profile", "p", "--rate-card", "r", "stray"}, "positional"},
		{"unknown flag", []string{"--typo"}, "flag provided but not defined"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run(append([]string{"cost"}, tc.args...), &stdout, &stderr); code != 2 ||
				stdout.Len() != 0 || !strings.Contains(stderr.String(), tc.want) {
				t.Fatalf("exit = %d, stdout = %q, stderr = %q; want usage error containing %q", code, &stdout, &stderr, tc.want)
			}
		})
	}
}

func TestCostCommandRuntimeErrors(t *testing.T) {
	card := costFixture("model-rate-card")
	profile := costFixture("task-token-profile")
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"read", []string{"--profile", profile, "--rate-card", filepath.Join(t.TempDir(), "missing.json")}, "read --rate-card"},
		{"schema", []string{"--profile", profile, "--rate-card", writeCostFixture(t, `{}`)}, "decode --rate-card"},
		{"calculation", []string{"--profile", profile, "--rate-card", card, "--current-usage", costFixture("current-usage")}, "calculate: pay-per-token requires paygo current usage"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run(append([]string{"cost"}, tc.args...), &stdout, &stderr); code != 1 ||
				stdout.Len() != 0 || !strings.Contains(stderr.String(), tc.want) {
				t.Fatalf("exit = %d, stdout = %q, stderr = %q; want runtime error containing %q", code, &stdout, &stderr, tc.want)
			}
		})
	}
}

type costBrokenWriter struct{}

func (costBrokenWriter) Write([]byte) (int, error) {
	return 0, errors.New("output unavailable")
}

func TestCostCommandReportsOutputFailure(t *testing.T) {
	args := []string{"cost", "--profile", costFixture("task-token-profile"), "--rate-card", costFixture("model-rate-card")}
	var stderr bytes.Buffer
	if code := run(args, costBrokenWriter{}, &stderr); code != 1 || !strings.Contains(stderr.String(), "write result: output unavailable") {
		t.Fatalf("exit = %d, stderr = %q; want write error", code, &stderr)
	}
}

func TestCostCommandHelp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"cost", "--help"}, &stdout, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("exit = %d, stderr = %q", code, &stderr)
	}
	for _, text := range []string{"Usage: sublector cost", "Pay per token:", "Subscription:", "Self-hosted:", "local JSON", "fits_full_allowance"} {
		if !strings.Contains(stdout.String(), text) {
			t.Fatalf("cost help does not mention %q: %s", text, &stdout)
		}
	}
}
