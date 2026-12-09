package clean_test

import (
	"context"
	"strings"
	"testing"

	"github.com/takealook97/vat/internal/clean"
	"github.com/takealook97/vat/internal/dockerx"
)

// replacingDocker recreates app_data under another project while the first
// container is being removed, after the batch has begun.
type replacingDocker struct {
	*fakeDocker
}

func (d replacingDocker) Remove(ctx context.Context, kind, id string) error {
	if err := d.fakeDocker.Remove(ctx, kind, id); err != nil {
		return err
	}
	if id != "c1" {
		return nil
	}
	for i, r := range d.resources {
		if r.ID == "app_data" {
			d.resources[i] = dockerx.Resource{Kind: "volume", ID: "app_data", Name: "app_data", Project: "other"}
		}
	}
	return nil
}

func TestTheInventoryIsReadAgainBeforeEachRemoval(t *testing.T) {
	t.Run("a volume replaced during an earlier removal survives", func(t *testing.T) {
		f := newFixture(t)
		d := replacingDocker{newFakeDocker(f.root)}

		report := f.run(clean.Options{Apply: true, Data: true}, d)

		for _, call := range d.calls {
			if call == "rm volume app_data" {
				t.Fatalf("the replaced volume was removed: %v", d.calls)
			}
		}
		got := item(report, "volume", "app/app_data")
		if got.State != clean.StateBlocked || !strings.Contains(got.Reason, "changed since it was inspected") {
			t.Errorf("app_data: %+v", got)
		}
		assertInventoryBeforeEachRemoval(t, d.calls)
	})
	t.Run("an unchanged project is still removed completely", func(t *testing.T) {
		f := newFixture(t)
		d := newFakeDocker(f.root)

		report := f.run(clean.Options{Apply: true, Data: true}, d)

		for _, name := range []string{"app-1", "app_data", "anon1", "app_default", "app-web"} {
			for _, it := range report.Items {
				if strings.HasSuffix(it.Name, "/"+name) && it.State != clean.StateRemoved {
					t.Errorf("%s: %+v", name, it)
				}
			}
		}
		if len(d.removed) != 5 {
			t.Errorf("removed %v, want all five", d.removed)
		}
		assertInventoryBeforeEachRemoval(t, d.calls)
	})
}

func assertInventoryBeforeEachRemoval(t *testing.T, calls []string) {
	t.Helper()
	previous := ""
	for _, call := range calls {
		if strings.HasPrefix(call, "stop ") && previous != "inventory" {
			t.Errorf("%q without an inventory right before it: %v", call, calls)
		}
		if strings.HasPrefix(call, "rm ") && previous != "inventory" && !strings.HasPrefix(previous, "stop ") {
			t.Errorf("%q without an inventory right before it: %v", call, calls)
		}
		previous = call
	}
}
