# Sublector v1 product vision

Status: approved direction. No code exists yet. Decisions 1 to 6 were made on 2026-11-07 and decisions 8 to 14 on 2026-12-29. Numbers match the Linear project, where decision 7 approved the ticket batch.

## Outcome

Operators who run fleets of coding agents choose a model for each agent by hand, across overlapping subscriptions, pay-per-token credits, and self-hosted models. Sublector replaces that guesswork with a repeatable calculation.

Given descriptions of a user's agents, the models those agents can reach, and fetched benchmark and pricing data, Sublector returns a deterministic JSON ranking of every eligible model for each agent, with a cost per task, a time per task, and a deal flag.

## Decisions

1. **Offline calculator.** The calling agent fetches benchmark and pricing data. Sublector makes no network calls.
2. **Fixed role types.** Sublector ships a set of role types, more than the four first described in the README. The calling agent picks the type that fits each of its user's agents.
3. **Adjustable weights.** A role type's weights are a starting point. The calling agent may change them freely for any agent.
4. **Subscription cost is a share of the fee.** It is the plan fee multiplied by the fraction of the allowance one task uses.
5. **Deal rule.** A deal scores within a set margin of the top model at no more than a set share of its cost. Sublector ships defaults, and the calling agent may override them.
6. **JSON ranking only.** Exporting a routing or fallback configuration is separate follow-up work.

Added 2026-12-29:

8. **Speed counts.** Rankings report time per task. Each role type is marked blocking, meaning another agent waits on its result, or background.
9. **Self-hosted models are a third cost type.** They have no per-task fee. Their limits are concurrency and the speed shared between running agents.
10. **Rate cards support price tiers.** Some providers charge more once a prompt passes a size limit, sometimes for the whole request.
11. **The ranked unit is a model at a reasoning effort.** The same model can score, cost, and take very different amounts at different efforts. A score measured at one effort never stands in for another.
12. **Dominated candidates are flagged.** A candidate is dominated when another scores at least as high for no more money, and is better on at least one of the two.
13. **One index version per ranking.** Benchmark indexes change their tests between versions, so mixed versions are rejected.
14. **Remaining usage counts.** The calling agent supplies each plan's remaining allowance and reset time. A plan that cannot cover a task is not recommended.

## Still open

- How strongly to favor an allowance that is about to reset
- The final list of role types
- The default deal thresholds
- Whether to accept benchmark results from sources other than Artificial Analysis, and how to show them
- Whether rankings should also vary by slice of work ([planning note](../../.planning/slice-model-selection.md))

## Constraints

- This repository is public, and Artificial Analysis limits its free data to internal use with attribution. Do not commit fetched Artificial Analysis data. Examples and test fixtures use synthetic values.

## Outside v1

- Evaluating combinations of subscriptions against projected workloads
- Allocating shared quota across agents
- Fetching or scraping data inside Sublector
