//go:build miya_mobile_patch

package view

import "testing"

func TestTouchReplySelectionScrollsAcrossScreens(t *testing.T) {
	t.Run("down", func(t *testing.T) { testReplySelectionScroll(t, false, true) })
	t.Run("up", func(t *testing.T) { testReplySelectionScroll(t, true, true) })
}
