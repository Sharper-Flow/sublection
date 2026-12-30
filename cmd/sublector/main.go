package main

import (
	"fmt"
	"io"
	"os"
)

type commandFunc func(args []string, stdout, stderr io.Writer) int

var commands = make(map[string]commandFunc)

func registerCommand(name string, run commandFunc) {
	if _, exists := commands[name]; exists {
		panic("duplicate sublector command: " + name)
	}
	commands[name] = run
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		args = []string{"help"}
	}
	command, ok := commands[args[0]]
	if !ok {
		fmt.Fprintf(stderr, "sublector: unknown command %q; run sublector help\n", args[0])
		return 2
	}
	return command(args[1:], stdout, stderr)
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
