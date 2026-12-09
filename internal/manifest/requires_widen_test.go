package manifest_test

import (
	"testing"

	"github.com/takealook97/vat/internal/manifest"
)

func TestWidenToRunningMovesOnlyTheUpperBoundOneLine(t *testing.T) {
	cases := []struct {
		constraint, running, want string
		ok                        bool
	}{
		{">=0.8.0 <0.9.0", "0.9.0", ">=0.8.0 <0.10.0", true},
		{">=0.8.0 <0.9.0", "v0.9.3", ">=0.8.0 <0.10.0", true},
		{">=0.1.0 <1.0.0", "1.0.0", ">=0.1.0 <1.1.0", true},
		{">=0.7.0 <0.8.0", "0.9.0", "", false},
		{"=0.8.2", "0.9.0", "", false},
		{">=0.8.0 <=0.9.0", "0.9.0", "", false},
		{"<0.9.0 >=0.8.0", "0.9.0", "", false},
		{">=0.8.0 <0.9.0", "dev", "", false},
		{">=0.8.0 <0.9.0", "0.9.0-rc1", "", false},
		{">=0.8.0 <0.9.0", "v0.9.0-4-g2ad652e", "", false},
		{">=x <0.9.0", "0.9.0", "", false},
		{">=0.8.0 <y", "0.9.0", "", false},
	}
	for _, c := range cases {
		// Act
		got, err := manifest.WidenToRunning(manifest.Requires{Vat: c.constraint}, c.running)

		// Assert
		if c.ok != (err == nil) {
			t.Errorf("%q under %s: err = %v, want ok=%v", c.constraint, c.running, err, c.ok)
			continue
		}
		if c.ok && got.Vat != c.want {
			t.Errorf("%q under %s = %q, want %q", c.constraint, c.running, got.Vat, c.want)
		}
	}
}
