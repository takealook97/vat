package lint_test

import (
	"testing"

	"github.com/takealook97/vat/internal/changeset"
)

func TestClosedUnlandedNamesNoParticipantsPlainly(t *testing.T) {
	for _, tc := range []struct {
		name         string
		participants []changeset.Participant
		want         string
	}{
		{"none", nil, "closed without landing evidence; the gate was waived, not met"},
		{"named", []changeset.Participant{{Name: "payments"}}, "closed without landing evidence for payments; the gate was waived, not met"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ws := fixture(t)
			set := changeset.Changeset{ID: "CS-0001", Status: changeset.StatusClosed, LandingWaived: true, Repositories: tc.participants}
			if err := changeset.Save(ws.Root, set); err != nil {
				t.Fatal(err)
			}
			got := rules(run(t, ws))["changeset/closed-unlanded"].Message
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
