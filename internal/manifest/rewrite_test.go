package manifest_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/takealook97/vat/internal/manifest"
)

var (
	oldRange  = manifest.Requires{Vat: ">=0.8.0 <0.9.0"}
	nextRange = manifest.Requires{Vat: ">=0.8.0 <0.10.0"}
)

// A team reviews its manifest by diff, so moving one version bound must not
// show up as a rewritten file.
func TestRewriteRequiresChangesOnlyTheScalar(t *testing.T) {
	// Arrange
	base := "# vat workspace manifest\nversion: 1\nworkspace:\n  name: acme\n" +
		"requires:\n  # keep the range one minor line wide\n  vat: %s\n" +
		"repos:\n  - name: payments\n    origin: https://example.com/payments.git\n" +
		"    role: product\n    description: 'decoy >=0.8.0 <0.9.0 and vat: x'\n" +
		"# vat: '>=0.8.0 <0.9.0' is what we used to say\n"
	cases := []struct {
		name, input, want string
	}{
		{"single-quoted", sprintf(base, "'>=0.8.0 <0.9.0'"), sprintf(base, "'>=0.8.0 <0.10.0'")},
		{"double-quoted", sprintf(base, `">=0.8.0 <0.9.0"`), sprintf(base, `">=0.8.0 <0.10.0"`)},
		{"inline comment", sprintf(base, "'>=0.8.0 <0.9.0'   # widened by hand"), sprintf(base, "'>=0.8.0 <0.10.0'   # widened by hand")},
		{"crlf", crlf(sprintf(base, "'>=0.8.0 <0.9.0'")), crlf(sprintf(base, "'>=0.8.0 <0.10.0'"))},
		{"bom", "\uFEFF" + sprintf(base, "'>=0.8.0 <0.9.0'"), "\uFEFF" + sprintf(base, "'>=0.8.0 <0.10.0'")},
		{"non-ascii before", "# café über\n" + sprintf(base, "'>=0.8.0 <0.9.0'"), "# café über\n" + sprintf(base, "'>=0.8.0 <0.10.0'")},
		{"no final newline", strings.TrimSuffix(sprintf(base, "'>=0.8.0 <0.9.0'"), "\n"), strings.TrimSuffix(sprintf(base, "'>=0.8.0 <0.10.0'"), "\n")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Act
			got, err := manifest.RewriteRequires([]byte(c.input), oldRange, nextRange)

			// Assert
			if err != nil {
				t.Fatalf("RewriteRequires: %v", err)
			}
			if string(got) != c.want {
				t.Errorf("got\n%q\nwant\n%q", got, c.want)
			}
		})
	}
}

// A constraint that starts with `>` cannot be a plain scalar, so the plain form
// is proven on an upper bound alone.
func TestRewriteRequiresKeepsAPlainScalarPlain(t *testing.T) {
	// Arrange
	input := "version: 1\nworkspace:\n  name: acme\nrequires:\n  vat: <0.9.0 # plain\n"

	// Act
	got, err := manifest.RewriteRequires([]byte(input),
		manifest.Requires{Vat: "<0.9.0"}, manifest.Requires{Vat: "<0.10.0"})

	// Assert
	if err != nil {
		t.Fatalf("RewriteRequires: %v", err)
	}
	if want := strings.Replace(input, "<0.9.0", "<0.10.0", 1); string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestRewriteRequiresRefusesFormsItCannotProve(t *testing.T) {
	// Arrange
	head := "version: 1\nworkspace:\n  name: acme\n"
	cases := map[string]string{
		"anchor":         head + "requires:\n  vat: &r '>=0.8.0 <0.9.0'\n",
		"alias":          head + "requires: &req\n  vat: '>=0.8.0 <0.9.0'\npolicy: *req\n",
		"merge key":      head + "requires:\n  <<: {}\n  vat: '>=0.8.0 <0.9.0'\n",
		"tag":            head + "requires:\n  vat: !!str '>=0.8.0 <0.9.0'\n",
		"flow mapping":   head + "requires: {vat: '>=0.8.0 <0.9.0'}\n",
		"multi-line":     head + "requires:\n  vat: >-\n    >=0.8.0 <0.9.0\n",
		"duplicate key":  head + "requires:\n  vat: '>=0.8.0 <0.9.0'\n  vat: '>=0.8.0 <0.9.0'\n",
		"two documents":  head + "requires:\n  vat: '>=0.8.0 <0.9.0'\n---\nversion: 1\n",
		"no requires":    head,
		"value on next":  head + "requires:\n  vat:\n    '>=0.8.0 <0.9.0'\n",
		"different text": head + "requires:\n  vat: '>=0.7.0 <0.8.0'\n",
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			// Act
			got, err := manifest.RewriteRequires([]byte(input), oldRange, nextRange)

			// Assert
			if err == nil {
				t.Fatalf("RewriteRequires accepted it and returned\n%s", got)
			}
			if got != nil {
				t.Errorf("returned bytes alongside the error: %q", got)
			}
		})
	}
}

func TestWithRequiresLeavesItsArgumentAlone(t *testing.T) {
	// Arrange
	original := manifest.Manifest{Requires: oldRange}

	// Act
	next := manifest.WithRequires(original, nextRange)

	// Assert
	if original.Requires != oldRange || next.Requires != nextRange {
		t.Errorf("original %v, next %v", original.Requires, next.Requires)
	}
}

func sprintf(format, value string) string { return strings.Replace(format, "%s", value, 1) }

func crlf(text string) string {
	return string(bytes.ReplaceAll([]byte(text), []byte("\n"), []byte("\r\n")))
}
