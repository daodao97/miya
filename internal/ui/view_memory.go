package desktopui

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/async"
	"miya/internal/chat/model"
	"miya/internal/memory"
	"miya/internal/memory/manager"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

type MemoryUI struct {
	Scope, Project             string
	List                       manager.List
	LoadedAt                   time.Time
	Loading, Busy              bool
	Err                        string
	editing                    bool
	Id                         string
	Version                    uint64
	kind, Content, task, until string
	File                       string
	Promotion                  *manager.Promotion
	filter                     string
	confirmDelete              string // entry ID awaiting a second click
}

type MemoryNoticeUI struct {
	Entry    memory.Entry
	LoadedAt time.Time
	loading  bool
	err      string
}

func (app *App) memoryCall(op string, r manager.Request, done func(json.RawMessage, error)) {
	cc := app.C
	finish := func(v any, err error) {
		var raw json.RawMessage
		if err == nil && v != nil {
			raw, _ = json.Marshal(v)
		}
		done(raw, err)
	}
	if remote := cc.State().Remote; remote != nil {
		go func() {
			var raw json.RawMessage
			err := remote.Call(op, r, &raw)
			cc.Dispatch(func() { done(raw, err); app.Bump() })
		}()
		return
	}
	v, err := cc.Memories().Op(op, r)
	if d, ok := v.(async.Reply); ok && err == nil {
		go func() { v, err := d(); cc.Dispatch(func() { finish(v, err); app.Bump() }) }()
		return
	}
	finish(v, err)
}

func (app *App) LoadMemory() {
	m := &app.Memories
	if m.Loading {
		return
	}
	m.Loading = true
	project, scope := app.C.State().Cwd, m.Scope
	revision := app.C.State().MemoryRevision
	app.memoryCall("memoryList", manager.Request{Project: project, Scope: scope}, func(raw json.RawMessage, err error) {
		// Don't display a previous project's results after navigation.
		if app.C.State().Cwd != project || m.Scope != scope || revision != app.C.State().MemoryRevision {
			m.Loading = false
			return
		}
		m.Loading = false
		m.LoadedAt = time.Now()
		if err != nil {
			m.List = manager.List{}
			m.Err = err.Error()
			return
		}
		var next manager.List
		if err = json.Unmarshal(raw, &next); err != nil {
			m.Err = err.Error()
			return
		}
		m.List = next
		m.Err = ""
	})
}

func (app *App) memoryAction(op string, r manager.Request, done func(json.RawMessage)) {
	m := &app.Memories
	if m.Busy {
		return
	}
	m.Busy = true
	m.Err = ""
	app.memoryCall(op, r, func(raw json.RawMessage, err error) {
		m.Busy = false
		if err != nil {
			m.Err = err.Error()
			m.LoadedAt = time.Time{}
			return
		}
		app.MemoryNotes = nil // Bodies are ephemeral, never persisted with notices.
		m.LoadedAt = time.Time{}
		if done != nil {
			done(raw)
		}
	})
}

func (app *App) memoryView() {
	widgets.TimedView(app.track, func(after func(time.Duration)) {
		m := &app.Memories
		if m.Project != app.C.State().Cwd {
			*m = MemoryUI{Project: app.C.State().Cwd, Scope: "project", kind: "fact"}
		}
		rootProject := m.Scope != "user" && manager.RootProject(app.C.State().Cwd)
		if !rootProject && !m.Loading && time.Since(m.LoadedAt) > 5*time.Second {
			app.LoadMemory()
		}
		if m.Loading || m.List.Extraction.Pending > 0 {
			after(time.Second)
		}
		ui.Column().Style(s.Width(s.Fill), s.Gap(20)).Children(func() {
			widgets.SettingsHeader(tr("Shared memory"), tr("Saved locally and shared by Codex and Claude. Current instructions and project files take priority. Forgetting removes Miya's content, but not agent history or backups."), func() {
				scopeOpts := []widgets.Option[string]{
					{Value: "project", Label: tr("Current project")},
					{Value: "user", Label: tr("User preferences")},
				}
				widgets.SegmentedOption("scope", m.Scope, scopeOpts, func(el ui.Element) {
					el.Label(tr("Memory scope")).Disabled(m.Busy || m.editing)
				}, func(next string) {
					m.Scope = next
					m.List = manager.List{}
					m.LoadedAt = time.Time{}
					app.Bump()
				})
				widgets.SmallButton(tr("Refresh"), m.Loading || m.Busy).Key("refresh").OnClick(func() {
					defer app.Bump()
					app.LoadMemory()
				})
			})
			if rootProject {
				widgets.SettingsCard().Key("no-project").Children(func() {
					widgets.MutedText(tr("Open a project first. Project memory and its automatic settings belong to a project folder, not the filesystem root.")).Style(s.LineHeight(1.5))
				})
				return
			}
			// While editing, the form follows the header instead of the switches.
			if m.Scope != "user" && !m.editing {
				app.memorySettings()
			}
			if m.Err != "" {
				ui.Text(m.Err).Key("error").Style(s.FontSize(12), s.TextColor(widgets.Danger), s.Padding(0, 2, 0, 2)).Selectable().Style(widgets.Reveal)
			}
			if m.editing {
				app.memoryForm()
				return
			}
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				ui.Text(tr("Memories")).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(widgets.Ink), s.Padding(0, 2, 0, 2))
				filterSig := widgets.ValueSignal(&m.filter)
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.TextInput(filterSig).Placeholder(tr("Filter content, type, or status")).Key("filter").Label(tr("Filter memories")).Style(s.Grow(1))
					ui.PrimaryButton(tr("Add memory")).Key("new").Disabled(m.Busy).OnClick(func() {
						defer app.Bump()
						m.editing = true
						m.Id = ""
						m.Version = 0
						m.Content = ""
						m.task = ""
						m.until = ""
						m.kind = "fact"
						if m.Scope == "user" {
							m.kind = "preference"
						}
					})
				})
				ui.Dynamic(func() {
					visible := m.List.Entries
					if filter := strings.ToLower(filterSig.Get()); filter != "" {
						visible = nil
						for _, e := range m.List.Entries {
							if strings.Contains(strings.ToLower(e.Content+" "+e.Kind+" "+e.State), filter) {
								visible = append(visible, e)
							}
						}
					}
					switch {
					case len(m.List.Entries) == 0:
						widgets.SettingsCard().Key("empty").Children(func() {
							widgets.MutedText(tr("No memories yet. Add one here or explicitly ask an agent to remember something in a conversation.")).Style(s.LineHeight(1.5))
						})
					case len(visible) == 0:
						widgets.SettingsCard().Key("empty").Children(func() { widgets.MutedText(tr("No matching memories.")) })
					default:
						widgets.SettingsCard().Key("entries").Style(s.Padding(0)).Style(s.Gap(0)).Style(s.Overflow(s.Clip)).Children(func() {
							// Each memory, with the line above it, is a row keyed by its
							// id: those the filter hides or that are forgotten
							// collapse, and the rest slide.
							for i, e := range visible {
								ui.Column().Key("entry:" + e.ID).Style(s.Width(s.Fill)).Style(widgets.RowMotion).Children(func() {
									if i > 0 {
										ui.Box().Key("sep").Style(s.Width(s.Fill), s.Height(1), s.Background(widgets.Line))
									}
									app.memoryRow(e)
								})
							}
						})
					}
				})
			})
		})
	})
}

// memorySettings holds the current project's memory switches.
func (app *App) memorySettings() {

	m := &app.Memories
	busy := m.Busy || m.Loading
	enabled := !m.List.Settings.Disabled
	toggle := func(key, title, help string, on, disabled bool, set func(bool)) {
		widgets.SettingSwitch(key, title, help, on, disabled, set)
	}
	configure := func(settings memory.Settings) {
		if m.Busy {
			return
		}
		m.List.Settings = settings
		app.memoryAction("memoryConfigure", manager.Request{Project: app.C.State().Cwd, Settings: &settings}, nil)
		app.Bump()
	}
	rows := []func(){
		func() {
			toggle("enabled", tr("Use memory tools in this project"), tr("Allow agents to query, save, correct, and forget memories and use the automatic features below. Disabling this preserves existing memories, which you can still manage here."), enabled, busy, func(v bool) {
				settings := m.List.Settings
				settings.Disabled = !v
				configure(settings)
			})
		},
		func() {
			toggle("user-preferences", tr("Include user preferences in searches"), tr("Include cross-project preferences saved under User preferences, such as explanation language and personal habits, when searching this project's memory."), m.List.Settings.UseUserPreferences, busy, func(v bool) {
				settings := m.List.Settings
				settings.UseUserPreferences = v
				configure(settings)
			})
		},
		func() {
			toggle("auto-inject", tr("Automatically recall relevant memories when sending"), tr("Find relevant memories locally before sending and attach them to the current agent. Search does not call a model; attached content uses conversation context."), m.List.Settings.AutoInject, busy || !enabled, func(v bool) {
				settings := m.List.Settings
				settings.AutoInject = v
				configure(settings)
			})
		},
		func() {
			toggle("auto-extract", tr("Automatically extract memories after each turn"), tr("Save stable preferences, explicit decisions, and reusable lessons in the background, adding at most one entry per turn. Task progress is excluded and no chat notice is inserted. Edit or forget entries here. Uses the selected agent's quota."), m.List.Settings.AutoExtract, busy || !enabled || !m.List.ExtractorAvailable && !m.List.Settings.AutoExtract, func(v bool) {
				settings := m.List.Settings
				settings.AutoExtract = v
				configure(settings)
			})
			if len(m.List.Extractors) == 0 {
				widgets.MutedText(tr("This background service does not support choosing an extraction agent yet. Upgrade to configure it.")).Style(s.LineHeight(1.5))
			} else {
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(6)).Children(func() {
					ui.Text(tr("Extraction agent")).Style(s.FontSize(12), s.TextColor(widgets.Muted), s.Margin(0, 4, 0, 0))
					for _, option := range m.List.Extractors {
						agent := option.Agent
						button := widgets.Quiet().Key("extractor:"+agent).Style(s.Height(28)).Style(s.PaddingX(10)).Style(s.Gap(6)).Style(s.BorderWidth(1), s.BorderColor(widgets.Line)).Label(tr("Memory extraction agent: ") + model.AgentName(agent)).Disabled(busy)
						if agent == m.List.Settings.ExtractionAgent() {
							button.Style(s.Background(widgets.Chosen))
						}
						button.Children(func() {
							widgets.AgentIcon(agent, 14)
							ui.Text(model.AgentName(agent)).Style(s.FontSize(12))
							if !option.Available {
								ui.Text(tr("Not configured")).Style(s.FontSize(11), s.TextColor(widgets.Muted))
							}
						})
						button.OnClick(func() {
							defer app.Bump()
							if agent != m.List.Settings.ExtractionAgent() {
								settings := m.List.Settings
								settings.ExtractorAgent = agent
								configure(settings)
							}
						})
					}
				})
				if agent := m.List.Settings.ExtractionAgent(); agent != "" {
					usable := app.usableProfilesForAgent(agent)
					curPID := app.C.MemoryProfileID()
					if len(usable) > 1 || curPID != "" {
						ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(6)).Children(func() {
							ui.Text(tr("Extraction profile")).Style(s.FontSize(12), s.TextColor(widgets.Muted), s.Margin(0, 4, 0, 0))
							defBtn := widgets.Quiet().Key("memory-profile:default").Style(s.Height(28)).Style(s.PaddingX(10)).Style(s.BorderWidth(1), s.BorderColor(widgets.Line)).Label(tr("Default profile")).Disabled(busy)
							if curPID == "" {
								defBtn.Style(s.Background(widgets.Chosen))
							}
							defBtn.Children(func() {
								ui.Text(tr("Default profile")).Style(s.FontSize(12))
							})
							defBtn.OnClick(func() {
								defer app.Bump()
								app.C.SetMemoryProfileID("")
							})
							for _, pv := range usable {
								label := textutil.FirstNonEmpty(pv.Name, pv.ID)
								btn := widgets.Quiet().Key("memory-profile:"+pv.ID).Style(s.Height(28)).Style(s.PaddingX(10)).Style(s.BorderWidth(1), s.BorderColor(widgets.Line)).Label(label).Disabled(busy)
								if curPID == pv.ID {
									btn.Style(s.Background(widgets.Chosen))
								}
								btn.Children(func() {
									ui.Text(label).Style(s.FontSize(12))
								})
								btn.OnClick(func() {
									defer app.Bump()
									app.C.SetMemoryProfileID(pv.ID)
								})
							}
						})
					}
				}
				widgets.MutedText(tr("Saved per project, independently of the conversation agent. Uses the selected agent's default model.")).Style(s.LineHeight(1.5))
			}
			if !m.List.ExtractorAvailable {
				widgets.MutedText(tr("No available ") + model.AgentName(m.List.Settings.ExtractionAgent()) + tr(". Automatic extraction is unavailable.")).Style(s.LineHeight(1.5))
			}
		},
	}
	if cur := app.C.Current(); cur.ID != 0 {
		rows = append(rows, func() {
			toggle("session-memory", tr("Use automatic memory in this conversation"), tr("Follow the project's automatic recall and extraction settings. Disabling this only stops automatic features for this conversation; manual memory tools remain available."), !cur.MemoryDisabled, busy, func(v bool) {
				disabled := !v
				app.memoryAction("memorySessionConfigure", manager.Request{Project: app.C.State().Cwd, Thread: cur.ID, SessionDisabled: &disabled}, nil)
			})
		})
	}
	footnote := ""
	if status := m.List.Extraction; status.Pending+status.Completed+status.Failed > 0 {
		footnote = fmt.Sprintf(tr("Extraction: %d waiting · %d completed · %d skipped or failed · %d saved · %d rejected"), status.Pending, status.Completed, status.Failed, status.Accepted, status.Rejected)
		if status.LastError != "" {
			footnote += tr("\nLatest extraction issue: ") + status.LastError
			if status.LastDetail != "" {
				footnote += " (" + status.LastDetail + ")"
			}
		}
		if !status.PausedUntil.IsZero() {
			footnote += fmt.Sprintf(tr("\nAutomatic extraction is paused after repeated failures and resumes after %s."), status.PausedUntil.Local().Format("15:04"))
		}
	}
	if status := m.List.Extraction; status.ConsolidationError != "" {
		footnote += tr("\nLatest consolidation issue: ") + status.ConsolidationError
		if status.ConsolidationDetail != "" {
			footnote += " (" + status.ConsolidationDetail + ")"
		}
	} else if !status.ConsolidatedAt.IsZero() {
		footnote += fmt.Sprintf(tr("\nLatest consolidation: %s · %d merged · %d marked as conflicts"), status.ConsolidatedAt.Local().Format("01-02 15:04"), status.Merged, status.Conflicts)
	}
	footnote = strings.TrimPrefix(footnote, "\n")
	widgets.SettingsGroup(tr("Project settings"), footnote, rows...)
}

func (app *App) memoryRow(e memory.Entry) {

	m := &app.Memories
	ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Padding(14, 16), s.Gap(8)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(6)).Children(func() {
			if e.Kind != "" {
				badge(widgets.MemoryKindLabel(e.Kind))
			}
			badge(widgets.MemoryStateLabel(e.State))
			ui.Textf(tr("Version %d"), e.Version).Style(s.FontSize(11), s.TextColor(widgets.Muted), widgets.TabularNums)
		})
		if e.Content != "" {
			ui.Text(e.Content).Style(s.FontSize(widgets.TypeUI), widgets.ProseBody(1.55)).Selectable()
		}
		if period := widgets.MemoryPeriod(e.ObservedAt, e.ValidUntil, false); period != "" || e.TaskKey != "" {
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(12)).Children(func() {
				if period != "" {
					ui.Text(period).Style(s.FontSize(11), s.TextColor(widgets.Muted), widgets.TabularNums)
				}
				if e.TaskKey != "" {
					ui.Text(tr("Task: ")+e.TaskKey).Style(s.FontSize(11), s.TextColor(widgets.Muted))
				}
			})
		}
		for _, src := range e.Sources {
			app.memorySourceView(src)
		}
		req := manager.Request{Project: app.C.State().Cwd, Scope: m.Scope, ID: e.ID, Version: e.Version, Thread: app.C.State().Active()}
		// Delete removes the record from this list. Miya keeps the tombstone, so
		// the old content still cannot be extracted again. Two clicks are needed.
		deleteButton := func() {
			if m.confirmDelete == e.ID {
				widgets.SmallButton(tr("Confirm delete"), m.Busy).Key("delete-confirm").Style(s.TextColor(widgets.Danger)).OnClick(func() {
					defer app.Bump()
					m.confirmDelete = ""
					app.memoryAction("memoryDelete", req, nil)
				})
				widgets.SmallButton(tr("Cancel"), m.Busy).Key("delete-cancel").OnClick(func() {
					defer app.Bump()
					m.confirmDelete = ""
				})
				return
			}
			widgets.SmallButton(tr("Delete"), m.Busy).Key("delete").Style(s.TextColor(widgets.Danger)).OnClick(func() {
				if app.confirmPrompt != nil || app.hasNativeWindow() {
					app.confirmDestructive(
						tr("Delete memory"),
						tr("Remove this memory record from the list? Miya keeps a tombstone so it will not be re-extracted."),
						tr("Delete"),
						func() {
							m.confirmDelete = ""
							app.memoryAction("memoryDelete", req, nil)
						},
					)
					return
				}
				defer app.Bump()
				m.confirmDelete = e.ID
			})
		}
		if e.State == "forgotten" {
			ui.Row().Style(s.Wrap(true), s.Gap(6)).Children(deleteButton)
			return
		}
		ui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
			widgets.SmallButton(tr("Edit"), m.Busy || e.State == "promoted").Key("edit").OnClick(func() {
				defer app.Bump()
				m.editing = true
				m.Id = e.ID
				m.Version = e.Version
				m.kind = e.Kind
				m.Content = e.Content
				m.task = e.TaskKey
				m.until = ""
				if !e.ValidUntil.IsZero() {
					m.until = e.ValidUntil.Format(time.RFC3339)
				}
			})
			if e.Scope.Kind == "project" && e.Kind == "preference" && e.State == "active" {
				widgets.SmallButton(tr("Promote to user scope"), m.Busy).Key("user").OnClick(func() {
					defer app.Bump()
					app.memoryAction("memoryPromoteUser", req, nil)
				})
			}
			if e.Scope.Kind == "project" && e.Kind == "fact" && e.State == "active" {
				widgets.SmallButton(tr("Promote to project file…"), m.Busy).Key("promote").OnClick(func() {
					defer app.Bump()
					m.Id = e.ID
					m.Version = e.Version
					m.Content = e.Content
					m.kind = e.Kind
					m.File = "AGENTS.md"
					m.Promotion = &manager.Promotion{}
				})
			}
			widgets.SmallButton(tr("Forget"), m.Busy).Key("forget").Style(s.TextColor(widgets.Danger)).OnClick(func() {
				defer app.Bump()
				app.memoryAction("memoryForget", req, nil)
			})
			deleteButton()
		})
		if m.Promotion != nil && m.Id == e.ID {
			app.memoryPromotionView(e)
		}
	})
}

func (app *App) memorySourceView(src memory.Source) {

	label := map[string]string{"manual": tr("Edited in memory settings"), "user_statement": tr("User statement"), "assistant_report": tr("Assistant report"), "tool_result": tr("Tool result")}[src.EvidenceKind]
	ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text(label+" · "+widgets.MemoryTime(src.ObservedAt)).Style(s.FontSize(11), s.TextColor(widgets.Muted), widgets.TabularNums)
			if src.Thread != "" {
				widgets.SmallButton(tr("Source conversation"), false).Key("source").Style(s.Height(24)).OnClick(func() {
					defer app.Bump()
					app.openMemorySource(src.Thread)
				})
				if src.Limited {
					ui.Text(tr("The backend did not provide stable message IDs. Precise navigation is limited.")).Style(s.FontSize(11), s.TextColor(widgets.Muted))
				}
			}
		})
		if src.Quote != "" {
			ui.Text(src.Quote).Style(s.FontSize(12), s.TextColor(widgets.Muted), s.LineHeight(1.45), s.Width(s.Fill), s.Padding(8, 10), s.Background(widgets.Bubble), s.Radius(6)).Selectable()
		}
	})
}

func (app *App) openMemorySource(raw string) {
	if ref, ok := model.ParseThreadURL(raw); ok {
		app.openThreadByRef(ref, tr("Source conversation unavailable. The memory retains its original source identity."), nil)
	}
}

func (app *App) memoryForm() {
	m := &app.Memories
	widgets.SettingsCard().Style(s.Padding(20)).Style(s.Gap(14)).Children(func() {
		title := tr("Add memory")
		if m.Id != "" {
			title = tr("Edit memory")
		}
		ui.Text(title).Style(s.FontSize(14), s.FontWeight(600))
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
			ui.Text(tr("Type")).Style(s.FontSize(12), s.TextColor(widgets.Muted))
			if m.Scope == "user" {
				badge(widgets.MemoryKindLabel(m.kind))
				return
			}
			kinds := []string{"preference", "fact", "progress"}
			labels := make([]string, len(kinds))
			i := 0
			for j, kind := range kinds {
				labels[j] = widgets.MemoryKindLabel(kind)
				if kind == m.kind {
					i = j
				}
			}
			kindSig := ui.NewSignal(i)
			ui.Segmented(kindSig, labels...).Key("kind").Label(tr("Memory type")).Disabled(m.Busy).OnChange(func() {
				if next := kindSig.Peek(); !m.Busy && next >= 0 && next < len(kinds) && kinds[next] != m.kind {
					m.kind = kinds[next]
					app.Bump()
				}
			})
		})
		contentSig := widgets.ValueSignal(&m.Content)
		ui.TextArea(contentSig).Lines(3, 10).Placeholder(tr("Information to retain")).Key("content").Style(s.Width(s.Fill)).Label(tr("Memory content"))
		if m.kind == "progress" {
			ui.TextInput(widgets.ValueSignal(&m.task)).Placeholder(tr("Task identifier, for example issue-123")).Key("task").Style(s.Width(s.Fill)).Label(tr("Task identifier"))
		}
		ui.TextInput(widgets.ValueSignal(&m.until)).Placeholder(tr("Optional RFC3339 time; empty means no expiration. Progress defaults to 7 days.")).Key("until").Style(s.Width(s.Fill)).Label(tr("Expiration"))
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			ui.Button(tr("Cancel")).Key("cancel").Disabled(m.Busy).OnClick(func() {
				defer app.Bump()
				m.editing = false
			})
			ui.PrimaryButton(tr("Save memory")).Key("save").Disabled(func() bool { return m.Busy || strings.TrimSpace(contentSig.Get()) == "" }).OnClick(func() {
				defer app.Bump()
				app.memoryAction("memorySave", manager.Request{Project: app.C.State().Cwd, Scope: m.Scope, ID: m.Id, Version: m.Version, Kind: m.kind, Content: contentSig.Peek(), TaskKey: m.task, ValidUntil: m.until, Thread: app.C.State().Active()}, func(json.RawMessage) { m.editing = false })
			})
		})
	})
}

func (app *App) memoryPromotionView(e memory.Entry) {

	m := &app.Memories
	ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(10), s.Background(widgets.Bubble), s.Radius(8)).Children(func() {
		widgets.MutedText(tr("Confirm the target and wording before writing to the project file. The original memory will stop being recalled."))
		files := []string{"AGENTS.md", "CLAUDE.md"}
		i := 0
		if m.File == "CLAUDE.md" {
			i = 1
		}
		fileSig := ui.NewSignal(i)
		ui.Segmented(fileSig, files...).Key("file").Label(tr("Target file")).Disabled(m.Busy).Style(s.AlignSelf(s.Start)).OnChange(func() {
			if next := fileSig.Peek(); !m.Busy && next >= 0 && next < len(files) && files[next] != m.File {
				m.File = files[next]
				m.Promotion = &manager.Promotion{}
				app.Bump()
			}
		})
		wordingSig := widgets.ValueSignal(&m.Content)
		ui.TextArea(wordingSig).Lines(2, 6).Key("wording").Style(s.Width(s.Fill)).Label(tr("Suggested wording")).OnChange(func() {
			m.Content = wordingSig.Peek()
			if m.Promotion != nil && m.Promotion.After != "" {
				m.Promotion = &manager.Promotion{}
				app.Bump()
			}
		})
		buildReq := func() manager.Request {
			return manager.Request{Project: app.C.State().Cwd, ID: e.ID, Version: e.Version, File: m.File, Content: wordingSig.Peek(), Thread: app.C.State().Active()}
		}
		ui.Row().Style(s.Wrap(true), s.Gap(8)).Children(func() {
			widgets.SmallButton(tr("Preview file changes"), m.Busy || strings.TrimSpace(m.Content) == "").Key("preview").OnClick(func() {
				defer app.Bump()
				app.memoryAction("memoryPromotionPreview", buildReq(), func(raw json.RawMessage) {
					var p manager.Promotion
					if json.Unmarshal(raw, &p) == nil {
						m.Promotion = &p
					}
				})
			})
			widgets.SmallButton(tr("Cancel promotion"), m.Busy).Key("cancel").OnClick(func() {
				defer app.Bump()
				m.Promotion = nil
			})
		})
		if m.Promotion != nil && m.Promotion.After != "" {
			ui.Text(tr("Updated ")+m.Promotion.File).Style(s.FontSize(12), s.FontWeight(600))
			ui.ScrollView().Key("preview-content").Style(s.MaxHeight(240), s.Width(s.Fill), s.Background(widgets.Panel), s.BorderWidth(1), s.BorderColor(widgets.Line), s.Radius(8)).Children(func() {
				ui.Text(m.Promotion.After).Style(s.FontSize(12), s.Font(widgets.MonoFont), s.LineHeight(1.5), s.Padding(10, 12)).Selectable()
			})
			ui.PrimaryButton(tr("Confirm writing to project file")).Key("confirm").Disabled(m.Busy).Style(s.AlignSelf(s.Start)).OnClick(func() {
				defer app.Bump()
				b, _ := json.Marshal(m.Promotion)
				req := buildReq()
				req.Preview = string(b)
				app.memoryAction("memoryPromoteFile", req, func(json.RawMessage) { m.Promotion = nil })
			})
		}
	})
}

func (app *App) memoryNoticeView(n *model.MemoryNotice) {
	widgets.TimedView(app.track, func(after func(time.Duration)) {
		if n == nil || !n.Explicit {
			return
		}
		if app.Mobile {
			ui.Text(tr("Miya memory changed. View it on the memory page; edit on your desktop.")).Style(s.FontSize(12), s.TextColor(widgets.Muted))
			return
		}
		if app.MemoryNotes == nil {
			app.MemoryNotes = map[string]*MemoryNoticeUI{}
		}
		key := fmt.Sprintf("%s/%s/%s/%d", n.Project, n.Scope, n.ID, n.Version)
		state := app.MemoryNotes[key]
		if state == nil {
			state = &MemoryNoticeUI{}
			app.MemoryNotes[key] = state
		}
		if !state.loading && (state.LoadedAt.IsZero() || (state.err != "" && time.Since(state.LoadedAt) > 3*time.Second)) {
			state.loading = true
			app.memoryCall("memoryGet", manager.Request{Project: n.Project, Scope: n.Scope, ID: n.ID, Version: n.Version}, func(raw json.RawMessage, err error) {
				state.loading = false
				state.LoadedAt = time.Now()
				state.Entry = memory.Entry{}
				if err != nil {
					state.err = err.Error()
					return
				}
				state.err = ""
				_ = json.Unmarshal(raw, &state.Entry)
			})
		}
		if state.err != "" {
			after(3 * time.Second)
		}
		ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(6), s.Background(widgets.Bubble), s.Radius(10)).Children(func() {
			scope := tr("Current project")
			if n.Scope == "user" {
				scope = tr("User preferences (across projects)")
			}
			ui.Text(tr("Miya memory · ")+scope).Style(s.FontSize(12), s.FontWeight(600))
			if state.err != "" {
				ui.Text(state.err).Style(s.FontSize(12), s.TextColor(widgets.Muted))
				return
			}
			e := state.Entry
			if e.ID == "" {
				ui.Text(tr("Loading memory…")).Style(s.FontSize(12), s.TextColor(widgets.Muted))
				return
			}
			if e.Content != "" {
				ui.Text(e.Content).Style(s.FontSize(12), s.LineHeight(1.4)).Selectable()
			}
			if e.State != "active" && e.State != "expired" && e.State != "conflicted" {
				ui.Text(widgets.MemoryStateLabel(e.State)).Style(s.FontSize(12), s.TextColor(widgets.Muted))
				return
			}
			if e.State == "conflicted" {
				ui.Text(widgets.MemoryStateLabel(e.State)).Style(s.FontSize(12), s.TextColor(widgets.Muted))
			}
			ui.Button(tr("Undo memory change")).Key("undo").Disabled(app.Memories.Busy).OnClick(func() {
				defer app.Bump()
				app.memoryAction("memoryForget", manager.Request{Project: n.Project, Scope: n.Scope, ID: n.ID, Version: n.Version}, nil)
			})
		})
	})
}
