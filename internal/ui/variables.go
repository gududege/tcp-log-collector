package ui

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	myui "github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/icons/lucide"

	"tcp-log-collector/internal/config"
	"tcp-log-collector/internal/plc"
)

// The Variables page: browser-like tabs, each holding PLC connections (S7 /
// OPC UA) with their variable lists. Definitions live in config.json and are
// loaded at startup; connections are only dialed by the explicit Connect
// button (never automatically).

// variablesPollInterval is the refresh cadence for connection state and values.
const variablesPollInterval = 500 * time.Millisecond

// variablesSaveDelay debounces text edits before they are written to config.json.
const variablesSaveDelay = 800 * time.Millisecond

// varDeleteDebounce throttles variable row deletions: a double click on the
// delete button must not remove two rows (the rows shift up in between).
const varDeleteDebounce = 450 * time.Millisecond

// varRowUI is the per-variable widget scratch (interval seconds as typed,
// write input draft, inline name error, last successfully read value). Not
// persisted.
type varRowUI struct {
	interval  string
	write     string
	nameErr   string
	lastValue string // last successfully formatted value (kept across read errors)
	lastTip   string
	flashRun  uint64    // counts shown value changes, so the highlight replays
	flashAt   time.Time // when the shown value last changed
}

// connRowUI is the per-connection widget scratch (NumberInput needs float64,
// Segmented needs an index, the endpoint is edited as scheme + host, the name
// error is shown inline). Not persisted.
type connRowUI struct {
	rack     float64
	slot     float64
	authIdx  int
	plcIdx   int
	nameErr  string
	epScheme string // one of opcuaSchemes
	epHost   string // host:port after the scheme
}

// varConnDraft is the add-connection form state.
type varConnDraft struct {
	name           string
	protocol       int // 0 = S7, 1 = OPC UA
	plcIdx         int // index into config.VarS7Types
	ip             string
	rack           float64
	slot           float64
	endpointScheme string // one of opcuaSchemes
	endpointHost   string // host:port after the scheme
	authIdx        int
	username       string
	password       string
}

// newVarConnDraft opens the add-connection form: S7 with the S7-1200 preset
// (rack 0, slot 0 — the historical default).
func newVarConnDraft() varConnDraft {
	return varConnDraft{plcIdx: 2, endpointScheme: opcuaSchemes[0]}
}

// opcuaSchemes are the endpoint URL schemes offered by the OPC UA form; the
// stored endpoint is the chosen scheme followed by the host:port.
var opcuaSchemes = []string{"opc.tcp://", "http://", "https://"}

// splitOPCUAEndpoint splits a stored endpoint into its scheme and host. A value
// with an unknown prefix is shown whole under the default scheme, so a
// hand-edited config is not lost.
func splitOPCUAEndpoint(endpoint string) (scheme, host string) {
	for _, s := range opcuaSchemes {
		if len(endpoint) >= len(s) && strings.EqualFold(endpoint[:len(s)], s) {
			return s, endpoint[len(s):]
		}
	}
	return opcuaSchemes[0], endpoint
}

// joinOPCUAEndpoint combines the scheme choice and host into the stored
// endpoint. A host that already carries a scheme (an unknown prefix from a
// hand-edited config, or a full URL pasted into the host field) is kept as-is
// instead of being double-prefixed.
func joinOPCUAEndpoint(scheme, host string) string {
	host = strings.TrimSpace(host)
	for _, s := range opcuaSchemes {
		if len(host) >= len(s) && strings.EqualFold(host[:len(s)], s) {
			return host
		}
	}
	if i := strings.Index(host, "://"); i > 0 {
		return host
	}
	return scheme + host
}

// s7TypeLabels returns the display labels of the PLC type presets (order
// matches config.VarS7Types).
func (a *App) s7TypeLabels() []string {
	return []string{"S7-200", "S7-300", "S7-1200", "S7-1500", a.t(Label_Option_PLCTypeCustom)}
}

type variablesState struct {
	loaded bool
	cfg    config.Variables // the edited copy; persisted through SaveVariableTabs
	active int

	// runtime status polled from the PLC manager
	statuses map[string]plc.Status
	lastPoll time.Time

	rows  map[string]*varRowUI
	conns map[string]*connRowUI

	// tab rename (double-click)
	rename        int // -1 = none
	renameBuf     string
	renameFocused bool // the rename editor held the keyboard focus last frame

	// add-connection form
	draftOpen bool
	draft     varConnDraft
	draftErr  string

	// pending connect/disconnect per connection: the connection ID maps to
	// the action sequence owning its spinner slot (a newer action for the
	// same connection takes the slot away from the stale callback).
	pendingConns map[string]uint64
	actionSeq    uint64
	actionErr    string // connect/disconnect errors (separate from s.err)

	// delete confirmations
	delTabOpen   bool
	delTabIndex  int
	delConnOpen  bool
	delConnID    string
	delConnLabel string

	browse browseState
	// browseSeq invalidates stale browse/node-type responses when the modal is
	// reopened or refreshed.
	browseSeq uint64

	// pendingDel is the variable deletion requested by a row's delete button
	// during the last build. Deleting in place would shrink conn.Variables
	// while varGrid's row loop still walks it (crash), so the change applies
	// after the frame finished building. lastDelAt throttles the requests so
	// a double click on a shrinking row cannot delete the next row too.
	pendingDel     bool
	pendingDelConn string
	pendingDelVar  string
	lastDelAt      time.Time

	// dirty tracking for the debounced config save: changeSeq counts edits,
	// and the in-flight save's snapshot seq decides whether the follow-up save
	// is needed (edits made during a save must not be lost). saveAt is the
	// debounce deadline in the wall-clock domain (time.Now), never c.Now — the
	// two must not be mixed. saveHold pauses auto-saving after a failed or
	// blocked save (no retry storm); the next edit re-arms it.
	dirty     bool
	saveAt    time.Time
	saving    bool
	saveHold  bool
	changeSeq uint64
	err       string
	errFrom   string // which component owns s.err ("save" / "tab") — clears only its own
}

func (a *App) variablesView(c *myui.Context) {
	s := &a.vars
	t := c.Theme()
	if !s.loaded {
		s.loaded = true
		s.cfg = a.ctrl.VariableTabs()
		s.statuses = map[string]plc.Status{}
		s.rows = map[string]*varRowUI{}
		s.conns = map[string]*connRowUI{}
		s.pendingConns = map[string]uint64{}
		s.rename = -1
		// No default tab is created here: an empty config stays empty (and
		// stays unwritten) until the user creates the first tab.
	}
	if len(s.cfg.Tabs) > 0 && (s.active < 0 || s.active >= len(s.cfg.Tabs)) {
		s.active = 0
	}

	// Poll connection state (state + latest values) and keep the frame timer
	// alive so auto-read values update without user interaction.
	now := c.Now()
	if s.lastPoll.IsZero() || now.Sub(s.lastPoll) >= variablesPollInterval {
		s.statuses = map[string]plc.Status{}
		for _, st := range a.ctrl.PLCStatuses() {
			s.statuses[st.ID] = st
		}
		s.lastPoll = now
	}
	// Debounced save: edits mark the section dirty; the save runs once typing
	// pauses (c.After keeps frames coming while dirty and not in-flight).
	// saveHold (failed/blocked save) stops the retry loop until the next edit.
	if s.dirty && !s.saving && !s.saveHold {
		wall := time.Now()
		if s.saveAt.IsZero() {
			s.saveAt = wall.Add(variablesSaveDelay)
		}
		if d := s.saveAt.Sub(wall); d <= 0 {
			a.saveVariables()
		} else {
			c.After(d)
		}
	}

	myui.Column(c).Fill().Grow(1).Gap(t.Space(2)).Children(func() {
		a.varTabBar(c)
		if s.err != "" {
			myui.Text(c, s.err).FontSize(t.FontSize - 1).TextColor(t.Danger).Wrap().Role(myui.RoleAlert)
		}
		if s.actionErr != "" {
			myui.Text(c, s.actionErr).FontSize(t.FontSize - 1).TextColor(t.Danger).Wrap().Role(myui.RoleAlert)
		}
		myui.Scroll(c).Fill().Grow(1).Children(func() {
			// Keyed by the active tab: switching crossfades the content, while the
			// tab's state is already the new one, so the layout is final at once.
			body := myui.Column(c).Key(s.active).FillWidth().Transition(motionSwap)
			body.Children(func() { a.varTabContent(c) })
		})
	})

	a.processPendingVarDelete()
	a.varDialogs(c)
	a.varBrowseModal(c)
}

// varTabBar renders the tab strip as accent pills, the same navigation shape as
// the SQL result tabs: one pill per tab (with a close button), "+" to add, and
// double-click rename.
func (a *App) varTabBar(c *myui.Context) {
	s := &a.vars
	t := c.Theme()
	myui.Row(c).FillWidth().Gap(t.Space(0.5)).AlignItems(myui.Center).Children(func() {
		for i := range s.cfg.Tabs {
			i := i
			if s.rename == i {
				// Inline rename: focused as it appears; commits on Enter,
				// the confirm button, or when the focus moves away.
				ti := myui.TextInput(c, &s.renameBuf).Width(t.Rem(12)).Grow(0).AutoFocus()
				focused := ti.Focused()
				if ti.Submitted() || (!focused && s.renameFocused) {
					a.renameVarTab(i, s.renameBuf)
				}
				s.renameFocused = focused
				okBtn := secondaryButton(c, "✓", nil)
				if okBtn.Clicked() {
					a.renameVarTab(i, s.renameBuf)
				}
				continue
			}
			active := i == s.active
			pill := myui.Row(c).AlignItems(myui.Center).Radius(t.Radius).Shrink(1).
				MaxWidth(t.Rem(18)).Transition(motionColor)
			switch {
			case active:
				pill.Background(t.Accent.Alpha(0.14))
			case pill.Hovered():
				pill.Background(t.SurfaceHover)
			}
			pill.Children(func() {
				btn := myui.ButtonBase(c).Gap(t.Space(0.75)).Shrink(1).MinWidth(0).
					Padding(t.Space(1), t.Space(1), t.Space(1), t.Space(2)).
					Radius(t.Radius).Transition(motionColor)
				if btn.Clicked() {
					s.active = i
				}
				if btn.DoubleClicked() {
					s.rename = i
					s.renameBuf = s.cfg.Tabs[i].Name
					s.renameFocused = false // a leftover true must not instantly "commit"
				}
				btn.Tooltip(a.t(Hint_RenameTab)).Children(func() {
					txt := myui.Text(c, s.cfg.Tabs[i].Name).FontSize(t.FontSize - 1).
						SingleLine().Shrink(1).MinWidth(0)
					if active {
						txt.Bold().TextColor(t.Accent)
					} else {
						txt.TextColor(t.TextMuted)
					}
				})
				// Close button (hidden while it is the only tab).
				if len(s.cfg.Tabs) > 1 {
					x := myui.ButtonBase(c).Padding(t.Space(0.75), t.Space(1)).
						Radius(max(t.Radius-2, 4)).Transition(motionColor)
					if x.Hovered() {
						x.Background(t.SurfacePressed)
					}
					if x.Clicked() {
						s.delTabOpen = true
						s.delTabIndex = i
					}
					x.Children(func() {
						color := t.TextMuted
						if active {
							color = t.Accent
						}
						myui.Icon(c, lucide.X()).Size(12, 12).TextColor(color)
					})
				}
			})
		}
		add := myui.ButtonBase(c).Gap(t.Space(1)).Padding(t.Space(1), t.Space(2)).Radius(t.Radius).
			Border(1, t.Border).Transition(motionColor)
		if add.Hovered() {
			add.Background(t.SurfaceHover)
		}
		if add.Clicked() {
			a.addVarTab()
		}
		add.Label(a.t(Label_Button_NewTab)).Children(func() {
			myui.Icon(c, lucide.Plus()).Size(14, 14).TextColor(t.TextMuted)
			myui.Text(c, a.t(Label_Button_NewTab)).FontSize(t.FontSize - 1).SingleLine().TextColor(t.TextMuted)
		})
	})
}

// varTabContent renders the active tab: the add-connection form and the
// connection cards.
func (a *App) varTabContent(c *myui.Context) {
	s := &a.vars
	t := c.Theme()
	if len(s.cfg.Tabs) == 0 {
		// No tabs yet (fresh config): point at the "+ New tab" button instead
		// of rendering an empty page.
		mutedText(c, a.t(Hint_NoVarTabs))
		return
	}
	tab := &s.cfg.Tabs[s.active]

	myui.Column(c).FillWidth().Gap(t.Space(1.5)).Children(func() {
		myui.Row(c).FillWidth().Gap(t.Space(1.5)).AlignItems(myui.Center).Children(func() {
			if secondaryButton(c, a.t(Label_Section_AddPLCConn), lucide.Plus()).
				Disabled(s.draftOpen).Clicked() {
				s.draftOpen = true
				s.draft = newVarConnDraft()
				s.draftErr = ""
			}
			if s.draftOpen {
				mutedText(c, a.t(Hint_ConnFormBusy)).FontSize(t.FontSize - 2)
			}
		})
		if s.draftOpen {
			a.varConnDraftForm(c)
		}
		if len(tab.Connections) == 0 && !s.draftOpen {
			emptyState(c, lucide.Cpu(), a.t(Hint_NoPLCConnections), a.t(Label_Section_AddPLCConn), func() {
				s.draftOpen = true
				s.draft = newVarConnDraft()
			})
			return
		}
		for j := range tab.Connections {
			a.varConnCard(c, tab, j)
		}
	})
}

// varConnDraftForm collects protocol + parameters of a new connection.
func (a *App) varConnDraftForm(c *myui.Context) {
	s := &a.vars
	t := c.Theme()
	card(c, func() {
		sectionHead(c, lucide.Plug(), a.t(Label_Section_AddPLCConn))
		optionForm(c, func() {
			optionField(c, a.t(Label_Field_Name), func() myui.Element {
				return myui.TextInput(c, &s.draft.name).Label(a.t(Label_Field_Name))
			})
			optionField(c, a.t(Label_Field_Protocol), func() myui.Element {
				return naturalRow(c, func() {
					segmented(c, &s.draft.protocol, "S7", "OPC UA")
				})
			})
			if s.draft.protocol == 0 {
				optionField(c, a.t(Label_Field_PLCIP), func() myui.Element {
					return myui.TextInput(c, &s.draft.ip).Label(a.t(Label_Field_PLCIP))
				})
				optionField(c, a.t(Label_Field_PLCType), func() myui.Element {
					return naturalRow(c, func() {
						seg := segmented(c, &s.draft.plcIdx, a.s7TypeLabels()...)
						if seg.Changed() {
							// A preset fills rack/slot; custom keeps the
							// current values for manual editing.
							if rack, slot, ok := config.PLCTypeRackSlot(config.VarS7Types()[s.draft.plcIdx]); ok {
								s.draft.rack = float64(rack)
								s.draft.slot = float64(slot)
							}
						}
					})
				})
				if config.VarS7Types()[s.draft.plcIdx] == config.VarPLCCustom {
					optionField(c, a.t(Label_Field_Rack), func() myui.Element {
						return naturalRow(c, func() {
							myui.NumberInput(c, &s.draft.rack, 0, 7, 1).Label(a.t(Label_Field_Rack))
						})
					})
					optionField(c, a.t(Label_Field_Slot), func() myui.Element {
						return naturalRow(c, func() {
							myui.NumberInput(c, &s.draft.slot, 0, 31, 1).Label(a.t(Label_Field_Slot))
						})
					})
				}
			} else {
				optionField(c, a.t(Label_Field_Endpoint), func() myui.Element {
					return myui.Row(c).FillWidth().Gap(t.Space(2)).AlignItems(myui.Center).Children(func() {
						myui.Select(c, &s.draft.endpointScheme, opcuaSchemes).
							Label(a.t(Label_Field_EndpointScheme))
						myui.TextInput(c, &s.draft.endpointHost).
							Placeholder(a.t(Placeholder_Host)).
							Label(a.t(Label_Field_EndpointHost)).
							Grow(1).Shrink(1).MinWidth(0)
					})
				})
				a.varAuthFields(c, &s.draft.authIdx, &s.draft.username, &s.draft.password)
			}
		})
		if s.draftErr != "" {
			noticeStrip(c, s.draftErr, true)
		}
		myui.Row(c).Gap(t.Space(1.5)).AlignItems(myui.Center).Children(func() {
			if accentButton(c, a.t(Label_Button_Save), lucide.Check()).Clicked() {
				a.createVarConn()
			}
			if ghostButton(c, a.t(Label_Button_Cancel), nil).Clicked() {
				s.draftOpen = false
				s.draftErr = ""
			}
		})
	})
}

// varAuthFields renders the OPC UA authentication selector and credentials.
func (a *App) varAuthFields(c *myui.Context, authIdx *int, username, password *string) {
	optionField(c, a.t(Label_Field_Auth), func() myui.Element {
		return naturalRow(c, func() {
			segmented(c, authIdx, a.t(Label_Option_AuthAnonymous), a.t(Label_Option_AuthUsername))
		})
	})
	if *authIdx == 1 {
		optionField(c, a.t(Label_Field_Username), func() myui.Element {
			return myui.TextInput(c, username).Label(a.t(Label_Field_Username))
		})
		optionField(c, a.t(Label_Field_Password), func() myui.Element {
			return myui.TextInput(c, password).Label(a.t(Label_Field_Password))
		})
	}
}

// connState returns the polled state of a connection ("stopped" when absent).
func (a *App) connState(id string) plc.Status {
	if st, ok := a.vars.statuses[id]; ok {
		return st
	}
	return plc.Status{ID: id, State: plc.StateStopped}
}

// varConnCard renders one connection: header with state and actions, the
// parameter form (read-only while connected) and the variable grid.
func (a *App) varConnCard(c *myui.Context, tab *config.VarTab, j int) {
	s := &a.vars
	t := c.Theme()
	conn := &tab.Connections[j]
	st := a.connState(conn.ID)
	connected := st.State == plc.StateConnected
	// Only a healthy connection locks the parameters: connecting and error
	// states keep them editable (and the card deletable) — the next connect
	// redials with the edited values.
	locked := st.State == plc.StateConnected

	card(c, func() {
		// Header: icon tile, name and target, state pill, then the actions.
		dotColor := t.TextMuted
		switch st.State {
		case plc.StateConnected:
			dotColor = t.Success
		case plc.StateConnecting:
			dotColor = t.Warning
		case plc.StateError:
			dotColor = t.Danger
		}
		myui.Row(c).FillWidth().Gap(t.Space(1.5)).AlignItems(myui.Center).Children(func() {
			iconTile(c, lucide.Cpu(), 30, 15)
			myui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(t.Space(0.25)).Children(func() {
				myui.Row(c).Gap(t.Space(1)).AlignItems(myui.Center).Children(func() {
					if n := strings.TrimSpace(conn.Name); n != "" {
						myui.Text(c, n).FontWeight(600).SingleLine().Shrink(1).MinWidth(0).Tooltip(n)
					}
					tagChip(c, conn.Protocol)
				})
				target := conn.TargetLabel()
				mutedText(c, target).FontSize(t.FontSize - 2).SingleLine().
					TruncateMiddle().Tooltip(target)
			})
			// The error text goes on its own line below (with the message); the
			// state pill above already marks the failure.
			if st.State != plc.StateError {
				statusChip(c, a.plcStateLabel(st.State), dotColor)
			}
			if s.pendingConns[conn.ID] != 0 {
				myui.Spinner(c)
			}
			if connected {
				if secondaryButton(c, a.t(Label_Button_Disconnect), lucide.Unplug()).
					Disabled(s.pendingConns[conn.ID] != 0).Clicked() {
					a.disconnectPLC(conn.ID)
				}
			} else {
				if secondaryButton(c, a.t(Label_Button_Connect), lucide.Plug()).
					Disabled(s.pendingConns[conn.ID] != 0 || !a.varParamsComplete(conn)).Clicked() {
					a.connectPLC(conn.ID)
				}
			}
			if dangerButton(c, a.t(Label_Button_DeleteConnection), lucide.Trash()).
				Disabled(locked).Clicked() {
				s.delConnOpen = true
				s.delConnID = conn.ID
				s.delConnLabel = conn.TargetLabel()
				if n := strings.TrimSpace(conn.Name); n != "" {
					s.delConnLabel = n + " (" + s.delConnLabel + ")"
				}
			}
		})
		if !connected && st.Err != "" {
			myui.Row(c).FillWidth().Gap(t.Space(1)).AlignItems(myui.Center).Children(func() {
				if st.State == plc.StateError {
					myui.Text(c, a.t(Label_State_Error)+":").Bold().SingleLine().TextColor(t.Danger)
				}
				myui.Text(c, st.Err).FontSize(t.FontSize - 1).TextColor(t.Danger).
					Grow(1).Shrink(1).Wrap().Role(myui.RoleAlert)
			})
		}
		if locked {
			myui.Text(c, a.t(Hint_ConnParamsLocked)).FontSize(t.FontSize - 2).TextColor(t.Warning).SingleLine()
		}
		// Edited parameters must not duplicate another connection's target:
		// the warning renders inline and the save refuses the snapshot (the
		// strict validation would otherwise fail on every save attempt).
		if targetErr := a.connTargetError(conn); targetErr != "" {
			myui.Text(c, targetErr).FontSize(t.FontSize - 1).TextColor(t.Warning).Wrap().Role(myui.RoleAlert)
		}

		// Parameters (read-only while connected). Text edits mark the section
		// dirty for the debounced save; NumberInput/Segmented save immediately.
		// They sit in an inset well so the variables below read as their own block.
		cui := a.connScratch(conn)
		myui.Column(c).FillWidth().Padding(t.Space(1.25), t.Space(1.5)).Radius(t.Radius).
			Background(t.Background).Border(1, t.Border).Children(func() {
			optionForm(c, func() {
				// The name is metadata, not a dial parameter: editable while
				// connected too. Empty or duplicate names are rejected inline and
				// never marked for save.
				optionFieldError(c, a.t(Label_Field_Name), cui.nameErr, func() myui.Element {
					ti := myui.TextInput(c, &conn.Name).Label(a.t(Label_Field_Name))
					if ti.Changed() {
						cui.nameErr = a.connNameError(conn)
						if cui.nameErr == "" {
							a.touchVars(false)
						}
					}
					return ti
				})
				if conn.Protocol == config.VarProtocolS7 {
					optionField(c, a.t(Label_Field_PLCIP), func() myui.Element {
						ti := myui.TextInput(c, &conn.S7.IP).Label(a.t(Label_Field_PLCIP)).Disabled(locked)
						if ti.Changed() {
							a.touchVars(false)
						}
						return ti
					})
					optionField(c, a.t(Label_Field_PLCType), func() myui.Element {
						return naturalRow(c, func() {
							seg := segmented(c, &cui.plcIdx, a.s7TypeLabels()...).Disabled(locked)
							if seg.Changed() {
								// A preset fills rack/slot; custom keeps the
								// stored values for manual editing.
								conn.S7.PLCType = config.VarS7Types()[cui.plcIdx]
								if rack, slot, ok := config.PLCTypeRackSlot(conn.S7.PLCType); ok {
									conn.S7.Rack, conn.S7.Slot = rack, slot
									cui.rack, cui.slot = float64(rack), float64(slot)
								}
								a.touchVars(true)
							}
						})
					})
					if cui.plcIdx == len(config.VarS7Types())-1 {
						optionField(c, a.t(Label_Field_Rack), func() myui.Element {
							return naturalRow(c, func() {
								ni := myui.NumberInput(c, &cui.rack, 0, 7, 1).Label(a.t(Label_Field_Rack)).Disabled(locked)
								if ni.Changed() {
									conn.S7.Rack = int(math.Round(cui.rack))
									a.touchVars(true)
								}
							})
						})
						optionField(c, a.t(Label_Field_Slot), func() myui.Element {
							return naturalRow(c, func() {
								ni := myui.NumberInput(c, &cui.slot, 0, 31, 1).Label(a.t(Label_Field_Slot)).Disabled(locked)
								if ni.Changed() {
									conn.S7.Slot = int(math.Round(cui.slot))
									a.touchVars(true)
								}
							})
						})
					}
				} else {
					optionField(c, a.t(Label_Field_Endpoint), func() myui.Element {
						return myui.Row(c).FillWidth().Gap(t.Space(2)).AlignItems(myui.Center).Children(func() {
							sel := myui.Select(c, &cui.epScheme, opcuaSchemes).
								Label(a.t(Label_Field_EndpointScheme)).Disabled(locked)
							ti := myui.TextInput(c, &cui.epHost).
								Placeholder(a.t(Placeholder_Host)).
								Label(a.t(Label_Field_EndpointHost)).
								Disabled(locked).Grow(1).Shrink(1).MinWidth(0)
							if sel.Changed() || ti.Changed() {
								conn.OPCUA.Endpoint = joinOPCUAEndpoint(cui.epScheme, cui.epHost)
								a.touchVars(sel.Changed())
							}
						})
					})
					var authChanged bool
					optionField(c, a.t(Label_Field_Auth), func() myui.Element {
						return naturalRow(c, func() {
							seg := segmented(c, &cui.authIdx, a.t(Label_Option_AuthAnonymous), a.t(Label_Option_AuthUsername))
							authChanged = seg.Changed()
						})
					})
					if authChanged {
						conn.OPCUA.Auth = config.VarAuthAnonymous
						if cui.authIdx == 1 {
							conn.OPCUA.Auth = config.VarAuthUsername
						}
						a.touchVars(true)
					}
					if cui.authIdx == 1 {
						optionField(c, a.t(Label_Field_Username), func() myui.Element {
							ti := myui.TextInput(c, &conn.OPCUA.Username).Label(a.t(Label_Field_Username)).Disabled(locked)
							if ti.Changed() {
								a.touchVars(false)
							}
							return ti
						})
						optionField(c, a.t(Label_Field_Password), func() myui.Element {
							ti := myui.TextInput(c, &conn.OPCUA.Password).Label(a.t(Label_Field_Password)).Disabled(locked)
							if ti.Changed() {
								a.touchVars(false)
							}
							return ti
						})
					}
				}
			})
		})

		a.varGrid(c, conn, st)
	})
}

// varGrid renders the variable table of one connection (header + rows) and
// the add-variable action.
func (a *App) varGrid(c *myui.Context, conn *config.VarConnection, st plc.Status) {
	t := c.Theme()
	myui.Column(c).FillWidth().Gap(t.Space(1)).Children(func() {
		myui.Row(c).FillWidth().Gap(t.Space(1.25)).AlignItems(myui.Center).Children(func() {
			iconTile(c, lucide.Variable(), 24, 13)
			myui.Text(c, a.t(Label_Section_Variables)).FontSize(t.FontSize).FontWeight(600).
				SingleLine().Role(myui.RoleHeading).Level(2)
			tagChip(c, fmt.Sprint(len(conn.Variables)))
			myui.Spacer(c).Grow(1)
			if secondaryButton(c, a.t(Label_Button_AddVariable), lucide.Plus()).Clicked() {
				a.addVarDef(conn)
			}
		})
		if len(conn.Variables) == 0 {
			mutedText(c, a.t(Hint_NoVariables)).FontSize(t.FontSize - 1)
			return
		}
		// Horizontal scroll keeps the grid usable in narrow windows. The header
		// and the rows share one inset well and the same row padding, so every
		// column lines up with its header.
		myui.Column(c).FillWidth().Padding(t.Space(1), t.Space(1.25)).Radius(t.Radius).
			Background(t.Background).Border(1, t.Border).Children(func() {
			myui.ScrollHorizontal(c).FillWidth().MinWidth(0).Shrink(1).Children(func() {
				myui.Column(c).Gap(t.Space(0.75)).MinWidth(t.Rem(72)).Children(func() {
					// Header row. The type column matches the Select's rendered
					// width (Rem(10)); narrower Widths are ignored by Select,
					// which would shift every following column off its header.
					myui.Row(c).Gap(t.Space(2)).AlignItems(myui.Center).
						Padding(t.Space(0.5), t.Space(1)).Children(func() {
						captionText(c, a.t(Label_Column_Name)).Width(t.Rem(8))
						captionText(c, a.t(Label_Column_Address)).Width(t.Rem(15))
						captionText(c, a.t(Label_Column_Type)).Width(t.Rem(10))
						captionText(c, a.t(Label_Column_Interval)).Width(t.Rem(6))
						captionText(c, a.t(Label_Column_Value)).Width(t.Rem(9))
						captionText(c, a.t(Label_Column_Write)).Width(t.Rem(9))
						myui.Text(c, "").Grow(1).Shrink(1)
					})
					for k := range conn.Variables {
						a.varRow(c, conn, k, st)
					}
				})
			})
		})
	})
}

// varRow renders one variable row: name, address (or browse), type, interval,
// current value, write value and the read/auto-toggle/write/delete actions
// with the result status of the last operation.
func (a *App) varRow(c *myui.Context, conn *config.VarConnection, k int, st plc.Status) {
	t := c.Theme()
	connected := st.State == plc.StateConnected
	def := &conn.Variables[k]
	row := a.rowScratch(def.ID)

	rowEl := myui.Row(c).FillWidth().Gap(t.Space(2)).AlignItems(myui.Center).
		Padding(t.Space(0.5), t.Space(1)).Radius(t.Radius).Transition(motionColor)
	if rowEl.Hovered() {
		rowEl.Background(t.Surface)
	}
	rowEl.Children(func() {
		// The variable name must be unique within the connection and not
		// empty; invalid edits show red and are not marked for save.
		ni := myui.TextInput(c, &def.Name).Width(t.Rem(8)).Shrink(0).Label(a.t(Label_Column_Name))
		if ni.Changed() {
			row.nameErr = a.varNameError(conn, def)
			if row.nameErr == "" {
				a.touchVars(false)
			}
		}
		if row.nameErr != "" {
			ni.TextColor(t.Danger).Tooltip(row.nameErr)
		} else {
			ni.Tooltip(def.Name)
		}

		// Address: text input for S7 with live validation; browse for OPC UA.
		if conn.Protocol == config.VarProtocolS7 {
			addrErr := ""
			if strings.TrimSpace(def.Address) != "" {
				if _, err := plc.ParseS7Address(def.Address, def.Type); err != nil {
					addrErr = err.Error()
				}
			}
			ai := myui.TextInput(c, &def.Address).Width(t.Rem(15)).Shrink(0).Label(a.t(Label_Column_Address))
			if addrErr != "" {
				ai.TextColor(t.Danger).Tooltip(addrErr)
			} else {
				ai.Tooltip(def.Address)
			}
			if ai.Changed() {
				a.touchVars(false)
			}
		} else {
			// Node ID text and the browse action share the fixed address
			// column, so the columns after it line up with the header (and
			// with S7 rows, which render no browse button).
			myui.Row(c).Width(t.Rem(15)).Shrink(0).Gap(t.Space(1)).AlignItems(myui.Center).Children(func() {
				myui.Text(c, def.Address).Grow(1).Shrink(1).MinWidth(0).SingleLine().
					TruncateMiddle().Tooltip(def.Address).TextColor(t.TextMuted)
				if actionButton(c, a.t(Label_Button_Browse)).Clicked() {
					a.openVarBrowse(conn, def)
				}
			})
		}

		ti := myui.Select(c, &def.Type, config.VarTypes(conn.Protocol)).Width(t.Rem(10)).Shrink(0).Label(a.t(Label_Column_Type))
		if ti.Changed() {
			a.touchVars(true)
		}

		// Interval in seconds, typed by hand (no stepper buttons); empty or
		// out-of-range input keeps the previous value and marks the field.
		// The pre-parse only feeds the invalid mark; the commit re-parses
		// after the input built, when the binding has the typed value.
		sec, perr := strconv.ParseFloat(strings.TrimSpace(row.interval), 64)
		intervalOK := perr == nil && sec >= 0 && sec <= 86400
		ni2 := myui.TextInput(c, &row.interval).Width(t.Rem(6)).Shrink(0).
			Label(a.t(Label_Column_Interval)).Invalid(!intervalOK).
			Tooltip(a.t(Hint_PollOff))
		if ni2.Changed() {
			if v, err := strconv.ParseFloat(strings.TrimSpace(row.interval), 64); err == nil && v >= 0 && v <= 86400 {
				def.IntervalMS = int(math.Round(v * 1000))
				a.touchVars(false)
			}
		}

		// Current value: the latest polled value or the read error.
		a.varValueCell(c, conn, def, row)

		// Write value draft with live format validation; an invalid draft
		// disables the write button.
		wErr := plc.ValidValueInput(def.Type, row.write)
		wi := myui.TextInput(c, &row.write).Width(t.Rem(9)).Shrink(0).Label(a.t(Label_Column_Write))
		if wErr != nil {
			wi.TextColor(t.Danger).Tooltip(wErr.Error())
		}
		// Read column: a manual read for variables without auto poll, the
		// auto-read on/off toggle for the others.
		if connected && def.IntervalMS > 0 {
			label := a.t(Label_Button_AutoOn)
			if st.Paused[def.ID] {
				label = a.t(Label_Button_AutoOff)
			}
			if actionButton(c, label).Clicked() {
				a.pauseVarDef(conn, def, !st.Paused[def.ID])
			}
		} else {
			if actionButton(c, a.t(Label_Button_Read)).Disabled(!connected).Clicked() {
				a.readVarDef(conn, def)
			}
		}
		if actionButton(c, a.t(Label_Button_Write)).Disabled(!connected || strings.TrimSpace(row.write) == "" || wErr != nil).Clicked() {
			a.writeVarDef(conn, def, row.write)
		}
		del := styleActionButton(c, myui.ButtonBase(c).Padding(t.Space(1), t.Space(1.5)).Radius(t.Radius).Label(a.t(Label_Button_Delete)))
		del.Children(func() {
			myui.Icon(c, lucide.X()).Size(12, 12).TextColor(t.TextMuted)
		})
		if del.Clicked() {
			a.requestVarDelete(conn.ID, def.ID)
			return
		}
		// Result of the last read/write: success or error, nothing before
		// the first operation.
		a.varStatusCell(c, conn, def)
	})
}

// varNameError validates a variable name edit: empty or duplicated names
// (within the connection) are rejected with a message, "" when acceptable.
func (a *App) varNameError(conn *config.VarConnection, def *config.VarDef) string {
	n := strings.TrimSpace(def.Name)
	if n == "" {
		return a.t(Fmt_VarNameEmpty)
	}
	for i := range conn.Variables {
		other := &conn.Variables[i]
		if other.ID != def.ID && strings.EqualFold(strings.TrimSpace(other.Name), n) {
			return fmt.Sprintf(a.t(Fmt_VarNameExists), n)
		}
	}
	return ""
}

// varValueCell renders the current value of one variable (TRUE/FALSE for
// bool). Read errors surface in the row status cell; the last successfully
// read value stays visible here instead of being blanked by "—".
func (a *App) varValueCell(c *myui.Context, conn *config.VarConnection, def *config.VarDef, row *varRowUI) {
	t := c.Theme()
	if st, ok := a.vars.statuses[conn.ID]; ok {
		if v, ok := st.Vars[def.ID]; ok {
			if v.Err == "" && v.Value != nil {
				text := row.lastValue
				if s, err := plc.FormatValue(def.Type, v.Value); err == nil {
					text = s
				} else {
					text = fmt.Sprint(v.Value)
				}
				noteVarValue(row, text, c.Now())
				row.lastTip = formatTime(v.At)
			}
		}
	}
	text := row.lastValue
	if text == "" {
		text = "—"
	}
	cell := a.dataText(myui.Text(c, text).Width(t.Rem(9)).Shrink(0).SingleLine().TruncateMiddle().
		Tooltip(row.lastTip).TextColor(t.Text).FontWeight(600).Selectable())
	// A changed value lights the cell for motionFlash and fades out in a Draw:
	// frames that only paint, a few hundred milliseconds per change, and nothing
	// at all once it is done or while the desktop asks for less motion.
	if row.flashRun > 0 && !c.Preferences().ReduceMotion {
		cell.Draw(func(p *myui.Painter, r myui.Rect) {
			age := p.Now().Sub(row.flashAt)
			if age < 0 || age >= motionFlash {
				return
			}
			k := 1 - float32(age)/float32(motionFlash)
			p.Fill(r, t.Accent.Alpha(0.16*k), t.Space(0.5))
			p.AnimationFrame()
		})
	}
}

// noteVarValue records the value about to be shown and reports whether it
// differs from the one shown before, which starts the one-shot highlight. The
// first value and a repeated one are not changes.
func noteVarValue(row *varRowUI, value string, now time.Time) bool {
	changed := row.lastValue != "" && row.lastValue != value
	if changed {
		row.flashRun++
		row.flashAt = now
	}
	row.lastValue = value
	return changed
}

// varStatusCell renders the result of the last read/write at the end of the
// row: success or error once one happened, nothing before the first
// operation.
func (a *App) varStatusCell(c *myui.Context, conn *config.VarConnection, def *config.VarDef) {
	t := c.Theme()
	st, ok := a.vars.statuses[conn.ID]
	if !ok {
		return
	}
	v, ok := st.Vars[def.ID]
	if !ok || v.At.IsZero() {
		return
	}
	if v.Err != "" {
		myui.Text(c, a.t(Label_State_VarError)).TextColor(t.Danger).SingleLine().Tooltip(v.Err)
		return
	}
	myui.Text(c, a.t(Label_State_VarSuccess)).TextColor(t.Success).SingleLine().Tooltip(formatTime(v.At))
}

// ---------- scratch maps ----------

func (a *App) rowScratch(id string) *varRowUI {
	s := &a.vars
	if row, ok := s.rows[id]; ok {
		return row
	}
	// Sync the interval scratch with the configured value.
	for _, tab := range s.cfg.Tabs {
		for _, conn := range tab.Connections {
			for _, def := range conn.Variables {
				if def.ID == id {
					row := &varRowUI{interval: strconv.FormatFloat(float64(def.IntervalMS)/1000, 'f', -1, 64)}
					s.rows[id] = row
					return row
				}
			}
		}
	}
	row := &varRowUI{}
	s.rows[id] = row
	return row
}

func (a *App) connScratch(conn *config.VarConnection) *connRowUI {
	s := &a.vars
	if cui, ok := s.conns[conn.ID]; ok {
		return cui
	}
	epScheme, epHost := splitOPCUAEndpoint(conn.OPCUA.Endpoint)
	cui := &connRowUI{
		rack:     float64(conn.S7.Rack),
		slot:     float64(conn.S7.Slot),
		authIdx:  0,
		plcIdx:   len(config.VarS7Types()) - 1,
		epScheme: epScheme,
		epHost:   epHost,
	}
	for i, t := range config.VarS7Types() {
		if t == conn.S7.PLCType {
			cui.plcIdx = i
		}
	}
	if conn.OPCUA.Auth == config.VarAuthUsername {
		cui.authIdx = 1
	}
	s.conns[conn.ID] = cui
	return cui
}

// connNameError validates a connection name edit: empty or duplicated names
// (across all tabs) are rejected with a message, "" when acceptable.
func (a *App) connNameError(conn *config.VarConnection) string {
	n := strings.TrimSpace(conn.Name)
	if n == "" {
		return a.t(Fmt_ConnNameEmpty)
	}
	if tabName, found := a.vars.cfg.FindDuplicateConnName(n, conn.ID); found {
		return fmt.Sprintf(a.t(Fmt_ConnNameExists), n, tabName)
	}
	return ""
}

// connTargetError reports when a connection's parameters duplicate another
// connection's target ("" when unique). Unlike the name checks this is
// evaluated on every build (not only on edits), so a draft edited while the
// other connection list changes still shows the conflict.
func (a *App) connTargetError(conn *config.VarConnection) string {
	if tabName, otherID, found := a.vars.cfg.FindDuplicateTarget(conn.Protocol, conn.Target(), conn.ID); found {
		return fmt.Sprintf(a.t(Fmt_VarTargetExists), conn.TargetLabel(), tabName, otherID)
	}
	return ""
}

// ---------- actions ----------

// setVarsErr records a page-level error tagged with its source; clearVarsErr
// drops only errors of the same source, so a save error does not wipe a tab
// rename error (and vice versa). Connection action errors live in actionErr.
func (a *App) setVarsErr(from, msg string) {
	s := &a.vars
	s.err = msg
	s.errFrom = from
}

func (a *App) clearVarsErr(from string) {
	s := &a.vars
	if s.errFrom == from {
		s.err = ""
		s.errFrom = ""
	}
}

// hasVarNameError reports whether any inline name validation error is still
// showing — a snapshot with such a name would fail the strict validation
// (and Normalize would silently rename it on disk).
func (a *App) hasVarNameError() bool {
	s := &a.vars
	for _, r := range s.rows {
		if r.nameErr != "" {
			return true
		}
	}
	for _, cu := range s.conns {
		if cu.nameErr != "" {
			return true
		}
	}
	return false
}

// varsSaveBlocked returns the localized reason a snapshot must not be
// persisted ("" = saveable): invalid names still on screen, or a document
// that would fail the strict validation (e.g. a duplicated connection target
// after editing parameters). Normalize runs first — exactly like the save
// path — so repairs it performs (default names) do not block the save.
func (a *App) varsSaveBlocked(snapshot config.Variables) string {
	if a.hasVarNameError() {
		return a.t(Msg_VariablesNameInvalid)
	}
	snapshot.Normalize()
	if err := snapshot.Validate(); err != nil {
		return fmt.Sprintf(a.t(Msg_VariablesInvalid), err)
	}
	return ""
}

// touchVars marks the section dirty; saveNow persists immediately (structural
// changes), otherwise the debounced save of the view takes over.
func (a *App) touchVars(saveNow bool) {
	s := &a.vars
	s.dirty = true
	s.changeSeq++
	s.saveAt = time.Time{} // schedule a fresh deadline on the next frame
	s.saveHold = false     // a new edit re-arms auto-saving
	if saveNow {
		a.saveVariables()
	}
}

// saveVariables persists the whole variables section (background). While a
// save is in flight new edits stay dirty; the completion callback schedules
// the follow-up save so no change is lost (last write wins on config.json).
// A failed or blocked save sets saveHold instead of retrying automatically:
// every retry would fail the same way until the user edits again.
func (a *App) saveVariables() {
	s := &a.vars
	if s.saving || s.saveHold {
		return
	}
	snapshot := s.cfg.Clone()
	if msg := a.varsSaveBlocked(snapshot); msg != "" {
		a.setVarsErr("save", msg)
		s.saveHold = true
		return
	}
	s.saving = true
	seq := s.changeSeq
	go func() {
		err := a.ctrl.SaveVariableTabs(snapshot)
		a.runUI(func() {
			s := &a.vars
			s.saving = false
			s.saveAt = time.Time{}
			if err != nil {
				a.setVarsErr("save", fmt.Sprintf(a.t(Msg_VariablesSaveFailed), err))
				s.saveHold = true
				return
			}
			a.clearVarsErr("save")
			if seq == s.changeSeq {
				s.dirty = false
			}
			// Otherwise edits happened during the save: dirty stays and the
			// view schedules the follow-up save.
		})
	}()
}

// flushVarsSave persists pending Variables edits synchronously — used where
// the debounced background save cannot run (leaving the page, quitting):
// the c.After timer only ticks while the Variables page builds frames.
// Blocked snapshots stay local (the invalid value is never written to disk).
func (a *App) flushVarsSave() {
	s := &a.vars
	if !s.loaded || !s.dirty {
		return
	}
	snapshot := s.cfg.Clone()
	if msg := a.varsSaveBlocked(snapshot); msg != "" {
		a.setVarsErr("save", msg)
		return
	}
	if err := a.ctrl.SaveVariableTabs(snapshot); err != nil {
		a.setVarsErr("save", fmt.Sprintf(a.t(Msg_VariablesSaveFailed), err))
		return
	}
	s.dirty = false
	s.saveHold = false
	a.clearVarsErr("save")
}

func (a *App) addVarTab() {
	s := &a.vars
	s.cfg.Tabs = append(s.cfg.Tabs, config.VarTab{
		ID:          config.NextVarID("vtab", s.cfg.EachVarID),
		Name:        config.NextVarTabName(s.cfg.Tabs),
		Connections: []config.VarConnection{},
	})
	s.active = len(s.cfg.Tabs) - 1
	a.touchVars(true)
}

func (a *App) renameVarTab(i int, name string) {
	s := &a.vars
	name = strings.TrimSpace(name)
	// Tab names must be unique and not empty: invalid input keeps the
	// rename editor open with an error instead of auto-renaming.
	if name == "" {
		a.setVarsErr("tab", a.t(Fmt_TabNameEmpty))
		return
	}
	for j, tab := range s.cfg.Tabs {
		if j != i && strings.EqualFold(tab.Name, name) {
			a.setVarsErr("tab", fmt.Sprintf(a.t(Fmt_TabNameExists), name))
			return
		}
	}
	s.rename = -1
	s.renameFocused = false
	a.clearVarsErr("tab")
	s.cfg.Tabs[i].Name = name
	a.touchVars(true)
}

// purgeConnScratch drops the widget scratch of one connection and its
// variables (IDs are never reused, so leftover entries would accumulate).
func (a *App) purgeConnScratch(conn *config.VarConnection) {
	s := &a.vars
	delete(s.conns, conn.ID)
	delete(s.pendingConns, conn.ID)
	for _, def := range conn.Variables {
		delete(s.rows, def.ID)
	}
}

func (a *App) deleteVarTab(i int) {
	s := &a.vars
	if i < 0 || i >= len(s.cfg.Tabs) {
		return
	}
	// Stop the connections of this tab before removing them.
	for j := range s.cfg.Tabs[i].Connections {
		a.disconnectPLC(s.cfg.Tabs[i].Connections[j].ID)
	}
	for j := range s.cfg.Tabs[i].Connections {
		a.purgeConnScratch(&s.cfg.Tabs[i].Connections[j])
	}
	s.cfg.Tabs = append(s.cfg.Tabs[:i], s.cfg.Tabs[i+1:]...)
	if s.active >= len(s.cfg.Tabs) {
		s.active = len(s.cfg.Tabs) - 1
	}
	if s.rename == i {
		s.rename = -1
	} else if s.rename > i {
		s.rename--
	}
	a.touchVars(true)
}

// createVarConn validates the draft form and appends the connection.
func (a *App) createVarConn() {
	s := &a.vars
	s.draftErr = ""
	var conn config.VarConnection
	if s.draft.protocol == 0 {
		if strings.TrimSpace(s.draft.ip) == "" {
			s.draftErr = fmt.Sprintf(a.t(Fmt_ErrEmpty), a.t(Label_Field_PLCIP))
			return
		}
		conn = config.VarConnection{
			Protocol: config.VarProtocolS7,
			S7: config.VarS7Params{
				IP:      strings.TrimSpace(s.draft.ip),
				PLCType: config.VarS7Types()[s.draft.plcIdx],
				Rack:    int(math.Round(s.draft.rack)),
				Slot:    int(math.Round(s.draft.slot)),
			},
		}
	} else {
		if strings.TrimSpace(s.draft.endpointHost) == "" {
			s.draftErr = fmt.Sprintf(a.t(Fmt_ErrEmpty), a.t(Label_Field_Endpoint))
			return
		}
		auth := config.VarAuthAnonymous
		if s.draft.authIdx == 1 {
			auth = config.VarAuthUsername
		}
		conn = config.VarConnection{
			Protocol: config.VarProtocolOPCUA,
			OPCUA: config.VarOPCUAParams{
				Endpoint:       joinOPCUAEndpoint(s.draft.endpointScheme, s.draft.endpointHost),
				SecurityPolicy: config.VarSecurityNone,
				SecurityMode:   config.VarSecurityNone,
				Auth:           auth,
				Username:       strings.TrimSpace(s.draft.username),
				Password:       s.draft.password,
			},
		}
	}
	// The name defaults to the next conn-N; a given name must be unique.
	conn.Name = strings.TrimSpace(s.draft.name)
	if conn.Name == "" {
		conn.Name = config.NextVarConnName(s.cfg)
	} else if tabName, found := s.cfg.FindDuplicateConnName(conn.Name, ""); found {
		s.draftErr = fmt.Sprintf(a.t(Fmt_ConnNameExists), conn.Name, tabName)
		return
	}
	// One target may exist only once across all tabs.
	if tabName, connID, found := s.cfg.FindDuplicateTarget(conn.Protocol, conn.Target(), ""); found {
		s.draftErr = fmt.Sprintf(a.t(Fmt_VarTargetExists), conn.TargetLabel(), tabName, connID)
		return
	}
	conn.ID = config.NextVarID("vconn", s.cfg.EachVarID)
	conn.Variables = []config.VarDef{}
	tab := &s.cfg.Tabs[s.active]
	tab.Connections = append(tab.Connections, conn)
	s.draftOpen = false
	a.touchVars(true)
}

func (a *App) deleteVarConn(id string) {
	s := &a.vars
	a.disconnectPLC(id)
	tab := &s.cfg.Tabs[s.active]
	for j := range tab.Connections {
		if tab.Connections[j].ID == id {
			a.purgeConnScratch(&tab.Connections[j])
			tab.Connections = append(tab.Connections[:j], tab.Connections[j+1:]...)
			break
		}
	}
	a.touchVars(true)
}

func (a *App) addVarDef(conn *config.VarConnection) {
	// Variable names default to the next var_N within the connection.
	conn.Variables = append(conn.Variables, config.VarDef{
		ID:         config.NextVarID("var", a.vars.cfg.EachVarID),
		Name:       config.NextVarDefName(conn),
		Type:       config.VarTypes(conn.Protocol)[0],
		IntervalMS: 0,
	})
	a.touchVars(true)
}

// requestVarDelete marks a variable for deletion; processPendingVarDelete
// applies it after the frame finished building. Requests within a short
// window of the previous one are dropped: on a double click the rows shift
// up after the first deletion and the second click would land on the delete
// button of the neighboring row.
func (a *App) requestVarDelete(connID, varID string) {
	s := &a.vars
	if !s.lastDelAt.IsZero() && time.Since(s.lastDelAt) < varDeleteDebounce {
		return
	}
	s.lastDelAt = time.Now()
	s.pendingDel = true
	s.pendingDelConn = connID
	s.pendingDelVar = varID
}

// processPendingVarDelete removes the variable deleted in the last frame.
func (a *App) processPendingVarDelete() {
	s := &a.vars
	if !s.pendingDel {
		return
	}
	s.pendingDel = false
	for ti := range s.cfg.Tabs {
		for ci := range s.cfg.Tabs[ti].Connections {
			conn := &s.cfg.Tabs[ti].Connections[ci]
			if conn.ID != s.pendingDelConn {
				continue
			}
			for k := range conn.Variables {
				if conn.Variables[k].ID != s.pendingDelVar {
					continue
				}
				conn.Variables = append(conn.Variables[:k], conn.Variables[k+1:]...)
				delete(s.rows, s.pendingDelVar)
				a.touchVars(true)
				return
			}
		}
	}
}

// varParamsComplete reports whether a connection has enough parameters to dial.
func (a *App) varParamsComplete(conn *config.VarConnection) bool {
	if conn.Protocol == config.VarProtocolS7 {
		return strings.TrimSpace(conn.S7.IP) != ""
	}
	_, host := splitOPCUAEndpoint(conn.OPCUA.Endpoint)
	return strings.TrimSpace(host) != ""
}

// runVarConnAction runs a connect/disconnect in the background with the
// pending spinner on that connection's card. Each connection owns its own
// slot: a second action on another connection does not cancel the first one,
// and a newer action for the same connection takes the slot from the stale
// callback.
func (a *App) runVarConnAction(id string, fn func() error) {
	s := &a.vars
	s.actionSeq++
	seq := s.actionSeq
	if s.pendingConns == nil {
		s.pendingConns = map[string]uint64{}
	}
	s.pendingConns[id] = seq
	s.actionErr = ""
	go func() {
		err := fn()
		a.runUI(func() {
			s := &a.vars
			if s.pendingConns[id] != seq {
				return // a newer action owns the slot (or the page reloaded)
			}
			delete(s.pendingConns, id)
			if err != nil {
				s.actionErr = err.Error()
			}
			s.lastPoll = time.Time{}
		})
	}()
}

func (a *App) connectPLC(id string) {
	a.runVarConnAction(id, func() error { return a.ctrl.ConnectPLC(id) })
}

func (a *App) disconnectPLC(id string) {
	a.runVarConnAction(id, func() error { return a.ctrl.DisconnectPLC(id) })
}

// pauseVarDef toggles the auto poll of one variable; the manager reports the
// new state via the polled status (the poll reset refreshes it at once).
func (a *App) pauseVarDef(conn *config.VarConnection, def *config.VarDef, paused bool) {
	if err := a.ctrl.PausePLCVar(conn.ID, def.ID, paused); err != nil {
		a.setToast(err.Error())
	}
	a.vars.lastPoll = time.Time{}
}

// readVarDef triggers one manual read; the result lands in the polled status.
func (a *App) readVarDef(conn *config.VarConnection, def *config.VarDef) {
	varID := def.ID
	go func() {
		err := a.ctrl.ReadPLCVar(conn.ID, varID)
		a.runUI(func() {
			if err != nil {
				a.setToast(err.Error())
			}
			a.vars.lastPoll = time.Time{}
		})
	}()
}

// writeVarDef writes the draft value; parse errors surface as a toast, PLC
// results land in the polled status.
func (a *App) writeVarDef(conn *config.VarConnection, def *config.VarDef, raw string) {
	varID := def.ID
	go func() {
		err := a.ctrl.WritePLCVar(conn.ID, varID, raw)
		a.runUI(func() {
			if err != nil {
				a.setToast(err.Error())
			}
			a.vars.lastPoll = time.Time{}
		})
	}()
}

// plcStateLabel translates a PLC connection state.
func (a *App) plcStateLabel(state string) string {
	switch state {
	case plc.StateConnecting:
		return a.t(Label_State_Connecting)
	case plc.StateConnected:
		return a.t(Label_State_Connected)
	case plc.StateError:
		return a.t(Label_State_Error)
	}
	return a.t(Label_State_Stopped)
}

// ---------- dialogs ----------

func (a *App) varDialogs(c *myui.Context) {
	s := &a.vars
	// Delete tab confirmation.
	if s.delTabOpen {
		name := ""
		if s.delTabIndex >= 0 && s.delTabIndex < len(s.cfg.Tabs) {
			name = s.cfg.Tabs[s.delTabIndex].Name
		}
		if myui.AlertDialog(c, &s.delTabOpen,
			a.t(Label_Dialog_DeleteVarTab),
			fmt.Sprintf(a.t(Msg_ConfirmDeletePLCTab), name),
			a.t(Label_Button_Cancel),
			a.t(Label_Dialog_DeleteVarTab),
		) == 1 {
			a.deleteVarTab(s.delTabIndex)
		}
	}
	// Delete connection confirmation.
	if s.delConnOpen {
		if myui.AlertDialog(c, &s.delConnOpen,
			a.t(Label_Dialog_DeleteConnection),
			fmt.Sprintf(a.t(Msg_ConfirmDeletePLCConn), s.delConnLabel),
			a.t(Label_Button_Cancel),
			a.t(Label_Dialog_DeleteConnection),
		) == 1 {
			a.deleteVarConn(s.delConnID)
		}
	}
}
