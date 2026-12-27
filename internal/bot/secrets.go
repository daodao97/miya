package bot

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"miya/internal/fsutil"
)

const secretsFileName = "channel-secrets.json"

// ChannelSecrets holds credentials for one bot channel. It is never included in
// bots.json, bot.View, svcproto.State, or phoneproto.State.
type ChannelSecrets struct {
	BotToken string `json:"botToken,omitempty"`
	AppToken string `json:"appToken,omitempty"`
}

// SecretStore keeps bot channel credentials in a 0600 private file inside the
// host's bots directory.
type SecretStore struct {
	mu   sync.Mutex
	path string
	data map[string]ChannelSecrets
}

func NewSecretStore(root string) *SecretStore {
	if root == "" {
		root = DefaultDir()
	}
	s := &SecretStore{
		path: filepath.Join(root, secretsFileName),
		data: map[string]ChannelSecrets{},
	}
	_ = s.load()
	return s
}

func secretKey(botID, channelID string) string {
	return botID + "/" + channelID
}

func (s *SecretStore) load() error {
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var m map[string]ChannelSecrets
	if err := json.Unmarshal(raw, &m); err != nil {
		return err
	}
	if m != nil {
		s.data = m
	}
	return nil
}

func (s *SecretStore) Get(botID, channelID string) (ChannelSecrets, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.data[secretKey(botID, channelID)]
	return v, ok
}

func (s *SecretStore) HasToken(botID, channelID string) bool {
	v, ok := s.Get(botID, channelID)
	return ok && (v.BotToken != "" || v.AppToken != "")
}

func (s *SecretStore) Put(botID, channelID string, sec ChannelSecrets) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data == nil {
		s.data = map[string]ChannelSecrets{}
	}
	s.data[secretKey(botID, channelID)] = sec
	return fsutil.WritePrivateJSON(s.path, s.data)
}

func (s *SecretStore) Delete(botID, channelID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.data, secretKey(botID, channelID))
	return fsutil.WritePrivateJSON(s.path, s.data)
}

func (s *SecretStore) DeleteBot(botID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	prefix := botID + "/"
	changed := false
	for k := range s.data {
		if len(k) > len(prefix) && k[:len(prefix)] == prefix {
			delete(s.data, k)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return fsutil.WritePrivateJSON(s.path, s.data)
}
