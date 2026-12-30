package main

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/Sharper-Flow/sublection/catalog"
)

func init() {
	registerCommand("roles", runRoles)
}

func runRoles(args []string, stdout, stderr io.Writer) int {
	if len(args) != 0 {
		fmt.Fprintln(stderr, "Usage: sublector roles")
		return 2
	}
	roles, err := catalog.Default()
	if err == nil {
		err = json.NewEncoder(stdout).Encode(roles)
	}
	if err != nil {
		fmt.Fprintf(stderr, "sublector: %v\n", err)
		return 1
	}
	return 0
}
