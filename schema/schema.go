// Package schema exposes Sublector's retrieval contracts and validated inputs.
// Non-count JSON numbers retain their exact decimal spelling as json.Number;
// nullable numbers use a nil pointer for null or an omitted measurement.
package schema

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

//go:embed contracts/*.json
var contracts embed.FS

// Document returns a fresh copy of the JSON Schema for a CLI topic.
func Document(topic string) ([]byte, error) {
	data, err := contracts.ReadFile("contracts/" + topic + ".json")
	if err != nil {
		return nil, fmt.Errorf("unknown schema topic %q", topic)
	}
	return data, nil
}

var compiled = sync.OnceValues(func() (map[string]*jsonschema.Schema, error) {
	compiler := jsonschema.NewCompiler()
	compiler.UseLoader(jsonschema.SchemeURLLoader{})
	compiler.AssertFormat()

	paths, err := fs.Glob(contracts, "contracts/*.json")
	if err != nil {
		return nil, err
	}
	schemas := make(map[string]*jsonschema.Schema, len(paths))
	for _, path := range paths {
		topic := path[len("contracts/") : len(path)-len(".json")]
		raw, err := Document(topic)
		if err != nil {
			return nil, err
		}
		resource, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
		if err != nil {
			return nil, fmt.Errorf("read %s schema: %w", topic, err)
		}
		url := "https://schemas.sublector.invalid/" + topic + ".json"
		if err := compiler.AddResource(url, resource); err != nil {
			return nil, fmt.Errorf("register %s schema: %w", topic, err)
		}
		contract, err := compiler.Compile(url)
		if err != nil {
			return nil, fmt.Errorf("compile %s schema: %w", topic, err)
		}
		schemas[topic] = contract
	}
	return schemas, nil
})

// Payload is one of the nine typed retrieval inputs.
type Payload interface {
	Subscription | ModelRateCard | AAEvaluationPoint | ModelIdentityMapping | TaskTokenProfile |
		Speed | SelfHostedDeployment | CurrentUsage | EvaluationTime
	topic() string
}

// Decode validates one JSON payload against the schema emitted for T, then
// decodes it and checks relationships between fields. If an object repeats
// a member name, the last value replaces earlier values for that member.
func Decode[T Payload](data []byte) (T, error) {
	var zero T
	topic := zero.topic()
	schemas, err := compiled()
	if err != nil {
		return zero, err
	}
	value, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		return zero, fmt.Errorf("read %s payload: %w", topic, err)
	}
	if err := schemas[topic].Validate(value); err != nil {
		return zero, err
	}
	// Decode the validated object: decoding the original JSON into a struct
	// could merge duplicate object members instead of keeping the last value.
	normalized, err := json.Marshal(value)
	if err != nil {
		return zero, fmt.Errorf("normalize %s payload: %w", topic, err)
	}
	var result T
	if err := json.Unmarshal(normalized, &result); err != nil {
		return zero, fmt.Errorf("decode %s payload: %w", topic, err)
	}
	if err := checkRelationships(result); err != nil {
		return zero, fmt.Errorf("validate %s payload: %w", topic, err)
	}
	return result, nil
}

func checkRelationships(value any) error {
	switch value := value.(type) {
	case ModelRateCard:
		if value.Tiers != nil {
			var previous Count
			for _, band := range value.Tiers.Bands {
				if band.AbovePromptTokens <= previous {
					return errors.New("tier thresholds must strictly increase")
				}
				previous = band.AbovePromptTokens
			}
		}
	case AAEvaluationPoint:
		return checkScoreScale(value)
	case SelfHostedDeployment:
		for concurrency := range value.TotalOutputTokensPerSecondByConcurrency {
			if concurrency > value.ConcurrencyLimit {
				return errors.New("measured concurrency exceeds concurrency_limit")
			}
		}
		// Schema validation supplies distinct positive decimal keys. Once all
		// keys are within the limit, the cardinality proves there are no gaps.
		if Count(len(value.TotalOutputTokensPerSecondByConcurrency)) != value.ConcurrencyLimit {
			return errors.New("throughput must cover every concurrency level from 1 through concurrency_limit")
		}
	}
	return nil
}

func checkScoreScale(point AAEvaluationPoint) error {
	minimum, maximum := point.Scale.Minimum, point.Scale.Maximum
	if minimum == nil && maximum == nil {
		return nil
	}
	score, ok := new(big.Rat).SetString(point.Score.String())
	if !ok {
		return errors.New("score cannot be compared as an exact number")
	}
	var min, max *big.Rat
	if minimum != nil {
		min, ok = new(big.Rat).SetString(minimum.String())
		if !ok {
			return errors.New("scale minimum cannot be compared as an exact number")
		}
	}
	if maximum != nil {
		max, ok = new(big.Rat).SetString(maximum.String())
		if !ok {
			return errors.New("scale maximum cannot be compared as an exact number")
		}
	}
	if min != nil && max != nil && min.Cmp(max) >= 0 {
		return errors.New("scale minimum must be less than maximum")
	}
	if min != nil && score.Cmp(min) < 0 || max != nil && score.Cmp(max) > 0 {
		return errors.New("score is outside the stated scale")
	}
	return nil
}
