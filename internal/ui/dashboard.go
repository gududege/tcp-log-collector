package ui

import (
	"fmt"
	"time"

	myui "github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/icons/lucide"
)

// dashRateSamples is how many status refreshes the receive-rate sparkline keeps:
// two per second, so two minutes of history.
const dashRateSamples = 240

type dashboardState struct {
	status      Status
	files       []DBFile
	lastRefresh time.Time

	// rates holds the recent receive-rate samples behind the dashboard
	// sparkline. It is session-only and sampled on the throttled status refresh;
	// a second page's frames keep sampling, so the curve is continuous.
	rates []float64
}

// dashboardView builds the overview: alerts, the four live metrics, then the
// read-only facts about the database, the writer and the protocol, grouped into
// cards. Every number comes from the status snapshot; the only derived drawing
// is the receive-rate history sampled from those snapshots.
func (a *App) dashboardView(c *myui.Context) {
	st := a.dash.status
	t := c.Theme()

	myui.Scroll(c).Fill().Grow(1).Children(func() {
		myui.Column(c).Gap(t.Space(2)).Children(func() {
			a.dashboardAlerts(c)

			// The four metric cards keep a fixed four-column layout at every
			// window width; MinWindowWidth guarantees all four stay visible.
			myui.Grid(c).Columns(4).Gap(t.Space(2)).Children(func() {
				a.dashboardStatCard(c, lucide.Inbox(), a.t(Label_Stat_ReceivedTotal),
					formatCount(st.ReceivedTotal), fmt.Sprintf(a.t(Fmt_Stat_Written), formatCount(st.WrittenRecords)), nil)
				a.dashboardStatCard(c, lucide.TrendingUp(), a.t(Label_Stat_ReceiveRate),
					fmt.Sprintf(a.t(Fmt_Rate), st.ReceivedRate), a.t(Label_Smoothed), func() {
						sparkline(c, a.dash.rates, t.Rem(2), t.Accent)
					})
				a.dashboardStatCard(c, lucide.Network(), a.t(Label_Stat_ActiveConns),
					fmt.Sprintf("%d", st.ActiveConns), fmt.Sprintf(a.t(Fmt_ServerClient), st.ServerCount, st.ClientCount), nil)
				a.dashboardStatCard(c, lucide.Layers(), a.t(Label_Stat_QueueBacklog),
					fmt.Sprintf("%d / %d", st.QueueLen, st.QueueCap),
					fmt.Sprintf(a.t(Fmt_QueueUsedPct), queuePercent(st)), func() {
						a.dashboardQueueBar(c, queuePercent(st))
					})
			})

			card(c, func() {
				sectionHead(c, lucide.Database(), a.t(Label_Section_Database))
				myui.Grid(c).Columns(a.pageColumns(c, 3, 260)).GapX(t.Space(2.5)).GapY(t.Space(2)).Children(func() {
					definition(c, a.t(Label_Field_CurrentFile), st.DBFile)
					definition(c, a.t(Label_Field_FileSize), formatMB(st.DBSizeMB))
					definition(c, a.t(Label_Field_NextRotation), a.rotationLine(st))
					definition(c, a.t(Label_Field_DataDir), st.DataDir)
					definition(c, a.t(Label_Section_Writer), a.writerState(st))
					last := "-"
					if !st.LastCommitAt.IsZero() {
						last = fmt.Sprintf(a.t(Fmt_CommitFile), formatTime(st.LastCommitAt), st.LastCommitID)
					}
					definition(c, a.t(Label_Field_LastCommit), last)
				})
			})

			myui.Grid(c).Columns(a.pageColumns(c, 2, 420)).Gap(t.Space(2)).Children(func() {
				card(c, func() {
					sectionHead(c, lucide.HardDriveDownload(), a.t(Label_Section_WriteStats))
					myui.Grid(c).Columns(2).GapX(t.Space(2)).GapY(t.Space(1.5)).Children(func() {
						a.metric(c, a.t(Label_Stat_Written), formatCount(st.WrittenRecords))
						a.metric(c, a.t(Label_Stat_Dropped), formatCount(st.DroppedRecords))
						a.metric(c, a.t(Label_Stat_WriteFailures), formatCount(st.WriteFailures))
						a.metric(c, a.t(Label_Field_Uptime), a.formatDuration(st.Uptime))
					})
				})

				card(c, func() {
					sectionHead(c, lucide.ShieldAlert(), a.t(Label_Section_ProtocolErrors))
					myui.Grid(c).Columns(2).GapX(t.Space(2)).GapY(t.Space(1.5)).Children(func() {
						a.metric(c, a.t(Label_Stat_Resyncs), formatCount(st.Resyncs))
						a.metric(c, a.t(Label_Stat_DiscardedBytes), formatCount(st.DiscardedBytes))
						a.metric(c, a.t(Label_Stat_ParseFailures), formatCount(st.ParseFailures))
						a.metric(c, a.t(Label_Stat_ConnErrors), formatCount(st.ConnErrors))
						a.metric(c, a.t(Label_Stat_IdleTimeouts), formatCount(st.IdleTimeouts))
					})
					mutedText(c, a.t(Hint_ProtocolErrors)).FontSize(t.FontSize - 2).Wrap()
				})
			})
		})
	})
}

// dashboardStatCard is one live metric: an accent icon tile, the label, the big
// tabular value, an optional extra (a sparkline or a queue bar) and a hint line.
func (a *App) dashboardStatCard(c *myui.Context, icon *myui.SVG, label, value, hint string, extra func()) {
	t := c.Theme()
	card(c, func() {
		myui.Row(c).FillWidth().AlignItems(myui.Center).Gap(t.Space(1.5)).Children(func() {
			iconTile(c, icon, 34, 16)
			myui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(t.Space(0.25)).Children(func() {
				captionText(c, label)
				val := a.dataText(myui.Text(c, value).FontSize(t.FontSize + 9).FontWeight(700).
					SingleLine().Shrink(1).MinWidth(0).Tooltip(value))
				val.ContentTransition(motionRoll)
			})
		})
		if extra != nil {
			extra()
		}
		if hint != "" {
			mutedText(c, hint).FontSize(t.FontSize - 2).SingleLine()
		}
	})
}

// dashboardQueueBar fills the queue card with the backlog's share of capacity.
// Near saturation it turns to the warning color, so a full queue reads before
// its number is parsed.
func (a *App) dashboardQueueBar(c *myui.Context, percent float64) {
	t := c.Theme()
	color := t.Accent
	switch {
	case percent >= 95:
		color = t.Danger
	case percent >= 80:
		color = t.Warning
	}
	progressTrack(c, percent/100, color)
}

// dashboardAlerts shows unacknowledged alerts as one warning card: each line
// carries its own acknowledge action, and the header acknowledges them all.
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
	root := myui.Column(c).FillWidth().Gap(t.Space(1.5)).
		Padding(t.Space(1.5), t.Space(2.5)).
		Background(t.Warning.Alpha(0.06)).Radius(t.Radius).
		Border(1, t.Warning.Alpha(0.30)).
		Role(myui.RoleAlert).Transition(motionAlert)
	root.Children(func() {
		myui.Row(c).FillWidth().Gap(t.Space(1.25)).AlignItems(myui.Center).Children(func() {
			tile := myui.Row(c).Size(28, 28).AlignItems(myui.Center).Justify(myui.Center).
				Shrink(0).Radius(t.Radius).Background(t.Warning.Alpha(0.14))
			tile.Children(func() {
				myui.Icon(c, lucide.TriangleAlert()).Size(15, 15).TextColor(t.Warning)
			})
			myui.Text(c, fmt.Sprintf(a.t(Fmt_WarningsTitle), len(active))).
				FontSize(t.FontSize).FontWeight(600).TextColor(t.Warning).SingleLine()
			myui.Badge(c, fmt.Sprint(len(active)))
			myui.Spacer(c).Grow(1)
			if secondaryButton(c, a.t(Label_Button_AckAll), nil).Clicked() {
				a.ctrl.AckAllAlerts()
				a.dash.lastRefresh = time.Time{}
			}
		})
		for _, al := range active {
			// Alert text is rendered in the current language (Key is the message
			// identifier, Args are parameters).
			msg := fmt.Sprintf(a.t(al.Key), al.Args...)
			if al.Count > 1 {
				// Alerts of the same kind are aggregated: show the occurrence count.
				msg = fmt.Sprintf("%s ×%d", msg, al.Count)
			}
			myui.Row(c).FillWidth().Gap(t.Space(1.5)).AlignItems(myui.Center).Children(func() {
				myui.Icon(c, lucide.TriangleAlert()).Size(13, 13).TextColor(t.Warning).Shrink(0)
				myui.Text(c, msg).FontSize(t.FontSize - 1).Grow(1).Shrink(1).MinWidth(0).Wrap()
				if compactButton(c, a.t(Label_Button_Ack), nil).Clicked() {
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
