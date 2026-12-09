package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/takealook97/vat/internal/manifest"
	"github.com/takealook97/vat/internal/ui"
	"github.com/takealook97/vat/internal/version"
)

// latestReleaseURL is the forge's answer to "what is published". It is read for
// one field, so there is no client library and no dependency: a release feed is
// not worth widening the import graph of a tool whose dependency count is a
// security property.
const latestReleaseURL = "https://api.github.com/repos/takealook97/vat/releases/latest"

// lookupTimeout bounds the one network call. A command that hangs is worse than
// one that says it could not find out.
const lookupTimeout = 5 * time.Second

// upgradeCommand is separate from `vat doctor` because diagnosis and repair are
// separate commands here. Doctor reports that a newer release exists; this acts
// on it, and somebody has to ask for it.
//
// It does not replace its own binary. Every install path vat supports is owned
// by something that already tracks what it put there — Homebrew keeps a
// manifest of the files in its Cellar, `go install` records the module version
// — and a binary that overwrites itself leaves both describing a file they did
// not write. So this runs the upgrade the installer would run, and when it
// cannot tell which that is, it says so rather than guessing.
func upgradeCommand() *Command {
	return &Command{
		Name:    "upgrade",
		Summary: "Install the newest published vat, the way this one was installed",
		Usage:   "vat upgrade [--check]",
		Long: `Compare this binary against the newest published release and, when it is
behind, run the upgrade for however it was installed.

vat replaces nothing itself. A Homebrew install is upgraded by Homebrew and a
` + "`go install`" + ` by the Go toolchain, because each keeps its own record of what it
put on disk. An install vat cannot account for — an unpacked release archive —
is reported with the release to fetch, and nothing is run.

After an install, the new binary is found where the installer put it. When it
reports a newer version and this directory is inside a workspace, its
vat repair runs here; otherwise run vat repair in each workspace.`,
		Examples: []string{
			"vat upgrade           # upgrade if a newer release is published",
			"vat upgrade --check   # say what would happen; run nothing",
		},
		Run: func(ctx context.Context, env *Env, args []string) error {
			set := newFlagSet("upgrade")
			check := set.Bool("check", false, "report what would be done and run nothing")
			if err := parseFlags(set, args); err != nil {
				return err
			}

			running := env.ToolVersion
			if running == "" {
				running = version.Short()
			}
			latest, err := lookupLatestRelease(ctx)
			if err != nil {
				return fmt.Errorf("find the newest release: %w", err)
			}

			if env.JSON {
				return emitJSON(env, map[string]any{
					"running": running,
					"latest":  latest,
					"current": isAtLeast(running, latest),
				})
			}

			if isAtLeast(running, latest) {
				env.Printer.Status(ui.LevelOK, "vat", running+" is the newest release")
				return nil
			}
			env.Printer.Status(ui.LevelWarn, "vat",
				fmt.Sprintf("running %s; %s is published", running, latest))

			executable, err := executablePath()
			if err != nil {
				return fmt.Errorf("locate this binary: %w", err)
			}
			name, arguments, ok := upgradeCommandFor(resolveExecutable(executable))
			if !ok {
				env.Printer.Status(ui.LevelInfo, executable,
					"vat cannot tell how this was installed, so it will not guess")
				env.Printer.Hint("\nFetch %s from", latest)
				env.Printer.Hint("  https://github.com/takealook97/vat/releases/tag/%s", latest)
				return findingsErrorf("")
			}

			line := name + " " + strings.Join(arguments, " ")
			if *check {
				env.Printer.Status(ui.LevelInfo, "would run", line)
				return nil
			}
			env.Printer.Status(ui.LevelInfo, "running", line)
			// Captured rather than streamed. An installer's output is somebody
			// else's bytes arriving on this terminal, and everything vat prints
			// goes through internal/ui so a control character in them is
			// rendered rather than executed. The cost is that progress appears
			// at the end instead of as it happens.
			output, runErr := runProgram(ctx, "", name, arguments...)
			printCaptured(env, output)
			if runErr != nil {
				return fmt.Errorf("%s: %w", line, runErr)
			}
			return repairAfterUpgrade(ctx, env, name, running)
		},
	}
}

// These are variables so a test can run the whole command without the network,
// an installer, or a second binary.
var (
	lookupLatestRelease = latestRelease
	executablePath      = os.Executable
	runProgram          = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Dir = dir
		return cmd.CombinedOutput()
	}
)

func printCaptured(env *Env, output []byte) {
	for _, printed := range strings.Split(strings.TrimRight(string(output), "\n"), "\n") {
		if printed != "" {
			env.Printer.Println("  " + printed)
		}
	}
}

// repairAfterUpgrade runs the new binary's repair in the current workspace.
//
// The binary is found where the installer itself puts it, never through PATH:
// PATH can name a different vat, and running an unverified one is how an
// upgrade ends up executing something nobody installed. It runs only when that
// binary reports a version newer than this one, because an install that
// changed nothing has nothing to adopt.
func repairAfterUpgrade(ctx context.Context, env *Env, installer, running string) error {
	binary := installedBinary(ctx, installer)
	if binary == "" {
		env.Printer.Status(ui.LevelInfo, "repair", "run vat repair in each workspace")
		return nil
	}
	installed, newer := verifiedVersion(ctx, env.Cwd, binary, running)
	root := env.workspaceRootIfAny()
	if !newer || root == "" {
		env.Printer.Status(ui.LevelInfo, "repair", "run vat repair in each workspace")
		return nil
	}
	args := []string{}
	if env.Quiet {
		args = append(args, "--quiet")
	}
	args = append(args, "--workspace", root, "repair")
	output, err := runProgram(ctx, env.Cwd, binary, args...)
	printCaptured(env, output)
	if err != nil {
		env.Printer.Status(ui.LevelFail, "repair", installed+" is installed, but its vat repair failed")
		return findingsErrorf("The upgrade succeeded. Run vat repair in %s.", root)
	}
	env.Printer.Status(ui.LevelOK, "repair", "ran "+installed+"'s vat repair in "+root)
	return nil
}

// verifiedVersion asks binary for its short version and answers whether it is
// newer than running. A binary that cannot answer, or answers something that
// is not a version, is not newer.
func verifiedVersion(ctx context.Context, cwd, binary, running string) (string, bool) {
	output, err := runProgram(ctx, cwd, binary, "version", "--short")
	if err != nil {
		return "", false
	}
	installed, ok := parseShortVersion(output)
	if !ok {
		return "", false
	}
	return installed, isNewer(installed, running)
}

// wellFormedVersion is the whole of a version answer: optional v, three
// numbers, an optional "-" part and an optional "+" part, each made of
// non-empty dot-separated identifiers. The constraint parser alone is too
// lenient: it accepts "v0.9.1+" and drops invalid metadata before comparing,
// which let a garbled answer start a repair.
var wellFormedVersion = regexp.MustCompile(
	`^v?[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?(\+[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$`)

// parseShortVersion reads what `vat version --short` prints: one bare version
// and nothing else. The plain `vat version` line carries the product name and
// the build identity, and reading that as a version is how a newer binary was
// once never judged newer, so anything with more than one word is refused.
func parseShortVersion(output []byte) (string, bool) {
	answer := strings.TrimSpace(string(output))
	if !wellFormedVersion.MatchString(answer) {
		return "", false
	}
	if _, err := manifest.ParseConstraint("=" + answer); err != nil {
		return "", false
	}
	return answer, true
}

// workspaceRootIfAny is the workspace this invocation is inside, or "". The
// version gate is not applied: the binary that will run there applies its own.
func (e *Env) workspaceRootIfAny() string {
	ws, err := e.open()
	if err != nil {
		return ""
	}
	return ws.Root
}

// installedBinary is where the installer that just ran writes vat, or "" when
// that cannot be told or nothing is there.
func installedBinary(ctx context.Context, installer string) string {
	dir := ""
	switch installer {
	case "go":
		if out, err := runProgram(ctx, "", "go", "env", "GOBIN"); err == nil {
			dir = strings.TrimSpace(string(out))
		}
		if dir == "" {
			if out, err := runProgram(ctx, "", "go", "env", "GOPATH"); err == nil {
				if paths := filepath.SplitList(strings.TrimSpace(string(out))); len(paths) > 0 && paths[0] != "" {
					dir = filepath.Join(paths[0], "bin")
				}
			}
		}
	case "brew":
		if out, err := runProgram(ctx, "", "brew", "--prefix"); err == nil && strings.TrimSpace(string(out)) != "" {
			dir = filepath.Join(strings.TrimSpace(string(out)), "bin")
		}
	}
	if dir == "" {
		return ""
	}
	name := "vat"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	// Resolved once, and that one path is both asked for its version and
	// run: resolving per call would let a link swapped in between send the
	// repair to a binary that was never asked. The race left is with whoever
	// can rewrite the install directory, who already controls the binary.
	binary, err := filepath.EvalSymlinks(filepath.Join(dir, name))
	if err != nil {
		return ""
	}
	if info, err := os.Stat(binary); err != nil || info.IsDir() {
		return ""
	}
	return binary
}

// isNewer answers whether candidate is a version strictly past running. A
// version either side that cannot be read is not newer: nothing is run on a
// guess.
func isNewer(candidate, running string) bool {
	constraint, err := manifest.ParseConstraint(">" + running)
	if err != nil {
		return false
	}
	ok, err := constraint.Allows(candidate)
	return err == nil && ok
}

// upgradeCommandFor names the command that owns this binary, or reports that
// nothing does. The decision is made on the path alone so it can be tested
// without installing vat several ways.
func upgradeCommandFor(executable string) (string, []string, bool) {
	path := strings.ReplaceAll(executable, "\\", "/")
	switch {
	// Every Homebrew prefix keeps its formulae under a Cellar, so the segment
	// identifies the installer without hard-coding /opt/homebrew, /usr/local,
	// and whatever prefix a linuxbrew user chose.
	case strings.Contains(path, "/Cellar/"):
		return "brew", []string{"upgrade", "takealook97/tap/vat"}, true
	case strings.Contains(path, "/go/bin/"):
		return "go", []string{"install", "github.com/takealook97/vat/cmd/vat@latest"}, true
	default:
		return "", nil, false
	}
}

// resolveExecutable follows symbolic links so the installer is judged by where
// the binary lives, not by the link on PATH that reached it. A path that cannot
// be resolved is classified as given: guessing a different one would be worse.
func resolveExecutable(executable string) string {
	resolved, err := filepath.EvalSymlinks(executable)
	if err != nil {
		return executable
	}
	return resolved
}

// latestRelease reads the tag of the newest published release.
func latestRelease(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, latestReleaseURL, nil)
	if err != nil {
		return "", err
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return "", err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s answered %s", latestReleaseURL, response.Status)
	}
	var body struct {
		TagName string `json:"tag_name"`
	}
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		return "", err
	}
	if body.TagName == "" {
		return "", fmt.Errorf("%s named no tag", latestReleaseURL)
	}
	return body.TagName, nil
}

// isAtLeast answers whether the running version is the newest or newer. A
// version that cannot be parsed — a development build — is treated as current,
// because telling its owner to upgrade names an action that does not apply to
// how they got it.
func isAtLeast(running, latest string) bool {
	constraint, err := manifest.ParseConstraint(">=" + latest)
	if err != nil {
		return true
	}
	ok, err := constraint.Allows(running)
	return err != nil || ok
}
