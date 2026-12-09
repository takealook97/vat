package gitx_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/takealook97/vat/internal/gitx"
)

func TestHasCommitAndRunNoLazyFetchAnswerFromTheLocalStore(t *testing.T) {
	ctx := context.Background()
	clone, _ := clonedPair(t)
	tip := commitFile(t, clone, "local.txt")
	missing := strings.Repeat("1", len(tip))

	if !gitx.HasCommit(ctx, clone, tip) {
		t.Errorf("HasCommit(%s) = false for a commit that is here", tip)
	}
	if gitx.HasCommit(ctx, clone, missing) {
		t.Error("HasCommit = true for an object that is not here")
	}
	if _, err := gitx.RunNoLazyFetch(ctx, clone, "cat-file", "-e", tip); err != nil {
		t.Errorf("RunNoLazyFetch on a present object: %v", err)
	}
	_, err := gitx.RunNoLazyFetch(ctx, clone, "cat-file", "-e", missing)
	var commandErr *gitx.CommandError
	if !errors.As(err, &commandErr) {
		t.Errorf("RunNoLazyFetch on a missing object = %v, want a CommandError", err)
	}
}

func TestFetchRefspecsReadsEveryValueAndNoneIsEmpty(t *testing.T) {
	ctx := context.Background()
	clone, _ := clonedPair(t)
	run(t, clone, "config", "--add", "remote.origin.fetch", "^refs/heads/skip")

	specs, err := gitx.FetchRefspecs(ctx, clone, "origin")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"+refs/heads/*:refs/remotes/origin/*", "^refs/heads/skip"}
	if !slices.Equal(specs, want) {
		t.Errorf("FetchRefspecs = %q, want %q", specs, want)
	}
	none, err := gitx.FetchRefspecs(ctx, clone, "absent")
	if err != nil || none == nil || len(none) != 0 {
		t.Errorf("FetchRefspecs for an absent remote = %q, %v; want an empty list", none, err)
	}
}
