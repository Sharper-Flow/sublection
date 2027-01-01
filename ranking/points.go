package ranking

import (
	"encoding/json"
	"fmt"
	"math/big"
	"slices"
	"sort"

	"github.com/Sharper-Flow/sublection/schema"
)

type modelEffort struct {
	model  string
	effort schema.Effort
}

type indexedPoint struct {
	score     *big.Rat
	candidate bool
	reference bool
}

type evaluation struct {
	version        string
	kind           string
	higherIsBetter bool
	unit           string
	minimum        string
	maximum        string
	points         map[modelEffort]indexedPoint
	population     []*big.Rat
}

type pointIndex struct {
	evaluations  map[string]*evaluation
	indexVersion string
}

func indexPoints(points, reference []json.RawMessage) (*pointIndex, error) {
	index := &pointIndex{evaluations: make(map[string]*evaluation)}
	for _, set := range []struct {
		name      string
		points    []json.RawMessage
		reference bool
	}{
		{"evaluation_points", points, false},
		{"reference_population", reference, true},
	} {
		for i, raw := range set.points {
			point, err := schema.Decode[schema.AAEvaluationPoint](raw)
			if err == nil {
				err = index.add(point, set.reference)
			}
			if err != nil {
				return nil, fmt.Errorf("%s[%d]: %w", set.name, i, err)
			}
		}
	}
	for _, e := range index.evaluations {
		slices.SortFunc(e.population, (*big.Rat).Cmp)
	}
	return index, nil
}

func (index *pointIndex) add(point schema.AAEvaluationPoint, reference bool) error {
	id := point.EvaluationID
	if version := point.IndexVersion; version != "" {
		if index.indexVersion != "" && version != index.indexVersion {
			return fmt.Errorf("evaluation %q: mixed index versions %q and %q", id, index.indexVersion, version)
		}
		index.indexVersion = version
	}
	minimum, maximum := scaleBound(point.Scale.Minimum), scaleBound(point.Scale.Maximum)
	e := index.evaluations[id]
	if e == nil {
		e = &evaluation{
			version: point.EvaluationVersion, kind: point.Kind, higherIsBetter: point.HigherIsBetter,
			unit: point.Scale.Unit, minimum: minimum, maximum: maximum,
			points: make(map[modelEffort]indexedPoint),
		}
		index.evaluations[id] = e
	} else {
		switch {
		case e.version != point.EvaluationVersion:
			return fmt.Errorf("evaluation %q: mixed evaluation versions %q and %q", id, e.version, point.EvaluationVersion)
		case e.kind != point.Kind:
			return fmt.Errorf("evaluation %q: conflicting kinds %q and %q", id, e.kind, point.Kind)
		case e.higherIsBetter != point.HigherIsBetter:
			return fmt.Errorf("evaluation %q: conflicting higher_is_better directions", id)
		case e.unit != point.Scale.Unit || e.minimum != minimum || e.maximum != maximum:
			return fmt.Errorf("evaluation %q: conflicting score scales", id)
		}
	}

	key := modelEffort{point.AAModelID, point.Effort}
	score := exactNumber(point.Score)
	entry := e.points[key]
	if entry.score != nil && entry.score.Cmp(score) != 0 {
		return fmt.Errorf("evaluation %q: conflicting duplicate scores for AA model %q at effort %q",
			id, key.model, effortName(key.effort))
	}
	if entry.score == nil {
		entry.score = score
	}
	if reference && !entry.reference {
		e.population = append(e.population, entry.score)
	}
	entry.reference = entry.reference || reference
	entry.candidate = entry.candidate || !reference
	e.points[key] = entry
	return nil
}

func effortName(e schema.Effort) string {
	if e.Level != "" {
		return e.Level
	}
	return e.Status
}

func scaleBound(n *json.Number) string {
	if n == nil {
		return ""
	}
	return exactNumber(*n).RatString()
}

// Schema decoding has already validated the JSON number and bounded its exponent.
func exactNumber(n json.Number) *big.Rat {
	value, _ := new(big.Rat).SetString(n.String())
	return value
}

func (e *evaluation) percentile(score *big.Rat) *big.Rat {
	n := len(e.population)
	firstEqual := sort.Search(n, func(i int) bool { return e.population[i].Cmp(score) >= 0 })
	firstHigher := sort.Search(n, func(i int) bool { return e.population[i].Cmp(score) > 0 })
	worse, tied := firstEqual, firstHigher-firstEqual
	if !e.higherIsBetter {
		worse = n - firstHigher
	}
	midrank := big.NewRat(2*int64(worse)+int64(tied), int64(n))
	return midrank.Mul(midrank, big.NewRat(50, 1))
}
