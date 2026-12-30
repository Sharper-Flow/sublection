package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
)

func TestRolesAppearsInHelp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"help"}, &stdout, &stderr)
	_, names, found := strings.Cut(stdout.String(), "\nCommands: ")
	if code != 0 || !found || !slices.Contains(strings.Split(strings.TrimSpace(names), ", "), "roles") {
		t.Fatalf("help exit %d, stdout %q, stderr %q; want roles listed", code, &stdout, &stderr)
	}
}

func TestRolesEmitsDeterministicJSON(t *testing.T) {
	output := func() []byte {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if code := run([]string{"roles"}, &stdout, &stderr); code != 0 || stderr.Len() != 0 {
			t.Fatalf("roles exit %d, stderr %q; want success and no stderr", code, &stderr)
		}
		return stdout.Bytes()
	}
	first := output()
	if !bytes.Equal(first, output()) {
		t.Fatal("roles returned different output on its second invocation")
	}

	var decoded struct {
		Version        string `json:"version"`
		AAIndexVersion string `json:"aa_index_version"`
		Roles          []struct {
			ID                 string `json:"id"`
			Description        string `json:"description"`
			Scheduling         string `json:"scheduling"`
			DefaultEvaluations []struct {
				ID            string `json:"evaluation_id"`
				Version       string `json:"evaluation_version"`
				Name          string `json:"evaluation_name"`
				Source        string `json:"source_url"`
				WeightPercent int    `json:"weight_percent"`
			} `json:"default_evaluations"`
		} `json:"roles"`
	}
	decoder := json.NewDecoder(bytes.NewReader(first))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&decoded); err != nil {
		t.Fatalf("decode roles: %v", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		t.Fatalf("roles emitted more than one JSON value or had trailing text: %v", err)
	}
	if decoded.Version == "" || decoded.AAIndexVersion == "" || len(decoded.Roles) != 14 {
		t.Fatalf("missing versions or incorrect role count: %+v", decoded)
	}
	for _, role := range decoded.Roles {
		if role.ID == "" || role.Description == "" || role.Scheduling == "" || len(role.DefaultEvaluations) == 0 {
			t.Errorf("incomplete JSON role: %+v", role)
		}
		for _, evaluation := range role.DefaultEvaluations {
			if evaluation.ID == "" || evaluation.Version == "" || evaluation.Name == "" ||
				evaluation.Source == "" || evaluation.WeightPercent <= 0 {
				t.Errorf("incomplete JSON evaluation for %s: %+v", role.ID, evaluation)
			}
		}
	}
}

func TestRolesRejectsArguments(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"roles", "extra"}, &stdout, &stderr)
	if code != 2 || stdout.Len() != 0 || stderr.String() != "Usage: sublector roles\n" {
		t.Fatalf("roles extra exit %d, stdout %q, stderr %q; want exit 2 and usage only on stderr", code, &stdout, &stderr)
	}
}

func TestRolesReportsWriteFailure(t *testing.T) {
	var stderr bytes.Buffer
	code := run([]string{"roles"}, brokenWriter{}, &stderr)
	if code != 1 || stderr.String() != "sublector: write failed\n" {
		t.Fatalf("roles exit %d, stderr %q; want exit 1 and the write error", code, &stderr)
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) {
	return 0, errors.New("write failed")
}
