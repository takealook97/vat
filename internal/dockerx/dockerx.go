// Package dockerx is what vat needs from docker, and nothing more: which engine
// the command line talks to, an inventory of the resources compose projects
// leave behind, and a stop and a remove by exact ID.
//
// It sits behind the Client interface for two reasons. A workspace that never
// runs docker pays nothing: no call is made until a command asks. And no test
// ever starts, stops or removes a real container: tests hand vat a fake.
//
// It decodes only the fields Resource carries. Environment values, full label
// sets and mount contents are never read into anything that is printed or
// logged, because they routinely hold credentials.
package dockerx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"os/exec"
	"sort"
	"strings"

	"github.com/takealook97/vat/internal/gitx"
)

// The two compose labels that place a resource, and the one the engine puts
// on a volume it created for an unnamed mount.
const (
	projectLabel    = "com.docker.compose.project"
	workingDirLabel = "com.docker.compose.project.working_dir"
	anonymousLabel  = "com.docker.volume.anonymous"
)

// Resource kinds.
const (
	KindContainer = "container"
	KindNetwork   = "network"
	KindVolume    = "volume"
	KindImage     = "image"
)

// Listing flags shared by the four inventories.
const (
	flagQuiet   = "--quiet"
	flagNoTrunc = "--no-trunc"
	flagAll     = "--all"
)

// ErrNotInstalled means there is no docker executable to ask.
var ErrNotInstalled = errors.New("docker is not installed")

// errNoEndpoint means a command was asked for before Endpoint chose the engine.
var errNoEndpoint = errors.New("docker endpoint not resolved; call Endpoint first")

// ErrUnreachable means docker ran but could not answer: the daemon is down,
// the socket is refused, or the context is broken.
var ErrUnreachable = errors.New("docker engine did not answer")

// Endpoint is the engine the docker command line would talk to.
type Endpoint struct {
	Host string
	// Local is true only for a unix socket, a named pipe, or a TCP host that is
	// a loopback address.
	Local bool
}

// Resource is one container, network, volume or image.
type Resource struct {
	Kind       string // container | network | volume | image
	ID, Name   string
	Project    string // com.docker.compose.project
	WorkingDir string // com.docker.compose.project.working_dir; containers only
	Running    bool
	// Anonymous is true for a volume the engine labelled as created for an
	// unnamed mount. An unlabelled volume is not assumed to be anonymous.
	Anonymous bool
	Volumes   []string // containers: names of mounted volumes, anonymous ones included
	UsedBy    []string // IDs of containers using a network, volume or image
}

// Client is the narrow surface vat uses.
type Client interface {
	Endpoint(ctx context.Context) (Endpoint, error)
	Inventory(ctx context.Context) ([]Resource, error)
	Stop(ctx context.Context, id string) error
	Remove(ctx context.Context, kind, id string) error
}

// New returns a Client that shells out to `docker`.
func New() Client { return &cli{bin: "docker"} }

// cli remembers the engine Endpoint chose and names it on every later
// command, so the engine that was classified is the one acted on.
type cli struct {
	bin  string
	host string
	// decided holds the first answer of Endpoint, error included, which every
	// later call returns: one invocation acts on one engine.
	decided *decision
}

type decision struct {
	endpoint Endpoint
	err      error
}

// selectors are the variables through which the docker command line picks an
// engine. No child sees them: the engine is passed as --host instead.
var selectors = map[string]bool{"DOCKER_HOST": true, "DOCKER_CONTEXT": true}

func childEnv() []string {
	env := gitx.ChildEnv(os.Environ())
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if name, _, _ := strings.Cut(kv, "="); !selectors[name] {
			out = append(out, kv)
		}
	}
	return out
}

// run executes docker against the chosen engine and returns stdout.
func (c *cli) run(ctx context.Context, args ...string) ([]byte, error) {
	if c.host == "" {
		return nil, errNoEndpoint
	}
	return c.exec(ctx, append([]string{"--host", c.host}, args...)...)
}

// exec executes docker as given. A missing binary and a failing command are
// different errors, so a caller can say which one happened.
func (c *cli) exec(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, c.bin, args...)
	cmd.Env = childEnv()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			return nil, ErrNotInstalled
		}
		detail := strings.TrimSpace(stderr.String())
		if len(detail) > 200 {
			detail = detail[:200]
		}
		return nil, fmt.Errorf("%w: docker %s: %s", ErrUnreachable, verb(args), gitx.Redact(detail))
	}
	return stdout.Bytes(), nil
}

// verb names a command for an error without the --host value.
func verb(args []string) string {
	if len(args) > 2 && args[0] == "--host" {
		return args[2]
	}
	return args[0]
}

// Endpoint decides the engine once, the way the docker command line does:
// DOCKER_CONTEXT when set, else DOCKER_HOST, else the current context. Every
// later command of this client goes to that engine and no other, and a later
// call returns the same answer without reading the environment or the context
// again, so a context switched during a run cannot change the engine.
//
// `docker --help` documents that a context overrides DOCKER_HOST. Reading
// DOCKER_HOST first would classify one engine while the child, inheriting
// DOCKER_CONTEXT, acted on another.
func (c *cli) Endpoint(ctx context.Context) (Endpoint, error) {
	if c.decided == nil {
		endpoint, err := c.resolve(ctx)
		c.decided = &decision{endpoint: endpoint, err: err}
	}
	return c.decided.endpoint, c.decided.err
}

// resolve reads the selectors and, when they say so, the context.
func (c *cli) resolve(ctx context.Context) (Endpoint, error) {
	host := os.Getenv("DOCKER_HOST")
	name := os.Getenv("DOCKER_CONTEXT")
	if name != "" || host == "" {
		args := []string{"context", "inspect", "--format", "{{json .Endpoints.docker.Host}}"}
		if name != "" {
			args = append(args, "--", name)
		}
		out, err := c.exec(ctx, args...)
		if err != nil {
			return Endpoint{}, err
		}
		if err := json.Unmarshal(bytes.TrimSpace(out), &host); err != nil {
			return Endpoint{}, fmt.Errorf("decode docker context: %w", err)
		}
	}
	c.host = host
	return Endpoint{Host: host, Local: IsLocalHost(host)}, nil
}

// IsLocalHost classifies a docker host address. Anything it cannot parse is
// not local: cleaning the wrong engine is worse than cleaning none.
func IsLocalHost(host string) bool {
	parsed, err := url.Parse(host)
	if err != nil {
		return false
	}
	switch parsed.Scheme {
	case "unix", "npipe":
		return true
	case "tcp", "http", "https":
		name := parsed.Hostname()
		if name == "localhost" {
			return true
		}
		ip := net.ParseIP(name)
		return ip != nil && ip.IsLoopback()
	}
	return false
}

// Stop stops one container by ID. No timeout override, no kill.
func (c *cli) Stop(ctx context.Context, id string) error {
	_, err := c.run(ctx, "container", "stop", "--", id)
	return err
}

// Remove removes one resource by ID, never with a force or volume flag.
func (c *cli) Remove(ctx context.Context, kind, id string) error {
	switch kind {
	case KindContainer, KindNetwork, KindVolume, KindImage:
		_, err := c.run(ctx, kind, "rm", "--", id)
		return err
	}
	return fmt.Errorf("unknown docker resource kind %q", kind)
}

// Inventory lists containers in every state, then networks, volumes and
// images, linking each to the containers that use it.
func (c *cli) Inventory(ctx context.Context) ([]Resource, error) {
	containers, err := c.containers(ctx)
	if err != nil {
		return nil, err
	}
	networks, err := c.networks(ctx, containers)
	if err != nil {
		return nil, err
	}
	volumes, err := c.volumes(ctx, containers)
	if err != nil {
		return nil, err
	}
	images, err := c.images(ctx, containers)
	if err != nil {
		return nil, err
	}
	all := make([]Resource, 0, len(containers)+len(networks)+len(volumes)+len(images))
	for _, ct := range containers {
		all = append(all, ct.Resource)
	}
	all = append(all, networks...)
	all = append(all, volumes...)
	return append(all, images...), nil
}

// container carries what the other kinds are linked through.
type container struct {
	Resource
	image    string
	networks []string
}

// inspect lists IDs with one command and decodes `<kind> inspect` of them into
// out. An empty list makes no second call.
func (c *cli) inspect(ctx context.Context, kind string, list []string, out any) error {
	raw, err := c.run(ctx, list...)
	if err != nil {
		return err
	}
	ids := strings.Fields(string(raw))
	if len(ids) == 0 {
		return nil
	}
	args := append([]string{kind, "inspect", "--"}, uniq(ids)...)
	data, err := c.run(ctx, args...)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("decode docker %s inspect: %w", kind, err)
	}
	return nil
}

func (c *cli) containers(ctx context.Context) ([]container, error) {
	var raw []struct {
		ID     string `json:"Id"`
		Name   string `json:"Name"`
		Image  string `json:"Image"`
		Config struct {
			Labels map[string]string `json:"Labels"`
		} `json:"Config"`
		State struct {
			Running bool `json:"Running"`
		} `json:"State"`
		Mounts []struct {
			Type string `json:"Type"`
			Name string `json:"Name"`
		} `json:"Mounts"`
		NetworkSettings struct {
			Networks map[string]struct {
				NetworkID string `json:"NetworkID"`
			} `json:"Networks"`
		} `json:"NetworkSettings"`
	}
	if err := c.inspect(ctx, KindContainer, []string{KindContainer, "ls", flagAll, flagQuiet, flagNoTrunc}, &raw); err != nil {
		return nil, err
	}
	out := make([]container, 0, len(raw))
	for _, r := range raw {
		ct := container{
			Resource: Resource{
				Kind: KindContainer, ID: r.ID, Name: strings.TrimPrefix(r.Name, "/"),
				Project:    r.Config.Labels[projectLabel],
				WorkingDir: r.Config.Labels[workingDirLabel],
				Running:    r.State.Running,
			},
			image: r.Image,
		}
		for _, m := range r.Mounts {
			if m.Type == "volume" && m.Name != "" {
				ct.Volumes = append(ct.Volumes, m.Name)
			}
		}
		for _, n := range r.NetworkSettings.Networks {
			if n.NetworkID != "" {
				ct.networks = append(ct.networks, n.NetworkID)
			}
		}
		out = append(out, ct)
	}
	return out, nil
}

func (c *cli) networks(ctx context.Context, containers []container) ([]Resource, error) {
	var raw []struct {
		ID         string                     `json:"Id"`
		Name       string                     `json:"Name"`
		Labels     map[string]string          `json:"Labels"`
		Containers map[string]json.RawMessage `json:"Containers"`
	}
	if err := c.inspect(ctx, KindNetwork, []string{KindNetwork, "ls", flagQuiet, flagNoTrunc}, &raw); err != nil {
		return nil, err
	}
	out := make([]Resource, 0, len(raw))
	for _, r := range raw {
		users := make([]string, 0, len(r.Containers))
		for id := range r.Containers {
			users = append(users, id)
		}
		for _, ct := range containers {
			if contains(ct.networks, r.ID) {
				users = append(users, ct.ID)
			}
		}
		out = append(out, Resource{Kind: KindNetwork, ID: r.ID, Name: r.Name, Project: r.Labels[projectLabel], UsedBy: uniq(users)})
	}
	return out, nil
}

func (c *cli) volumes(ctx context.Context, containers []container) ([]Resource, error) {
	var raw []struct {
		Name   string            `json:"Name"`
		Labels map[string]string `json:"Labels"`
	}
	if err := c.inspect(ctx, KindVolume, []string{KindVolume, "ls", flagQuiet}, &raw); err != nil {
		return nil, err
	}
	out := make([]Resource, 0, len(raw))
	for _, r := range raw {
		var users []string
		for _, ct := range containers {
			if contains(ct.Volumes, r.Name) {
				users = append(users, ct.ID)
			}
		}
		_, anonymous := r.Labels[anonymousLabel]
		out = append(out, Resource{
			Kind: KindVolume, ID: r.Name, Name: r.Name, Project: r.Labels[projectLabel],
			Anonymous: anonymous, UsedBy: users,
		})
	}
	return out, nil
}

func (c *cli) images(ctx context.Context, containers []container) ([]Resource, error) {
	var raw []struct {
		ID       string   `json:"Id"`
		RepoTags []string `json:"RepoTags"`
		Config   struct {
			Labels map[string]string `json:"Labels"`
		} `json:"Config"`
	}
	if err := c.inspect(ctx, KindImage, []string{KindImage, "ls", flagAll, flagQuiet, flagNoTrunc}, &raw); err != nil {
		return nil, err
	}
	out := make([]Resource, 0, len(raw))
	for _, r := range raw {
		name := r.ID
		if len(r.RepoTags) > 0 {
			name = r.RepoTags[0]
		}
		var users []string
		for _, ct := range containers {
			if ct.image == r.ID {
				users = append(users, ct.ID)
			}
		}
		out = append(out, Resource{Kind: KindImage, ID: r.ID, Name: name, Project: r.Config.Labels[projectLabel], UsedBy: users})
	}
	return out, nil
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

// uniq returns the sorted distinct values of list, never nil.
func uniq(list []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(list))
	for _, item := range list {
		if !seen[item] {
			seen[item] = true
			out = append(out, item)
		}
	}
	sort.Strings(out)
	return out
}
