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

// connectionListPane renders the connection list on the left: a pane header
// with the new-connection action, then one selectable card per connection.
func (a *App) connectionListPane(c *myui.Context) {
	s := &a.conn
	t := c.Theme()
	pending := s.pendingAction != ""

	// Leave space on the right for the splitter: the header and the list cards
	// do not touch it.
	myui.Column(c).FillHeight().Gap(t.Space(1.25)).Padding(0, t.Space(3), 0, 0).Children(func() {
		sectionHeadTrailing(c, lucide.Network(), a.t(Label_Page_Connections), func() {
			tagChip(c, fmt.Sprint(len(s.list)))
			myui.Spacer(c).Grow(1)
			if accentButton(c, a.t(Label_Button_NewConnection), lucide.Plus()).
				Disabled(pending).Clicked() {
				a.newConnectionDraft()
			}
		})

		myui.Scroll(c).Fill().Grow(1).Children(func() {
			myui.Column(c).Gap(t.Space(1)).Children(func() {
				if len(s.list) == 0 {
					emptyState(c, lucide.Network(), a.t(Hint_NoConnections),
						a.t(Label_Button_NewConnection), func() { a.newConnectionDraft() })
					return
				}
				for _, conn := range s.list {
					a.connectionListItem(c, conn, pending)
				}
			})
		})
	})
}

// connectionListItem is one connection in the list: its state as a tinted pill,
// its name and destination, in a card that takes the accent while it is the one
// being edited.
func (a *App) connectionListItem(c *myui.Context, conn Connection, pending bool) {
	s := &a.conn
	t := c.Theme()
	selected := conn.ID == s.selected

	color := t.TextMuted
	switch conn.Status {
	case "running", "connected":
		color = t.Success
	case "connecting", "backoff":
		color = t.Warning
	}
	destination := connectionDestination(conn)

	item := myui.ButtonBase(c).
		Label(fmt.Sprintf(a.t(Fmt_ConnectionListItem), conn.Name, a.stateLabel(conn.Status))).
		FillWidth().AlignItems(myui.Center).Gap(t.Space(1.5)).
		Padding(t.Space(1.25), t.Space(1.5)).Radius(t.Radius).
		Border(1, t.Border.Alpha(0)).Transition(motionColor)
	switch {
	case selected:
		item.Background(t.Accent.Alpha(0.10)).Border(1, t.Accent.Alpha(0.40))
	case item.Hovered():
		item.Background(t.SurfaceHover)
	}
	if item.Clicked() && !pending {
		a.selectConnection(conn)
	}
	item.Children(func() {
		myui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(t.Space(0.25)).Children(func() {
			myui.Text(c, conn.Name).FontWeight(600).SingleLine().
				Shrink(1).MinWidth(0).Tooltip(conn.Name)
			mutedText(c, destination).FontSize(t.FontSize - 2).SingleLine().
				TruncateMiddle().Tooltip(destination)
		})
		statusChip(c, a.stateLabel(conn.Status), color)
		myui.Icon(c, lucide.ChevronRight()).Size(13, 13).TextColor(t.TextMuted).Shrink(0)
	})
}

// connectionDestination returns the address a connection listens on or dials.
func connectionDestination(conn Connection) string {
	if conn.Type == "client" {
		if addr := strings.TrimSpace(conn.RemoteAddr); addr != "" {
			return addr
		}
		return fmt.Sprintf("%s:%d", conn.RemoteIP, conn.RemotePort)
	}
	if addr := strings.TrimSpace(conn.LocalAddr); addr != "" {
		return addr
	}
	return fmt.Sprintf("%s:%d", conn.LocalIP, conn.LocalPort)
}

// connectionEditorPane renders the edit form and runtime state on the right. The
// body is keyed by connection so switching one crossfades the other out.
func (a *App) connectionEditorPane(c *myui.Context) {
	s := &a.conn
	t := c.Theme()
	myui.Scroll(c).Fill().Grow(1).Children(func() {
		// Add distance between all controls in the editor and the splitter (left padding).
		myui.Column(c).FillWidth().Gap(t.Space(2)).Padding(0, 0, 0, t.Space(4)).Children(func() {
			if !s.editing {
				emptyState(c, lucide.Network(), a.t(Hint_ConnectionList), "", nil)
				return
			}

			running := a.selectedConnectionRunning()
			pending := s.pendingAction != ""

			body := myui.Column(c).FillWidth().Key(s.draft.ID).Gap(t.Space(2)).Transition(motionSwap)
			body.Children(func() {
				title := a.t(Label_Section_EditConnection)
				if s.isNew {
					title = a.t(Label_Button_NewConnection)
				}
				myui.Row(c).FillWidth().Gap(t.Space(1.5)).AlignItems(myui.Center).Children(func() {
					iconTile(c, lucide.Cable(), 34, 16)
					myui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(t.Space(0.5)).Children(func() {
						myui.Text(c, title).FontSize(t.FontSize + 2).FontWeight(600).
							Role(myui.RoleHeading).Level(2).SingleLine()
						myui.Row(c).Gap(t.Space(1)).AlignItems(myui.Center).Children(func() {
							tagChip(c, fmt.Sprintf(a.t(Fmt_ConnectionID), s.draft.ID))
							if running {
								statusChip(c, a.stateLabel("running"), t.Success)
							}
						})
					})
				})

				if running {
					myui.Row(c).FillWidth().Gap(t.Space(1)).AlignItems(myui.Center).Children(func() {
						myui.Icon(c, lucide.Lock()).Size(12, 12).TextColor(t.Warning).Shrink(0)
						myui.Text(c, a.t(Hint_ConnectionRunning)).FontSize(t.FontSize - 2).
							TextColor(t.Warning).SingleLine()
					})
				}
				if s.err != "" {
					noticeStrip(c, s.err, true)
				}
				if s.msg != "" {
					noticeStrip(c, s.msg, false)
				}

				a.connectionParamsCard(c, running, pending)
				a.connectionRuntimeView(c)

				// Action buttons: all disabled while pending, with a Spinner shown.
				// A single non-wrapping row; on a narrow window the group scrolls
				// horizontally instead of wrapping.
				myui.ScrollHorizontal(c).FillWidth().MinWidth(0).Shrink(1).Children(func() {
					myui.Row(c).Gap(t.Space(1.5)).AlignItems(myui.Center).Children(func() {
						// mygo's Clicked() is always false while disabled, so the
						// Disabled argument is itself the click guard.
						if accentButton(c, a.t(Label_Button_SaveConnection), lucide.Save()).
							Disabled(running || pending).Clicked() {
							a.saveConnection()
						}
						if !s.isNew {
							if running {
								if secondaryButton(c, a.t(Label_Button_StopConnection), lucide.Square()).
									Disabled(pending).Clicked() {
									a.stopConnection(s.draft.ID)
								}
							} else {
								if secondaryButton(c, a.t(Label_Button_StartConnection), lucide.Play()).
									Disabled(pending).Clicked() {
									a.startConnection(s.draft.ID)
								}
							}
							if dangerButton(c, a.t(Label_Button_DeleteConnection), lucide.Trash()).
								Disabled(running || pending).Clicked() {
								s.deleteOpen = true
							}
						}
						if ghostButton(c, a.t(Label_Button_Cancel), nil).
							Disabled(pending).Clicked() {
							a.clearConnectionEditor()
						}
						if pending {
							myui.Spinner(c).Label(a.t(Hint_Loading))
							mutedText(c, a.t(Hint_Loading)).FontSize(t.FontSize - 2)
						}
					})
				})

				// Delete confirmation: only the confirm-button branch performs
				// the deletion; Escape does not.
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
	})
}

// connectionParamsCard holds the name/type/protocol/autostart and the endpoint
// parameters as two groups in one card, separated by a rule.
func (a *App) connectionParamsCard(c *myui.Context, running, pending bool) {
	s := &a.conn
	disabled := running || pending
	card(c, func() {
		sectionHead(c, lucide.SlidersHorizontal(), a.t(Label_Section_ConnectionParams))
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

		myui.Divider(c)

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
	t := c.Theme()
	card(c, func() {
		sectionHead(c, lucide.Activity(), a.t(Label_Section_Runtime))
		myui.Grid(c).Columns(2).GapX(t.Space(2)).GapY(t.Space(1.5)).Children(func() {
			definition(c, a.t(Label_Field_State), a.stateLabel(conn.Status))
			if conn.Type == "server" {
				definition(c, a.t(Label_Field_ListenAddr), conn.LocalAddr)
			} else {
				definition(c, a.t(Label_Field_RemoteAddr), conn.RemoteAddr)
				if conn.LastError != "" {
					definition(c, a.t(Label_Field_LastError), conn.LastError)
				}
				if !conn.NextRetryAt.IsZero() {
					definition(c, a.t(Label_Field_NextRetry), formatTime(conn.NextRetryAt))
				}
			}
			definition(c, a.t(Label_Stat_ActiveConns), fmt.Sprintf("%d", conn.ActiveConns))
			definition(c, a.t(Label_Stat_Received), formatCount(conn.ReceivedTotal))
			definition(c, a.t(Label_Stat_ConnErrors), formatCount(conn.ConnErrors))
		})
	})

	if conn.Type == "server" && len(conn.Peers) > 0 {
		card(c, func() {
			sectionHeadTrailing(c, lucide.Users(), a.t(Label_Section_RemoteClients), func() {
				tagChip(c, fmt.Sprint(len(conn.Peers)))
			})
			for i, p := range conn.Peers {
				if i > 0 {
					myui.Divider(c)
				}
				myui.Row(c).FillWidth().Gap(t.Space(2)).AlignItems(myui.Center).Children(func() {
					myui.Text(c, p.RemoteAddr).FontWeight(600).Grow(1).Shrink(1).MinWidth(0).
						SingleLine().TruncateMiddle().Tooltip(p.RemoteAddr)
					mutedText(c, fmt.Sprintf(a.t(Fmt_PeerStats),
						formatCount(p.Received), formatTime(p.ConnectedAt))).
						FontSize(t.FontSize - 2).SingleLine()
				})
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
