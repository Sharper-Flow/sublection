package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/Sharper-Flow/sublection/cost"
	"github.com/Sharper-Flow/sublection/schema"
)

func init() {
	registerCommand("cost", runCost)
}

const costUsage = `Usage: sublector cost --profile FILE ROUTE [options]

Routes:
  Pay per token: --rate-card FILE
  Subscription:  --subscription FILE [--model ID] [--rate-card FILE]
  Self-hosted:   --deployment FILE --concurrency N

All files are local JSON. A rate card supplied with a subscription
identifies the covered model and effort; the plan sets the cost and currency.
Use --model to select a model for a weighted allowance without a rate card.
If both are supplied, their model IDs must match. The allowance_consumption
field reports the task's use of the plan quota, not a monetary charge.
The fits_full_allowance field reports whether one task uses no more than
the full published subscription allowance, regardless of remaining quota
or overage. Its value is null when fit is unknown or does not apply.

Use --speed on a remote route. For subscription quota, supply both
--current-usage and --evaluation-time. Pay-per-token usage is validated
against the rate card but does not set a task quota.

Options:
`

func runCost(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("sublector cost", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {}
	fail := func(err error) int {
		fmt.Fprintf(stderr, "sublector cost: %v\n", err)
		return 1
	}
	usageError := func(message string) int {
		fmt.Fprintf(stderr, "sublector cost: %s; run sublector cost --help\n", message)
		return 2
	}

	var in cost.Input
	flags.StringVar(&in.ProviderModelID, "model", "", "covered provider model `ID` for the subscription")
	var profile *schema.TaskTokenProfile
	loadFiles := []func() error{
		costJSONFile(flags, "profile", "task token profile", &profile),
		costJSONFile(flags, "rate-card", "model rate card", &in.RateCard),
		costJSONFile(flags, "subscription", "subscription terms", &in.Subscription),
		costJSONFile(flags, "deployment", "self-hosted deployment", &in.Deployment),
		costJSONFile(flags, "speed", "remote speed evidence", &in.Speed),
		costJSONFile(flags, "current-usage", "current usage snapshot", &in.CurrentUsage),
		costJSONFile(flags, "evaluation-time", "evaluation timestamp", &in.EvaluationTime),
	}
	concurrency := flags.Int64("concurrency", 0, "positive number of concurrent self-hosted tasks")
	if err := flags.Parse(args); err != nil {
		if err != flag.ErrHelp {
			return 2
		}
		var help bytes.Buffer
		help.WriteString(costUsage)
		flags.SetOutput(&help)
		flags.PrintDefaults()
		if _, err := help.WriteTo(stdout); err != nil {
			return fail(fmt.Errorf("write help: %w", err))
		}
		return 0
	}
	if flags.NArg() != 0 {
		return usageError("unexpected positional arguments")
	}
	supplied := make(map[string]bool)
	var emptyPath string
	flags.Visit(func(f *flag.Flag) {
		supplied[f.Name] = true
		if f.Name != "model" && f.Value.String() == "" && emptyPath == "" {
			emptyPath = f.Name
		}
	})
	if emptyPath != "" {
		return usageError("--" + emptyPath + " requires a file path")
	}
	if !supplied["profile"] {
		return usageError("--profile is required")
	}
	switch {
	case supplied["deployment"]:
		if supplied["rate-card"] || supplied["subscription"] || supplied["speed"] ||
			supplied["current-usage"] || supplied["evaluation-time"] {
			return usageError("--deployment cannot be combined with remote terms or evidence")
		}
		if *concurrency <= 0 {
			return usageError("--deployment requires positive --concurrency")
		}
		in.CostType = cost.SelfHosted
		in.Concurrency = schema.Count(*concurrency)
	case supplied["subscription"]:
		in.CostType = cost.Subscription
	case supplied["rate-card"]:
		in.CostType = cost.PayPerToken
	default:
		return usageError("supply --rate-card, --subscription, or --deployment")
	}
	if in.CostType != cost.SelfHosted && supplied["concurrency"] {
		return usageError("--concurrency requires --deployment")
	}
	if supplied["model"] {
		if in.CostType != cost.Subscription {
			return usageError("--model requires --subscription")
		}
		if strings.TrimSpace(in.ProviderModelID) == "" {
			return usageError("--model requires a provider model ID")
		}
	}
	if supplied["evaluation-time"] && (in.CostType != cost.Subscription || !supplied["current-usage"]) {
		return usageError("--evaluation-time requires --subscription and --current-usage")
	}
	for _, load := range loadFiles {
		if err := load(); err != nil {
			return fail(err)
		}
	}
	in.Profile = *profile
	result, err := cost.Calculate(in)
	if err != nil {
		return fail(fmt.Errorf("calculate: %w", err))
	}
	if err := json.NewEncoder(stdout).Encode(result); err != nil {
		return fail(fmt.Errorf("write result: %w", err))
	}
	return 0
}

func costJSONFile[T schema.Payload](flags *flag.FlagSet, name, description string, dst **T) func() error {
	path := flags.String(name, "", "local JSON `file` containing "+description)
	return func() error {
		if *path == "" {
			return nil
		}
		data, err := os.ReadFile(*path)
		if err != nil {
			return fmt.Errorf("read --%s: %w", name, err)
		}
		value, err := schema.Decode[T](data)
		if err != nil {
			return fmt.Errorf("decode --%s %q: %w", name, *path, err)
		}
		*dst = &value
		return nil
	}
}
