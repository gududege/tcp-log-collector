package ui

import (
	"fmt"

	myui "github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/icons/lucide"

	"tcp-log-collector/internal/config"
	"tcp-log-collector/internal/plc"
)

// The OPC UA node browser: a modal with a lazily loaded address space tree.
// Expanding a node browses one level (async); selecting a variable node
// resolves its data type (async) and the Select button fills the variable's
// address and type.

// browseItem is one node of the browse tree.
type browseItem struct {
	node plc.BrowseNode
	open *bool // nil for leaves
	// loaded marks that the children have been fetched; loading guards the
	// in-flight browse request (and the node type resolution below).
	loaded  bool
	loading bool
	kids    []*browseItem

	// type resolution of variable nodes (on selection); reason names why a
	// variable cannot be bound (plc.BrowseRejectStruct/Array)
	typeKnown bool
	dataType  string
	reason    string
	typeErr   string
}

// browseState is the session state of the browse modal.
type browseState struct {
	open    bool
	connID  string
	varID   string // the variable being edited
	title   string
	root    []*browseItem
	sel     *browseItem
	err     string
	loading bool
}

// openVarBrowse opens the modal for one variable of one connection and starts
// loading the root level (the Objects folder).
func (a *App) openVarBrowse(conn *config.VarConnection, def *config.VarDef) {
	s := &a.vars
	s.browse = browseState{
		open:   true,
		connID: conn.ID,
		varID:  def.ID,
		title:  conn.TargetLabel(),
	}
	a.beginBrowseSession()
	a.browseLoad(nil, "")
}

// browseLoad loads the children of parent into item (nil item = root level).
func (a *App) browseLoad(item *browseItem, parent string) {
	s := &a.vars
	if item != nil {
		item.loading = true
	} else {
		s.browse.loading = true
	}
	connID := s.browse.connID
	// The session token captured here is compared, never re-armed: loads of
	// one session may run concurrently (root, expansions, type lookups).
	seq := s.browseSeq

	go func() {
		nodes, err := a.ctrl.BrowseOPCUA(connID, parent)
		a.runUI(func() {
			s := &a.vars
			if seq != s.browseSeq || !s.browse.open {
				return // modal closed, refreshed or reopened in the meantime
			}
			if err != nil {
				s.browse.err = err.Error()
				if item != nil {
					item.loading = false
				} else {
					s.browse.loading = false
				}
				return
			}
			kids := make([]*browseItem, 0, len(nodes))
			for _, n := range nodes {
				// Objects and variables get their open flag allocated once so
				// expansion state survives across frames: struct/UDT instances
				// are variables that hold member variables.
				bi := &browseItem{node: n}
				if n.NodeClass == plc.NodeClassObject || n.NodeClass == plc.NodeClassVariable {
					bi.open = boolPtr(false)
				}
				kids = append(kids, bi)
			}
			if item != nil {
				item.kids = kids
				item.loaded = true
				item.loading = false
				// A variable without children was a leaf all along: collapse
				// it back (its expansion just cost one browse).
				if len(kids) == 0 && item.node.NodeClass == plc.NodeClassVariable {
					item.open = nil
				}
			} else {
				s.browse.root = kids
				s.browse.loading = false
			}
		})
	}()
}

// beginBrowseSession starts a new browse session: it bumps the token so
// responses of the previous session (or of a closed modal) are dropped. Only
// the UI thread calls it; async responses compare against the token.
func (a *App) beginBrowseSession() uint64 {
	s := &a.vars
	s.browseSeq++
	return s.browseSeq
}

func boolPtr(v bool) *bool { return &v }

// varBrowseModal renders the node browser modal.
func (a *App) varBrowseModal(c *myui.Context) {
	s := &a.vars
	if !s.browse.open {
		return
	}
	t := c.Theme()
	dialogWidth := float32(720)
	if w, _ := c.Size(); w > 120 && dialogWidth > w-80 {
		dialogWidth = w - 80
	}

	myui.Modal(c, &s.browse.open, func() {
		myui.Column(c).Width(dialogWidth).Gap(10).Children(func() {
			// Header.
			myui.Row(c).FillWidth().Gap(t.Space(2)).AlignItems(myui.Center).Children(func() {
				myui.Icon(c, lucide.Binoculars()).Size(16, 16).TextColor(t.Accent)
				myui.Text(c, fmt.Sprintf(a.t(Fmt_BrowseTitle), s.browse.title)).Bold().SingleLine().Grow(1).Shrink(1)
				if s.browse.loading {
					myui.Spinner(c)
				}
				refresh := styleActionButton(c, myui.ButtonBase(c).Padding(t.Space(1), t.Space(2)).Radius(t.Radius).Label(a.t(Label_Button_Refresh)))
				refresh.Children(func() {
					myui.Icon(c, lucide.RefreshCw()).Size(14, 14).TextColor(t.TextMuted)
				})
				if refresh.Clicked() {
					a.browseRefresh()
				}
			})

			// Tree. A selection hint (struct/array) must not replace the tree —
			// it shows below the details; only a fatal browse error (nothing
			// loaded at all) renders here.
			myui.Scroll(c).FillWidth().MaxHeight(320).Children(func() {
				switch {
				case len(s.browse.root) == 0 && s.browse.err != "":
					myui.Text(c, s.browse.err).TextColor(t.Danger).Wrap().Role(myui.RoleAlert)
				case len(s.browse.root) == 0 && s.browse.loading:
					mutedText(c, a.t(Hint_Loading))
				case len(s.browse.root) == 0:
					mutedText(c, a.t(Hint_BrowseEmpty))
				default:
					a.varBrowseTree(c)
				}
			})

			// Selected node details.
			a.varBrowseDetails(c)

			if s.browse.err != "" {
				myui.Text(c, s.browse.err).FontSize(t.FontSize - 1).TextColor(t.Danger).Wrap().Role(myui.RoleAlert)
			}

			// Footer actions.
			myui.Row(c).FillWidth().Gap(t.Space(2)).AlignItems(myui.Center).Children(func() {
				myui.Spacer(c).Grow(1)
				if myui.Button(c, a.t(Label_Button_Cancel)).Clicked() {
					s.browse.open = false
				}
				sel := s.browse.sel
				ok := sel != nil && sel.node.Selectable && sel.typeKnown && sel.dataType != "" && sel.typeErr == ""
				if myui.PrimaryButton(c, a.t(Label_Browse_Select)).
					Disabled(!ok).Clicked() {
					a.browseSelect()
				}
			})
		})
	})
}

// browseRefresh reloads the root level.
func (a *App) browseRefresh() {
	s := &a.vars
	s.browse.err = ""
	s.browse.sel = nil
	s.browse.root = nil
	a.beginBrowseSession()
	a.browseLoad(nil, "")
}

// varBrowseTree builds the tree of loaded nodes (TreeBase).
func (a *App) varBrowseTree(c *myui.Context) {
	s := &a.vars
	t := c.Theme()
	tree := myui.TreeBase(c)
	tree.Root.Gap(2).Children(func() {
		var build func(items []*browseItem)
		build = func(items []*browseItem) {
			for _, it := range items {
				it := it
				open := it.open // nil for leaves (variables and other nodes)
				item := tree.Item(open)
				item.Row.Gap(4).Padding(2, 6).PaddingStart(6 + 16*float32(item.Depth())).Radius(t.Radius)
				if item.Row.Hovered() {
					item.Row.Background(t.SurfaceHover)
				}
				if item.Row.Clicked() {
					// A container toggles on click (in addition to the
					// keyboard's Right/Left), then is selected as usual.
					if open != nil {
						*open = !*open
					}
					a.browseSelectNode(it)
				}
				item.Row.Children(func() {
					// Expansion arrow for containers.
					if open != nil {
						icon := lucide.ChevronRight()
						if *open {
							icon = lucide.ChevronDown()
						}
						myui.Icon(c, icon).Size(12, 12).TextColor(t.TextMuted)
					} else {
						myui.Box(c).Size(12, 12)
					}
					// Node icon.
					if it.node.NodeClass == plc.NodeClassVariable {
						myui.Icon(c, lucide.Variable()).Size(13, 13).TextColor(t.Accent)
					} else {
						folder := lucide.Folder()
						if it.open != nil && *it.open {
							folder = lucide.FolderOpen()
						}
						myui.Icon(c, folder).Size(13, 13).TextColor(t.TextMuted)
					}
					myui.Text(c, it.node.DisplayName).SingleLine().Grow(1).Shrink(1).
						TruncateMiddle().Tooltip(it.node.NodeID)
				})
				// Lazy load: expanding an unloaded container browses one level.
				if open != nil && *open && !it.loaded && !it.loading {
					a.browseLoad(it, it.node.NodeID)
				}
				item.Group(func() {
					build(it.kids)
				})
			}
		}
		build(s.browse.root)
	})
}

// browseSelectNode marks the selected node and resolves its data type.
// Variables that cannot be bound (structs/arrays) resolve too, so the modal
// can explain why instead of the generic message.
func (a *App) browseSelectNode(it *browseItem) {
	s := &a.vars
	s.browse.sel = it
	s.browse.err = ""
	if it.node.NodeClass != plc.NodeClassVariable {
		return
	}
	if it.typeKnown || it.loading {
		return
	}
	it.loading = true
	connID := s.browse.connID
	nodeID := it.node.NodeID
	seq := s.browseSeq
	go func() {
		typ, selectable, reason, err := a.ctrl.OPCUANodeType(connID, nodeID)
		a.runUI(func() {
			s := &a.vars
			if seq != s.browseSeq || !s.browse.open {
				return
			}
			it.loading = false
			it.typeKnown = true
			if err != nil {
				it.typeErr = err.Error()
				s.browse.err = err.Error()
				return
			}
			it.dataType = typ
			it.reason = reason
			it.node.Selectable = selectable && typ != ""
			if !it.node.Selectable {
				s.browse.err = a.browseRejectText(reason)
			}
		})
	}()
}

// browseRejectText translates a rejection reason into a user hint.
func (a *App) browseRejectText(reason string) string {
	switch reason {
	case plc.BrowseRejectStruct:
		return a.t(Hint_BrowseStruct)
	case plc.BrowseRejectArray:
		return a.t(Hint_BrowseArray)
	}
	return a.t(Hint_BrowseNotVariable)
}

// browseDetails renders the selected node's details and type resolution.
func (a *App) varBrowseDetails(c *myui.Context) {
	s := &a.vars
	t := c.Theme()
	sel := s.browse.sel
	if sel == nil {
		return
	}
	card(c, func() {
		kv(c, a.t(Label_Column_Name), sel.node.DisplayName)
		kv(c, a.t(Label_Column_Address), sel.node.NodeID)
		switch {
		case sel.node.NodeClass != plc.NodeClassVariable:
			kv(c, a.t(Label_Column_Type), a.t(Hint_BrowseNotVariable))
		case sel.loading:
			kv(c, a.t(Label_Column_Type), a.t(Hint_Loading))
		case sel.typeErr != "":
			myui.Row(c).Gap(t.Space(2)).AlignItems(myui.Center).Children(func() {
				myui.Text(c, a.t(Label_Column_Type)).Width(t.Rem(8)).Shrink(0).TextColor(t.TextMuted).SingleLine()
				myui.Text(c, sel.typeErr).TextColor(t.Danger).Wrap()
			})
		case sel.dataType != "":
			kv(c, a.t(Label_Column_Type), sel.dataType)
		default:
			kv(c, a.t(Label_Column_Type), a.browseRejectText(sel.reason))
		}
	})
}

// browseSelect writes the selected node into the variable's address and type.
func (a *App) browseSelect() {
	s := &a.vars
	sel := s.browse.sel
	if sel == nil || !sel.node.Selectable {
		return
	}
	connID := s.browse.connID
	varID := s.browse.varID
	for ti := range s.cfg.Tabs {
		for ci := range s.cfg.Tabs[ti].Connections {
			conn := &s.cfg.Tabs[ti].Connections[ci]
			if conn.ID != connID {
				continue
			}
			for vi := range conn.Variables {
				def := &conn.Variables[vi]
				if def.ID != varID {
					continue
				}
				def.Address = sel.node.NodeID
				// Fill the type when the resolved type is supported.
				if sel.dataType != "" && config.ValidVarType(conn.Protocol, sel.dataType) {
					def.Type = sel.dataType
				}
				s.browse.open = false
				a.touchVars(true)
				return
			}
		}
	}
}
