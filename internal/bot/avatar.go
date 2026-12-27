package bot

import (
	"hash/fnv"
	"slices"
	"strings"
)

// AvatarSpec identifies a built-in geometric mascot avatar by shape and color
// (encoded as "<shape>:<color>", e.g. "blob:blue", or "initials" for plain letters).
type AvatarSpec struct {
	Shape string
	Color string
}

const AvatarInitials = "initials"

// AvatarShapes lists the curated built-in geometric bot silhouettes in picker order.
var AvatarShapes = []string{
	"blob",
	"squircle",
	"cloud",
	"clover",
	"flower",
	"star",
	"sparkle",
	"heart",
	"pebble",
	"bean",
	"capsule",
	"hex",
	"gem",
	"shield",
	"teardrop",
	"house",
}

// AvatarColors lists the curated Light/Dark adaptive avatar colors in picker order.
var AvatarColors = []string{
	"ink",
	"blue",
	"cyan",
	"green",
	"yellow",
	"orange",
	"red",
	"magenta",
	"violet",
	"brown",
	"gray",
}

// NormalizeAvatar validates and canonicalizes an avatar string. Empty returns "".
func NormalizeAvatar(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" {
		return ""
	}
	if raw == AvatarInitials {
		return AvatarInitials
	}
	shape, color, ok := strings.Cut(raw, ":")
	if !ok {
		if slices.Contains(AvatarShapes, raw) {
			return raw + ":ink"
		}
		return ""
	}
	if !slices.Contains(AvatarShapes, shape) {
		return ""
	}
	if !slices.Contains(AvatarColors, color) {
		color = "ink"
	}
	return shape + ":" + color
}

// ParseAvatar decodes raw into an AvatarSpec. If raw is empty or invalid, it
// deterministically picks a pleasant built-in shape and color from seed.
// Returns ok=false when raw explicitly requests AvatarInitials.
func ParseAvatar(raw, seed string, builtin bool) (AvatarSpec, bool) {
	norm := NormalizeAvatar(raw)
	if norm == AvatarInitials {
		return AvatarSpec{}, false
	}
	if norm != "" {
		shape, color, _ := strings.Cut(norm, ":")
		return AvatarSpec{Shape: shape, Color: color}, true
	}
	if builtin {
		return AvatarSpec{Shape: "blob", Color: "blue"}, true
	}
	return DefaultAvatarFor(seed), true
}

// DefaultAvatarFor deterministically maps a bot ID or name to a distinct
// geometric shape and vibrant color.
func DefaultAvatarFor(seed string) AvatarSpec {
	h := fnv.New32a()
	_, _ = h.Write([]byte(strings.ToLower(strings.TrimSpace(seed))))
	sum := h.Sum32()
	// Avoid gray/brown/ink for random defaults so bots stand out cleanly.
	vibrant := []string{"blue", "cyan", "green", "orange", "red", "magenta", "violet", "yellow"}
	shape := AvatarShapes[int(sum)%len(AvatarShapes)]
	color := vibrant[int(sum/uint32(len(AvatarShapes)))%len(vibrant)]
	return AvatarSpec{Shape: shape, Color: color}
}

// FormatAvatar encodes shape and color into the persisted avatar token.
func FormatAvatar(shape, color string) string {
	return NormalizeAvatar(shape + ":" + color)
}
