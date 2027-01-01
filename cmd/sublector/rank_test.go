package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestRankBinary(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "sublector")
	if out, err := exec.Command("go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build sublector: %v\n%s", err, out)
	}
	fixture := filepath.Join("..", "..", "ranking", "testdata", "fleet.json")
	payload, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	expected, err := os.ReadFile(filepath.Join(filepath.Dir(fixture), "fleet.expected.json"))
	if err != nil {
		t.Fatal(err)
	}

	run := func(input []byte, args ...string) ([]byte, string, int) {
		t.Helper()
		cmd := exec.Command(binary, args...)
		cmd.Stdin = bytes.NewReader(input)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		stdout, err := cmd.Output()
		if err == nil {
			return stdout, stderr.String(), 0
		}
		if exit, ok := err.(*exec.ExitError); ok {
			return stdout, stderr.String(), exit.ExitCode()
		}
		t.Fatalf("run sublector: %v", err)
		return nil, "", 0
	}
	success := func(input []byte, args ...string) []byte {
		t.Helper()
		out, stderr, code := run(input, args...)
		if stderr != "" || code != 0 {
			t.Fatalf("sublector %v: exit %d, stderr %q", args, code, stderr)
		}
		return out
	}
	first := success(nil, "rank", fixture)
	// Reference [2,4,6,8]: Cedar's 7 beats three scores (75), Pine's
	// 5 beats two (50). The API charges $1/$2 per input/output token.
	// The plan charges $16 for 16 tokens and has 14 remaining. The local
	// deployment measures 4 output tokens/s across two slots.
	readJSON := func(data []byte) any {
		t.Helper()
		if !json.Valid(data) {
			t.Fatalf("want one valid JSON document, got %s", data)
		}
		d := json.NewDecoder(bytes.NewReader(data))
		d.UseNumber()
		var value any
		if err := d.Decode(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	if !reflect.DeepEqual(readJSON(first), readJSON(expected)) {
		t.Fatalf("sublector rank produced\n%s\nwant\n%s", first, expected)
	}
	if second := success(nil, "rank", fixture); !bytes.Equal(second, first) {
		t.Fatalf("repeated run changed bytes:\n%s\n%s", first, second)
	}
	if stdin := success(payload, "rank", "-"); !bytes.Equal(stdin, first) {
		t.Fatalf("stdin and file differ:\n%s\n%s", stdin, first)
	}
	if help := success(nil, "rank", "--help"); !bytes.Contains(help, []byte("Usage: sublector rank FILE")) ||
		!bytes.Contains(help, []byte("sublector rank -")) {
		t.Fatalf("rank help = %q", help)
	}
	if help := success(nil, "help"); !bytes.Contains(help, []byte("rank")) {
		t.Fatalf("rank missing from command list: %q", help)
	}
	for _, tc := range []struct {
		name string
		args []string
		in   string
		code int
		want string
	}{
		{"missing input", []string{"rank"}, "", 2, "expected one local JSON file or - for stdin"},
		{"extra argument", []string{"rank", "-", "extra"}, "", 2, "expected one local JSON file"},
		{"unknown flag", []string{"rank", "--threshold"}, "", 2, "run sublector rank --help"},
		{"unreadable file", []string{"rank", filepath.Join(t.TempDir(), "absent.json")}, "", 1, "absent.json"},
		{"invalid stdin", []string{"rank", "-"}, `{"agents":[]}`, 1, "invalid ranking payload"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, stderr, code := run([]byte(tc.in), tc.args...)
			if len(out) != 0 || code != tc.code || !strings.Contains(stderr, tc.want) {
				t.Fatalf("got exit %d, stdout %q, stderr %q; want exit %d with %q only on stderr", code, out, stderr, tc.code, tc.want)
			}
		})
	}
}
