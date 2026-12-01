package mobile

import "testing"

func TestPendingTextIgnoresFileLines(t *testing.T) {
	if !samePendingText("看看这个\n📎 phone-123.mov", "看看这个") {
		t.Fatal("the desktop's line for a video kept the echo from matching")
	}
	if samePendingText("看看这个\n📎 a.mov", "别的") {
		t.Fatal("different texts matched")
	}
}
