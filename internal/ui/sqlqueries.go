package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	myui "github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/icons/lucide"

	"tcp-log-collector/internal/config"
)

// sqlQueriesState is the session state for "save query / load query / export".
type sqlQueriesState struct {
	saveOpen bool
	saveName string
	saveErr  string
	saveSQL  string
	saveKind string
	saving   bool

	loadOpen    bool
	loadLoading bool
	loadFetched bool
	loadErr     string
	saved       []SavedQuery

	deleteOpen bool
	deleteName string
	deleteKind string
	deleting   bool

	exportOpen bool
}

// sqlQueryKindForMode maps the UI query mode to its saved-query kind.
func sqlQueryKindForMode(mode int) string {
	if mode == sqlModeAdvanced {
		return config.SavedQueryKindAdvanced
	}
	return config.SavedQueryKindBasic
}

// sqlNormalizeSavedQueryKind maps legacy/empty or invalid kinds to basic.
func sqlNormalizeSavedQueryKind(kind string) string {
	normalized, _ := config.NormalizeSavedQueryKind(kind)
	return normalized
}

// sqlSavedQueriesForMode filters the cached saved queries to the active mode's kind.
func sqlSavedQueriesForMode(items []SavedQuery, mode int) []SavedQuery {
	kind := sqlQueryKindForMode(mode)
	out := make([]SavedQuery, 0, len(items))
	for _, item := range items {
		if sqlNormalizeSavedQueryKind(item.Kind) == kind {
			out = append(out, item)
		}
	}
	return out
}

// sqlQueryTimeout bounds read/write time on the local query store, preventing indefinite waits on errors.
const sqlQueryTimeout = 10 * time.Second

// sqlSaveableSQL returns the SQL the Save query action snapshots: the Basic
// statement in Basic mode, or the whole Advanced editor draft (all statements).
func (a *App) sqlSaveableSQL() string {
	s := &a.sql
	if s.queryMode == sqlModeAdvanced {
		return strings.TrimSpace(s.advanceDraft)
	}
	return strings.TrimSpace(s.stmt)
}

// openSaveQueryDialog opens the save query dialog and snapshots the SQL currently in the editor.
func (a *App) openSaveQueryDialog() {
	s := &a.sql
	q := &s.queries
	stmt := a.sqlSaveableSQL()
	if stmt == "" {
		return
	}
	q.saveSQL = stmt
	q.saveKind = sqlQueryKindForMode(s.queryMode)
	q.saveName = ""
	q.saveErr = ""
	q.saving = false
	q.saveOpen = true
}

// sqlSaveQueryDialog draws the save query dialog.
func (a *App) sqlSaveQueryDialog(c *myui.Context) {
	s := &a.sql
	q := &s.queries
	if !q.saveOpen {
		return
	}
	t := c.Theme()
	dialogWidth := float32(640)
	if w, _ := c.Size(); w > 120 && dialogWidth > w-80 {
		dialogWidth = w - 80
	}

	myui.Modal(c, &q.saveOpen, func() {
		myui.Column(c).Width(dialogWidth).Gap(10).Children(func() {
			myui.Text(c, a.t(Label_Dialog_SaveQuery)).FontSize(14).Bold()
			mutedText(c, a.t(Hint_QueryNameUnique)).FontSize(11)

			name := myui.TextInput(c, &q.saveName).
				Label(a.t(Label_Field_QueryName)).
				Placeholder(a.t(Hint_QueryNamePlaceholder))
			if name.Submitted() {
				a.applySaveQuery()
			}

			myui.Text(c, a.t(Label_Section_SQLEditor)).FontSize(11).Bold()
			myui.Scroll(c).FillWidth().MaxHeight(140).Children(func() {
				myui.Text(c, q.saveSQL).FontSize(11).TextColor(t.TextMuted).FillWidth()
			})

			if q.saveErr != "" {
				myui.Text(c, q.saveErr).FontSize(12).TextColor(t.Danger)
			}

			myui.Row(c).FillWidth().Gap(t.Space(2)).AlignItems(myui.Center).Children(func() {
				myui.Spacer(c).Grow(1)
				if myui.Button(c, a.t(Label_Button_Cancel)).Clicked() {
					q.saveOpen = false
					q.saveErr = ""
				}
				save := myui.PrimaryButton(c, a.t(Label_Button_Save)).
					Border(1, c.Theme().AccentPressed).
					Disabled(q.saving || strings.TrimSpace(q.saveSQL) == "")
				if save.Clicked() {
					a.applySaveQuery()
				}
			})
		})
	})
}

// applySaveQuery validates the name and saves the current SQL asynchronously.
func (a *App) applySaveQuery() {
	s := &a.sql
	q := &s.queries
	if q.saving {
		return
	}
	name := strings.TrimSpace(q.saveName)
	switch {
	case name == "":
		q.saveErr = a.t(Msg_QueryNameEmpty)
		return
	case len([]rune(name)) > config.MaxQueryNameLen:
		q.saveErr = fmt.Sprintf(a.t(Msg_QueryNameTooLong), config.MaxQueryNameLen)
		return
	case strings.TrimSpace(q.saveSQL) == "":
		q.saveErr = a.t(Msg_SQLEmpty)
		return
	}

	q.saving = true
	q.saveErr = ""
	sqlText := q.saveSQL
	kind := sqlNormalizeSavedQueryKind(q.saveKind)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), sqlQueryTimeout)
		defer cancel()
		err := a.ctrl.SaveQuery(ctx, kind, name, sqlText)
		a.runUI(func() {
			q.saving = false
			if err != nil {
				if errors.Is(err, ErrQueryExists) {
					q.saveErr = a.t(Msg_QueryExists)
				} else {
					q.saveErr = fmt.Sprintf(a.t(Msg_QuerySaveFailed), err.Error())
				}
				return
			}
			q.saveOpen = false
			q.saveName = ""
			q.saved = nil // refetch the list the next time it is opened for loading
			q.loadFetched = false
			a.setToast(fmt.Sprintf(a.t(Msg_QuerySaved), name))
		})
	}()
}

// refreshSavedQueries asynchronously pulls the list of saved queries (called on demand when the menu opens).
func (a *App) refreshSavedQueries() {
	q := &a.sql.queries
	if q.loadLoading {
		return
	}
	q.loadLoading = true
	q.loadErr = ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), sqlQueryTimeout)
		defer cancel()
		list, err := a.ctrl.SavedQueries(ctx)
		a.runUI(func() {
			q.loadLoading = false
			q.loadFetched = true
			if err != nil {
				q.loadErr = fmt.Sprintf(a.t(Msg_QueryLoadFailed), err.Error())
				return
			}
			q.loadErr = ""
			q.saved = list
		})
	}()
}

// sqlLoadButton draws the "Load query" button and its popover list: the list is fetched on demand
// when the popover opens, and each query row has a trailing delete button with a confirmation dialog.
func (a *App) sqlLoadButton(c *myui.Context) {
	s := &a.sql
	q := &s.queries
	if q.loadOpen {
		if !q.loadFetched {
			a.refreshSavedQueries()
		}
	} else {
		// Allow refetching the next time the popover opens after it closes, avoiding a stale list.
		q.loadFetched = false
	}

	t := c.Theme()
	btn := sqlTextButton(c, a.t(Label_Button_LoadQuery), lucide.FolderOpen(), false).Height(sqlControlHeight)
	if btn.Clicked() {
		q.loadOpen = !q.loadOpen
	}

	panel := myui.PopoverBase(c, btn, &q.loadOpen, func(panel myui.Element) {
		panel.MinWidth(320).MaxWidth(420).Padding(10).
			Background(t.Surface).Border(1, t.Border).Radius(t.Radius+2).
			Shadow(0, 8, 24, 0, myui.RGBA(0, 0, 0, 0.18))
		visible := sqlSavedQueriesForMode(q.saved, a.sql.queryMode)
		myui.Column(c).Gap(8).Children(func() {
			switch {
			case q.loadLoading && len(visible) == 0:
				mutedText(c, a.t(Hint_Loading)).FontSize(11)
			case q.loadErr != "":
				myui.Text(c, q.loadErr).FontSize(11).TextColor(t.Danger).Wrap()
			case len(visible) == 0:
				mutedText(c, a.t(Hint_NoSavedQueries)).FontSize(11)
			default:
				myui.Scroll(c).FillWidth().MaxHeight(320).Children(func() {
					myui.Column(c).Gap(t.Space(0.5)).Children(func() {
						for _, item := range visible {
							a.sqlLoadQueryRow(c, item)
						}
					})
				})
			}
		})
	})
	panel.AttachedOrigin().Transition(motionPop)
	if panel.Dismissed() {
		q.loadOpen = false
	}
}

// sqlLoadQueryRow draws one saved query row: the name loads the query and the trailing trash
// icon asks for confirmation before deleting it.
func (a *App) sqlLoadQueryRow(c *myui.Context, item SavedQuery) {
	t := c.Theme()
	q := &a.sql.queries
	myui.Row(c).FillWidth().AlignItems(myui.Center).Gap(t.Space(1)).Children(func() {
		name := myui.ButtonBase(c).Label(item.Name).Grow(1).Shrink(1).
			Padding(t.Space(1), t.Space(1.5)).Radius(t.Radius).Transition(motionColor)
		if name.Hovered() {
			name.Background(t.SurfaceHover)
		}
		if name.Clicked() {
			a.loadSavedQuery(item)
		}
		name.Children(func() {
			myui.Text(c, item.Name).Grow(1).Shrink(1).SingleLine().
				TruncateMiddle().TextColor(t.Text).TextAlign(myui.Start)
		})

		delLabel := a.t(Label_Button_DeleteQuery)
		del := myui.ButtonBase(c).Label(delLabel).Tooltip(delLabel).
			Padding(t.Space(1), t.Space(1.25)).Radius(t.Radius).Transition(motionColor)
		if del.Hovered() {
			del.Background(t.SurfaceHover)
		}
		if del.Clicked() {
			q.deleteName = item.Name
			q.deleteKind = sqlNormalizeSavedQueryKind(item.Kind)
			q.deleteOpen = true
			q.loadOpen = false
		}
		del.Children(func() {
			myui.Icon(c, lucide.Trash()).Size(14, 14).TextColor(t.TextMuted)
		})
	})
}

// sqlDeleteQueryDialog shows the confirmation dialog for deleting a saved query.
func (a *App) sqlDeleteQueryDialog(c *myui.Context) {
	q := &a.sql.queries
	if !q.deleteOpen {
		return
	}
	if myui.AlertDialog(c, &q.deleteOpen,
		a.t(Label_Dialog_DeleteQuery),
		fmt.Sprintf(a.t(Msg_ConfirmDeleteQuery), q.deleteName),
		a.t(Label_Button_Cancel),
		a.t(Label_Button_Delete),
	) == 1 {
		a.applyDeleteSavedQuery(q.deleteKind, q.deleteName)
	}
}

// applyDeleteSavedQuery deletes a saved query of the given kind asynchronously and updates the cached list.
func (a *App) applyDeleteSavedQuery(kind, name string) {
	q := &a.sql.queries
	kind = sqlNormalizeSavedQueryKind(kind)
	name = strings.TrimSpace(name)
	if q.deleting || name == "" {
		return
	}
	q.deleting = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), sqlQueryTimeout)
		defer cancel()
		err := a.ctrl.DeleteSavedQuery(ctx, kind, name)
		a.runUI(func() {
			q.deleting = false
			if err != nil {
				a.setToast(fmt.Sprintf(a.t(Msg_QueryDeleteFailed), err.Error()))
				return
			}
			kept := make([]SavedQuery, 0, len(q.saved))
			for _, item := range q.saved {
				if sqlNormalizeSavedQueryKind(item.Kind) == kind && strings.EqualFold(item.Name, name) {
					continue
				}
				kept = append(kept, item)
			}
			q.saved = kept
			a.setToast(fmt.Sprintf(a.t(Msg_QueryDeleted), name))
		})
	}()
}

// loadSavedQuery puts the saved SQL into its kind's workspace:
// Basic queries sync the query bar and run the Basic query; Advanced queries
// replace the editor draft and wait for an explicit query action.
// The list is filtered by the current mode, but the kind stored on the query decides the dispatch.
func (a *App) loadSavedQuery(item SavedQuery) {
	s := &a.sql
	s.queries.loadOpen = false
	if strings.TrimSpace(item.SQL) == "" {
		return
	}
	if sqlNormalizeSavedQueryKind(item.Kind) == config.SavedQueryKindAdvanced {
		if s.queryMode != sqlModeAdvanced {
			s.queryMode = sqlModeAdvanced
			a.applySQLMode(sqlModeAdvanced)
		}
		s.advanceDraft = item.SQL
		s.advanceInitialized = true
		s.advanceCaret = len([]rune(item.SQL))
		s.advanceErr = ""
		a.setToast(fmt.Sprintf(a.t(Msg_QueryLoaded), item.Name))
		return
	}
	if s.queryMode != sqlModeBasic {
		s.queryMode = sqlModeBasic
		a.applySQLMode(sqlModeBasic)
	}
	s.stmt = item.SQL
	s.baseStmt = item.SQL
	if tab := a.activeSQLTab(); tab != nil {
		tab.page = 1
		tab.err = ""
	}
	s.limitErr = ""
	// The editor and query bar always stay in two-way sync: loaded statements are also parsed back into the condition boxes.
	a.sqlEditorChanged()
	a.runSQL(true)
	a.setToast(fmt.Sprintf(a.t(Msg_QueryLoaded), item.Name))
}
