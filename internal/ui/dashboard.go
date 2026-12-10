package ui

import (
	"fmt"
	"time"

	myui "github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/icons/lucide"
)

type dashboardState struct {
	status      Status
	files       []DBFile
	lastRefresh time.Time
}

func (a *App) dashboardView(c *myui.Context) {
	st := a.dash.status
	t := c.Theme()

	myui.Scroll(c).Fill().Grow(1).Children(func() {
		myui.Column(c).Gap(t.Space(2)).Children(func() {
			a.dashboardAlerts(c)

			// The four metric cards in the first row use a fixed four-column layout and no longer wrap with window width;
			// the minimum window width (ui.MinWindowWidth) ensures all four columns remain fully visible at the minimum width.
			myui.Grid(c).Columns(4).Gap(t.Space(2)).Children(func() {
				a.statCard(c, a.t(Label_Stat_ReceivedTotal), formatCount(st.ReceivedTotal),
					fmt.Sprintf(a.t(Fmt_Stat_Written), formatCount(st.WrittenRecords)))
				a.statCard(c, a.t(Label_Stat_ReceiveRate), fmt.Sprintf(a.t(Fmt_Rate), st.ReceivedRate), a.t(Label_Smoothed))
				a.statCard(c, a.t(Label_Stat_ActiveConns), fmt.Sprintf("%d", st.ActiveConns),
					fmt.Sprintf(a.t(Fmt_ServerClient), st.ServerCount, st.ClientCount))
				a.statCard(c, a.t(Label_Stat_QueueBacklog), fmt.Sprintf("%d / %d", st.QueueLen, st.QueueCap),
					fmt.Sprintf(a.t(Fmt_QueueUsedPct), queuePercent(st)))
			})

			sectionTitle(c, a.t(Label_Section_Database))
			card(c, func() {
				kv(c, a.t(Label_Field_CurrentFile), st.DBFile)
				kv(c, a.t(Label_Field_FileSize), formatMB(st.DBSizeMB))
				kv(c, a.t(Label_Field_NextRotation), a.rotationLine(st))
				kv(c, a.t(Label_Field_DataDir), st.DataDir)
				kv(c, a.t(Label_Section_Writer), a.writerState(st))
				last := "-"
				if !st.LastCommitAt.IsZero() {
					last = fmt.Sprintf(a.t(Fmt_CommitFile), formatTime(st.LastCommitAt), st.LastCommitID)
				}
				kv(c, a.t(Label_Field_LastCommit), last)
			})

			sectionTitle(c, a.t(Label_Section_ProtocolErrors))
			card(c, func() {
				myui.Grid(c).Columns(a.pageColumns(c, 5, 150)).Gap(t.Space(2)).Children(func() {
					kv(c, a.t(Label_Stat_Resyncs), formatCount(st.Resyncs))
					kv(c, a.t(Label_Stat_DiscardedBytes), formatCount(st.DiscardedBytes))
					kv(c, a.t(Label_Stat_ParseFailures), formatCount(st.ParseFailures))
					kv(c, a.t(Label_Stat_ConnErrors), formatCount(st.ConnErrors))
					kv(c, a.t(Label_Stat_IdleTimeouts), formatCount(st.IdleTimeouts))
				})
				mutedText(c, a.t(Hint_ProtocolErrors)).
					FontSize(11).TextColor(t.TextMuted)
			})

			sectionTitle(c, a.t(Label_Section_WriteStats))
			card(c, func() {
				myui.Grid(c).Columns(a.pageColumns(c, 4, 160)).Gap(t.Space(2)).Children(func() {
					kv(c, a.t(Label_Stat_Written), formatCount(st.WrittenRecords))
					kv(c, a.t(Label_Stat_Dropped), formatCount(st.DroppedRecords))
					kv(c, a.t(Label_Stat_WriteFailures), formatCount(st.WriteFailures))
					kv(c, a.t(Label_Field_Uptime), a.formatDuration(st.Uptime))
				})
			})
		})
	})
}

func (a *App) dashboardAlerts(c *myui.Context) {
	active := make([]Alert, 0)
	for _, al := range a.dash.status.Alerts {
		if !al.Acknowledged {
			active = append(active, al)
		}
	}
	if len(active) == 0 {
		return
	}
	t := c.Theme()
	root := myui.Column(c).Gap(t.Space(1.5)).Padding(t.Space(2.5)).
		Background(t.Surface).Radius(t.Radius).Border(1, t.Warning).
		Role(myui.RoleAlert).Transition(motionAlert)
	root.Children(func() {
		myui.Row(c).Gap(t.Space(1.5)).AlignItems(myui.Center).Children(func() {
			myui.Icon(c, lucide.TriangleAlert()).Size(16, 16).TextColor(t.Warning)
			myui.Text(c, fmt.Sprintf(a.t(Fmt_WarningsTitle), len(active))).Bold().TextColor(t.Warning)
			myui.Badge(c, fmt.Sprint(len(active)))
			myui.Spacer(c).Grow(1)
			if actionButton(c, a.t(Label_Button_AckAll)).Clicked() {
				a.ctrl.AckAllAlerts()
				a.dash.lastRefresh = time.Time{}
			}
		})
		for _, al := range active {
			// Alert text is rendered in the current language (Key is the message identifier, Args are parameters).
			msg := fmt.Sprintf(a.t(al.Key), al.Args...)
			if al.Count > 1 {
				// Alerts of the same kind are aggregated by kind: show the cumulative occurrence count.
				msg = fmt.Sprintf("%s ×%d", msg, al.Count)
			}
			myui.Row(c).Gap(t.Space(2)).AlignItems(myui.Center).Children(func() {
				myui.Icon(c, lucide.TriangleAlert()).Size(14, 14).TextColor(t.Warning)
				myui.Text(c, msg).FontSize(t.FontSize - 1).Grow(1).Wrap()
				if actionButton(c, a.t(Label_Button_Ack)).Clicked() {
					a.ctrl.AckAlert(al.ID)
					a.dash.lastRefresh = time.Time{}
				}
			})
		}
	})
}

func queuePercent(st Status) float64 {
	if st.QueueCap <= 0 {
		return 0
	}
	return float64(st.QueueLen) / float64(st.QueueCap) * 100
}

func (a *App) writerState(st Status) string {
	if !st.Running {
		return a.t(Label_WriterState_Stopped)
	}
	return a.t(Label_WriterState_Running)
}

func (a *App) rotationLine(st Status) string {
	if st.NextRotation.IsZero() {
		return "-"
	}
	left := time.Until(st.NextRotation)
	if left <= 0 {
		return fmt.Sprintf(a.t(Fmt_DueNow), formatTime(st.NextRotation))
	}
	return fmt.Sprintf(a.t(Fmt_DueIn), formatTime(st.NextRotation), a.formatDuration(left))
}
