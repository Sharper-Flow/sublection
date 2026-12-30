package cost

import (
	"encoding/json"
	"fmt"
	"math/big"
	"slices"

	"github.com/Sharper-Flow/sublection/schema"
)

const highestBand = "highest-triggered-band"

var promptClasses = [...]string{"input", "cached_input_read", "cache_write"}

func validateTiers(t *schema.PriceTiers) error {
	if t == nil {
		return nil
	}
	if len(t.Bands) == 0 {
		return fmt.Errorf("price tiers require at least one band")
	}
	var prior schema.Count
	for _, band := range t.Bands {
		if band.AbovePromptTokens <= prior || band.AbovePromptTokens > maxCount {
			return fmt.Errorf("invalid or non-increasing prompt threshold")
		}
		prior = band.AbovePromptTokens
	}
	switch t.AppliesTo {
	case "whole-request":
		if t.ExcessOnly != nil {
			return fmt.Errorf("whole-request tiers cannot have an excess-only rule")
		}
	case "excess-only":
		rule := t.ExcessOnly
		if rule == nil {
			return fmt.Errorf("excess-only tiers require an allocation rule")
		}
		for _, selector := range [...]string{rule.OutputRate, rule.ReasoningRate} {
			if selector != "base" && selector != highestBand {
				return fmt.Errorf("invalid excess-only rate selector %q", selector)
			}
		}
		if !t.IncludeCachedTokens {
			if !slices.Equal(rule.PromptTokenOrder, []string{"input"}) {
				return fmt.Errorf("excess-only prompt order must contain only input when cache is excluded")
			}
		} else {
			for _, class := range promptClasses {
				if len(rule.PromptTokenOrder) != len(promptClasses) || !slices.Contains(rule.PromptTokenOrder, class) {
					return fmt.Errorf("excess-only prompt order must contain each prompt class once")
				}
			}
		}
	default:
		return fmt.Errorf("invalid tier pricing rule %q", t.AppliesTo)
	}
	return nil
}

func payPerToken(profile schema.TaskTokenProfile, rate *schema.ModelRateCard) Value[Decimal] {
	total := new(big.Rat)
	for _, g := range profile.RequestGroups {
		request, err := priceRequest(g, rate)
		if err != nil {
			return unknown[Decimal](err.Error())
		}
		request.Mul(request, big.NewRat(int64(g.Count), 1))
		total.Add(total, request)
	}
	total.Quo(total, big.NewRat(1_000_000, 1))
	return known(Decimal{total})
}

func priceRequest(g schema.RequestGroup, rate *schema.ModelRateCard) (*big.Rat, error) {
	total := new(big.Rat)
	counts := [...]schema.Count{g.InputTokens, g.CachedInputReadTokens, g.CacheWriteTokens}
	base := &rate.Prices
	output, reasoning := base, base
	t := rate.Tiers
	highest := base
	if t != nil {
		size := counts[0]
		if t.IncludeCachedTokens {
			size += counts[1] + counts[2]
		}
		for i := range t.Bands {
			if size <= t.Bands[i].AbovePromptTokens {
				break
			}
			highest = &t.Bands[i].Prices
		}
	}

	if t != nil && t.AppliesTo == "excess-only" {
		if err := priceExcessPrompt(total, counts, rate); err != nil {
			return nil, err
		}
		if t.ExcessOnly.OutputRate == highestBand {
			output = highest
		}
		if t.ExcessOnly.ReasoningRate == highestBand {
			reasoning = highest
		}
	} else {
		output, reasoning = highest, highest
		for class, count := range counts {
			if err := addCharge(total, count, promptRate(highest, class), promptClasses[class]); err != nil {
				return nil, err
			}
		}
	}

	outputTokens := g.OutputTokens
	if g.ReasoningTokens > 0 {
		switch output.ReasoningBilling {
		case "included-in-output":
			outputTokens += g.ReasoningTokens
		case "separate":
			if err := addCharge(total, g.ReasoningTokens, reasoning.Reasoning, "reasoning"); err != nil {
				return nil, err
			}
		default:
			return nil, fmt.Errorf("reasoning billing is unknown")
		}
	}
	if err := addCharge(total, outputTokens, output.Output, "output"); err != nil {
		return nil, err
	}
	return total, nil
}

func priceExcessPrompt(total *big.Rat, counts [3]schema.Count, rate *schema.ModelRateCard) error {
	t := rate.Tiers
	if !t.IncludeCachedTokens {
		for class := 1; class < len(counts); class++ {
			if err := addCharge(total, counts[class], promptRate(&rate.Prices, class), promptClasses[class]); err != nil {
				return err
			}
		}
	}
	var consumed schema.Count
	band := 0 // The number of whole thresholds already consumed.
	prices := &rate.Prices
	for _, name := range t.ExcessOnly.PromptTokenOrder {
		class := slices.Index(promptClasses[:], name)
		for left := counts[class]; left > 0; {
			if band < len(t.Bands) && consumed == t.Bands[band].AbovePromptTokens {
				prices = &t.Bands[band].Prices
				band++
			}
			width := left
			if band < len(t.Bands) {
				width = min(width, t.Bands[band].AbovePromptTokens-consumed)
			}
			if err := addCharge(total, width, promptRate(prices, class), name); err != nil {
				return err
			}
			consumed += width
			left -= width
		}
	}
	return nil
}

func promptRate(p *schema.TokenPrices, class int) *json.Number {
	return [...]*json.Number{p.Input, p.CachedInputRead, p.CacheWrite}[class]
}

func addCharge(total *big.Rat, count schema.Count, rate *json.Number, class string) error {
	if count == 0 {
		return nil
	}
	if rate == nil {
		return fmt.Errorf("%s price is unavailable", class)
	}
	price, ok := nonnegativeDecimal(string(*rate))
	if !ok {
		return fmt.Errorf("%s price is invalid", class)
	}
	total.Add(total, price.Mul(price, big.NewRat(int64(count), 1)))
	return nil
}
