package profile

import (
	"slices"
	"strings"
)

// MergeEnv merges KEY=VALUE environment variable layers in order. Later layers
// override earlier values for the same key without leaving duplicate entries.
func MergeEnv(layers ...[]string) []string {
	var order []string
	values := map[string]string{}
	for _, layer := range layers {
		for _, kv := range layer {
			k, v, ok := strings.Cut(kv, "=")
			if !ok {
				continue
			}
			k = strings.TrimSpace(k)
			if k == "" {
				continue
			}
			if _, exists := values[k]; !exists {
				order = append(order, k)
			}
			values[k] = v
		}
	}
	if len(order) == 0 {
		return nil
	}
	out := make([]string, 0, len(order))
	for _, k := range order {
		out = append(out, k+"="+values[k])
	}
	return out
}

// MapToEnv converts a profile's env map into a deterministic sorted KEY=VALUE slice.
func MapToEnv(m map[string]string) []string {
	if len(m) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		if trimmed := strings.TrimSpace(k); trimmed != "" {
			keys = append(keys, trimmed)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	slices.Sort(keys)
	keys = slices.Compact(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+"="+m[k])
	}
	return out
}

// EnvValue returns the effective value of key from env (last definition wins).
func EnvValue(env []string, key string) string {
	prefix := key + "="
	val := ""
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, prefix); ok {
			val = v
		}
	}
	return val
}

// WithoutEnvKeys returns a copy of env with any matching keys removed.
func WithoutEnvKeys(env []string, keys ...string) []string {
	if len(env) == 0 || len(keys) == 0 {
		return append([]string(nil), env...)
	}
	drop := make(map[string]bool, len(keys))
	for _, k := range keys {
		drop[k] = true
	}
	out := make([]string, 0, len(env))
	for _, kv := range env {
		k, _, ok := strings.Cut(kv, "=")
		if ok && drop[strings.TrimSpace(k)] {
			continue
		}
		out = append(out, kv)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// EnvWithDir returns env merged with dirKey=dir when dir is non-empty.
func EnvWithDir(env []string, dirKey, dir string) []string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return MergeEnv(env)
	}
	return MergeEnv(env, []string{dirKey + "=" + dir})
}
