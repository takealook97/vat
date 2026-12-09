package gitx

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
)

// git config answers "no such key" with exit 1 on --get and exit 5 on --unset.
// Every other failure means the question could not be asked, and treating it as
// "not set" would let a broken repository read as one nobody configured.
const (
	configKeyMissing   = 1
	configUnsetMissing = 5
)

func exitCode(err error) int {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return -1
}

// LocalConfig reads key from the repository's own config file only. A value in
// the global or system file is not this clone's choice and is not returned. The
// value is exactly what the file holds, spaces included.
func LocalConfig(ctx context.Context, dir, key string) (string, bool, error) {
	return readConfig(ctx, dir, "--local", key)
}

// EffectiveConfig reads key as git itself resolves it, from every scope.
func EffectiveConfig(ctx context.Context, dir, key string) (string, bool, error) {
	return readConfig(ctx, dir, "", key)
}

// SetLocalConfig writes key into the repository's own config file.
func SetLocalConfig(ctx context.Context, dir, key, value string) error {
	_, err := Run(ctx, dir, "config", "--local", key, value)
	return err
}

// UnsetLocalConfig removes key from the repository's own config file. A key
// that is already absent is not an error: the state asked for holds.
func UnsetLocalConfig(ctx context.Context, dir, key string) error {
	_, err := Run(ctx, dir, "config", "--local", "--unset-all", key)
	if err != nil && exitCode(err) == configUnsetMissing {
		return nil
	}
	return err
}

// HooksDir returns the absolute directory git runs this repository's hooks
// from, with core.hooksPath applied wherever it is set.
func HooksDir(ctx context.Context, dir string) (string, error) {
	out, err := readHooksPath(ctx, dir)
	if err != nil {
		return "", err
	}
	return absoluteFrom(dir, out), nil
}

// git prints these paths relative to the directory it ran in unless they are
// already absolute.
func absoluteFrom(dir, path string) string {
	path = filepath.FromSlash(path)
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(dir, path)
}
