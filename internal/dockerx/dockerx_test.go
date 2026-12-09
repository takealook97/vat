package dockerx_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/takealook97/vat/internal/dockerx"
)

// The test binary doubles as a fake docker: re-executed with DOCKERX_FAKE set,
// it replays canned output keyed by its arguments and records each call. That
// works on every platform, where a shell script would not.
func TestMain(m *testing.M) {
	if os.Getenv("DOCKERX_FAKE") == "1" {
		os.Exit(fakeDocker())
	}
	os.Exit(m.Run())
}

type reply struct {
	Out  string `json:"out"`
	Code int    `json:"code"`
}

func fakeDocker() int {
	args := strings.Join(os.Args[1:], " ")
	for _, name := range []string{"DOCKER_HOST", "DOCKER_CONTEXT"} {
		if _, ok := os.LookupEnv(name); ok {
			args += " [inherited " + name + "]"
		}
	}
	logFile, err := os.OpenFile(os.Getenv("DOCKERX_LOG"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err == nil {
		_, _ = fmt.Fprintln(logFile, args)
		_ = logFile.Close()
	}
	data, err := os.ReadFile(os.Getenv("DOCKERX_SCRIPT"))
	if err != nil {
		return 3
	}
	var script map[string]reply
	if err := json.Unmarshal(data, &script); err != nil {
		return 3
	}
	r, ok := script[args]
	if !ok {
		_, _ = fmt.Fprintln(os.Stderr, "Cannot connect to the Docker daemon")
		return 1
	}
	_, _ = fmt.Fprint(os.Stdout, r.Out)
	return r.Code
}

// fake installs a script and returns a client and a reader of the calls made.
func fake(t *testing.T, script map[string]reply) (dockerx.Client, func() []string) {
	t.Helper()
	dir := t.TempDir()
	data, err := json.Marshal(script)
	if err != nil {
		t.Fatal(err)
	}
	scriptPath := filepath.Join(dir, "script.json")
	if err := os.WriteFile(scriptPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(dir, "calls.log")
	t.Setenv("DOCKERX_FAKE", "1")
	t.Setenv("DOCKERX_SCRIPT", scriptPath)
	t.Setenv("DOCKERX_LOG", logPath)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return dockerx.NewWithBinary(exe), func() []string {
		data, _ := os.ReadFile(logPath)
		return strings.Split(strings.TrimSpace(string(data)), "\n")
	}
}

// localHost is the engine resolvedFake selects through DOCKER_HOST.
const localHost = "unix:///run/docker.sock"

// resolvedFake is fake with the engine already chosen, as clean always does
// before anything else; every scripted command carries --host.
func resolvedFake(t *testing.T, script map[string]reply) (dockerx.Client, func() []string) {
	t.Helper()
	hosted := make(map[string]reply, len(script))
	for args, r := range script {
		hosted["--host "+localHost+" "+args] = r
	}
	client, calls := fake(t, hosted)
	t.Setenv("DOCKER_CONTEXT", "")
	t.Setenv("DOCKER_HOST", localHost)
	if _, err := client.Endpoint(context.Background()); err != nil {
		t.Fatal(err)
	}
	return client, func() []string {
		out := []string{}
		for _, call := range calls() {
			if call != "" {
				out = append(out, strings.TrimPrefix(call, "--host "+localHost+" "))
			}
		}
		return out
	}
}

func TestIsLocalHostClassifiesEndpoints(t *testing.T) {
	cases := map[string]bool{
		"unix:///var/run/docker.sock":      true,
		"npipe:////./pipe/docker_engine":   true,
		"tcp://127.0.0.1:2375":             true,
		"tcp://localhost:2375":             true,
		"tcp://[::1]:2376":                 true,
		"tcp://192.0.2.10:2376":            false,
		"tcp://build.example.invalid:2376": false,
		"ssh://user@build.example.invalid": false,
		"":                                 false,
		"::not a url":                      false,
	}
	for host, want := range cases {
		if got := dockerx.IsLocalHost(host); got != want {
			t.Errorf("IsLocalHost(%q) = %v, want %v", host, got, want)
		}
	}
}

func TestEndpointPrefersDockerHostThenTheContext(t *testing.T) {
	ctx := context.Background()
	client, calls := fake(t, map[string]reply{
		"context inspect --format {{json .Endpoints.docker.Host}}": {Out: `"unix:///run/docker.sock"` + "\n"},
	})
	t.Setenv("DOCKER_CONTEXT", "")
	t.Setenv("DOCKER_HOST", "")
	ep, err := client.Endpoint(ctx)
	if err != nil || !ep.Local || ep.Host != "unix:///run/docker.sock" {
		t.Fatalf("context endpoint = %+v, %v", ep, err)
	}
	if n := len(calls()); n != 1 {
		t.Errorf("the context was asked %d times", n)
	}
	// A client decides once, so DOCKER_HOST is read by a new one.
	other, otherCalls := fake(t, map[string]reply{})
	t.Setenv("DOCKER_HOST", "tcp://192.0.2.1:2376")
	ep, err = other.Endpoint(ctx)
	if err != nil || ep.Local {
		t.Fatalf("DOCKER_HOST endpoint = %+v, %v", ep, err)
	}
	if got := strings.Join(otherCalls(), ""); got != "" {
		t.Errorf("DOCKER_HOST still asked the context: %q", got)
	}
}

// The engine is decided once per client, and the command builds one client
// per invocation: a context switch in the middle of a run cannot send the
// inspection after the removals to another engine.
func TestTheEndpointIsDecidedOncePerClient(t *testing.T) {
	ctx := context.Background()
	const first, second = "unix:///run/fixture-first.sock", "unix:///run/fixture-second.sock"
	client, calls := fake(t, map[string]reply{
		"context inspect --format {{json .Endpoints.docker.Host}} -- first":  {Out: `"` + first + `"`},
		"context inspect --format {{json .Endpoints.docker.Host}} -- second": {Out: `"` + second + `"`},
		"--host " + first + " container ls --all --quiet --no-trunc":         {},
		"--host " + first + " network ls --quiet --no-trunc":                 {},
		"--host " + first + " volume ls --quiet":                             {},
		"--host " + first + " image ls --all --quiet --no-trunc":             {},
	})
	t.Setenv("DOCKER_HOST", "")
	t.Setenv("DOCKER_CONTEXT", "first")
	if _, err := client.Endpoint(ctx); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOCKER_CONTEXT", "second")

	ep, err := client.Endpoint(ctx)
	if err != nil || ep.Host != first {
		t.Fatalf("second Endpoint = %+v, %v; want %s", ep, err, first)
	}
	if _, err := client.Inventory(ctx); err != nil {
		t.Fatalf("Inventory after the switch: %v", err)
	}

	inspections := 0
	for _, call := range calls() {
		if strings.HasPrefix(call, "context inspect") {
			inspections++
		}
		if strings.Contains(call, second) {
			t.Errorf("a command went to the second engine: %q", call)
		}
	}
	if inspections != 1 {
		t.Errorf("the context was inspected %d times: %v", inspections, calls())
	}
}

func TestEndpointRejectsMalformedContextOutput(t *testing.T) {
	client, _ := fake(t, map[string]reply{
		"context inspect --format {{json .Endpoints.docker.Host}}": {Out: "not json"},
	})
	t.Setenv("DOCKER_CONTEXT", "")
	t.Setenv("DOCKER_HOST", "")
	if _, err := client.Endpoint(context.Background()); err == nil {
		t.Fatal("malformed context accepted")
	}
}

const (
	cWeb = "c-web"
	cDB  = "c-db"
)

func inventoryScript() map[string]reply {
	return map[string]reply{
		"container ls --all --quiet --no-trunc": {Out: cWeb + "\n" + cDB + "\n"},
		"container inspect -- c-db c-web": {Out: `[
 {"Id":"c-web","Name":"/demo-web-1","Image":"sha256:img1",
  "Config":{"Labels":{"com.docker.compose.project":"demo","com.docker.compose.project.working_dir":"/work/demo","secret.label":"x"},"Env":["TOKEN=never-read"]},
  "State":{"Running":true},
  "Mounts":[{"Type":"bind","Source":"/work/demo"},{"Type":"volume","Name":"demo_data"}],
  "NetworkSettings":{"Networks":{"demo_default":{"NetworkID":"n-demo"}}}},
 {"Id":"c-db","Name":"/demo-db-1","Image":"sha256:img2",
  "Config":{"Labels":{"com.docker.compose.project":"demo","com.docker.compose.project.working_dir":"/work/demo"}},
  "State":{"Running":false},
  "Mounts":[{"Type":"volume","Name":"anon123"}],
  "NetworkSettings":{"Networks":{"demo_default":{"NetworkID":"n-demo"}}}}]`},
		"network ls --quiet --no-trunc":            {Out: "n-demo\n"},
		"network inspect -- n-demo":                {Out: `[{"Id":"n-demo","Name":"demo_default","Labels":{"com.docker.compose.project":"demo"},"Containers":{"c-web":{}}}]`},
		"volume ls --quiet":                        {Out: "demo_data\nanon123\n"},
		"volume inspect -- anon123 demo_data":      {Out: `[{"Name":"anon123","Labels":{"com.docker.volume.anonymous":""}},{"Name":"demo_data","Labels":{"com.docker.compose.project":"demo"}}]`},
		"image ls --all --quiet --no-trunc":        {Out: "sha256:img1\nsha256:img2\nsha256:img1\n"},
		"image inspect -- sha256:img1 sha256:img2": {Out: `[{"Id":"sha256:img1","RepoTags":["demo-web:latest"],"Config":{"Labels":{"com.docker.compose.project":"demo"}}},{"Id":"sha256:img2","RepoTags":[],"Config":{"Labels":null}}]`},
	}
}

func TestInventoryLinksEveryKind(t *testing.T) {
	client, _ := resolvedFake(t, inventoryScript())
	resources, err := client.Inventory(context.Background())
	if err != nil {
		t.Fatalf("Inventory: %v", err)
	}
	byID := map[string]dockerx.Resource{}
	for _, r := range resources {
		byID[r.Kind+":"+r.ID] = r
	}
	if len(byID) != 7 {
		t.Fatalf("got %d resources: %+v", len(byID), resources)
	}
	web := byID["container:c-web"]
	if web.Name != "demo-web-1" || web.Project != "demo" || web.WorkingDir != "/work/demo" || !web.Running ||
		len(web.Volumes) != 1 || web.Volumes[0] != "demo_data" {
		t.Errorf("web = %+v", web)
	}
	if got := byID["network:n-demo"].UsedBy; len(got) != 2 {
		t.Errorf("network used by %v", got)
	}
	if got := byID["volume:anon123"]; got.Project != "" || !got.Anonymous || len(got.UsedBy) != 1 || got.UsedBy[0] != cDB {
		t.Errorf("anonymous volume = %+v", got)
	}
	if byID["volume:demo_data"].Anonymous {
		t.Error("a labelled named volume reads as anonymous")
	}
	if got := byID["image:sha256:img1"]; got.Name != "demo-web:latest" || got.Project != "demo" || got.UsedBy[0] != cWeb {
		t.Errorf("image = %+v", got)
	}
	if got := byID["image:sha256:img2"]; got.Name != "sha256:img2" {
		t.Errorf("untagged image = %+v", got)
	}
}

func TestInventoryOfAnEmptyEngineMakesNoInspectCall(t *testing.T) {
	client, calls := resolvedFake(t, map[string]reply{
		"container ls --all --quiet --no-trunc": {},
		"network ls --quiet --no-trunc":         {},
		"volume ls --quiet":                     {},
		"image ls --all --quiet --no-trunc":     {},
	})
	resources, err := client.Inventory(context.Background())
	if err != nil || len(resources) != 0 {
		t.Fatalf("Inventory = %v, %v", resources, err)
	}
	for _, call := range calls() {
		if strings.Contains(call, "inspect") {
			t.Errorf("unexpected call %q", call)
		}
	}
}

func TestInventoryRejectsMalformedJSONAtEveryKind(t *testing.T) {
	for _, key := range []string{
		"container inspect -- c-db c-web", "network inspect -- n-demo",
		"volume inspect -- anon123 demo_data", "image inspect -- sha256:img1 sha256:img2",
	} {
		script := inventoryScript()
		script[key] = reply{Out: "{not json"}
		client, _ := resolvedFake(t, script)
		_, err := client.Inventory(context.Background())
		if err == nil || errors.Is(err, dockerx.ErrUnreachable) {
			t.Errorf("%s: malformed JSON gave %v", key, err)
		}
	}
}

func TestMissingBinaryAndUnreachableDaemonAreDistinct(t *testing.T) {
	ctx := context.Background()
	missing := dockerx.NewWithBinary(filepath.Join(t.TempDir(), "no-such-docker"))
	if _, err := missing.Inventory(ctx); err == nil {
		t.Error("an inventory ran before an engine was chosen")
	}
	t.Setenv("DOCKER_CONTEXT", "")
	t.Setenv("DOCKER_HOST", "")
	if _, err := missing.Endpoint(ctx); !errors.Is(err, dockerx.ErrNotInstalled) {
		t.Errorf("missing binary endpoint: %v", err)
	}
	if _, err := missing.Endpoint(ctx); !errors.Is(err, dockerx.ErrNotInstalled) {
		t.Errorf("a second Endpoint did not repeat the first answer: %v", err)
	}
	hosted := dockerx.NewWithBinary(filepath.Join(t.TempDir(), "no-such-docker"))
	t.Setenv("DOCKER_HOST", localHost)
	if _, err := hosted.Endpoint(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := hosted.Inventory(ctx); !errors.Is(err, dockerx.ErrNotInstalled) {
		t.Errorf("missing binary: %v", err)
	}
	down, _ := resolvedFake(t, map[string]reply{})
	_, err := down.Inventory(ctx)
	if !errors.Is(err, dockerx.ErrUnreachable) || errors.Is(err, dockerx.ErrNotInstalled) {
		t.Errorf("unreachable daemon: %v", err)
	}
	for _, stage := range []string{"network ls --quiet --no-trunc", "volume ls --quiet", "image ls --all --quiet --no-trunc"} {
		script := inventoryScript()
		delete(script, stage)
		client, _ := resolvedFake(t, script)
		if _, err := client.Inventory(ctx); !errors.Is(err, dockerx.ErrUnreachable) {
			t.Errorf("%s failing: %v", stage, err)
		}
	}
}

func TestStopAndRemovePassOnlyTheID(t *testing.T) {
	ctx := context.Background()
	client, calls := resolvedFake(t, map[string]reply{
		"container stop -- c-web": {},
		"container rm -- c-web":   {},
		"network rm -- n-demo":    {},
		"volume rm -- demo_data":  {},
		"image rm -- sha256:img1": {},
	})
	if err := client.Stop(ctx, cWeb); err != nil {
		t.Fatal(err)
	}
	for _, r := range [][2]string{{"container", cWeb}, {"network", "n-demo"}, {"volume", "demo_data"}, {"image", "sha256:img1"}} {
		if err := client.Remove(ctx, r[0], r[1]); err != nil {
			t.Fatalf("Remove %v: %v", r, err)
		}
	}
	if err := client.Remove(ctx, "builder", "x"); err == nil {
		t.Error("an unknown kind was removed")
	}
	for _, call := range calls() {
		for _, flag := range []string{"-f", "--force", "-v", "--volumes", "prune"} {
			for _, field := range strings.Fields(call) {
				if field == flag {
					t.Errorf("call %q carries %s", call, flag)
				}
			}
		}
	}
	if got := calls(); len(got) != 5 {
		t.Errorf("calls = %v", got)
	}
	if err := client.Stop(ctx, "unknown"); !errors.Is(err, dockerx.ErrUnreachable) {
		t.Errorf("failing stop: %v", err)
	}
}

func TestTheContextWinsOverDockerHostAndEveryCommandNamesTheEngine(t *testing.T) {
	ctx := context.Background()
	const chosen = "unix:///run/chosen.sock"
	client, calls := fake(t, map[string]reply{
		"context inspect --format {{json .Endpoints.docker.Host}} -- fixture-ctx": {Out: `"` + chosen + `"`},
		"--host " + chosen + " container stop -- c-web":                           {},
		"--host " + chosen + " container rm -- c-web":                             {},
	})
	t.Setenv("DOCKER_HOST", "unix:///run/other.sock")
	t.Setenv("DOCKER_CONTEXT", "fixture-ctx")

	ep, err := client.Endpoint(ctx)
	if err != nil || ep.Host != chosen || !ep.Local {
		t.Fatalf("endpoint = %+v, %v", ep, err)
	}
	if err := client.Stop(ctx, cWeb); err != nil {
		t.Fatal(err)
	}
	if err := client.Remove(ctx, "container", cWeb); err != nil {
		t.Fatal(err)
	}

	got := calls()
	if len(got) != 3 {
		t.Fatalf("calls = %v", got)
	}
	for _, call := range got {
		if strings.Contains(call, "[inherited") {
			t.Errorf("a child saw an engine selector: %q", call)
		}
	}
	for _, call := range got[1:] {
		if !strings.HasPrefix(call, "--host "+chosen+" ") {
			t.Errorf("a command did not name the engine: %q", call)
		}
	}
}

func TestARemoteContextIsNotLocal(t *testing.T) {
	client, calls := fake(t, map[string]reply{
		"context inspect --format {{json .Endpoints.docker.Host}} -- far": {Out: `"ssh://build.example.invalid"`},
	})
	t.Setenv("DOCKER_HOST", "unix:///run/docker.sock")
	t.Setenv("DOCKER_CONTEXT", "far")
	ep, err := client.Endpoint(context.Background())
	if err != nil || ep.Local {
		t.Fatalf("endpoint = %+v, %v", ep, err)
	}
	if got := calls(); len(got) != 1 {
		t.Errorf("calls = %v", got)
	}
}
