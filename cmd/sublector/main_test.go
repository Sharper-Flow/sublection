package main

import (
	"os/exec"
	"strings"
	"testing"
)

func TestHelpDispatch(t *testing.T) {
	cmd := exec.Command("go", "run", ".", "help")
	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("sublector help: %v\n%s", err, output)
	}
	if !strings.HasPrefix(string(output), "Usage: sublector <command>") {
		t.Errorf("sublector help stdout = %q, want command usage", output)
	}
}
