package hooks

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"
)

// fifoHook puts a named pipe where the private post-merge would be. Opening it
// for reading blocks until something opens it for writing, so a command that
// opens it hangs.
func fifoHook(t *testing.T, dir string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("windows has no named pipe to create with mkfifo")
	}
	mkfifo, err := exec.LookPath("mkfifo")
	if err != nil {
		t.Skipf("no mkfifo on this machine: %v", err)
	}
	writeFile(t, hookPath(dir)+".placeholder", "")
	if out, err := exec.Command(mkfifo, hookPath(dir)).CombinedOutput(); err != nil {
		t.Skipf("mkfifo failed here: %v %s", err, out)
	}
}

// returnsWithoutAWriter runs fn and fails the test when it has not returned
// within the limit. A hung call is released by opening the pipe for writing, so
// a regression fails instead of leaving the goroutine and the test binary stuck.
func returnsWithoutAWriter(t *testing.T, dir, name string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		if release, err := os.OpenFile(hookPath(dir), os.O_RDWR, 0); err == nil {
			_ = release.Close()
		}
		<-done
		t.Fatalf("%s opened a named pipe and waited for a writer", name)
	}
}

func TestAPostMergeThatIsNotARegularFileIsNeverOpened(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t)
	fifoHook(t, dir)
	opts := Options{Root: dir}
	var installed, checked, removed Report

	returnsWithoutAWriter(t, dir, "install", func() { installed, _ = Install(ctx, opts) })
	returnsWithoutAWriter(t, dir, "check", func() { checked, _ = Check(ctx, opts) })
	returnsWithoutAWriter(t, dir, "remove", func() { removed, _ = Remove(ctx, opts) })

	if installed.Snippet == "" {
		t.Errorf("install printed no snippet for a post-merge it cannot own: %s", levels(installed))
	}
	if checked.Warnings() == 0 || !strings.Contains(levels(checked), HookName+"="+LevelWarn) {
		t.Errorf("check did not warn about the pipe: %s", levels(checked))
	}
	if removed.Warnings() == 0 {
		t.Errorf("remove did not report the pipe as left alone: %s", levels(removed))
	}
	info, err := os.Lstat(hookPath(dir))
	if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		t.Errorf("the pipe was replaced or removed: %v", err)
	}
}
