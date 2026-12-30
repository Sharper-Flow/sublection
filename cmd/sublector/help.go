package main

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
)

func init() {
	registerCommand("help", runHelp)
}

func runHelp(args []string, stdout, stderr io.Writer) int {
	if len(args) != 0 {
		fmt.Fprintln(stderr, "Usage: sublector help")
		return 2
	}
	names := slices.Sorted(maps.Keys(commands))
	if _, err := fmt.Fprintf(stdout, "Usage: sublector <command> [args]\n\nCommands: %s\n", strings.Join(names, ", ")); err != nil {
		fmt.Fprintf(stderr, "sublector: %v\n", err)
		return 1
	}
	return 0
}
