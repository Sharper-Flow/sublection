package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/Sharper-Flow/sublection/schema"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

func TestSchemaCommand(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "sublector")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build sublector: %v\n%s", err, out)
	}
	for _, topic := range []string{
		"subscription", "model-rate-card", "aa-evaluation-point", "model-identity-mapping",
		"task-token-profile", "speed", "self-hosted-deployment", "current-usage", "evaluation-time",
		"supporting-evidence",
	} {
		t.Run(topic, func(t *testing.T) {
			args := []string{"schema", "--topic", topic}
			out, stderr, err := runBinary(bin, args...)
			if err != nil || len(stderr) != 0 {
				t.Fatalf("schema command: %v; stderr = %s", err, stderr)
			}
			want, err := schema.Document(topic)
			if err != nil || !bytes.Equal(out, want) {
				t.Fatalf("stdout differs from the embedded document: %v", err)
			}
			again, stderr, err := runBinary(bin, args...)
			if err != nil || len(stderr) != 0 || !bytes.Equal(out, again) {
				t.Fatalf("second invocation differs: %v; stderr = %s", err, stderr)
			}

			var head struct {
				Dialect string `json:"$schema"`
			}
			if err := json.Unmarshal(out, &head); err != nil || head.Dialect != "https://json-schema.org/draft/2020-12/schema" {
				t.Fatalf("schema dialect = %q, JSON error = %v", head.Dialect, err)
			}
			resource := readJSON(t, out)
			compiler := jsonschema.NewCompiler()
			compiler.UseLoader(jsonschema.SchemeURLLoader{})
			compiler.AssertFormat()
			const url = "https://test.invalid/schema.json"
			if err := compiler.AddResource(url, resource); err != nil {
				t.Fatal(err)
			}
			compiled, err := compiler.Compile(url)
			if err != nil {
				t.Fatal(err)
			}
			example, err := os.ReadFile(filepath.Join("..", "..", "schema", "testdata", topic+".json"))
			if err != nil {
				t.Fatal(err)
			}
			if err := compiled.Validate(readJSON(t, example)); err != nil {
				t.Fatalf("emitted schema rejected canonical example: %v", err)
			}
		})
	}

	for _, tc := range []struct {
		name string
		args []string
	}{
		{"unknown topic", []string{"--topic", "non-aa-evaluation-point"}},
		{"path topic", []string{"--topic", "../contracts/speed"}},
		{"empty topic", []string{"--topic", ""}},
		{"missing arguments", nil},
		{"missing topic", []string{"--topic"}},
		{"unexpected argument", []string{"--topic", "speed", "extra"}},
		{"unsupported flag", []string{"--unknown", "speed"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, stderr, err := runBinary(bin, append([]string{"schema"}, tc.args...)...)
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 2 || len(out) != 0 || len(stderr) == 0 {
				t.Fatalf("invalid arguments: error = %v; stdout = %q; stderr = %q", err, out, stderr)
			}
		})
	}
}

func runBinary(bin string, args ...string) (stdout, stderr []byte, err error) {
	var stderrBuf bytes.Buffer
	cmd := exec.Command(bin, args...)
	cmd.Stderr = &stderrBuf
	stdout, err = cmd.Output()
	return stdout, stderrBuf.Bytes(), err
}

func readJSON(t *testing.T, data []byte) any {
	t.Helper()
	value, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return value
}
