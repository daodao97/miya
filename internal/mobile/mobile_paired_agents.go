package mobile

import (
	"crypto/rand"
	"encoding/json"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	agentmeta "miya/internal/agent/catalog"
	"miya/internal/appmodel"
	"miya/internal/chat/model"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

type mobilePairedAgents struct {
	pickerOpen     bool
	pickerDevice   phoneproto.PairedComputer
	loading        bool
	requestID      string
	problem        string
	catalogs       map[string][]phoneproto.PairedAgentOption
	selectedDevice model.AgentDevice
	selectedOption phoneproto.PairedAgentOption
	lookup         func(reqID, deviceID string)
}

func pairedComputerIcon(comp phoneproto.PairedComputer) string {
	if comp.ID == "" {
		return "device-desktop"
	}
	for _, part := range strings.FieldsFunc(strings.ToLower(comp.Name), func(r rune) bool {
		return r == '-' || r == '_' || r == '.' || r == ' '
	}) {
		switch part {
		case "mbp", "mba", "macbook", "macbookpro", "macbookair", "laptop", "notebook":
			return "device-laptop"
		}
	}
	return "server-single"
}

func (m *App) pairedComputerByID(id string) (phoneproto.PairedComputer, bool) {
	if id == "" {
		return phoneproto.PairedComputer{}, false
	}
	for _, c := range m.State.PairedComputers {
		if c.ID == id {
			return c, true
		}
	}
	return phoneproto.PairedComputer{}, false
}

func (m *App) pairedLocalComputerName() string {
	return textutil.FirstNonEmpty(m.Host, tr("This computer"))
}

func (m *App) pairedDeviceDisplayName(d model.AgentDevice) string {
	if d.ID == "" {
		return m.pairedLocalComputerName()
	}
	if comp, ok := m.pairedComputerByID(d.ID); ok && comp.Name != "" {
		return comp.Name
	}
	return textutil.FirstNonEmpty(d.Name, d.ID)
}

func (m *App) activeAgentDevice() model.AgentDevice {
	if m.Open != 0 {
		if cur := m.Viewer.Current(); cur.ID == m.Open && cur.AgentDevice.ID != "" {
			return cur.AgentDevice
		}
		if listed, _ := m.find(m.Open); listed.ID == m.Open && listed.AgentDevice.ID != "" {
			return listed.AgentDevice
		}
		return model.AgentDevice{}
	}
	if m.chatBot(m.ComposerProject()).ID != "" {
		return model.AgentDevice{}
	}
	return m.paired.selectedDevice
}

func (m *App) canSelectPairedAgent(project string) bool {
	if m.chatBot(project).ID != "" {
		return false
	}
	return len(m.State.PairedComputers) > 0 || m.paired.selectedDevice.ID != ""
}

func (m *App) clearSelectedPairedAgent() {
	m.paired.selectedDevice = model.AgentDevice{}
	m.paired.selectedOption = phoneproto.PairedAgentOption{}
}

func (m *App) resetPairedAgents() {
	lookup := m.paired.lookup
	m.paired = mobilePairedAgents{lookup: lookup}
}

func (m *App) syncPairedState(state phoneproto.State) {
	if d := m.paired.selectedDevice; d.ID != "" {
		found := false
		for _, comp := range state.PairedComputers {
			if comp.ID == d.ID {
				found = true
				m.paired.selectedDevice.Name = comp.Name
				break
			}
		}
		if !found {
			m.clearSelectedPairedAgent()
		}
	}
	if m.paired.pickerDevice.ID != "" {
		found := false
		for _, comp := range state.PairedComputers {
			if comp.ID == m.paired.pickerDevice.ID {
				found = true
				m.paired.pickerDevice = comp
				break
			}
		}
		if !found {
			m.paired.pickerDevice = phoneproto.PairedComputer{}
			m.paired.loading = false
			m.paired.requestID = ""
			m.paired.problem = ""
		}
	}
}

func (m *App) pairedOptionFor(d model.AgentDevice, agent string) (phoneproto.PairedAgentOption, bool) {
	if d.ID == "" {
		return phoneproto.PairedAgentOption{}, false
	}
	if m.Open == 0 && m.paired.selectedDevice.ID == d.ID && m.paired.selectedDevice.ProfileID == d.ProfileID && m.paired.selectedOption.Agent == agent {
		return m.paired.selectedOption, true
	}
	for _, opt := range m.paired.catalogs[d.ID] {
		if opt.Agent == agent && opt.ProfileID == d.ProfileID {
			return opt, true
		}
	}
	return phoneproto.PairedAgentOption{Agent: agent, ProfileID: d.ProfileID, ProfileName: d.ProfileName}, false
}

func (m *App) pairedAgentOptions(d model.AgentDevice, agent string) phoneproto.AgentOptions {
	opt, _ := m.pairedOptionFor(d, agent)
	models := opt.Models
	if len(models) == 0 && opt.Model != "" {
		models = []phoneproto.ModelOption{{Value: opt.Model, Label: opt.Model, Efforts: opt.Efforts, DefaultEffort: opt.Effort}}
	}
	return phoneproto.AgentOptions{
		Agent:      agent,
		Descriptor: agentmeta.For(agent),
		Current:    remote.SendOptions{Model: opt.Model, Effort: opt.Effort, Policy: "on-request"},
		Models:     models,
	}
}

func (m *App) selectPairedAgent(comp phoneproto.PairedComputer, opt phoneproto.PairedAgentOption) {
	m.paired.selectedDevice = model.AgentDevice{
		ID:          comp.ID,
		Name:        comp.Name,
		ProfileID:   opt.ProfileID,
		ProfileName: opt.ProfileName,
	}
	m.paired.selectedOption = opt
	m.paired.pickerOpen = false
	m.paired.pickerDevice = phoneproto.PairedComputer{}
	m.paired.problem = ""
	m.clearImages()
	m.wheel.kind = ""
}

func (m *App) requestPairedAgents(deviceID string) {
	if deviceID == "" {
		return
	}
	reqID := rand.Text()
	m.paired.loading = true
	m.paired.requestID = reqID
	m.paired.problem = ""
	if m.paired.lookup != nil {
		m.paired.lookup(reqID, deviceID)
		return
	}
	conn, gen := m.Conn, m.Generation
	if conn == nil {
		m.paired.loading = false
		m.paired.requestID = ""
		m.paired.problem = tr("Not connected to desktop")
		return
	}
	go func() {
		if err := conn.Send(remote.Request{Op: "paired-agents", RequestID: reqID, AgentDeviceID: deviceID}); err != nil {
			m.onMain(gen, func() {
				if m.paired.requestID != reqID {
					return
				}
				m.paired.loading = false
				m.paired.requestID = ""
				m.paired.problem = tr("Cannot reach the agent computer. Check that it is online and paired, then retry.")
				m.Refresh()
			})
		}
	}()
}

func (m *App) receivePairedAgents(f remote.Frame) {
	defer m.Refresh()
	var reply phoneproto.PairedAgentCatalogReply
	_ = json.Unmarshal(f.Data, &reply)
	reqID := textutil.FirstNonEmpty(f.RequestID, reply.RequestID)
	if m.paired.requestID != "" && reqID != "" && reqID != m.paired.requestID {
		return
	}
	m.paired.loading = false
	m.paired.requestID = ""
	if f.Error != "" {
		m.paired.problem = tr(f.Error)
		return
	}
	m.paired.problem = ""
	if m.paired.catalogs == nil {
		m.paired.catalogs = map[string][]phoneproto.PairedAgentOption{}
	}
	m.paired.catalogs[reply.DeviceID] = reply.Options
	if m.paired.selectedDevice.ID == reply.DeviceID {
		for _, opt := range reply.Options {
			if opt.Agent == m.paired.selectedOption.Agent && opt.ProfileID == m.paired.selectedDevice.ProfileID {
				m.paired.selectedOption = opt
				m.paired.selectedDevice.ProfileName = opt.ProfileName
				break
			}
		}
	}
}

func (m *App) ensurePairedCatalogForOpenThread() {
	d := m.activeAgentDevice()
	if m.Open == 0 || d.ID == "" || m.paired.loading {
		return
	}
	if _, ok := m.paired.catalogs[d.ID]; ok {
		return
	}
	if m.Conn != nil || m.paired.lookup != nil {
		m.requestPairedAgents(d.ID)
	}
}

func (m *App) newConversationPairedPicker(project string) {
	c := ui.Current()
	p := m.Pal
	ui.Show(func() bool {
		m.revision().Get()
		return m.canSelectPairedAgent(project)
	}, func() {
		d := ui.NewMemo(func() model.AgentDevice {
			m.revision().Get()
			return m.paired.selectedDevice
		})
		label := ui.NewMemo(func() string {
			return tr("Run agent on ") + m.pairedDeviceDisplayName(d.Get())
		})
		btn := m.phoneButton().Key("pick-agent-device").
			Style(s.MaxWidth(s.Percent(100)), s.Padding(2, 10), s.Gap(6), s.Background(s.Transparent)).
			Label(tr("Agent computer")).Description(label)
		btn.Children(func() {
			ui.DynamicOn(func() string {
				dev := d.Get()
				if dev.ID == "" {
					return "device-desktop"
				}
				if comp, ok := m.pairedComputerByID(dev.ID); ok {
					return pairedComputerIcon(comp)
				}
				return pairedComputerIcon(phoneproto.PairedComputer{ID: dev.ID, Name: dev.Name})
			}, func(icon string) {
				widgets.Icon(icon, 16, p.muted)
			})
			ui.Text(label).Style(s.MinWidth(0), s.FontSize(m.Font(14)), s.FontWeight(400), s.TextColor(p.muted), s.SingleLine(true), s.Ellipsis("…"))
			widgets.Icon("chevron-down", 13, p.muted)
		})
		btn.OnClick(func() {
			defer m.Refresh()
			c.Blur()
			mobileFeedback(mygo.Haptics.Selection)
			m.paired.pickerDevice = phoneproto.PairedComputer{}
			m.paired.problem = ""
			m.paired.loading = false
			m.paired.requestID = ""
			m.paired.pickerOpen = true
		})
	})
}

func (m *App) pairedAgentPickerSheet() {
	c := ui.Current()
	ui.Watch(func() bool {
		m.revision().Get()
		path := m.Router().Path()
		return m.Loaded && m.Link != "" && m.Open == 0 && (path == "/" || path == "/thread")
	}, func(allowed, _ bool) {
		if !allowed && m.paired.pickerOpen {
			m.paired.pickerOpen = false
			m.paired.pickerDevice = phoneproto.PairedComputer{}
			m.paired.loading = false
			m.paired.requestID = ""
			m.Refresh()
		}
	})
	p := m.Pal
	m.mobileBottomSheet("paired-agent-picker", &m.paired.pickerOpen, tr("Agent computer"), func(panel ui.Element) {
		panel.Style(s.Radius(24)).Style(s.Overflow(s.Clip)).Style(s.Background(m.groupedSurface()))
		ui.DynamicOn(m.revision().Get, func(_ uint64) {
			dev := m.paired.pickerDevice
			title := tr("Agent computer")
			if dev.ID != "" {
				title = dev.Name
			}
			ui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Gap(8), s.Padding(8, 12, 4, 14)).Children(func() {
				if dev.ID != "" {
					m.navActionTinted("paired-back", tr("Back"), "arrow-left", 18, p.muted).OnClick(func() {
						defer m.Refresh()
						m.paired.pickerDevice = phoneproto.PairedComputer{}
						m.paired.loading = false
						m.paired.requestID = ""
						m.paired.problem = ""
					})
				}
				ui.Text(title).Style(s.FontSize(m.Font(20)), s.FontWeight(600), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"), s.Padding(0, 0, 0, 4))
				m.navActionTinted("close-paired-picker", tr("Close"), "x", 18, p.muted).OnClick(func() {
					defer m.Refresh()
					c.Blur()
					m.paired.pickerOpen = false
					m.paired.pickerDevice = phoneproto.PairedComputer{}
					m.paired.loading = false
					m.paired.requestID = ""
				})
			})
			if dev.ID == "" {
				m.pairedComputerList()
				return
			}
			m.pairedComputerAgents(dev)
		})
	})
}

func (m *App) pairedComputerList() {
	c := ui.Current()
	p := m.Pal
	selectedID := m.paired.selectedDevice.ID
	list := ui.ScrollView().Key("paired-computer-list").Style(s.Width(s.Fill), s.MinHeight(0), s.MaxHeight(func() float32 {
		return min(420, c.Size().Get().Height/2)
	}), s.Shrink(1))
	widgets.ScrollbarsWhileScrolling(list)
	list.Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(4, 8, 12, 8), s.Gap(2)).Children(func() {
			localSelected := selectedID == ""
			localName := m.pairedLocalComputerName()
			localRow := m.phoneButton().Key("paired-local").Style(s.Width(s.Fill), s.MinHeight(48), s.Padding(8, 12), s.Gap(10), s.Radius(12)).Role(ui.RoleRadio).Checked(localSelected).Label(localName)
			if localSelected {
				localRow.Style(s.Background(m.groupedFieldBackground(true)))
			}
			localRow.Children(func() {
				widgets.Icon("device-desktop", 18, p.muted)
				ui.Text(localName).Style(s.Grow(1), s.MinWidth(0), s.FontSize(m.Font(16)), s.SingleLine(true), s.Ellipsis("…"))
				if localSelected {
					widgets.Icon("check", 18, p.link)
				}
			})
			localRow.OnClick(func() {
				defer m.Refresh()
				c.Blur()
				if !localSelected {
					mobileFeedback(mygo.Haptics.Selection)
				}
				m.clearSelectedPairedAgent()
				m.paired.pickerOpen = false
			})

			for _, comp := range m.State.PairedComputers {
				selected := selectedID == comp.ID
				row := m.phoneButton().Key("paired-comp:"+comp.ID).Style(s.Width(s.Fill), s.MinHeight(48), s.Padding(8, 12), s.Gap(10), s.Radius(12)).Label(comp.Name)
				if selected {
					row.Style(s.Background(m.groupedFieldBackground(true)))
				}
				row.Children(func() {
					widgets.Icon(pairedComputerIcon(comp), 18, p.muted)
					ui.Text(comp.Name).Style(s.Grow(1), s.MinWidth(0), s.FontSize(m.Font(16)), s.SingleLine(true), s.Ellipsis("…"))
					if selected {
						widgets.Icon("check", 18, p.link)
					}
					widgets.Icon("chevron-right", 14, p.muted)
				})
				target := comp
				row.OnClick(func() {
					defer m.Refresh()
					mobileFeedback(mygo.Haptics.Selection)
					m.paired.pickerDevice = target
					m.requestPairedAgents(target.ID)
				})
			}
		})
	})
}

func (m *App) pairedComputerAgents(dev phoneproto.PairedComputer) {
	c := ui.Current()
	p := m.Pal
	ui.Text(tr("The agent receives your messages, files it reads and command output. Writes and commands require approval on the project computer.")).
		Style(s.Padding(4, 18, 10, 18), s.FontSize(m.Font(13)), s.LineHeight(1.45), s.TextColor(p.muted))
	if m.paired.loading {
		ui.Row().Key("paired-loading").Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(16, 18, 24, 18), s.Gap(10)).Children(func() {
			ui.Spinner().Style(s.FontSize(m.Font(14)))
			ui.Text(tr("Loading agents…")).Style(s.FontSize(m.Font(15)), s.TextColor(p.muted))
		})
		return
	}
	if m.paired.problem != "" {
		ui.Column().Key("paired-error").Style(s.Width(s.Fill), s.Padding(4, 18, 18, 18), s.Gap(12)).Children(func() {
			ui.Text(m.paired.problem).Style(s.FontSize(m.Font(14)), s.LineHeight(1.45), s.TextColor(p.danger))
			m.secondaryActionButton("paired-retry", tr("Retry"), false).OnClick(func() {
				defer m.Refresh()
				m.requestPairedAgents(dev.ID)
			})
		})
		return
	}
	options := m.paired.catalogs[dev.ID]
	if len(options) == 0 {
		ui.Column().Key("paired-empty").Style(s.Width(s.Fill), s.Padding(4, 18, 18, 18), s.Gap(12)).Children(func() {
			ui.Text(tr("Sign in to Codex, Claude Code or Pi on this computer first.")).Style(s.FontSize(m.Font(14)), s.LineHeight(1.45), s.TextColor(p.muted))
			m.secondaryActionButton("paired-retry", tr("Retry"), false).OnClick(func() {
				defer m.Refresh()
				m.requestPairedAgents(dev.ID)
			})
		})
		return
	}
	list := ui.ScrollView().Key("paired-agent-options").Style(s.Width(s.Fill), s.MinHeight(0), s.MaxHeight(func() float32 {
		return min(420, c.Size().Get().Height/2)
	}), s.Shrink(1))
	widgets.ScrollbarsWhileScrolling(list)
	list.Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(0, 8, 12, 8), s.Gap(2)).Children(func() {
			for _, opt := range options {
				title := appmodel.AgentName(opt.Agent)
				if opt.ProfileName != "" {
					title += " · " + opt.ProfileName
				}
				checked := m.paired.selectedDevice.ID == dev.ID && m.paired.selectedDevice.ProfileID == opt.ProfileID && m.paired.selectedOption.Agent == opt.Agent
				row := m.phoneButton().Key("paired-opt:"+opt.Agent+":"+opt.ProfileID).Style(s.Width(s.Fill), s.MinHeight(48), s.Padding(8, 12), s.Gap(10), s.Radius(12)).Role(ui.RoleRadio).Checked(checked).Label(title)
				if checked {
					row.Style(s.Background(m.groupedFieldBackground(true)))
				}
				row.Children(func() {
					widgets.AgentIcon(opt.Agent, 22)
					ui.Text(title).Style(s.Grow(1), s.MinWidth(0), s.FontSize(m.Font(16)), s.SingleLine(true), s.Ellipsis("…"))
					if checked {
						widgets.Icon("check", 18, p.link)
					}
				})
				chosen := opt
				row.OnClick(func() {
					defer m.Refresh()
					c.Blur()
					mobileFeedback(mygo.Haptics.Selection)
					m.selectPairedAgent(dev, chosen)
				})
			}
		})
	})
}

func (m *App) pairedComposerInfo(d model.AgentDevice) {
	p := m.Pal
	icon := "server-single"
	if comp, ok := m.pairedComputerByID(d.ID); ok {
		icon = pairedComputerIcon(comp)
	} else {
		icon = pairedComputerIcon(phoneproto.PairedComputer{ID: d.ID, Name: d.Name})
	}
	label := m.pairedDeviceDisplayName(d)
	if d.ProfileName != "" {
		label += " · " + d.ProfileName
	}
	if m.Open == 0 {
		btn := m.phoneButton().Key("composer-paired-device").Style(s.Width(s.Fill), s.MinHeight(44), s.Padding(0, 6), s.Gap(8)).Label(tr("Agent computer")).Description(label)
		btn.Children(func() {
			widgets.Icon(icon, 16, p.muted)
			ui.Text(label).Style(s.Grow(1), s.MinWidth(0), s.FontSize(m.Font(14)), s.TextColor(p.ink), s.SingleLine(true), s.Ellipsis("…"))
			widgets.Icon("chevron-right", 14, p.muted)
		})
		btn.OnClick(func() {
			defer m.Refresh()
			m.compose = composeText
			m.paired.pickerDevice = phoneproto.PairedComputer{}
			m.paired.problem = ""
			m.paired.pickerOpen = true
		})
		return
	}
	ui.Row().Key("composer-paired-device").Style(s.Width(s.Fill), s.Padding(2, 6), s.Align(s.Center), s.Gap(8)).Children(func() {
		widgets.Icon(icon, 15, p.muted)
		ui.Text(label).Style(s.Grow(1), s.MinWidth(0), s.FontSize(m.Font(13)), s.TextColor(p.muted), s.SingleLine(true), s.Ellipsis("…"))
		if m.paired.loading {
			ui.Spinner().Style(s.FontSize(m.Font(12)))
		} else {
			refresh := m.phoneButton().Key("paired-refresh-models").Style(s.MinHeight(44), s.Padding(0, 8)).Label(tr("Refresh models"))
			refresh.Children(func() {
				ui.Text(tr("Refresh models")).Style(s.FontSize(m.Font(13)), s.TextColor(p.link))
			})
			refresh.OnClick(func() {
				defer m.Refresh()
				m.requestPairedAgents(d.ID)
			})
		}
	})
}
