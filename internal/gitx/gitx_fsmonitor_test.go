package gitx

import (
	"context"
	"strings"
	"testing"
)

// Only the landing proof turns the file-system monitor off; every other
// caller keeps the configuration the user's git applies.
func TestOnlyTheLandingProofTurnsTheFileSystemMonitorOff(t *testing.T) {
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "core.fsmonitor")
	t.Setenv("GIT_CONFIG_VALUE_0", "inherited-monitor")
	ctx := context.Background()

	plain := commandEnv(ctx)
	strict := commandEnv(ForLandingProof(ctx))

	if got := lookup(plain, "GIT_CONFIG_VALUE_0"); got != "inherited-monitor" {
		t.Errorf("a plain caller's configuration changed: GIT_CONFIG_VALUE_0=%q", got)
	}
	for name, want := range map[string]string{
		"GIT_CONFIG_COUNT": "1", "GIT_CONFIG_KEY_0": "core.fsmonitor", "GIT_CONFIG_VALUE_0": "false",
	} {
		if got := lookup(strict, name); got != want {
			t.Errorf("landing proof: %s=%q, want %q", name, got, want)
		}
		if n := count(strict, name); n != 1 {
			t.Errorf("landing proof: %s appears %d times", name, n)
		}
	}
}

func TestAPlainCallerGetsNoMonitorSetting(t *testing.T) {
	for _, name := range []string{"GIT_CONFIG_COUNT", "GIT_CONFIG_KEY_0", "GIT_CONFIG_VALUE_0"} {
		t.Setenv(name, "")
	}
	for _, kv := range commandEnv(context.Background()) {
		if strings.HasPrefix(kv, "GIT_CONFIG_") && !strings.HasSuffix(kv, "=") {
			t.Errorf("a plain caller got %q", kv)
		}
	}
}

func lookup(env []string, name string) string {
	value := ""
	for _, kv := range env {
		if k, v, _ := strings.Cut(kv, "="); k == name {
			value = v
		}
	}
	return value
}

func count(env []string, name string) int {
	n := 0
	for _, kv := range env {
		if k, _, _ := strings.Cut(kv, "="); k == name {
			n++
		}
	}
	return n
}
