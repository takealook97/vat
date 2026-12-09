package lint_test

import (
	"os"
	"strings"
	"testing"

	"github.com/takealook97/vat/internal/lint"
	"github.com/takealook97/vat/internal/workspace"
)

func TestManagedGitignoreDetectsStaleEntries(t *testing.T) {
	ws := fixture(t)
	render := workspace.RenderGitignoreRegion(ws.Manifest)
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(ws.GitignorePath(), []byte(s), 0644); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want bool) {
		t.Helper()
		_, got := rules(run(t, ws))["workspace/gitignore-drift"]
		if got != want {
			t.Fatalf("drift = %v, want %v", got, want)
		}
	}
	write(render + "\nold/\n")
	check(false)
	write(strings.Replace(render, ".vat/\n", ".vat/\nold/\n", 1) + "\n")
	check(true)
	if _, err := lint.Fix(ws, reference); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(ws.GitignorePath())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "old/") {
		t.Fatalf("stale entry remains: %s", data)
	}
	check(false)
}
