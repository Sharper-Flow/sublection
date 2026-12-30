package catalog

import (
	"strings"
	"testing"
)

func TestResolveRejectsAnyInvalidCapabilityMapping(t *testing.T) {
	for _, tt := range []struct {
		name    string
		mapping map[capability]string
		want    string
	}{
		{"missing", map[capability]string{"good": "indexed"}, `unknown capability "broken"`},
		{"empty", map[capability]string{"good": "indexed", "broken": ""}, `capability "broken" has no evaluation mapping`},
		{"outside index", map[capability]string{"good": "indexed", "broken": "other"}, `evaluation "other" outside the index`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			shares := []capabilityShare{{"good", 60}, {"broken", 40}}
			index := map[string]indexedEvaluation{"indexed": {name: "Synthetic evaluation", version: "1"}}
			got, err := resolve(shares, tt.mapping, index)
			if err == nil || !strings.Contains(err.Error(), tt.want) || got != nil {
				t.Fatalf("resolve = %v, %v; want no result and error containing %q", got, err, tt.want)
			}
		})
	}
}
