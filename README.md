# Sublector

## Purpose

**Sublector picks the right model for each of your agents.**

A fleet of coding agents rarely needs one model everywhere. The agent writing an architecture plan can justify a slow, expensive model. A file lookup that others are waiting on needs a fast, cheap one. The models within reach may be paid for by subscription, billed per token, or running on your own hardware, and the best choice shifts as prices and models change.

Sublector (`sublector`) is a command-line tool that turns that choice into a repeatable calculation. You give it your agents, the models they can reach, and current benchmark and pricing data, which your own agent fetches. It returns a JSON ranking of every eligible model and reasoning effort for each agent, showing:

- **Score** on the benchmarks that matter for that agent's role
- **Cost per task**
- **Time per task**

It makes no network calls and stores nothing, so the same inputs always give the same ranking. The approved direction is recorded in the [product vision](.concord/docs/product-vision.md).

## Use Cases

Sublector performs the ranking step. The calling agent or system does the fetching and updating.

### Daily refresh of agent mappings

A scheduled agent runs once a day and keeps each agent on a sensible model:

1. Collects what is available today: models, prices, plan terms, and benchmark results.
2. Checks current usage: how much of each subscription allowance is left, when it resets, and pay-per-token spend.
3. Runs Sublector to rank the candidates for each agent.
4. Compares the rankings with the current mappings and updates the ones worth changing, or proposes the changes for approval.

Sublector never edits a configuration. When the supplied usage shows that a plan cannot cover one task, Sublector excludes that route.

### A personal development machine with mixed billing

One developer has several subscriptions, some pay-per-token accounts, and perhaps a self-hosted model. Sublector puts them on the same footing, showing for each agent how each option scores, what a task costs, and how long it takes. A daily refresh picks up price changes, new models, and allowances that are running low.

### Orchestration systems such as Concord

A system that dispatches many agents can call Sublector to choose a model and reasoning effort for each role it defines, instead of relying on a hand-maintained table. The system keeps control of dispatch, permissions, and fallbacks; Sublector supplies the ranking and the reasons for it.

## Problem

Software development workflows increasingly coordinate teams of specialized agents across the full software development lifecycle (SDLC):
- System architects and planners
- Implementers and code generators
- Automated reviewers and verifiers
- Fast lookup, search, and research agents

Operators running these agent fleets often pay for multiple overlapping subscriptions and credit pools (such as Claude Pro/Max, OpenAI Team/Pro, Z.AI coding plans, GitHub Copilot, and pay-as-you-go provider credits). Each plan provides different model access tiers, usage allowances, rate limits, caching discounts, and reasoning token charges.

When an agent orchestrates or configures this pipeline, selecting the right model for each task requires balancing several moving variables:
1. **Entitlements**: Which models are covered under the user's active or evaluated subscriptions?
2. **Benchmark Capability**: How do candidate models score on individual Artificial Analysis benchmarks or the overall Intelligence Index?
3. **True Effective Cost**: What does a task actually cost across differing token types (prompt input, cached input read, cache write/creation, output, and separately counted reasoning/thinking tokens)?
4. **Subscription Economics**: What share of a plan's fee does one task use up?
5. **Speed**: How long does a task take, and is another agent waiting on the result?

While agents can look up current model cards, pricing tables, and benchmark scorecards, calculating multi-tier token mathematics, allowance shares, and role-weighted rankings inside raw model context is error-prone, noisy, and unstandardized.

## Design Principles

- **Stateless & deterministic**: Sublector reads local inputs and returns structured JSON without storing user profiles, credentials, or subscription lists.
- **Caller-owned retrieval**: Sublector provides schemas for the data it needs. The caller retrieves pricing, usage, and benchmark data.
- **Composable calculations**: The caller can calculate the cost of one task on one route or rank routes across an agent fleet.

## Capabilities

Run the four commands below from a clone with Go 1.26 or later.

### 1. Retrieval Schemas

`sublector schema --topic <topic>` prints the JSON Schema (Draft 2020-12) for one kind of data. The output for a topic is the same on every run. The calling agent fetches the data; Sublector makes no network calls.

```bash
go run ./cmd/sublector schema --topic subscription
```

| Topic | What it describes |
| --- | --- |
| `subscription` | Fee, billing period, allowance and its unit, per-model rates for weighted allowances, reset window, covered models, and overage terms |
| `model-rate-card` | Per-million-token rates and optional price tiers by prompt size |
| `aa-evaluation-point` | An Artificial Analysis score, its scale and direction, evaluation and index versions, and reasoning effort where applicable |
| `supporting-evidence` | A non-Artificial Analysis benchmark result, with who ran the test, whether they make the model, sample size, reasoning effort where applicable, and source URL. It never fills a missing Artificial Analysis score or affects ranking. |
| `model-identity-mapping` | A provider model and effort mapped to an Artificial Analysis model ID, or marked unmapped |
| `task-token-profile` | Typical token use by request, including prompt size and any conversion to requests or messages per task |
| `speed` | Time per task, output speed, and time to first token, with a source for each measurement |
| `self-hosted-deployment` | Concurrency and context limits, and measured total throughput by concurrency level |
| `current-usage` | Remaining allowance and reset time, or pay-per-token spend and budget |
| `evaluation-time` | The caller-supplied time at which to evaluate usage |

Every topic has a [synthetic example](schema/testdata). These payloads use made-up values, not fetched data.

### 2. Cost per Task

The `cost` command takes one task token profile and one route. A route is a way to access a model: a per-token rate card, a subscription, or a self-hosted deployment.

- **Pay-per-token**: each token type multiplied by its rate, using the price tier the request falls in
- **Subscription**: the plan fee multiplied by the share of the allowance the task uses
- **Self-hosted**: no per-task fee; the limits are concurrency and the speed shared between running agents

When the inputs cannot support a cost, the JSON result gives a null amount and the reason.

```bash
go run ./cmd/sublector cost \
  --profile schema/testdata/task-token-profile.json \
  --subscription schema/testdata/subscription.json \
  --speed schema/testdata/speed.json \
  --current-usage schema/testdata/current-usage.json \
  --evaluation-time schema/testdata/evaluation-time.json
```

This synthetic subscription sample returns about USD 0.274 and 8.5 seconds per task. The full allowance can cover one task (`fits_full_allowance` is `true`), and the remaining allowance covers 26 tasks before the supplied reset at `2026-06-01T12:30:00Z`.

#### Weighted allowances

Some plans meter usage in credits or usage dollars at rates that depend on the model and token type. Set the allowance unit to `credits` or `usage_dollars`. In the subscription terms, `allowance_rates_per_million` maps provider model IDs to `input`, `cached_input_read`, `cache_write`, `output`, and `reasoning` rates in plan units per million tokens. Every token type the task uses needs a rate. If a rate is missing, `allowance_consumption` has a null `value` and an `unknown_reason`. A published rate of zero is valid.

If the plan meters reasoning at the output rate, repeat that rate under `reasoning`; Sublector does not fill it in from `output`.

If the plan publishes rates but no full limit, keep the weighted unit and rates and set `allowance.amount` to `null`. Sublector can still report consumption and, with a matching current usage balance and evaluation time, `tasks_remaining`. The fee estimate and full-allowance fit stay unknown. `rank` does not rank routes without a cost estimate.

For `cost`, select the covered model with `--model`; no API prices are needed. A subscription rate card can still identify the model, but its prices do not affect the plan estimate. If supplied together, `--model` and the rate card must name the same model. `rank` uses each route's provider model.

```bash
go run ./cmd/sublector cost \
  --profile schema/testdata/task-token-profile.json \
  --subscription schema/testdata/subscription-weighted.json \
  --model synthetic-model \
  --current-usage schema/testdata/current-usage-weighted.json \
  --evaluation-time schema/testdata/evaluation-time.json
```

The synthetic task uses 0.25 credits (`allowance_consumption` reports the `unit` and `value`). It fits the full allowance of 0.5 credits, and the remaining balance covers two tasks. The balance must be in the same unit as the allowance.

The estimated `amount` is EUR 9: half of the EUR 18 plan fee. Usage dollars work the same way as credits for quota calculations. They measure allowance consumed, not money billed; `amount` is still the task's share of the plan fee, in the fee's currency.

### 3. Role Types

```bash
go run ./cmd/sublector roles
```

The command prints the versioned role catalog as JSON: the Artificial Analysis Intelligence Index version and each role's ID, description, scheduling default, and two sets of weights. The `default` set (`default_evaluations`) needs individual benchmark scores that the [Artificial Analysis API](https://artificialanalysis.ai/api/v2/openapi) provides on paid tiers. The `free` set (`free_evaluations`) uses the single overall Intelligence Index score available on the free tier.

With unmodified `free` weights, the same model at the same reasoning effort scores the same for every role within a ranking. Cost and time can still vary by task profile and route. The free API reports the index version only as major.minor; the caller must supply the source-verified major.minor.patch version required by the [evaluation point schema](schema/contracts/aa-evaluation-point.json).

Match each agent's duties to a role description. A **blocking** default means the caller normally waits for the result; a **background** default means the caller normally continues other work. The caller can override the mark or benchmark weights per agent. The caller chooses a role, not its internal capabilities.

The benchmark identities come from the [Artificial Analysis Intelligence Index v5.1.1 methodology](https://artificialanalysis.ai/methodology/intelligence-benchmarking). The weights are Sublector's starting points, not Artificial Analysis scores or composite weights. The index does not directly measure technical architecture, independent review, repository lookup speed, or UI design. The defaults for those duties use related benchmark tasks as proxies.

### 4. Model Ranking

```bash
go run ./cmd/sublector rank ranking/testdata/fleet.json
```

The [synthetic fleet](ranking/testdata/fleet.json) returns separate results for `writer`, `lead`, and `builder`. For `writer`, `cedar` at medium effort scores 75 through both the API and the subscription. The API route costs USD 9 and takes 3 seconds; the subscription costs USD 7 and takes 5 seconds. Sublector marks the API route as dominated. For `builder`, the JSON lists excluded routes and reasons, including missing evaluations and a deployment context limit. The sample replaces the `default` weights with a synthetic index, so it does not demonstrate either unmodified built-in set.

How ranking works:

- A candidate is a **model at a specific reasoning effort**. A score measured at one effort is never applied to another.
- Each `agents` entry can set `weight_set` beside `role`. Omit it to select `default`, or name `default` or `free`. Sublector rejects unknown names and never falls back to the other set when a score is missing. A `weights` object replaces the selected set's weights.
- Each scored evaluation needs a `reference_population`. The `free` set also needs the source-verified full index version described under [Role Types](#3-role-types).
- Each ranked route shows its weighted score and cost per task. When time per task is unknown, its value is `null` and the entry gives the reason.
- Each agent's result names the selected set in `weight_set` and lists the effective `weights`. `weights_differ_from_default` compares those weights with the selected set, so unmodified `free` weights report `false`.
- Candidates with missing scores, unknown costs, or no identity mapping are excluded and listed with the reason.
- **Remaining usage**: The subscription cost result reports how many tasks fit in the remaining allowance (`tasks_remaining`) and when the allowance resets (`resets_at`), when known. Sublector excludes a subscription when the full or remaining allowance cannot cover one task. Sublector also excludes a pay-per-token route when known spend reaches its budget. Remaining allowance and reset time do not change the order of eligible routes.
- A **dominated** flag marks a candidate when another scores at least as high for no more money, and is better on at least one of the two.
- Inputs that mix benchmark index versions are rejected.

#### Measured task profiles

Token use for the same work can vary by model and reasoning effort. Each agent's required `task_profile` is its shared estimate. The optional `task_profiles` array holds measurements for particular models and efforts. Each entry has `provider`, `provider_model_id`, `effort`, and a nested `task_profile`. Write `effort` as in a candidate's `identity`, for example `{"status": "applicable", "level": "medium"}`.

Both kinds of profile use the [task token profile schema](schema/contracts/task-token-profile.json) and must name the enclosing agent in `agent_id`. See the `writer` agent's entry for `cedar` at medium effort in the [synthetic fleet](ranking/testdata/fleet.json).

- Every reachable route with the entry's exact provider, model, and effort uses its profile, with that route's own rates.
- A route with no matching entry uses the shared estimate. An entry for another effort does not match.
- Each ranked or excluded route reports `task_profile_id` and `task_profile_source` (`measured` or `shared-estimate`). On an excluded route, these fields do not mean that Sublector calculated a cost.
- Sublector rejects duplicate provider, model, and effort entries, entries that match none of the agent's reachable routes, and conflicting workloads under one `profile_id`.

A direct time per task in `speed` applies only when its `task_profile_id` matches the selected profile.

## Outside v1

- Evaluating combinations of subscriptions against projected monthly workloads
- Allocating shared quota across agents
- Exporting routing or fallback configuration from Sublector itself (see the separate [router import](#export-routing-configuration))
- Fetching or scraping data inside Sublector

Whether rankings should also vary by slice of work is an open question, explored in [One implementation agent, several model choices](.planning/slice-model-selection.md).

## Workflow Example

The calling agent uses the schemas to gather current terms, prices, usage, and benchmark results. It assigns each agent a role and puts the fleet, reachable routes, and evidence into one JSON payload. Pass the file to the ranking command or use `-` to read from standard input. The caller uses the results to decide whether to update its agent mappings.

## Export routing configuration

Use an [OpenCode Model Routing build that includes `import-sublector`](https://github.com/Sharper-Flow/opencode-model-routing#import-a-sublector-ranking). From your Sublector clone, pass your own fleet input to `rank`:

```bash
go run ./cmd/sublector rank fleet.json | omr import-sublector -
```

The router prints an OpenCode 2 configuration fragment. The first ranked route becomes the primary model; the remaining routes become fallbacks in rank order. Agents without ranked routes are reported on standard error and omitted. Neither command writes configuration. Review the proposed settings rather than replacing your existing configuration with the fragment.

Use OpenCode agent names and native provider and model IDs in the fleet input. An explicit primary effort must match the model's OpenCode variant name. The router rejects repeated `provider/model` keys within one agent's ranking. It also rejects fallbacks with applicable effort because the [fallback format](https://github.com/Sharper-Flow/opencode-model-routing/blob/26c357675a4a7b577b7afd0a8eb5ade65a81e2d7/schema/fallback-schema.json#L9-L24) cannot carry variants. The synthetic ranking example above includes duplicate model keys and is not an export example.

## License

[MIT](LICENSE)
