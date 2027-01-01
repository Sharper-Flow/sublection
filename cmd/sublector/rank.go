package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/Sharper-Flow/sublection/ranking"
)

func init() {
	registerCommand("rank", runRank)
}

const rankUsage = `Usage: sublector rank FILE
       sublector rank -

Read one local ranking JSON payload from FILE or standard input and write one
JSON result. The payload contains agents with task profiles and reachable
candidate IDs, candidates with exact model/effort identities and route terms,
evaluation_points, and a reference_population for the scored evaluations.
Each agent can set weight_set to "free" to use the composite index score;
omitting weight_set or setting it to "default" uses the benchmark set.
`

func runRank(args []string, stdout, stderr io.Writer) int {
	fail := func(err error) int {
		fmt.Fprintf(stderr, "sublector rank: %v\n", err)
		return 1
	}
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		if _, err := io.WriteString(stdout, rankUsage); err != nil {
			return fail(fmt.Errorf("write help: %w", err))
		}
		return 0
	}
	if len(args) != 1 || args[0] == "" || (args[0] != "-" && strings.HasPrefix(args[0], "-")) {
		fmt.Fprintln(stderr, "sublector rank: expected one local JSON file or - for stdin; run sublector rank --help")
		return 2
	}

	var data []byte
	var err error
	if args[0] == "-" {
		data, err = io.ReadAll(os.Stdin)
	} else {
		data, err = os.ReadFile(args[0])
	}
	if err != nil {
		return fail(fmt.Errorf("read %q: %w", args[0], err))
	}
	result, err := ranking.Evaluate(data)
	if err != nil {
		return fail(err)
	}
	if err := json.NewEncoder(stdout).Encode(result); err != nil {
		return fail(fmt.Errorf("write result: %w", err))
	}
	return 0
}
