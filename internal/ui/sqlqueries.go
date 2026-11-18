package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	myui "github.com/egoist/mygo/ui"

	"tcp-log-collector/internal/config"
)

// sqlQueriesState is the session state for "save query / load query / export".
type sqlQueriesState struct {
	saveOpen bool
	saveName string
	saveErr  string
	saveSQL  string
	saving   bool

	loadOpen    bool
	loadLoading bool
	loadFetched bool
	loadErr     string
	saved       []SavedQuery

	exportOpen bool
}

// sqlQueryTimeout bounds read/write time on the local query store, preventing indefinite waits on errors.
const sqlQueryTimeout = 10 * time.Second

// openSaveQueryDialog opens the save query dialog and snapshots the SQL currently in the editor.
func (a *App) openSaveQueryDialog() {
	s := &a.sql
	q := &s.queries
	if strings.TrimSpace(s.stmt) == "" {
		return
	}
	q.saveSQL = s.stmt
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
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), sqlQueryTimeout)
		defer cancel()
		err := a.ctrl.SaveQuery(ctx, name, sqlText)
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

// sqlLoadButton draws the "Load query" menu button: the menu is drawn by MyGo,
// and saved queries are fetched on demand when it opens.
func (a *App) sqlLoadButton(c *myui.Context) {
	s := &a.sql
	q := &s.queries
	if q.loadOpen {
		if !q.loadFetched {
			a.refreshSavedQueries()
		}
	} else {
		// Allow refetching the next time the menu opens after it closes, avoiding a stale list.
		q.loadFetched = false
	}

	// Keep the button enabled: switching it to Disabled while the menu is open makes the native menu button
	// consider the anchor unavailable and collapse the menu (repeated clicks during loading are deduplicated
	// by refreshSavedQueries).
	btn := myui.ButtonBase(c).Label(a.t(Label_Button_LoadQuery)).
		Padding(c.Theme().Space(1.5), c.Theme().Space(2.5)).Radius(c.Theme().Radius)
	styleActionButton(c, btn)
	btn.Children(func() { myui.Text(c, a.t(Label_Button_LoadQuery)) })
	btn.PopoverMenuButton(func(m *myui.Menu) {
		switch {
		case q.loadLoading && len(q.saved) == 0:
			m.Item(a.t(Hint_Loading)).Disabled(true)
		case q.loadErr != "":
			m.Item(q.loadErr).Disabled(true)
		case len(q.saved) == 0:
			m.Item(a.t(Hint_NoSavedQueries)).Disabled(true)
		default:
			for _, item := range q.saved {
				if m.Item(item.Name).Chosen() {
					a.loadSavedQuery(item)
				}
			}
		}
	}, myui.PopoverMenuButtonOptions{Open: &q.loadOpen, At: myui.AnchorBottomStart, Self: myui.AnchorTopStart})
}

// loadSavedQuery puts the saved SQL into the editor and syncs the query bar and results (auto-executes).
func (a *App) loadSavedQuery(item SavedQuery) {
	s := &a.sql
	s.stmt = item.SQL
	s.baseStmt = item.SQL
	s.page = 1
	s.err = ""
	s.limitErr = ""
	s.queries.loadOpen = false
	// The editor and query bar always stay in two-way sync: loaded statements are also parsed back into the condition boxes.
	a.sqlEditorChanged()
	a.runSQL(true)
	a.setToast(fmt.Sprintf(a.t(Msg_QueryLoaded), item.Name))
}
