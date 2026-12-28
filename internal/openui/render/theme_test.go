package render

import "testing"

func TestIsKnownIconName(t *testing.T) {
	yes := []string{"check", "globe", "clock", "star", "check-circle", "map-pin", "alert-triangle", "lightbulb", "minus"}
	for _, name := range yes {
		if !isKnownIconName(name) {
			t.Errorf("isKnownIconName(%q) = false, want true", name)
		}
	}
	no := []string{"", "09:00", "✓", "1.", "•", "A", "X", "Globe", "Check", "🚀", "unknown-marker"}
	for _, raw := range no {
		if isKnownIconName(raw) {
			t.Errorf("isKnownIconName(%q) = true, want false", raw)
		}
	}
}
