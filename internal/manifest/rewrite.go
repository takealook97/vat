package manifest

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// WithRequires returns a copy of m demanding r of the tool. The receiver is
// never mutated.
func WithRequires(m Manifest, r Requires) Manifest {
	out := m
	out.Requires = r
	return out
}

// errUnsupportedRequires is wrapped by every form RewriteRequires declines.
var errUnsupportedRequires = errors.New("requires.vat is not in a form vat can rewrite in place")

// RewriteRequires returns data with the requires.vat scalar changed from old to
// next and every other byte left as it was.
//
// Save re-encodes the whole manifest, which drops comments, reorders keys and
// normalises quoting. A team that reviews its manifest by diff would then see
// the whole file change to move one version bound, so this edit splices the one
// scalar instead. It supports only the forms it can prove it understands, a
// single-line plain, single-quoted or double-quoted value in a block mapping,
// and refuses everything else rather than guess at a byte span.
func RewriteRequires(data []byte, old, next Requires) ([]byte, error) {
	original, err := Parse(data)
	if err != nil {
		return nil, err
	}
	if original.Requires.Vat != old.Vat {
		return nil, fmt.Errorf("requires.vat is %q, not %q; nothing was rewritten", original.Requires.Vat, old.Vat)
	}
	value, err := locateRequiresVat(data)
	if err != nil {
		return nil, err
	}
	out, err := spliceScalar(data, value, old.Vat, next.Vat)
	if err != nil {
		return nil, err
	}
	// The splice is proven by its result, not by its reasoning: whatever the
	// edit did, the file must now read as exactly the manifest it was meant to.
	rewritten, err := Parse(out)
	if err != nil {
		return nil, fmt.Errorf("%w: the rewritten file does not parse: %w", errUnsupportedRequires, err)
	}
	if !reflect.DeepEqual(rewritten, WithRequires(original, next)) {
		return nil, fmt.Errorf("%w: the rewritten file reads differently", errUnsupportedRequires)
	}
	return out, nil
}

// locateRequiresVat returns the value node of requires.vat after refusing
// every structure whose bytes the splice could misjudge.
func locateRequiresVat(data []byte) (*yaml.Node, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := decoder.Decode(&doc); err != nil {
		return nil, fmt.Errorf("parse %s: %w", FileName, err)
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: the file holds more than one document", errUnsupportedRequires)
	}
	if err := refuseIndirection(&doc); err != nil {
		return nil, err
	}
	if len(doc.Content) != 1 {
		return nil, fmt.Errorf("%w: the file is empty", errUnsupportedRequires)
	}
	requires, err := uniqueValue(doc.Content[0], "requires")
	if err != nil {
		return nil, err
	}
	vat, err := uniqueValue(requires, "vat")
	if err != nil {
		return nil, err
	}
	if vat.Kind != yaml.ScalarNode {
		return nil, fmt.Errorf("%w: the value is not a scalar", errUnsupportedRequires)
	}
	switch vat.Style {
	case 0, yaml.SingleQuotedStyle, yaml.DoubleQuotedStyle:
		return vat, nil
	default:
		return nil, fmt.Errorf("%w: the value is a multi-line or flow scalar", errUnsupportedRequires)
	}
}

// refuseIndirection walks the document for anchors, aliases, explicit tags and
// merge keys. Each makes the text at one place mean something defined at
// another, so a byte span found here might not be the value that is read.
func refuseIndirection(node *yaml.Node) error {
	switch {
	case node.Kind == yaml.AliasNode:
		return fmt.Errorf("%w: the file uses an alias", errUnsupportedRequires)
	case node.Anchor != "":
		return fmt.Errorf("%w: the file uses an anchor", errUnsupportedRequires)
	case node.Style&yaml.TaggedStyle != 0:
		return fmt.Errorf("%w: the file uses an explicit tag", errUnsupportedRequires)
	case node.Kind == yaml.ScalarNode && node.Tag == "!!merge":
		return fmt.Errorf("%w: the file uses a merge key", errUnsupportedRequires)
	}
	for _, child := range node.Content {
		if err := refuseIndirection(child); err != nil {
			return err
		}
	}
	return nil
}

// uniqueValue returns the value under key in a block mapping, refusing a flow
// mapping, a missing key and a repeated one.
func uniqueValue(mapping *yaml.Node, key string) (*yaml.Node, error) {
	if mapping.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%w: %s is not inside a mapping", errUnsupportedRequires, key)
	}
	if mapping.Style&yaml.FlowStyle != 0 {
		return nil, fmt.Errorf("%w: %s is inside a flow mapping", errUnsupportedRequires, key)
	}
	var found *yaml.Node
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value != key {
			continue
		}
		if found != nil {
			return nil, fmt.Errorf("%w: %s appears twice", errUnsupportedRequires, key)
		}
		if mapping.Content[i].Line != mapping.Content[i+1].Line && mapping.Content[i+1].Kind == yaml.ScalarNode {
			return nil, fmt.Errorf("%w: %s is not on its key's line", errUnsupportedRequires, key)
		}
		found = mapping.Content[i+1]
	}
	if found == nil {
		return nil, fmt.Errorf("%w: there is no %s", errUnsupportedRequires, key)
	}
	return found, nil
}

// spliceScalar replaces the scalar on value's line, matching the whole line so
// that a decoy elsewhere, another `vat:` key or a comment holding the same
// text, can never be the span that changes.
func spliceScalar(data []byte, value *yaml.Node, old, next string) ([]byte, error) {
	if bytes.ContainsRune(bytes.ReplaceAll(data, []byte("\r\n"), nil), '\r') {
		return nil, fmt.Errorf("%w: the file uses bare carriage returns", errUnsupportedRequires)
	}
	oldRaw, err := quote(value.Style, old)
	if err != nil {
		return nil, err
	}
	nextRaw, err := quote(value.Style, next)
	if err != nil {
		return nil, err
	}
	start := 0
	for line := 1; line < value.Line; line++ {
		newline := bytes.IndexByte(data[start:], '\n')
		if newline < 0 {
			return nil, fmt.Errorf("%w: the value's line is past the end", errUnsupportedRequires)
		}
		start += newline + 1
	}
	end := len(data)
	if newline := bytes.IndexByte(data[start:], '\n'); newline >= 0 {
		end = start + newline
	}
	line := strings.TrimSuffix(string(data[start:end]), "\r")
	if value.Line == 1 {
		line = strings.TrimPrefix(line, byteOrderMark)
	}
	pattern := regexp.MustCompile(`^([ \t]*vat[ \t]*:[ \t]+)` + regexp.QuoteMeta(oldRaw) + `([ \t]*(#.*)?)$`)
	match := pattern.FindStringSubmatchIndex(line)
	if match == nil {
		return nil, fmt.Errorf("%w: the value's line is not `vat: <constraint>`", errUnsupportedRequires)
	}
	offset := start
	if value.Line == 1 && bytes.HasPrefix(data, []byte(byteOrderMark)) {
		offset += len(byteOrderMark)
	}
	from := offset + match[3]
	to := from + len(oldRaw)
	out := make([]byte, 0, len(data)-len(oldRaw)+len(nextRaw))
	out = append(out, data[:from]...)
	out = append(out, nextRaw...)
	return append(out, data[to:]...), nil
}

const byteOrderMark = "\uFEFF"

// quote renders a constraint in the style it was written in.
func quote(style yaml.Style, text string) (string, error) {
	switch style {
	case yaml.SingleQuotedStyle:
		return "'" + strings.ReplaceAll(text, "'", "''") + "'", nil
	case yaml.DoubleQuotedStyle:
		if strings.ContainsAny(text, `"\`) {
			return "", fmt.Errorf("%w: the value holds an escape", errUnsupportedRequires)
		}
		return `"` + text + `"`, nil
	default:
		return text, nil
	}
}
