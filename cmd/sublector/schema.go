package main

import (
	"fmt"
	"io"

	"github.com/Sharper-Flow/sublection/schema"
)

func init() {
	registerCommand("schema", runSchema)
}

func runSchema(args []string, stdout, stderr io.Writer) int {
	if len(args) != 2 || args[0] != "--topic" {
		fmt.Fprintln(stderr, "Usage: sublector schema --topic <topic>")
		return 2
	}
	document, err := schema.Document(args[1])
	if err != nil {
		fmt.Fprintf(stderr, "sublector: %v\n", err)
		return 2
	}
	if _, err := stdout.Write(document); err != nil {
		fmt.Fprintf(stderr, "sublector: %v\n", err)
		return 1
	}
	return 0
}
