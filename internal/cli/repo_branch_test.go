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
	// Recorded from 1199d5e~1, before the JSON rows gained their two fields.
	// Literals, so the comparison cannot pass by running the changed code twice.
	const wantText = "NAME    ROLE     GROUP  BRANCH   STATE    ORIGIN\n" +
		"first   product         main     missing  https://example.invalid/first\n" +
		"second  product         develop  missing  https://example.invalid/second\n"
	const wantTSV = "first\tproduct\t\tmain\tmissing\thttps://example.invalid/first\n" +
		"second\tproduct\t\tdevelop\tmissing\thttps://example.invalid/second\n"
	if _, text := h.run("repo", "list"); text != wantText {
		t.Fatalf("text output changed:\n%q", text)
	}
	if _, tsv := h.run("repo", "list", "--format", "tsv"); tsv != wantTSV {
		t.Fatalf("tsv output changed:\n%q", tsv)
	}
}

func TestRepoListNamesTheEffectiveDefaultWhenTheManifestOmitsIt(t *testing.T) {
	h := newFixture(t)
	h.mustRun("init", "--name", "acme")
	h.mustRun("repo", "add", "first", "--origin", "https://example.invalid/first", "--no-clone")
	path := h.path("vat.yaml")
	text := readFile(t, path)
	stripped := strings.Replace(text, "    default_branch: main\n", "", 1)
	if stripped == text {
		t.Fatalf("fixture manifest has no workspace default_branch line:\n%s", text)
	}
	writeFile(t, path, stripped)
	_, output, stderr := h.runSplit("repo", "list")
	var rows []struct {
		Default   string `json:"workspace_default_branch"`
		Effective string `json:"effective_branch"`
	}
	if err := json.Unmarshal([]byte(output), &rows); err != nil || len(rows) != 1 {
		t.Fatalf("%v %s %s", err, output, stderr)
	}
	if rows[0].Default != "main" || rows[0].Effective != "main" {
		t.Fatalf("row = %+v, want the effective default main in both", rows[0])
	}
}
