package cli

import (
	"os"
	"testing"
)

// gitignoreBaselineLint is what `vat lint` printed for this workspace at
// 17b58d8~1, before the drift check compared the whole managed region. It is a
// literal, recorded from that commit, so the comparison cannot pass by running
// the changed code twice.
const gitignoreBaselineLint = "WARN  repo/checks-missing · payments  declares no canonical checks, so a changeset cannot verify it\n" +
	"      → add checks: to payments in vat.yaml\n\n" +
	"Result\n" +
	"WARN  lint                      0 errors, 1 warning across 43 rules\n"

func TestLintOutputForACleanManagedRegionIsUnchanged(t *testing.T) {
	h := adoptedFixture(t, "payments")
	f, err := os.OpenFile(h.path(".gitignore"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("\n# the user's own\nscratch/\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	code, output := h.run("lint", "--offline")
	if got := output; got != gitignoreBaselineLint {
		t.Fatalf("exit %d, output changed:\n%q", code, got)
	}
}
