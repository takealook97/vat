package clean

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/takealook97/vat/internal/dockerx"
	"github.com/takealook97/vat/internal/workspace"
)

// dockerPlan is what clean decided about the local engine.
type dockerPlan struct {
	items    []Item
	coverage []string
	actions  []dockerAction
	// roots are where an in-scope project's working directory may be.
	roots []string
}

type dockerAction struct {
	item     Item
	project  string
	resource dockerx.Resource
	// allowed are the container IDs that may use the resource: the project's
	// own, which go before it does.
	allowed map[string]bool
}

// removalOrder: containers release networks, images and volumes.
var removalOrder = map[string]int{
	dockerx.KindContainer: 0, dockerx.KindNetwork: 1, dockerx.KindImage: 2, dockerx.KindVolume: 3,
}

// judgeDocker places compose projects inside or outside the workspace and
// plans the removal of those wholly inside it.
func judgeDocker(ctx context.Context, ws *workspace.Workspace, client dockerx.Client, linked []string, opts Options) *dockerPlan {
	plan := &dockerPlan{}
	if client == nil {
		return plan
	}
	endpoint, err := client.Endpoint(ctx)
	if err != nil {
		plan.coverage = append(plan.coverage, dockerUnavailable(err))
		return plan
	}
	if !endpoint.Local {
		plan.coverage = append(plan.coverage, "docker: the engine is not local, so no container was inspected or removed")
		return plan
	}
	resources, err := client.Inventory(ctx)
	if err != nil {
		plan.coverage = append(plan.coverage, dockerUnavailable(err))
		return plan
	}
	plan.roots = append([]string{ws.Root}, linked...)
	projects := placeProjects(resources, plan.roots)
	names := make([]string, 0, len(projects))
	for name := range projects {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		placement := projects[name]
		switch {
		case placement.inside && placement.outside:
			plan.coverage = append(plan.coverage, fmt.Sprintf(
				"docker project %s: containers both inside and outside the workspace, so nothing of it was removed", name))
		case placement.inside:
			plan.judgeProject(name, resources, opts)
		}
	}
	plan.reportUnplaced(resources, projects)
	return plan
}

func dockerUnavailable(err error) string {
	if errors.Is(err, dockerx.ErrNotInstalled) {
		return "docker: not installed, so no container was inspected"
	}
	return "docker: the engine did not answer, so no container was inspected"
}

type placement struct {
	inside, outside bool
	containers      map[string]bool
}

// placeProjects groups containers by compose project and places each by its
// working directory label: never by name alone.
func placeProjects(resources []dockerx.Resource, roots []string) map[string]*placement {
	projects := map[string]*placement{}
	for _, r := range resources {
		if r.Kind != dockerx.KindContainer || r.Project == "" {
			continue
		}
		p := projects[r.Project]
		if p == nil {
			p = &placement{containers: map[string]bool{}}
			projects[r.Project] = p
		}
		p.containers[r.ID] = true
		if r.WorkingDir != "" && insideAny(r.WorkingDir, roots) {
			p.inside = true
		} else {
			p.outside = true
		}
	}
	return projects
}

func insideAny(dir string, roots []string) bool {
	for _, root := range roots {
		if within(dir, root) {
			return true
		}
	}
	return false
}

// judgeProject plans one project that sits wholly inside the workspace.
func (p *dockerPlan) judgeProject(name string, resources []dockerx.Resource, opts Options) {
	own := map[string]bool{}
	for _, r := range resources {
		if r.Kind == dockerx.KindContainer && r.Project == name {
			own[r.ID] = true
		}
	}
	for _, r := range resources {
		label := name + "/" + r.Name
		if unclaimedVolume(r, own) {
			p.items = append(p.items, Item{Kind: r.Kind, Name: label, State: StateRetained,
				Reason: "the project uses it, but vat cannot tell whose it is"})
			continue
		}
		if !belongs(r, name, own) {
			continue
		}
		if r.Kind != dockerx.KindContainer {
			if outside := usedOutside(r, own); outside {
				p.items = append(p.items, Item{Kind: r.Kind, Name: label, State: StateRetained,
					Reason: "a container outside the project uses it"})
				continue
			}
		}
		state, reason := StateRemovable, "belongs to a compose project inside the workspace"
		switch {
		case r.Kind == dockerx.KindContainer && r.Running:
			reason = "running; it is stopped first"
		case r.Kind == dockerx.KindVolume && !opts.Data:
			state, reason = StateHeld, "a volume holds data; --data removes it"
		}
		item := Item{Kind: r.Kind, Name: label, State: state, Reason: reason}
		p.items = append(p.items, item)
		if state == StateRemovable {
			p.actions = append(p.actions, dockerAction{item: item, project: name, resource: r, allowed: own})
		}
	}
	sort.SliceStable(p.actions, func(a, b int) bool {
		return removalOrder[p.actions[a].resource.Kind] < removalOrder[p.actions[b].resource.Kind]
	})
}

// belongs reports whether a resource is the project's: its label says so, or
// it is a volume the engine labelled anonymous that only the project's
// containers use.
func belongs(r dockerx.Resource, project string, own map[string]bool) bool {
	if r.Project == project {
		return true
	}
	return projectOnlyVolume(r, own) && r.Anonymous
}

// unclaimedVolume is a volume only the project uses that carries neither the
// project's label nor the engine's anonymous one. A named volume created
// outside compose looks exactly like that, and may hold data nobody else has.
func unclaimedVolume(r dockerx.Resource, own map[string]bool) bool {
	return projectOnlyVolume(r, own) && !r.Anonymous
}

func projectOnlyVolume(r dockerx.Resource, own map[string]bool) bool {
	return r.Kind == dockerx.KindVolume && r.Project == "" && len(r.UsedBy) > 0 && !usedOutside(r, own)
}

func usedOutside(r dockerx.Resource, own map[string]bool) bool {
	for _, id := range r.UsedBy {
		if !own[id] {
			return true
		}
	}
	return false
}

// reportUnplaced names projects that have resources but no container to place
// them: nothing proves where they came from, so none of it is removed.
func (p *dockerPlan) reportUnplaced(resources []dockerx.Resource, projects map[string]*placement) {
	counts := map[string]int{}
	for _, r := range resources {
		if r.Kind != dockerx.KindContainer && r.Project != "" && projects[r.Project] == nil {
			counts[r.Project]++
		}
	}
	names := make([]string, 0, len(counts))
	for name := range counts {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		p.coverage = append(p.coverage, fmt.Sprintf(
			"docker project %s: %d resources and no container to place them, so nothing of it was removed", name, counts[name]))
	}
}

// apply stops and removes each planned resource by ID, reading the inventory
// again before each one. One reading for the whole batch would judge the last
// volume on what the engine held before the first container stopped, and a
// volume recreated under the same name in that time would be removed.
func (p *dockerPlan) apply(ctx context.Context, client dockerx.Client, _ Options) []Item {
	if len(p.actions) == 0 {
		return nil
	}
	// What the plan kept stays reported: after the containers go, a held
	// volume has no container left to place it, and would otherwise vanish
	// from the report while it still holds data.
	out := make([]Item, 0, len(p.items))
	for _, item := range p.items {
		if item.State != StateRemovable {
			out = append(out, item)
		}
	}
	// removed are the containers this run removed, by ID. stopped are
	// projects one of whose containers was blocked: what is left of them can
	// no longer be told apart from a project that moved, so it stays.
	removed := map[string]bool{}
	stopped := map[string]bool{}
	planned := plannedContainers(p.actions)
	for _, action := range p.actions {
		if stopped[action.project] {
			out = append(out, withState(action.item, StateBlocked,
				"its project could not be removed completely, so it was not removed"))
			continue
		}
		emptied := allRemoved(planned[action.project], removed)
		r, blocked := p.recheck(ctx, client, action, emptied, removed)
		if blocked != nil {
			if action.resource.Kind == dockerx.KindContainer && blocked.State == StateBlocked {
				stopped[action.project] = true
			}
			out = append(out, *blocked)
			continue
		}
		if r.Kind == dockerx.KindContainer && r.Running {
			if err := client.Stop(ctx, r.ID); err != nil {
				out = append(out, withState(action.item, StateFailed, "could not stop it"))
				continue
			}
		}
		if err := client.Remove(ctx, r.Kind, r.ID); err != nil {
			out = append(out, withState(action.item, StateFailed, "docker refused the removal"))
			continue
		}
		if r.Kind == dockerx.KindContainer {
			removed[r.ID] = true
		}
		out = append(out, withState(action.item, StateRemoved, action.item.Reason))
	}
	return out
}

// recheck reads the inventory and judges one planned resource on it. It
// returns the item to report instead of removing, or nil when removal may go
// ahead.
func (p *dockerPlan) recheck(ctx context.Context, client dockerx.Client, action dockerAction, emptied bool, removed map[string]bool) (dockerx.Resource, *Item) {
	block := func(state, reason string) (dockerx.Resource, *Item) {
		item := withState(action.item, state, reason)
		return dockerx.Resource{}, &item
	}
	resources, err := client.Inventory(ctx)
	if err != nil {
		return block(StateBlocked, "docker did not answer before removal")
	}
	// Placed again from what the engine holds now: a container of the same
	// project can have appeared outside the workspace since the plan.
	placed := placeProjects(resources, p.roots)[action.project]
	if (placed == nil && !emptied) || (placed != nil && (!placed.inside || placed.outside)) {
		return block(StateBlocked,
			"its project is no longer wholly inside the workspace, so nothing more of it was removed")
	}
	var r dockerx.Resource
	found := false
	for _, candidate := range resources {
		if candidate.Kind == action.resource.Kind && candidate.ID == action.resource.ID {
			r, found = candidate, true
			break
		}
	}
	if !found {
		return block(StateRetained, "it was already gone")
	}
	if placedThroughUsers(action.resource) {
		return r, recheckUserPlaced(r, action, removed, block)
	}
	// The key can now name another resource: a volume is keyed by its name,
	// and one recreated under it says nothing of the one judged.
	if !belongs(r, action.project, action.allowed) {
		return block(StateBlocked, "it changed since it was inspected, so it was not removed")
	}
	if r.Kind != dockerx.KindContainer && usedOutside(r, action.allowed) {
		return block(StateBlocked, "a container outside the project began using it")
	}
	return r, nil
}

// plannedContainers lists, per project, the containers the plan removes.
func plannedContainers(actions []dockerAction) map[string][]string {
	planned := map[string][]string{}
	for _, action := range actions {
		if action.resource.Kind == dockerx.KindContainer {
			planned[action.project] = append(planned[action.project], action.resource.ID)
		}
	}
	return planned
}

// allRemoved reports whether this run removed every planned container of a
// project, and there was at least one. Only then does the run explain why the
// project has no container left: one removal says nothing of the others.
func allRemoved(planned []string, removed map[string]bool) bool {
	for _, id := range planned {
		if !removed[id] {
			return false
		}
	}
	return len(planned) > 0
}

// placedThroughUsers is a volume the plan gave the project only because the
// project's containers were its users: it carries no project label.
func placedThroughUsers(r dockerx.Resource) bool {
	return r.Kind == dockerx.KindVolume && r.Project == ""
}

// recheckUserPlaced judges such a volume on the fresh inventory. With its
// users removed by this run it has no user left, and that is what the run
// expects; any user it has now, or a planned user the run did not remove,
// means its placement no longer holds.
func recheckUserPlaced(r dockerx.Resource, action dockerAction, removed map[string]bool,
	block func(state, reason string) (dockerx.Resource, *Item)) *Item {
	changed := func() *Item {
		_, item := block(StateBlocked, "it changed since it was inspected, so it was not removed")
		return item
	}
	if r.Project != "" || !r.Anonymous || len(r.UsedBy) > 0 {
		return changed()
	}
	for _, user := range action.resource.UsedBy {
		if !removed[user] {
			return changed()
		}
	}
	return nil
}
