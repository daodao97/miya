package projection

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	codex "miya/internal/agent/codex/native"
)

func TestActivityPreservesLegacyNativeWireFields(t *testing.T) {
	item := codex.Item{ID: "item-1", Type: "mcpToolCall", Cwd: "/workspace", Phase: "commentary",
		Server: "miya", Tool: "memory", Arguments: json.RawMessage(`{"query":"task"}`),
		Result: json.RawMessage(`{"ok":true}`), ReceiverThreadIDs: []string{"child-1"},
		AggregatedOutput: "preserved legacy output"}
	want, err := json.Marshal(item)
	if err != nil {
		t.Fatal(err)
	}
	activity := Activity(item)
	got, err := json.Marshal(activity)
	if err != nil {
		t.Fatal(err)
	}
	var a, b any
	if json.Unmarshal(want, &a) != nil || json.Unmarshal(got, &b) != nil || !reflect.DeepEqual(a, b) {
		t.Fatalf("legacy item fields changed:\nold %s\nnew %s", want, got)
	}
	activity.Phase, activity.Tool = "", "updated"
	got, err = json.Marshal(activity)
	if err != nil {
		t.Fatal(err)
	}
	var restored codex.Item
	if err := json.Unmarshal(got, &restored); err != nil || restored.Phase != "" || restored.Tool != "updated" || restored.AggregatedOutput != item.AggregatedOutput {
		t.Fatalf("metadata update lost compatibility fields: %+v, %v", restored, err)
	}
}

func TestImageGenerationProjectsImagesAndDropsBase64Wire(t *testing.T) {
	var pngBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.SetRGBA(0, 0, color.RGBA{R: 20, G: 120, B: 240, A: 255})
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	savedPath := filepath.Join(t.TempDir(), "generated.png")
	if err := os.WriteFile(savedPath, pngBuf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	b64 := base64.StdEncoding.EncodeToString(pngBuf.Bytes())
	rawResult, _ := json.Marshal(b64)

	t.Run("savedPath preferred and base64 stripped from wire", func(t *testing.T) {
		item := codex.Item{
			ID:        "img-1",
			Type:      "imageGeneration",
			Status:    "completed",
			SavedPath: savedPath,
			Result:    rawResult,
		}
		m, ok := ItemMessage(item)
		if !ok || m.Role != "tool" {
			t.Fatalf("unexpected message: ok=%v %+v", ok, m)
		}
		if len(m.Images) != 1 || !strings.HasPrefix(m.Images[0], "file://") || !strings.HasSuffix(m.Images[0], "generated.png") {
			t.Fatalf("expected file:// savedPath URI in Images, got %+v", m.Images)
		}
		if !strings.Contains(m.Content, savedPath) {
			t.Fatalf("content should retain savedPath: %q", m.Content)
		}
		wire, err := json.Marshal(m.Item)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(wire), b64) {
			t.Fatalf("Activity wire retained base64 result blob (%d bytes)", len(wire))
		}
	})

	t.Run("base64 result fallback when savedPath absent", func(t *testing.T) {
		item := codex.Item{
			ID:     "img-2",
			Type:   "imageGeneration",
			Status: "completed",
			Result: rawResult,
		}
		m, ok := ItemMessage(item)
		if !ok || len(m.Images) != 1 || !strings.HasPrefix(m.Images[0], "file://") {
			t.Fatalf("expected cached file:// URI from base64 result, got ok=%v images=%+v", ok, m.Images)
		}
		wire, err := json.Marshal(m.Item)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(wire), b64) {
			t.Fatalf("Activity wire retained base64 result blob (%d bytes)", len(wire))
		}
	})
}
