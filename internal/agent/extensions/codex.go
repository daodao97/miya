package extensions

import (
	"bytes"
	"reflect"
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

// deleteTOML removes only expressions belonging to the chosen server. Key
// positions, not lines starting with "[", identify tables in multiline values.
func deleteTOML(raw []byte, name string) ([]byte, error) {
	var p unstable.Parser
	p.Reset(raw)
	var table []string
	var next []byte
	cursor := 0
	for p.NextExpression() {
		n := p.Expression()
		var keys []string
		first := -1
		for it := n.Key(); it.Next(); {
			if first < 0 {
				first = int(it.Node().Raw.Offset)
			}
			keys = append(keys, string(it.Node().Data))
		}
		end := first
		if n.Kind == unstable.KeyValue {
			keys = append(slices.Clone(table), keys...)
			end = int(n.Raw.Offset + n.Raw.Length)
		} else {
			table = keys
		}
		if len(keys) == 1 && keys[0] == "mcp_servers" && n.Kind == unstable.KeyValue && n.Value().Kind == unstable.InlineTable {
			// Inline parent tables have no independent section boundaries.
			for child := n.Value().Child(); child != nil; child = child.Next() {
				it := child.Key()
				if !it.Next() || string(it.Node().Data) != name {
					continue
				}
				start, stop := int(child.Raw.Offset), int(child.Raw.Offset+child.Raw.Length)
				// TOML 1.1 permits trailing commas, but keep 1.0 syntax
				// when removing the last entry of a single-line table.
				if child.Next() != nil {
					comma := bytes.IndexByte(raw[stop:child.Next().Raw.Offset], ',')
					if comma < 0 {
						return nil, ErrUnsupported
					}
					stop += comma + 1
				} else if child != n.Value().Child() {
					comma := bytes.LastIndexByte(raw[cursor:start], ',')
					if comma < 0 {
						return nil, ErrUnsupported
					}
					start = cursor + comma
				}
				next = append(next, raw[cursor:start]...)
				cursor = stop
			}
			continue
		}
		if len(keys) < 2 || keys[0] != "mcp_servers" || keys[1] != name {
			continue
		}
		start := bytes.LastIndexByte(raw[:first], '\n') + 1
		if end < first || start < cursor || end > len(raw) {
			return nil, ErrUnsupported
		}
		next = append(next, raw[cursor:start]...)
		if nl := bytes.IndexByte(raw[end:], '\n'); nl >= 0 {
			cursor = end + nl + 1
		} else {
			cursor = len(raw)
		}
	}
	if p.Error() != nil || cursor == 0 {
		return nil, ErrUnsupported
	}
	next = append(next, raw[cursor:]...)
	// Reject any edit that would also change a neighboring table or key.
	before, after := map[string]any{}, map[string]any{}
	if toml.Unmarshal(raw, &before) != nil || toml.Unmarshal(next, &after) != nil {
		return nil, ErrUnsupported
	}
	servers, ok := before["mcp_servers"].(map[string]any)
	if !ok || servers[name] == nil {
		return nil, ErrUnsupported
	}
	delete(servers, name)
	if len(servers) == 0 && after["mcp_servers"] == nil {
		delete(before, "mcp_servers")
	}
	if !reflect.DeepEqual(before, after) {
		return nil, ErrUnsupported
	}
	return next, nil
}
