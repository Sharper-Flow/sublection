# Sublector

## Purpose

**Sublector picks the right model for each of your agents.**

A fleet of coding agents rarely needs one model everywhere. The agent writing an architecture plan can justify a slow, expensive model. A file lookup that others are waiting on needs a fast, cheap one. The models within reach may be paid for by subscription, billed per token, or running on your own hardware, and the best choice shifts as prices and models change.

Sublector (`sublector`) will be a command-line tool that turns that choice into a repeatable calculation. You give it your agents, the models they can reach, and current benchmark and pricing data, which your own agent fetches. It returns a JSON ranking of every eligible model and reasoning effort for each agent, showing:

- **Score** on the benchmarks that matter for that agent's role
- **Cost per task**
- **Time per task**
- **Deals**: models that come close to the top score for much less money

It makes no network calls and stores nothing, so the same inputs always give the same ranking. The approved direction is recorded in the [product vision](.concord/docs/product-vision.md).

## Use Cases

These describe how Sublector is meant to be used. None of it works yet.

### Daily refresh of agent mappings

A scheduled agent runs once a day and keeps each agent on a sensible model:

1. Collects what is available today: models, prices, plan terms, and benchmark results.
2. Checks current usage: how much of each subscription allowance is left, when it resets, and pay-per-token spend.
3. Runs Sublector to rank the candidates for each agent.
4. Compares the rankings with the current mappings and updates the ones worth changing, or proposes the changes for approval.

The agent does the fetching and the updating. Sublector only calculates, so it stores nothing and never edits a configuration itself. Remaining usage is part of the input, so a plan that is used up is not recommended.

### A personal development machine with mixed billing

One developer has several subscriptions, some pay-per-token accounts, and perhaps a self-hosted model. Sublector puts them on the same footing, showing for each agent which option scores well enough, what a task costs, and how long it takes. A daily refresh picks up price changes, new models, and allowances that are running low.

### Orchestration systems such as Concord

A system that dispatches many agents can call Sublector to choose a model and reasoning effort for each role it defines, instead of relying on a hand-maintained table. The system keeps control of dispatch, permissions, and fallbacks; Sublector supplies the ranking and the reasons for it.

> **Status: Design phase.** This repository is in the design and specification phase. No executable code or schema implementations exist yet; the commands, schemas, and workflows below describe planned behavior.

## Problem

Software development workflows increasingly coordinate teams of specialized agents across the full software development lifecycle (SDLC):
- System architects and planners
- Implementers and code generators
- Automated reviewers and verifiers
- Fast lookup, search, and research agents

Operators running these agent fleets often pay for multiple overlapping subscriptions and credit pools (such as Claude Pro/Max, OpenAI Team/Pro, Z.AI coding plans, GitHub Copilot, and pay-as-you-go provider credits). Each plan provides different model access tiers, usage allowances, rate limits, caching discounts, and reasoning token charges.

When an agent orchestrates or configures this pipeline, selecting the right model for each task requires balancing several moving variables:
1. **Entitlements**: Which models are covered under the user's active or evaluated subscriptions?
2. **Benchmark Capability**: How do candidate models score on role-relevant benchmarks (such as the Artificial Analysis Intelligence Index, Coding Index, output speed, and time to first token)?
3. **True Effective Cost**: What does a task actually cost across differing token types (prompt input, cached input read, cache write/creation, output, and separately counted reasoning/thinking tokens)?
4. **Subscription Economics**: What share of a plan's fee does one task use up?
5. **Speed**: How long does a task take, and is another agent waiting on the result?

While agents can look up current model cards, pricing tables, and benchmark scorecards, calculating multi-tier token mathematics, allowance shares, and role-weighted rankings inside raw model context is error-prone, noisy, and unstandardized.

## Design Principles

- **Stateless & Deterministic**: Sublector will store no user profiles, credentials, or subscription lists. It will take inputs via command flags or JSON stdin, execute mathematical models, and return structured JSON output.
- **Agent-First Data Retrieval**: Modern coding agents already handle web retrieval, documentation lookup, and live pricing inspection. Sublector will not build scrapers or authenticated third-party API clients. Instead, Sublector will provide:
  - Exact schemas defining what data points an agent should retrieve for subscriptions, model cards, and Artificial Analysis benchmark metrics.
  - Normalized calculation engines to process those retrieved facts reliably.
- **Composable Math**: Calculation functions will be invokable individually or chained together by agent orchestrators to evaluate single tasks or whole agent fleets.

## Planned Capabilities

### 1. Retrieval Schemas
Emit machine-readable specifications so agents know what to fetch and in what shape:
- Subscriptions (fee, billing period, allowance and its unit, reset window, covered models, overage terms)
- Model rate cards (input, cached input reads, cache writes, output, and reasoning tokens where billed separately), with optional price tiers by prompt size
- Benchmark points (evaluation and version, index version, reasoning effort, score, scale, and whether higher is better)
- Speed (time per task, output speed, and time to first token)
- Self-hosted deployments (concurrency limit, context limit, and measured throughput at each concurrency level)
- Task token profiles (typical token use per task, including prompt size per request)
- Current usage (remaining allowance, reset time, and pay-per-token spend against any budget)

### 2. Cost per Task
Compute what one task costs under each way of paying:
- **Pay-per-token**: each token type multiplied by its rate, using the price tier the request falls in
- **Subscription**: the plan fee multiplied by the share of the allowance the task uses
- **Self-hosted**: no per-task fee; the limits are concurrency and the speed shared between running agents

When the inputs cannot support a cost, the result is an explicit unknown with the reason, never a silent estimate.

### 3. Role Types

`sublector roles` prints the versioned catalog as deterministic JSON without network access. The catalog gives the Artificial Analysis Intelligence Index version and, for each role, a stable ID, description, scheduling default, and weighted benchmark defaults.

Match each agent's duties to a role description. A **blocking** default means the caller normally waits for the result; a **background** default means the caller normally continues other work. The caller can override the mark or benchmark weights per agent. The caller chooses a role, not its internal capabilities.

The benchmark identities come from the [Artificial Analysis Intelligence Index v5.1.1 methodology](https://artificialanalysis.ai/methodology/intelligence-benchmarking). The weights are Sublector's starting points, not Artificial Analysis scores or composite weights. The index does not directly measure technical architecture, independent review, repository lookup speed, or UI design. The defaults for those duties use related benchmark tasks as proxies.

### 4. Model Ranking
Rank every eligible candidate for each agent:
- A candidate is a **model at a specific reasoning effort**. A score measured at one effort is never applied to another.
- Each entry shows its weighted score, cost per task, and time per task.
- The output lists the benchmarks and weights used.
- Candidates with missing scores, unknown costs, or no identity mapping are listed with the reason.
- **Remaining usage** counts: a candidate whose allowance cannot cover a task, or whose budget is spent, is listed as unavailable with its reset time.
- A **deal** flag marks a candidate that scores close to the top one at a much lower cost. Default thresholds are not final, and callers may override them.
- A **dominated** flag marks a candidate when another scores at least as high for no more money, and is better on at least one of the two.
- Inputs that mix benchmark index versions are rejected.

## Outside v1

- Evaluating combinations of subscriptions against projected monthly workloads
- Allocating shared quota across agents
- Exporting routing or fallback configuration
- Fetching or scraping data inside Sublector

Whether rankings should also vary by slice of work is an open question, explored in [One implementation agent, several model choices](.planning/slice-model-selection.md).

## Planned Workflow Example

Apart from `sublector schema`, command names and flags are illustrative.

```bash
# 1. The calling agent asks which data to fetch, and in what shape
sublector schema --topic subscription

# 2. The agent fetches current terms, prices, and benchmark results
#    with its own lookup tools.

# 3. The agent maps each of its user's agents to a role type, then
#    pipes the agents, candidate models, and fetched data into Sublector
sublector rank < payload.json

# 4. Sublector returns JSON for each agent:
#    - Every eligible model and effort, ranked by weighted score
#    - Cost per task and time per task
#    - Deal and dominated flags
#    - Candidates that could not be ranked, with the reason
```

## License

[MIT](LICENSE)
