package workspace

import "github.com/takealook97/vat/internal/changeset"

// Target is a working tree and the branch it lands on.
type Target struct {
	// Dir is the absolute path of the working tree.
	Dir string
	// Branch is the branch the tree ships from: its manifest override, or the
	// workspace default.
	Branch string
}

// LandingTarget maps a participant name onto its working tree and the branch
// work there lands on.
//
// `vat ship` judges landing against this branch and `vat clean` removes only
// what reached it. Two resolutions would let clean delete a branch ship still
// considers open, so both commands call this one.
func (w *Workspace) LandingTarget(name string) (Target, bool) {
	dir, ok := w.ParticipantDir(name)
	if !ok {
		return Target{}, false
	}
	if name == changeset.WorkspaceParticipant {
		return Target{Dir: dir, Branch: w.Manifest.Workspace.DefaultBranch}, true
	}
	repo, _ := w.Manifest.Find(name)
	return Target{Dir: dir, Branch: repo.Branch(w.Manifest.Workspace.DefaultBranch)}, true
}
