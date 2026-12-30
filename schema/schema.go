// Package schema exposes Sublector's retrieval contracts and validated inputs.
package schema

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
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
// decodes it and checks relationships between fields.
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
	var result T
	if err := json.Unmarshal(data, &result); err != nil {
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
		if min, max := value.Scale.Minimum, value.Scale.Maximum; min != nil && max != nil && *min >= *max {
			return errors.New("scale minimum must be less than maximum")
		}
		if value.Scale.Minimum != nil && value.Score < *value.Scale.Minimum ||
			value.Scale.Maximum != nil && value.Score > *value.Scale.Maximum {
			return errors.New("score is outside the stated scale")
		}
	case SelfHostedDeployment:
		for concurrency := range value.TotalOutputTokensPerSecondByConcurrency {
			if concurrency > value.ConcurrencyLimit {
				return errors.New("measured concurrency exceeds concurrency_limit")
			}
		}
	}
	return nil
}
