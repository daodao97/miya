package icloudsync

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/tailscale/tailcat"

	"miya/internal/remote"
	"miya/internal/service/workspaces"
)

type memoryBackend struct {
	mu   sync.Mutex
	data map[string][]byte
}

func newMemoryBackend() *memoryBackend {
	return &memoryBackend{data: map[string][]byte{}}
}

func (m *memoryBackend) key(service, account, group string) string {
	return service + "|" + account + "|" + group
}

func (m *memoryBackend) Read(service, account, group string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.data[m.key(service, account, group)]
	if !ok {
		return nil, ErrNotFound
	}
	return append([]byte(nil), b...), nil
}

func (m *memoryBackend) Write(service, account, group string, data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[m.key(service, account, group)] = append([]byte(nil), data...)
	return nil
}

func testLink(t *testing.T) (string, string) {
	t.Helper()
	id := tailcat.NewPrivateKey()
	id.Public.RegionID = 1
	link := remote.Link(id.Public.Addr())
	desktopID, err := workspaces.IDFromLink(link)
	if err != nil {
		t.Fatal(err)
	}
	return desktopID, link
}

func TestPublishMultiMacAndRetire(t *testing.T) {
	restore := SetBackend(newMemoryBackend())
	defer restore()

	now := time.Unix(1_700_000_000, 0)
	oldNow := nowFunc
	nowFunc = func() time.Time { return now }
	defer func() { nowFunc = oldNow }()

	id1, link1 := testLink(t)
	id2, link2 := testLink(t)

	if err := PublishDesktop(link1, "MacBook-Pro", []string{"MacBook-Pro.local:42430", "192.168.1.20:42430", "8.8.8.8:42430"}); err != nil {
		t.Fatalf("PublishDesktop mac1: %v", err)
	}
	now = now.Add(time.Second)
	if err := PublishDesktop(link2, "Mac-Studio", []string{"Mac-Studio.local:42430", "192.168.1.30:42430"}); err != nil {
		t.Fatalf("PublishDesktop mac2: %v", err)
	}

	reg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(reg.Items) != 2 {
		t.Fatalf("got %d items, want 2: %+v", len(reg.Items), reg.Items)
	}
	// Newest updated item comes first.
	if reg.Items[0].ID != id2 || reg.Items[1].ID != id1 {
		t.Fatalf("unexpected order: %+v", reg.Items)
	}
	if len(reg.Items[1].LANAddrs) != 2 || reg.Items[1].LANAddrs[0] != "MacBook-Pro.local:42430" || reg.Items[1].LANAddrs[1] != "192.168.1.20:42430" {
		t.Fatalf("mac1 LANAddrs = %v, want .local + private IP only", reg.Items[1].LANAddrs)
	}

	// Retiring mac1 tombstones it while keeping mac2 active.
	now = now.Add(time.Second)
	if err := RetireDesktop(id1); err != nil {
		t.Fatalf("RetireDesktop: %v", err)
	}
	reg, err = Load()
	if err != nil {
		t.Fatalf("Load after retire: %v", err)
	}
	var got1, got2 Desktop
	for _, item := range reg.Items {
		switch item.ID {
		case id1:
			got1 = item
		case id2:
			got2 = item
		}
	}
	if got1.Active() || got1.RemovedAt == 0 || got1.Link != "" {
		t.Fatalf("mac1 was not tombstoned: %+v", got1)
	}
	if !got2.Active() || got2.Link != link2 {
		t.Fatalf("mac2 affected by mac1 retirement: %+v", got2)
	}

	// Re-publishing mac1 with a newer timestamp revives it cleanly.
	now = now.Add(time.Second)
	if err := PublishDesktop(link1, "MacBook-Pro", []string{"192.168.1.25:42430"}); err != nil {
		t.Fatalf("republish mac1: %v", err)
	}
	reg, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if !reg.Items[0].Active() || reg.Items[0].ID != id1 || len(reg.Items[0].LANAddrs) != 1 || reg.Items[0].LANAddrs[0] != "192.168.1.25:42430" {
		t.Fatalf("republished mac1 = %+v", reg.Items[0])
	}
}

func TestIsolatedDisablesICloudSync(t *testing.T) {
	restore := SetBackend(newMemoryBackend())
	defer restore()
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())

	_, link := testLink(t)
	if err := PublishDesktop(link, "Dev-Mac", nil); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("PublishDesktop in isolated mode = %v, want ErrUnavailable", err)
	}
	if _, err := Load(); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Load in isolated mode = %v, want ErrUnavailable", err)
	}
}
