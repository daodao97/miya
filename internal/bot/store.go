package bot

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"miya/internal/fsutil"
)

const storeFileName = "bots.json"

type storeFile struct {
	Version          int   `json:"version"`
	DefaultDismissed bool  `json:"defaultDismissed,omitempty"`
	Bots             []Bot `json:"bots"`
}

// Store persists bot records in <root>/bots.json and manages each bot's home
// directory under <root>/<folder>/.
type Store struct {
	mu               sync.Mutex
	root             string
	bots             []Bot
	defaultDismissed bool
	now              func() time.Time
}

// NewStore opens or initializes a bot store at root.
func NewStore(root string) (*Store, error) {
	if root == "" {
		root = DefaultDir()
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	s := &Store{root: abs, now: time.Now}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) Root() string { return s.root }

func (s *Store) HomePath(b Bot) string {
	return filepath.Join(s.root, b.Folder)
}

func (s *Store) IsHomePath(path string) bool {
	return IsHomePathIn(s.root, path)
}

func (s *Store) load() error {
	path := filepath.Join(s.root, storeFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var doc storeFile
	if err := json.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("parse bots store: %w", err)
	}
	if doc.Version > FormatVersion {
		return fmt.Errorf("unsupported bots store version %d", doc.Version)
	}
	s.bots = doc.Bots
	s.defaultDismissed = doc.DefaultDismissed
	return nil
}

func (s *Store) saveLocked() error {
	doc := storeFile{Version: FormatVersion, DefaultDismissed: s.defaultDismissed, Bots: s.bots}
	if doc.Bots == nil {
		doc.Bots = []Bot{}
	}
	return fsutil.WritePrivateJSON(filepath.Join(s.root, storeFileName), doc)
}

func (s *Store) viewLocked(b Bot) View {
	home := s.HomePath(b)
	files := ReadHomeFiles(home)
	enabledChannels := 0
	for _, ch := range b.Channels {
		if ch.Enabled {
			enabledChannels++
		}
	}
	return View{
		ID:              b.ID,
		Builtin:         b.Builtin,
		Members:         append([]string(nil), b.Members...),
		Version:         b.Version,
		Name:            b.Name,
		Avatar:          b.Avatar,
		Folder:          b.Folder,
		HomePath:        home,
		Purpose:         PurposeFromSoul(files.Soul),
		Agent:           b.Agent,
		ProfileID:       b.ProfileID,
		Model:           b.Model,
		Effort:          b.Effort,
		Policy:          b.Policy,
		Paused:          b.Paused,
		FirstRun:        b.FirstRun,
		HomeServerID:    b.HomeServerID,
		HomeAgent:       b.HomeAgent,
		CanUndoMem:      HasMemoryUndo(home),
		LookAroundOn:    b.LookAround.Enabled,
		MemoryTidyOn:    b.MemoryTidy.Enabled,
		EnabledChannels: enabledChannels,
		CreatedAt:       b.CreatedAt,
		UpdatedAt:       b.UpdatedAt,
	}
}

// All returns a shallow copy of all stored Bot records.
func (s *Store) All() []Bot {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Bot, len(s.bots))
	copy(out, s.bots)
	return out
}

// List returns views of all configured bots, ordered by name.
func (s *Store) List() []View {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]View, 0, len(s.bots))
	for _, b := range s.bots {
		out = append(out, s.viewLocked(b))
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Builtin != out[j].Builtin {
			return out[i].Builtin
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

// Get looks up a bot by ID.
func (s *Store) Get(id string) (Bot, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, b := range s.bots {
		if b.ID == id {
			return b, true
		}
	}
	return Bot{}, false
}

// ByName looks up a bot by ID or case-insensitive name.
func (s *Store) ByName(selector string) (Bot, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	selector = strings.TrimSpace(selector)
	if selector == "" {
		return Bot{}, false
	}
	for _, b := range s.bots {
		if b.ID == selector {
			return b, true
		}
	}
	for _, b := range s.bots {
		if strings.EqualFold(b.Name, selector) {
			return b, true
		}
	}
	return Bot{}, false
}

// ByHomePath returns the bot whose home directory matches path.
func (s *Store) ByHomePath(path string) (Bot, bool) {
	if path == "" {
		return Bot{}, false
	}
	clean := normalizePath(path)
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, b := range s.bots {
		if normalizePath(s.HomePath(b)) == clean {
			return b, true
		}
	}
	return Bot{}, false
}

func normalizePath(path string) string {
	clean := filepath.Clean(path)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		return resolved
	}
	return clean
}

// Detail returns the bot's view along with its SOUL.md, MEMORY.md, and topic list.
func (s *Store) detailLocked(b Bot, home string) Detail {
	files := ReadHomeFiles(home)
	return Detail{
		Bot:          s.viewLocked(b),
		Soul:         files.Soul,
		Memory:       files.Memory,
		Rules:        files.Rules,
		MemoryTopics: files.Topics,
		Skills:       files.Skills,
		LookAround:   b.LookAround,
		MemoryTidy:   b.MemoryTidy,
	}
}

func (s *Store) commitDetailLocked(idx int, b Bot, home string) Detail {
	b.Version++
	b.UpdatedAt = s.now().UTC()
	s.bots[idx] = b
	_ = s.saveLocked()
	return s.detailLocked(b, home)
}

func (s *Store) Detail(id string) (Detail, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.indexLocked(id)
	if idx < 0 {
		return Detail{}, ErrNotFound
	}
	b := s.bots[idx]
	return s.detailLocked(b, s.HomePath(b)), nil
}

// Create creates a new bot record and initializes its home folder.
func (s *Store) Create(in CreateInput) (View, error) {
	name, err := ValidateName(in.Name)
	if err != nil {
		return View{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, existing := range s.bots {
		if strings.EqualFold(existing.Name, name) {
			return View{}, ErrNameExists
		}
	}
	if err := s.validateMembers(in.Members, ""); err != nil {
		return View{}, err
	}
	if len(in.Starters) > 4 {
		return View{}, fmt.Errorf("Too many starter roles")
	}
	for _, starter := range in.Starters {
		if _, err := ValidateName(starter.Name); err != nil {
			return View{}, err
		}
	}
	// Publish a template's roles and group together in one registry write.
	base := len(s.bots)
	var homes []string
	committed := false
	defer func() {
		if !committed {
			s.bots = s.bots[:base]
			for _, home := range homes {
				_ = os.RemoveAll(home)
			}
		}
	}()
	create := func(name, purpose, avatar string, members []string) (Bot, error) {
		folder := s.reserveFolderLocked(Slugify(name))
		now := s.now().UTC()
		b := Bot{
			ID:        newID(),
			Members:   members,
			Version:   1,
			Name:      name,
			Avatar:    NormalizeAvatar(avatar),
			Folder:    folder,
			Agent:     strings.TrimSpace(in.Agent),
			ProfileID: strings.TrimSpace(in.ProfileID),
			Model:     strings.TrimSpace(in.Model),
			Effort:    strings.TrimSpace(in.Effort),
			Policy:    strings.TrimSpace(in.Policy),
			FirstRun:  true,
			CreatedAt: now,
			UpdatedAt: now,
		}
		home := s.HomePath(b)
		if err := os.MkdirAll(s.root, 0700); err != nil {
			return Bot{}, err
		}
		if err := os.Mkdir(home, 0700); err != nil {
			return Bot{}, err
		}
		homes = append(homes, home)
		if err := EnsureHome(home, b, purpose); err != nil {
			return Bot{}, err
		}
		s.bots = append(s.bots, b)
		return b, nil
	}
	members := append([]string(nil), in.Members...)
	for _, starter := range in.Starters {
		roleName := strings.TrimSpace(starter.Name)
		if strings.EqualFold(roleName, name) {
			return View{}, ErrNameExists
		}
		for _, existing := range s.bots {
			if strings.EqualFold(existing.Name, roleName) {
				return View{}, ErrNameExists
			}
		}
		role, err := create(roleName, starter.Purpose, starter.Avatar, nil)
		if err != nil {
			return View{}, err
		}
		members = append(members, role.ID)
	}
	b, err := create(name, in.Purpose, in.Avatar, members)
	if err != nil {
		return View{}, err
	}
	if err := s.saveLocked(); err != nil {
		return View{}, err
	}
	committed = true
	return s.viewLocked(b), nil
}

func (s *Store) reserveFolderLocked(base string) string {
	used := map[string]bool{}
	for _, b := range s.bots {
		used[b.Folder] = true
	}
	candidate := base
	for i := 2; ; i++ {
		if !used[candidate] {
			// Also avoid colliding with a leftover directory owned by another bot.
			if err := assertOwnsHome(filepath.Join(s.root, candidate), ""); err == nil {
				if _, statErr := os.Stat(filepath.Join(s.root, candidate)); os.IsNotExist(statErr) {
					return candidate
				}
			}
		}
		candidate = fmt.Sprintf("%s-%d", base, i)
	}
}

// Update modifies a bot's metadata and persists both bots.json and its home bot.json.
func (s *Store) Update(in UpdateInput) (View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.indexLocked(in.ID)
	if idx < 0 {
		return View{}, ErrNotFound
	}
	b := s.bots[idx]
	if in.Version != 0 && in.Version != b.Version {
		return View{}, ErrVersion
	}
	if in.Members != nil {
		if len(b.Members) == 0 || len(*in.Members) == 0 {
			return View{}, fmt.Errorf("A group must keep at least one member")
		}
		if err := s.validateMembers(*in.Members, b.ID); err != nil {
			return View{}, err
		}
		b.Members = append([]string(nil), (*in.Members)...)
	}
	if in.Name != nil {
		name, err := ValidateName(*in.Name)
		if err != nil {
			return View{}, err
		}
		for i, other := range s.bots {
			if i != idx && strings.EqualFold(other.Name, name) {
				return View{}, ErrNameExists
			}
		}
		b.Name = name
	}
	if in.Avatar != nil {
		b.Avatar = NormalizeAvatar(*in.Avatar)
	}
	if in.Agent != nil {
		b.Agent = strings.TrimSpace(*in.Agent)
	}
	if in.ProfileID != nil {
		b.ProfileID = strings.TrimSpace(*in.ProfileID)
	}
	if in.Model != nil {
		b.Model = strings.TrimSpace(*in.Model)
	}
	if in.Effort != nil {
		b.Effort = strings.TrimSpace(*in.Effort)
	}
	if in.Policy != nil {
		b.Policy = strings.TrimSpace(*in.Policy)
	}
	if in.Paused != nil {
		b.Paused = *in.Paused
	}
	if in.MemoryTidy != nil {
		b.MemoryTidy.Enabled = *in.MemoryTidy
	}
	b.Version++
	b.UpdatedAt = s.now().UTC()
	if err := EnsureHome(s.HomePath(b), b, ""); err != nil {
		return View{}, err
	}
	prev := s.bots[idx]
	s.bots[idx] = b
	if err := s.saveLocked(); err != nil {
		s.bots[idx] = prev
		return View{}, err
	}
	return s.viewLocked(b), nil
}

// MarkFirstRunDone clears FirstRun after the bot handles its first owner turn.
func (s *Store) MarkFirstRunDone(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.indexLocked(id)
	if idx < 0 || !s.bots[idx].FirstRun {
		return nil
	}
	s.bots[idx].FirstRun = false
	s.bots[idx].Version++
	s.bots[idx].UpdatedAt = s.now().UTC()
	return s.saveLocked()
}

// SetHomeThread records (or clears, when serverID is empty) the bot's primary Home Chat.
func (s *Store) SetHomeThread(id, serverID, agent string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.indexLocked(id)
	if idx < 0 {
		return ErrNotFound
	}
	if s.bots[idx].HomeServerID == serverID && s.bots[idx].HomeAgent == agent {
		return nil
	}
	s.bots[idx].HomeServerID = serverID
	s.bots[idx].HomeAgent = agent
	s.bots[idx].Version++
	s.bots[idx].UpdatedAt = s.now().UTC()
	return s.saveLocked()
}

// SaveFiles updates SOUL.md and/or MEMORY.md for a bot.
func (s *Store) SaveFiles(in FilesUpdate) (Detail, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.indexLocked(in.ID)
	if idx < 0 {
		return Detail{}, ErrNotFound
	}
	b := s.bots[idx]
	home := s.HomePath(b)
	if err := EnsureHome(home, b, ""); err != nil {
		return Detail{}, err
	}
	if in.Soul != nil {
		if err := WriteSoul(home, *in.Soul); err != nil {
			return Detail{}, err
		}
	}
	if in.Memory != nil {
		if err := WriteMemory(home, *in.Memory); err != nil {
			return Detail{}, err
		}
	}
	if in.Rules != nil {
		if err := WriteRules(home, *in.Rules); err != nil {
			return Detail{}, err
		}
	}
	return s.commitDetailLocked(idx, b, home), nil
}

// EnsureDefault seeds the built-in coordinator bot on first launch when no
// bots exist and the user has not explicitly deleted the built-in bot.
func (s *Store) EnsureDefault(agent, profileID, policy string) (View, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.bots) > 0 || s.defaultDismissed {
		return View{}, false, nil
	}
	folder := s.reserveFolderLocked(Slugify(DefaultCoordinatorName))
	now := s.now().UTC()
	b := Bot{
		ID:        newID(),
		Builtin:   true,
		Version:   1,
		Name:      DefaultCoordinatorName,
		Avatar:    "blob:blue",
		Folder:    folder,
		Agent:     strings.TrimSpace(agent),
		ProfileID: strings.TrimSpace(profileID),
		Policy:    strings.TrimSpace(policy),
		FirstRun:  false,
		CreatedAt: now,
		UpdatedAt: now,
	}
	home := s.HomePath(b)
	if err := os.MkdirAll(s.root, 0o700); err != nil {
		return View{}, false, err
	}
	if err := os.Mkdir(home, 0o700); err != nil {
		return View{}, false, err
	}
	if err := EnsureHome(home, b, DefaultCoordinatorPurpose); err != nil {
		_ = os.RemoveAll(home)
		return View{}, false, err
	}
	s.bots = append(s.bots, b)
	if err := s.saveLocked(); err != nil {
		s.bots = s.bots[:len(s.bots)-1]
		_ = os.RemoveAll(home)
		return View{}, false, err
	}
	return s.viewLocked(b), true, nil
}

// AddRule appends a standing rule to a bot's RULES.md.
func (s *Store) AddRule(id, rule string) ([]string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.indexLocked(id)
	if idx < 0 {
		return nil, false, ErrNotFound
	}
	rules, added, err := AddRule(s.HomePath(s.bots[idx]), rule)
	if err != nil || !added {
		return rules, added, err
	}
	s.bots[idx].Version++
	s.bots[idx].UpdatedAt = s.now().UTC()
	_ = s.saveLocked()
	return rules, true, nil
}

// RemoveRule removes a standing rule from a bot's RULES.md.
func (s *Store) RemoveRule(id, selector string) ([]string, string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.indexLocked(id)
	if idx < 0 {
		return nil, "", false, ErrNotFound
	}
	rules, removedText, removed, err := RemoveRule(s.HomePath(s.bots[idx]), selector)
	if err != nil || !removed {
		return rules, removedText, removed, err
	}
	s.bots[idx].Version++
	s.bots[idx].UpdatedAt = s.now().UTC()
	_ = s.saveLocked()
	return rules, removedText, true, nil
}

// ForgetMemory removes lines matching fact from the bot's MEMORY.md.
func (s *Store) ForgetMemory(id, fact string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.indexLocked(id)
	if idx < 0 {
		return false, ErrNotFound
	}
	home := s.HomePath(s.bots[idx])
	removed, err := ForgetMemoryLine(home, fact)
	if err != nil || !removed {
		return removed, err
	}
	s.bots[idx].Version++
	s.bots[idx].UpdatedAt = s.now().UTC()
	_ = s.saveLocked()
	return true, nil
}

// UndoMemory restores the bot's previous MEMORY.md snapshot.
func (s *Store) UndoMemory(id string) (Detail, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.indexLocked(id)
	if idx < 0 {
		return Detail{}, ErrNotFound
	}
	b := s.bots[idx]
	home := s.HomePath(b)
	if err := UndoMemory(home); err != nil {
		return Detail{}, err
	}
	return s.commitDetailLocked(idx, b, home), nil
}

// UpdateLookAround saves a bot's LookAround settings and linked automation ID.
func (s *Store) UpdateLookAround(id string, cfg LookAroundConfig) (View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.indexLocked(id)
	if idx < 0 {
		return View{}, ErrNotFound
	}
	if strings.TrimSpace(cfg.Schedule) == "" {
		cfg.Schedule = DefaultLookAroundCron
	}
	s.bots[idx].LookAround = cfg
	s.bots[idx].Version++
	s.bots[idx].UpdatedAt = s.now().UTC()
	if err := s.saveLocked(); err != nil {
		return View{}, err
	}
	return s.viewLocked(s.bots[idx]), nil
}

// SaveChannel creates or updates one external channel config on a bot.
func (s *Store) SaveChannel(botID string, ch ChannelConfig) (ChannelConfig, View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.indexLocked(botID)
	if idx < 0 {
		return ChannelConfig{}, View{}, ErrNotFound
	}
	ch.Kind = strings.ToLower(strings.TrimSpace(ch.Kind))
	if ch.Kind != ChannelKindTelegram && ch.Kind != ChannelKindSlack && ch.Kind != ChannelKindWebot {
		return ChannelConfig{}, View{}, fmt.Errorf("Unsupported channel kind %q", ch.Kind)
	}
	ch.BaseURL = strings.TrimRight(strings.TrimSpace(ch.BaseURL), "/")
	if ch.Kind == ChannelKindWebot && ch.BaseURL == "" {
		ch.BaseURL = DefaultWebotURL
	}
	switch strings.ToLower(strings.TrimSpace(ch.SessionMode)) {
	case SessionModeShared:
		ch.SessionMode = SessionModeShared
	case SessionModePerChat:
		ch.SessionMode = SessionModePerChat
	default:
		ch.SessionMode = SessionModeAuto
	}
	if strings.TrimSpace(ch.Access) == "" {
		ch.Access = DefaultChannelAccess
	}
	ch.AllowedChats = cleanStringList(ch.AllowedChats)
	ch.AllowedUsers = cleanStringList(ch.AllowedUsers)
	b := &s.bots[idx]
	if ch.ID == "" {
		ch.ID = "ch_" + newID()[4:]
		b.Channels = append(b.Channels, ch)
	} else {
		replaced := false
		for i := range b.Channels {
			if b.Channels[i].ID == ch.ID {
				b.Channels[i] = ch
				replaced = true
				break
			}
		}
		if !replaced {
			b.Channels = append(b.Channels, ch)
		}
	}
	b.Version++
	b.UpdatedAt = s.now().UTC()
	if err := s.saveLocked(); err != nil {
		return ChannelConfig{}, View{}, err
	}
	return ch, s.viewLocked(*b), nil
}

// DeleteChannel removes a channel config from a bot.
func (s *Store) DeleteChannel(botID, channelID string) (View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.indexLocked(botID)
	if idx < 0 {
		return View{}, ErrNotFound
	}
	b := &s.bots[idx]
	kept := b.Channels[:0]
	for _, ch := range b.Channels {
		if ch.ID != channelID {
			kept = append(kept, ch)
		}
	}
	b.Channels = kept
	b.Version++
	b.UpdatedAt = s.now().UTC()
	if err := s.saveLocked(); err != nil {
		return View{}, err
	}
	return s.viewLocked(*b), nil
}

// Delete removes the bot record and optionally deletes its home folder.
func (s *Store) Delete(id string, removeFiles bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.indexLocked(id)
	if idx < 0 {
		return ErrNotFound
	}
	home := s.HomePath(s.bots[idx])
	wasBuiltin := s.bots[idx].Builtin
	s.bots = append(s.bots[:idx], s.bots[idx+1:]...)
	if wasBuiltin {
		s.defaultDismissed = true
	}
	if err := s.saveLocked(); err != nil {
		return err
	}
	if removeFiles && IsHomePathIn(s.root, home) {
		_ = os.RemoveAll(home)
	}
	return nil
}

func (s *Store) indexLocked(id string) int {
	for i, b := range s.bots {
		if b.ID == id {
			return i
		}
	}
	return -1
}

func cleanStringList(in []string) []string {
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, item := range in {
		item = strings.TrimSpace(item)
		if item != "" && !seen[item] {
			seen[item] = true
			out = append(out, item)
		}
	}
	return out
}
