package hooks

import (
	"github.com/takealook97/vat/internal/gitx"
	"github.com/takealook97/vat/internal/workspace"
)

// ForWorkspace names the root and every cloned active repository, so the CLI
// and doctor look at the same set.
func ForWorkspace(ws *workspace.Workspace) Options {
	active := ws.Manifest.Active()
	repositories := make([]Repository, 0, len(active))
	for _, repo := range active {
		dir := ws.RepoPath(repo)
		if gitx.IsRepository(dir) {
			repositories = append(repositories, Repository{Name: repo.Name, Dir: dir})
		}
	}
	return Options{Root: ws.Root, Repositories: repositories}
}
