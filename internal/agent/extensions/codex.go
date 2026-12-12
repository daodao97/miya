package extensions

import (
	"bytes"
	"slices"
	"strconv"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
)

// Patch only the flag in Codex's TOML. Use parsed key positions so quoted
// names, nested tables and table-like text in multiline strings stay intact.
func editTOML(raw []byte, name string, s server, exists, on bool) ([]byte, error) {
	if !exists {
		entry, err := toml.Marshal(map[string]any{"mcp_servers": map[string]server{name: s}})
		if err != nil {
			return nil, err
		}
		// A parent [mcp_servers] table may already exist.
		entry = bytes.TrimPrefix(entry, []byte("[mcp_servers]\n"))
		next := append(bytes.Clone(raw), '\n')
		next = append(next, entry...)
		return checkedTOML(next, name, on)
	}
	var p unstable.Parser
	p.Reset(raw)
	var table []string
	insert := -1
	target := []string{"mcp_servers", name}
	flag := append(slices.Clone(target), "enabled")
	for p.NextExpression() {
		n := p.Expression()
		var keys []string
		for it := n.Key(); it.Next(); {
			keys = append(keys, string(it.Node().Data))
		}
		if n.Kind != unstable.KeyValue {
			table = keys
			if slices.Equal(table, target) {
				start := int(n.Child().Raw.Offset)
				end := bytes.IndexByte(raw[start:], '\n')
				if end < 0 {
					insert = len(raw)
				} else {
					insert = start + end
				}
			}
			continue
		}
		if slices.Equal(append(slices.Clone(table), keys...), flag) {
			v := n.Value()
			if v.Kind != unstable.Bool {
				return nil, ErrUnsupported
			}
			start := int(v.Raw.Offset)
			next := append(bytes.Clone(raw[:start]), strconv.FormatBool(on)...)
			next = append(next, raw[start+int(v.Raw.Length):]...)
			return checkedTOML(next, name, on)
		}
	}
	if p.Error() != nil || insert < 0 {
		return nil, ErrUnsupported
	}
	next := append(bytes.Clone(raw[:insert]), "\nenabled = "+strconv.FormatBool(on)...)
	return checkedTOML(append(next, raw[insert:]...), name, on)
}
func checkedTOML(data []byte, name string, on bool) ([]byte, error) {
	var doc struct {
		Servers map[string]server `toml:"mcp_servers"`
	}
	if err := toml.Unmarshal(data, &doc); err != nil || doc.Servers[name] == nil || doc.Servers[name].enabled("codex") != on {
		return nil, ErrUnsupported
	}
	return data, nil
}
