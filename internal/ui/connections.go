package ui

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	myui "github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/icons/lucide"

	"tcp-log-collector/internal/protocols/protocol_a"
)

// connDraft is the editing state in the form; ports use bounded numbers (NumberInput),
// while reconnect/idle times keep string drafts to avoid introducing arbitrary limits.
type connDraft struct {
	ID       string
	Name     string
	Type     string
	Protocol string
	Enabled  bool

	LocalIP    string
	LocalPort  float64
	RemoteIP   string
	RemotePort float64

	ReconnectInitial string
	ReconnectMax     string
	IdleTimeout      string
}

type connectionsState struct {
	lastRefresh time.Time
	list        []Connection

	editing  bool
	isNew    bool
	selected string
	draft    connDraft

	// listPercent is kept in-session only and is not persisted.
	listPercent float32

	pendingAction string
	actionSeq     uint64
	deleteOpen    bool

	fieldErr map[string]string

	msg string
	err string
}

func (a *App) connectionsView(c *myui.Context) {
	s := &a.conn

	now := c.Now()
	if s.lastRefresh.IsZero() || now.Sub(s.lastRefresh) >= 500*time.Millisecond {
		s.list = a.ctrl.Connections()
		s.lastRefresh = now
	}
	if s.listPercent <= 0 {
		s.listPercent = 28
	}
	if s.fieldErr == nil {
		s.fieldErr = map[string]string{}
	}

	myui.SplitPercent(c, &s.listPercent,
		func() { a.connectionListPane(c) },
		func() { a.connectionEditorPane(c) },
	).Fill().Grow(1).SplitReset(28)
}

// connectionListPane renders the connection list on the left.
func (a *App) connectionListPane(c *myui.Context) {
	s := &a.conn
	t := c.Theme()
	pending := s.pendingAction != ""
	// Leave space on the right for the splitter: neither the list buttons nor "New connection" touch the edge.
	myui.Column(c).FillHeight().Gap(t.Space(1)).Padding(0, t.Space(3), 0, 0).Children(func() {
		myui.Row(c).Gap(t.Space(2)).AlignItems(myui.Center).Children(func() {
			myui.Text(c, a.t(Label_Page_Connections)).
				FontSize(t.FontSize + 1).Bold().
				Role(myui.RoleHeading).Level(2)
			myui.Spacer(c).Grow(1)
			if actionButton(c, a.t(Label_Button_NewConnection)).
				Disabled(pending).Clicked() {
				a.newConnectionDraft()
			}
		})
		myui.Scroll(c).Fill().Grow(1).Children(func() {
			myui.Column(c).Gap(t.Space(0.5)).Children(func() {
				if len(s.list) == 0 {
					emptyState(c, lucide.Network(), a.t(Hint_NoConnections),
						a.t(Label_Button_NewConnection), func() { a.newConnectionDraft() })
					return
				}
				for _, conn := range s.list {
					label := fmt.Sprintf(a.t(Fmt_ConnectionListItem), conn.Name, a.stateLabel(conn.Status))
					// Buttons no longer stretch indefinitely with the panel; beyond the cap they stay left-aligned with trailing space.
					btn := myui.Button(c, label).FillWidth().MaxWidth(t.Rem(22)).Label(conn.Name)
					if conn.ID == s.selected {
						btn = btn.Background(t.Accent).TextColor(t.AccentText)
					}
					if btn.Clicked() && !pending {
						a.selectConnection(conn)
					}
				}
			})
		})
	})
}

// connectionEditorPane renders the edit form and runtime state on the right.
func (a *App) connectionEditorPane(c *myui.Context) {
	s := &a.conn
	t := c.Theme()
	myui.Scroll(c).Fill().Grow(1).Children(func() {
		// Add distance between all controls in the editor and the splitter (left padding).
		myui.Column(c).Gap(t.Space(2)).Padding(0, 0, 0, t.Space(4)).Children(func() {
			if !s.editing {
				emptyState(c, lucide.Network(), a.t(Hint_ConnectionList), "", nil)
				return
			}

			running := a.selectedConnectionRunning()
			pending := s.pendingAction != ""

			myui.Row(c).Gap(t.Space(2)).AlignItems(myui.Center).Children(func() {
				title := a.t(Label_Section_EditConnection)
				if s.isNew {
					title = a.t(Label_Button_NewConnection)
				}
				myui.Text(c, title).FontSize(t.FontSize + 2).Bold().
					Role(myui.RoleHeading).Level(2)
				myui.Text(c, fmt.Sprintf(a.t(Fmt_ConnectionID), s.draft.ID)).
					FontSize(t.FontSize - 2).TextColor(t.TextMuted)
				myui.Spacer(c).Grow(1)
				if running {
					myui.Text(c, a.t(Hint_ConnectionRunning)).
						FontSize(t.FontSize - 1).TextColor(t.Warning)
				}
			})

			if s.err != "" {
				myui.Text(c, s.err).FontSize(t.FontSize - 1).TextColor(t.Danger).Wrap().
					Role(myui.RoleAlert)
			}
			if s.msg != "" {
				myui.Text(c, s.msg).FontSize(t.FontSize - 1).TextColor(t.Success).Wrap()
			}

			a.connectionGeneralForm(c, running, pending)
			a.connectionEndpointForm(c, running, pending)
			a.connectionRuntimeView(c)

			// Action buttons: all disabled while pending, with a Spinner shown.
			// Laid out in a single non-wrapping row; when the window is too narrow, the button group scrolls horizontally instead of wrapping into multiple rows.
			myui.ScrollHorizontal(c).FillWidth().MinWidth(0).Shrink(1).Children(func() {
				myui.Row(c).Gap(t.Space(2)).AlignItems(myui.Center).Children(func() {
					// mygo's Clicked() is always false while disabled,
					// so the Disabled argument is itself the click guard; no extra check is needed.
					if actionButton(c, a.t(Label_Button_SaveConnection)).
						Disabled(running || pending).Clicked() {
						a.saveConnection()
					}
					if !s.isNew {
						if running {
							if actionButton(c, a.t(Label_Button_StopConnection)).
								Disabled(pending).Clicked() {
								a.stopConnection(s.draft.ID)
							}
						} else {
							if actionButton(c, a.t(Label_Button_StartConnection)).
								Disabled(pending).Clicked() {
								a.startConnection(s.draft.ID)
							}
						}
						if actionButton(c, a.t(Label_Button_DeleteConnection)).
							Disabled(running || pending).Clicked() {
							s.deleteOpen = true
						}
					}
					if actionButton(c, a.t(Label_Button_Cancel)).
						Disabled(pending).Clicked() {
						a.clearConnectionEditor()
					}
					if pending {
						myui.Spinner(c).Label(a.t(Hint_Loading))
						mutedText(c, a.t(Hint_Loading)).FontSize(t.FontSize - 2)
					}
				})
			})

			// Delete confirmation: only the confirm-button branch performs the deletion; Escape does not.
			if s.deleteOpen {
				if myui.AlertDialog(c, &s.deleteOpen,
					a.t(Label_Dialog_DeleteConnection),
					fmt.Sprintf(a.t(Msg_ConfirmDeleteConnection), s.draft.Name, s.draft.ID),
					a.t(Label_Button_Cancel),
					a.t(Label_Button_DeleteConnection),
				) == 1 {
					a.deleteConnection(s.draft.ID)
				}
			}
		})
	})
}

// connectionGeneralForm renders name/type/protocol/autostart.
func (a *App) connectionGeneralForm(c *myui.Context, running, pending bool) {
	s := &a.conn
	disabled := running || pending
	card(c, func() {
		optionForm(c, func() {
			optionFieldError(c, a.t(Label_Field_Name), s.fieldErr["name"], func() myui.Element {
				return myui.TextInput(c, &s.draft.Name).
					Label(a.t(Label_Field_Name)).Disabled(disabled)
			})
			optionField(c, a.t(Label_Field_Type), func() myui.Element {
				return myui.Select(c, &s.draft.Type, []string{"server", "client"}).
					Label(a.t(Label_Field_Type)).Disabled(disabled)
			})
			optionField(c, a.t(Label_Field_Protocol), func() myui.Element {
				protocols := a.ctrl.Protocols()
				if len(protocols) == 0 {
					protocols = []string{protocol_a.ProtocolName}
				}
				return myui.Select(c, &s.draft.Protocol, protocols).
					Label(a.t(Label_Field_Protocol)).Disabled(disabled)
			})
			optionField(c, a.t(Label_Field_AutostartWithApp), func() myui.Element {
				return myui.Checkbox(c, &s.draft.Enabled, "").
					Label(a.t(Label_Field_AutostartWithApp)).Disabled(disabled)
			})
		})
	})
}

// connectionEndpointForm renders endpoints and reconnect/idle parameters.
func (a *App) connectionEndpointForm(c *myui.Context, running, pending bool) {
	s := &a.conn
	disabled := running || pending
	card(c, func() {
		optionForm(c, func() {
			if s.draft.Type == "client" {
				optionFieldError(c, a.t(Label_Field_RemoteIP), s.fieldErr["remote_ip"], func() myui.Element {
					return myui.TextInput(c, &s.draft.RemoteIP).
						Label(a.t(Label_Field_RemoteIP)).Disabled(disabled)
				})
				optionFieldError(c, a.t(Label_Field_RemotePort), s.fieldErr["remote_port"], func() myui.Element {
					return myui.NumberInput(c, &s.draft.RemotePort, 0, 65535, 1).
						Label(a.t(Label_Field_RemotePort)).Disabled(disabled)
				})
				optionFieldError(c, a.t(Label_Field_ReconnectInitial), s.fieldErr["reconnect_initial"], func() myui.Element {
					return myui.TextInput(c, &s.draft.ReconnectInitial).
						Label(a.t(Label_Field_ReconnectInitial)).Disabled(disabled)
				})
				optionFieldError(c, a.t(Label_Field_ReconnectMax), s.fieldErr["reconnect_max"], func() myui.Element {
					return myui.TextInput(c, &s.draft.ReconnectMax).
						Label(a.t(Label_Field_ReconnectMax)).Disabled(disabled)
				})
			} else {
				optionFieldError(c, a.t(Label_Field_LocalIP), s.fieldErr["local_ip"], func() myui.Element {
					return myui.TextInput(c, &s.draft.LocalIP).
						Label(a.t(Label_Field_LocalIP)).Disabled(disabled)
				})
				optionFieldError(c, a.t(Label_Field_LocalPort), s.fieldErr["local_port"], func() myui.Element {
					return myui.NumberInput(c, &s.draft.LocalPort, 0, 65535, 1).
						Label(a.t(Label_Field_LocalPort)).Disabled(disabled)
				})
			}
			optionFieldError(c, a.t(Label_Field_IdleTimeoutOff), s.fieldErr["idle_timeout"], func() myui.Element {
				return myui.TextInput(c, &s.draft.IdleTimeout).
					Label(a.t(Label_Field_IdleTimeoutOff)).Disabled(disabled)
			})
		})
	})
}

// connectionRuntimeView shows the selected connection's runtime state and remote clients.
func (a *App) connectionRuntimeView(c *myui.Context) {
	conn, ok := a.selectedStatus()
	if !ok {
		return
	}
	card(c, func() {
		kv(c, a.t(Label_Field_State), a.stateLabel(conn.Status))
		if conn.Type == "server" {
			kv(c, a.t(Label_Field_ListenAddr), conn.LocalAddr)
		} else {
			kv(c, a.t(Label_Field_RemoteAddr), conn.RemoteAddr)
			if conn.LastError != "" {
				kv(c, a.t(Label_Field_LastError), conn.LastError)
			}
			if !conn.NextRetryAt.IsZero() {
				kv(c, a.t(Label_Field_NextRetry), formatTime(conn.NextRetryAt))
			}
		}
		kv(c, a.t(Label_Stat_ActiveConns), fmt.Sprintf("%d", conn.ActiveConns))
		kv(c, a.t(Label_Stat_Received), formatCount(conn.ReceivedTotal))
		kv(c, a.t(Label_Stat_ConnErrors), formatCount(conn.ConnErrors))
	})

	if conn.Type == "server" && len(conn.Peers) > 0 {
		sectionTitle(c, a.t(Label_Section_RemoteClients))
		card(c, func() {
			for _, p := range conn.Peers {
				kv(c, p.RemoteAddr, fmt.Sprintf(a.t(Fmt_PeerStats),
					formatCount(p.Received), formatTime(p.ConnectedAt)))
			}
		})
	}
}

// selectConnection copies the snapshot into an editing draft.
func (a *App) selectConnection(conn Connection) {
	s := &a.conn
	s.editing = true
	s.isNew = false
	s.selected = conn.ID
	s.draft = draftFromConnection(conn)
	s.fieldErr = map[string]string{}
	s.msg = ""
	s.err = ""
}

func (a *App) newConnectionDraft() {
	s := &a.conn
	protocol := protocol_a.ProtocolName
	if names := a.ctrl.Protocols(); len(names) > 0 {
		protocol = names[0]
	}
	s.editing = true
	s.isNew = true
	s.selected = ""
	s.draft = connDraft{
		ID:               a.ctrl.NextConnectionID(),
		Name:             "",
		Type:             "server",
		Protocol:         protocol,
		Enabled:          true,
		LocalIP:          "127.0.0.1",
		LocalPort:        9000,
		RemoteIP:         "",
		RemotePort:       0,
		ReconnectInitial: "1000",
		ReconnectMax:     "30000",
		IdleTimeout:      "0",
	}
	s.fieldErr = map[string]string{}
	s.msg = ""
	s.err = ""
}

func (a *App) clearConnectionEditor() {
	s := &a.conn
	s.editing = false
	s.isNew = false
	s.selected = ""
	s.fieldErr = map[string]string{}
	s.msg = ""
	s.err = ""
}

func (a *App) selectedStatus() (Connection, bool) {
	s := &a.conn
	for _, conn := range s.list {
		if conn.ID == s.selected {
			return conn, true
		}
	}
	return Connection{}, false
}

func (a *App) selectedConnectionRunning() bool {
	if conn, ok := a.selectedStatus(); ok {
		return conn.Status != "stopped"
	}
	return false
}

func draftFromConnection(c Connection) connDraft {
	return connDraft{
		ID:               c.ID,
		Name:             c.Name,
		Type:             c.Type,
		Protocol:         c.Protocol,
		Enabled:          c.Enabled,
		LocalIP:          c.LocalIP,
		LocalPort:        float64(c.LocalPort),
		RemoteIP:         c.RemoteIP,
		RemotePort:       float64(c.RemotePort),
		ReconnectInitial: strconv.Itoa(c.ReconnectInitialMS),
		ReconnectMax:     strconv.Itoa(c.ReconnectMaxMS),
		IdleTimeout:      strconv.Itoa(c.IdleTimeoutMS),
	}
}

func (a *App) saveConnection() {
	s := &a.conn
	s.err = ""
	s.msg = ""
	s.fieldErr = map[string]string{}

	parse := func(key, field, v string, allowZero bool) (int, bool) {
		v = strings.TrimSpace(v)
		if v == "" {
			if allowZero {
				return 0, true
			}
			s.fieldErr[key] = fmt.Sprintf(a.t(Fmt_ErrEmpty), field)
			return 0, false
		}
		n, err := strconv.Atoi(v)
		if err != nil {
			s.fieldErr[key] = fmt.Sprintf(a.t(Fmt_ErrNotInteger), field)
			return 0, false
		}
		if n < 0 || (!allowZero && n == 0) {
			s.fieldErr[key] = fmt.Sprintf(a.t(Fmt_ErrNotPositive), field)
			return 0, false
		}
		return n, true
	}

	initial, ok := parse("reconnect_initial", a.t(Label_Field_ReconnectInitialInterval), s.draft.ReconnectInitial, false)
	if !ok {
		a.showFirstFieldError()
		return
	}
	maxInterval, ok := parse("reconnect_max", a.t(Label_Field_ReconnectMaxInterval), s.draft.ReconnectMax, false)
	if !ok {
		a.showFirstFieldError()
		return
	}
	idle, ok := parse("idle_timeout", a.t(Label_Field_IdleTimeout), s.draft.IdleTimeout, true)
	if !ok {
		a.showFirstFieldError()
		return
	}

	conn := Connection{
		ID:                 s.draft.ID,
		Name:               strings.TrimSpace(s.draft.Name),
		Type:               s.draft.Type,
		Protocol:           s.draft.Protocol,
		Enabled:            s.draft.Enabled,
		LocalIP:            strings.TrimSpace(s.draft.LocalIP),
		LocalPort:          int(math.Round(s.draft.LocalPort)),
		RemoteIP:           strings.TrimSpace(s.draft.RemoteIP),
		RemotePort:         int(math.Round(s.draft.RemotePort)),
		ReconnectInitialMS: initial,
		ReconnectMaxMS:     maxInterval,
		IdleTimeoutMS:      idle,
	}
	if conn.Name == "" {
		conn.Name = conn.ID
	}
	a.runConnectionAction("save", func() error {
		return a.ctrl.SaveConnection(conn)
	}, a.t(Msg_ConnectionSaved), func() {
		s.isNew = false
		s.selected = conn.ID
	})
}

// showFirstFieldError also puts the first field error at the top of the page (RoleAlert).
func (a *App) showFirstFieldError() {
	for _, msg := range a.conn.fieldErr {
		a.conn.err = msg
		return
	}
}

func (a *App) startConnection(id string) {
	a.runConnectionAction("start", func() error {
		return a.ctrl.StartConnection(id)
	}, a.t(Msg_ConnectionStarted), nil)
}

func (a *App) stopConnection(id string) {
	a.runConnectionAction("stop", func() error {
		return a.ctrl.StopConnection(id)
	}, a.t(Msg_ConnectionStopped), nil)
}

func (a *App) deleteConnection(id string) {
	a.runConnectionAction("delete", func() error {
		return a.ctrl.DeleteConnection(id)
	}, a.t(Msg_ConnectionDeleted), func() {
		a.clearConnectionEditor()
	})
	// Delete success is reported via a global Toast even in an empty editor state (the callback writes the result).
}

// runConnectionAction runs connection operations asynchronously in a uniform way: snapshot the incremented sequence first,
// the goroutine calls only the concurrency-safe Controller, and results return to the UI thread where stale results are dropped by sequence.
func (a *App) runConnectionAction(action string, fn func() error, success string, onSuccess func()) {
	s := &a.conn
	s.actionSeq++
	seq := s.actionSeq
	s.pendingAction = action
	s.err = ""
	s.msg = ""

	go func() {
		err := fn()
		a.runUI(func() {
			if seq != a.conn.actionSeq {
				return
			}
			a.conn.pendingAction = ""
			if err != nil {
				a.conn.err = err.Error()
				return
			}
			if onSuccess != nil {
				onSuccess()
			}
			a.conn.msg = success
			a.conn.err = ""
			a.conn.lastRefresh = time.Time{}
			a.conn.list = a.ctrl.Connections()
			// Draft backfill happens only after a save action: start/stop success also reaches here,
			// and backfilling would silently wipe unsaved edits in the form.
			if action == "save" && a.conn.editing && !a.conn.isNew {
				if updated, ok := a.selectedStatus(); ok {
					a.conn.draft = draftFromConnection(updated)
				}
			}
			if action == "delete" {
				a.setToast(success)
			}
		})
	}()
}
