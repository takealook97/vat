package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/takealook97/vat/internal/manifest"
)

func TestRepoListJSONEffectiveBranches(t *testing.T) {
	h := newFixture(t)
	h.mustRun("init", "--name", "acme")
	_, empty, _ := h.runSplit("repo", "list")
	if strings.TrimSpace(empty) != "[]" {
		t.Fatalf("empty = %q", empty)
	}
	h.mustRun("repo", "add", "first", "--origin", "https://example.invalid/first", "--no-clone")
	h.mustRun("repo", "add", "second", "--origin", "https://example.invalid/second", "--branch", "develop", "--no-clone")
	_, textBefore := h.run("repo", "list")
	_, output, stderr := h.runSplit("repo", "list")
	var old []manifest.Repo
	if err := json.Unmarshal([]byte(output), &old); err != nil || len(old) != 2 {
		t.Fatalf("old decoder: %v %s %s", err, output, stderr)
	}
	var rows []struct {
		Name      string `json:"name"`
		Default   string `json:"workspace_default_branch"`
		Effective string `json:"effective_branch"`
	}
	if err := json.Unmarshal([]byte(output), &rows); err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		want := row.Default
		if row.Name == "second" {
			want = "develop"
		}
		if row.Default == "" || row.Effective != want {
			t.Errorf("row = %+v, want effective %q", row, want)
		}
	}
	_, textAfter := h.run("repo", "list")
	if textBefore != textAfter {
		t.Fatal("text output changed")
	}
}
