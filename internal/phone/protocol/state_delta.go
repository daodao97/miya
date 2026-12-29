package protocol

import (
	"bytes"
	"encoding/json"
	"errors"

	"miya/internal/chat/model"
)

var errStateDeltaMismatch = errors.New("protocol: state delta mismatch")

// StateDelta carries only the top-level sections and project thread lists of
// State that changed since the previous snapshot on the same phoneSession.
// A nil raw field leaves the phone's existing section untouched.
type StateDelta struct {
	Scalars          json.RawMessage       `json:"scalars,omitempty"`
	AgentUIs         json.RawMessage       `json:"agentUIs,omitempty"`
	Collaboration    json.RawMessage       `json:"collaboration,omitempty"`
	Bots             json.RawMessage       `json:"bots,omitempty"`
	BotThreads       map[string][]byte     `json:"botThreads,omitempty"`
	RemovedBots      []string              `json:"removedBots,omitempty"`
	Translation      json.RawMessage       `json:"translation,omitempty"`
	Translating      json.RawMessage       `json:"translating,omitempty"`
	ProjectsFull     json.RawMessage       `json:"projectsFull,omitempty"`
	ProjectPatches   []ProjectThreadsPatch `json:"projectPatches,omitempty"`
	CompletionUnread json.RawMessage       `json:"completionUnread,omitempty"`
	Waiting          json.RawMessage       `json:"waiting,omitempty"`
	WaitingVersions  json.RawMessage       `json:"waitingVersions,omitempty"`
	Approvals        json.RawMessage       `json:"approvals,omitempty"`
	Agents           json.RawMessage       `json:"agents,omitempty"`
	PairedComputers  json.RawMessage       `json:"pairedComputers,omitempty"`
	Profiles         json.RawMessage       `json:"profiles,omitempty"`
	ProfileDefaults  json.RawMessage       `json:"profileDefaults,omitempty"`
	Quotas           json.RawMessage       `json:"quotas,omitempty"`
	Notifications    json.RawMessage       `json:"notifications,omitempty"`
}

// IndexedThread updates a single changed thread summary at Index within a
// project's thread list when the list length is unchanged.
type IndexedThread struct {
	Index  int          `json:"i"`
	Thread model.Thread `json:"t"`
}

// ProjectThreadsPatch updates one project inside State.Projects without
// retransmitting unchanged projects or unchanged thread summaries.
type ProjectThreadsPatch struct {
	Index          int             `json:"index"`
	Path           string          `json:"path"`
	Name           string          `json:"name"`
	Current        bool            `json:"current,omitempty"`
	ThreadCount    int             `json:"threadCount"`
	ChangedThreads []IndexedThread `json:"changedThreads,omitempty"`
	FullThreads    []model.Thread  `json:"fullThreads,omitempty"`
}

type stateScalars struct {
	TurnControls        bool   `json:"turnControls,omitempty"`
	SendReceipts        bool   `json:"sendReceipts,omitempty"`
	ProfileRetry        bool   `json:"profileRetry,omitempty"`
	DesktopWindows      bool   `json:"desktopWindows,omitempty"`
	DesktopControl      bool   `json:"desktopControl,omitempty"`
	DesktopVoice        bool   `json:"desktopVoice,omitempty"`
	MemoryRevision      uint64 `json:"memoryRevision,omitempty"`
	BotsRevision        uint64 `json:"botsRevision,omitempty"`
	AutomationRevision  uint64 `json:"automationRevision,omitempty"`
	BotsSupported       bool   `json:"botsSupported,omitempty"`
	TranslationRevision uint64 `json:"translationRevision,omitempty"`
	Memory              bool   `json:"memory,omitempty"`
	ReferenceSource     string `json:"referenceSource"`
	Files               bool   `json:"files,omitempty"`
	ProjectIcons        bool   `json:"projectIcons,omitempty"`
	ProjectIconsShown   *bool  `json:"projectIconsShown,omitempty"`
	ProjectGit          bool   `json:"projectGit,omitempty"`
	ProjectGitReview    bool   `json:"projectGitReview,omitempty"`
	RemoteFiles         bool   `json:"remoteFiles,omitempty"`
	WebPorts            bool   `json:"webPorts,omitempty"`
	Runtime             bool   `json:"runtime,omitempty"`
	WebServices         bool   `json:"webServices,omitempty"`
	FileReferences      bool   `json:"fileReferences,omitempty"`
	AutomationWebhook   bool   `json:"automationWebhook,omitempty"`
	AutomationBriefing  bool   `json:"automationBriefing,omitempty"`
	AutomationReview    bool   `json:"automationReview,omitempty"`
	Automations         bool   `json:"automations,omitempty"`
	AutomationRun       bool   `json:"automationRun,omitempty"`
	AutomationCreate    bool   `json:"automationCreate,omitempty"`
	Translate           bool   `json:"translate,omitempty"`
	Status              string `json:"status"`
	Agent               string `json:"agent"`
	Model               string `json:"model"`
	Effort              string `json:"effort"`
}

func extractScalars(s State) stateScalars {
	return stateScalars{
		TurnControls:        s.TurnControls,
		SendReceipts:        s.SendReceipts,
		ProfileRetry:        s.ProfileRetry,
		DesktopWindows:      s.DesktopWindows,
		DesktopControl:      s.DesktopControl,
		DesktopVoice:        s.DesktopVoice,
		MemoryRevision:      s.MemoryRevision,
		BotsRevision:        s.BotsRevision,
		AutomationRevision:  s.AutomationRevision,
		BotsSupported:       s.BotsSupported,
		TranslationRevision: s.TranslationRevision,
		Memory:              s.Memory,
		ReferenceSource:     s.ReferenceSource,
		Files:               s.Files,
		ProjectIcons:        s.ProjectIcons,
		ProjectIconsShown:   s.ProjectIconsShown,
		ProjectGit:          s.ProjectGit,
		ProjectGitReview:    s.ProjectGitReview,
		RemoteFiles:         s.RemoteFiles,
		WebPorts:            s.WebPorts,
		Runtime:             s.Runtime,
		WebServices:         s.WebServices,
		FileReferences:      s.FileReferences,
		AutomationWebhook:   s.AutomationWebhook,
		AutomationBriefing:  s.AutomationBriefing,
		AutomationReview:    s.AutomationReview,
		Automations:         s.Automations,
		AutomationRun:       s.AutomationRun,
		AutomationCreate:    s.AutomationCreate,
		Translate:           s.Translate,
		Status:              s.Status,
		Agent:               s.Agent,
		Model:               s.Model,
		Effort:              s.Effort,
	}
}

func applyScalars(s *State, sc stateScalars) {
	s.TurnControls = sc.TurnControls
	s.SendReceipts = sc.SendReceipts
	s.ProfileRetry = sc.ProfileRetry
	s.DesktopWindows = sc.DesktopWindows
	s.DesktopControl = sc.DesktopControl
	s.DesktopVoice = sc.DesktopVoice
	s.MemoryRevision = sc.MemoryRevision
	s.BotsRevision = sc.BotsRevision
	s.AutomationRevision = sc.AutomationRevision
	s.BotsSupported = sc.BotsSupported
	s.TranslationRevision = sc.TranslationRevision
	s.Memory = sc.Memory
	s.ReferenceSource = sc.ReferenceSource
	s.Files = sc.Files
	s.ProjectIcons = sc.ProjectIcons
	s.ProjectIconsShown = sc.ProjectIconsShown
	s.ProjectGit = sc.ProjectGit
	s.ProjectGitReview = sc.ProjectGitReview
	s.RemoteFiles = sc.RemoteFiles
	s.WebPorts = sc.WebPorts
	s.Runtime = sc.Runtime
	s.WebServices = sc.WebServices
	s.FileReferences = sc.FileReferences
	s.AutomationWebhook = sc.AutomationWebhook
	s.AutomationBriefing = sc.AutomationBriefing
	s.AutomationReview = sc.AutomationReview
	s.Automations = sc.Automations
	s.AutomationRun = sc.AutomationRun
	s.AutomationCreate = sc.AutomationCreate
	s.Translate = sc.Translate
	s.Status = sc.Status
	s.Agent = sc.Agent
	s.Model = sc.Model
	s.Effort = sc.Effort
}

func diffRawJSON(prev, next any) json.RawMessage {
	a, err1 := json.Marshal(prev)
	b, err2 := json.Marshal(next)
	if err1 != nil || err2 != nil || bytes.Equal(a, b) {
		return nil
	}
	return b
}

// ComputeStateDelta computes a compact StateDelta from prev to next. When
// changed is false, prev and next are wire-identical. When useFull is true,
// sending the full State JSON is smaller or safer than sending the delta.
func ComputeStateDelta(prev, next State, fullNextJSON []byte) (deltaJSON []byte, changed bool, useFull bool) {
	var d StateDelta
	anyChanged := false
	mark := func(raw json.RawMessage, dst *json.RawMessage) {
		if raw != nil {
			*dst = raw
			anyChanged = true
		}
	}

	mark(diffRawJSON(extractScalars(prev), extractScalars(next)), &d.Scalars)
	mark(diffRawJSON(prev.AgentUIs, next.AgentUIs), &d.AgentUIs)
	mark(diffRawJSON(prev.Collaboration, next.Collaboration), &d.Collaboration)
	mark(diffRawJSON(prev.Bots, next.Bots), &d.Bots)
	mark(diffRawJSON(prev.Translation, next.Translation), &d.Translation)
	mark(diffRawJSON(prev.Translating, next.Translating), &d.Translating)
	mark(diffRawJSON(prev.CompletionUnread, next.CompletionUnread), &d.CompletionUnread)
	mark(diffRawJSON(prev.Waiting, next.Waiting), &d.Waiting)
	mark(diffRawJSON(prev.WaitingVersions, next.WaitingVersions), &d.WaitingVersions)
	mark(diffRawJSON(prev.Approvals, next.Approvals), &d.Approvals)
	mark(diffRawJSON(prev.Agents, next.Agents), &d.Agents)
	mark(diffRawJSON(prev.PairedComputers, next.PairedComputers), &d.PairedComputers)
	mark(diffRawJSON(prev.Profiles, next.Profiles), &d.Profiles)
	mark(diffRawJSON(prev.ProfileDefaults, next.ProfileDefaults), &d.ProfileDefaults)
	mark(diffRawJSON(prev.Quotas, next.Quotas), &d.Quotas)
	mark(diffRawJSON(prev.Notifications, next.Notifications), &d.Notifications)

	// Diff BotThreads per home path.
	for k := range prev.BotThreads {
		if _, ok := next.BotThreads[k]; !ok {
			d.RemovedBots = append(d.RemovedBots, k)
			anyChanged = true
		}
	}
	for k, nextList := range next.BotThreads {
		prevList, existed := prev.BotThreads[k]
		if !existed {
			if raw, err := json.Marshal(nextList); err == nil {
				if d.BotThreads == nil {
					d.BotThreads = make(map[string][]byte)
				}
				d.BotThreads[k] = raw
				anyChanged = true
			}
			continue
		}
		if raw := diffRawJSON(prevList, nextList); raw != nil {
			if d.BotThreads == nil {
				d.BotThreads = make(map[string][]byte)
			}
			d.BotThreads[k] = raw
			anyChanged = true
		}
	}

	// Diff Projects per project path; when project order matches, patch only
	// projects that changed and only the changed thread summaries within them.
	sameProjectOrder := len(prev.Projects) == len(next.Projects)
	if sameProjectOrder {
		for i := range prev.Projects {
			if prev.Projects[i].Path != next.Projects[i].Path {
				sameProjectOrder = false
				break
			}
		}
	}
	if !sameProjectOrder {
		mark(diffRawJSON(prev.Projects, next.Projects), &d.ProjectsFull)
	} else {
		for i := range next.Projects {
			pp, np := prev.Projects[i], next.Projects[i]
			metaChanged := pp.Name != np.Name || pp.Current != np.Current
			if len(pp.Threads) == len(np.Threads) {
				var changedThreads []IndexedThread
				for ti := range np.Threads {
					if diffRawJSON(pp.Threads[ti], np.Threads[ti]) != nil {
						changedThreads = append(changedThreads, IndexedThread{Index: ti, Thread: np.Threads[ti]})
					}
				}
				if !metaChanged && len(changedThreads) == 0 {
					continue
				}
				patch := ProjectThreadsPatch{
					Index:       i,
					Path:        np.Path,
					Name:        np.Name,
					Current:     np.Current,
					ThreadCount: len(np.Threads),
				}
				if len(changedThreads)*2 <= len(np.Threads) {
					patch.ChangedThreads = changedThreads
				} else {
					patch.FullThreads = np.Threads
				}
				d.ProjectPatches = append(d.ProjectPatches, patch)
				anyChanged = true
			} else {
				d.ProjectPatches = append(d.ProjectPatches, ProjectThreadsPatch{
					Index:       i,
					Path:        np.Path,
					Name:        np.Name,
					Current:     np.Current,
					ThreadCount: len(np.Threads),
					FullThreads: np.Threads,
				})
				anyChanged = true
			}
		}
	}

	if !anyChanged {
		return nil, false, false
	}
	encoded, err := json.Marshal(d)
	if err != nil {
		return nil, true, true
	}
	if len(fullNextJSON) > 0 && len(encoded) >= (len(fullNextJSON)*3)/4 {
		return nil, true, true
	}
	return encoded, true, false
}

// ApplyStateDelta applies raw StateDelta JSON onto base and returns the updated
// State snapshot without mutating base's backing slices or maps.
func ApplyStateDelta(base State, raw []byte) (State, error) {
	var d StateDelta
	if err := json.Unmarshal(raw, &d); err != nil {
		return base, err
	}
	out := base
	if d.Scalars != nil {
		var sc stateScalars
		if err := json.Unmarshal(d.Scalars, &sc); err != nil {
			return base, err
		}
		applyScalars(&out, sc)
	}
	if d.AgentUIs != nil {
		out.AgentUIs = nil
		if err := json.Unmarshal(d.AgentUIs, &out.AgentUIs); err != nil {
			return base, err
		}
	}
	if d.Collaboration != nil {
		out.Collaboration = nil
		if err := json.Unmarshal(d.Collaboration, &out.Collaboration); err != nil {
			return base, err
		}
	}
	if d.Bots != nil {
		out.Bots = nil
		if err := json.Unmarshal(d.Bots, &out.Bots); err != nil {
			return base, err
		}
	}
	if len(d.RemovedBots) > 0 || len(d.BotThreads) > 0 {
		nextMap := make(map[string][]model.Thread, len(out.BotThreads)+len(d.BotThreads))
		for k, v := range out.BotThreads {
			nextMap[k] = v
		}
		for _, k := range d.RemovedBots {
			delete(nextMap, k)
		}
		for k, rawThreads := range d.BotThreads {
			var list []model.Thread
			if err := json.Unmarshal(rawThreads, &list); err != nil {
				return base, err
			}
			nextMap[k] = list
		}
		if len(nextMap) == 0 && base.BotThreads == nil {
			out.BotThreads = nil
		} else {
			out.BotThreads = nextMap
		}
	}
	if d.Translation != nil {
		out.Translation = nil
		if err := json.Unmarshal(d.Translation, &out.Translation); err != nil {
			return base, err
		}
	}
	if d.Translating != nil {
		out.Translating = nil
		if err := json.Unmarshal(d.Translating, &out.Translating); err != nil {
			return base, err
		}
	}
	if d.ProjectsFull != nil {
		out.Projects = nil
		if err := json.Unmarshal(d.ProjectsFull, &out.Projects); err != nil {
			return base, err
		}
	} else if len(d.ProjectPatches) > 0 {
		projects := append([]model.ProjectSnapshot(nil), out.Projects...)
		for _, patch := range d.ProjectPatches {
			if patch.Index < 0 || patch.Index >= len(projects) || projects[patch.Index].Path != patch.Path {
				return base, errStateDeltaMismatch
			}
			cur := projects[patch.Index]
			cur.Name = patch.Name
			cur.Current = patch.Current
			if patch.FullThreads != nil || patch.ThreadCount == 0 {
				cur.Threads = patch.FullThreads
			} else if len(cur.Threads) == patch.ThreadCount {
				threads := append([]model.Thread(nil), cur.Threads...)
				for _, ct := range patch.ChangedThreads {
					if ct.Index < 0 || ct.Index >= len(threads) {
						return base, errStateDeltaMismatch
					}
					threads[ct.Index] = ct.Thread
				}
				cur.Threads = threads
			} else {
				return base, errStateDeltaMismatch
			}
			projects[patch.Index] = cur
		}
		out.Projects = projects
	}
	if d.CompletionUnread != nil {
		out.CompletionUnread = nil
		if err := json.Unmarshal(d.CompletionUnread, &out.CompletionUnread); err != nil {
			return base, err
		}
	}
	if d.Waiting != nil {
		out.Waiting = nil
		if err := json.Unmarshal(d.Waiting, &out.Waiting); err != nil {
			return base, err
		}
	}
	if d.WaitingVersions != nil {
		out.WaitingVersions = nil
		if err := json.Unmarshal(d.WaitingVersions, &out.WaitingVersions); err != nil {
			return base, err
		}
	}
	if d.Approvals != nil {
		out.Approvals = nil
		if err := json.Unmarshal(d.Approvals, &out.Approvals); err != nil {
			return base, err
		}
	}
	if d.Agents != nil {
		out.Agents = nil
		if err := json.Unmarshal(d.Agents, &out.Agents); err != nil {
			return base, err
		}
	}
	if d.PairedComputers != nil {
		out.PairedComputers = nil
		if err := json.Unmarshal(d.PairedComputers, &out.PairedComputers); err != nil {
			return base, err
		}
	}
	if d.Profiles != nil {
		out.Profiles = nil
		if err := json.Unmarshal(d.Profiles, &out.Profiles); err != nil {
			return base, err
		}
	}
	if d.ProfileDefaults != nil {
		out.ProfileDefaults = nil
		if err := json.Unmarshal(d.ProfileDefaults, &out.ProfileDefaults); err != nil {
			return base, err
		}
	}
	if d.Quotas != nil {
		out.Quotas = nil
		if err := json.Unmarshal(d.Quotas, &out.Quotas); err != nil {
			return base, err
		}
	}
	if d.Notifications != nil {
		out.Notifications = base.Notifications
		if err := json.Unmarshal(d.Notifications, &out.Notifications); err != nil {
			return base, err
		}
	}
	return out, nil
}
