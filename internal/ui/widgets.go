package ui

import (
	"fmt"
	"time"

	myui "github.com/egoist/mygo/ui"

	"tcp-log-collector/internal/i18n"
)

// This file holds lightweight shared widget compositions so page code stays focused on business logic.

// followOption is the i18n key for the "follow current file" option (an identifier used as the selection value).
const followOption = Label_Option_FollowCurrentFile

// contentMaxWidth is the maximum width of a form or document page's content (DIP): beyond it
// the page no longer stretches, leaving the excess blank on the right, so cards, forms and prose
// do not become full-screen bars. Data pages are not capped: see contentCap.
const contentMaxWidth float32 = 1280

// contentCap returns the widest a page's content may grow, or 0 for a page that fills the window.
// Lists and tables gain room with every DIP, so the data pages fill the whole width; forms and
// prose keep a measure so controls and lines stay readable on a wide screen.
func contentCap(p Page) float32 {
	switch p {
	case PageDashboard, PageLogViewer, PageSQLExplorer:
		return 0
	default:
		return contentMaxWidth
	}
}

// MinWindowWidth is the main window's minimum width (DIP), ensuring the four metric cards
// in the Dashboard's first row always show in four columns, each at least 200 DIP:
//
//	4×200 (cards) + 3×8 (column gap at default density) = 824
//	+ 220 (sidebar) + 32 (content left/right padding) + 6 (scrollbar) ≈ 1082
//
// 1100 accommodates the slightly larger column gap under "comfortable" density (Spacing=5).
const MinWindowWidth = 1100

// formControlMaxWidth is the maximum width for form controls: inputs and dropdowns beyond the label column
// stop stretching once they reach it (scales with the theme font size).
func formControlMaxWidth(c *myui.Context) float32 { return c.Theme().Rem(34) }

// naturalRow wraps controls that should not stretch with width (switches, segmented selectors, checkboxes),
// keeping them at their natural width and left-aligned in the form row instead of stretched to the full row.
func naturalRow(c *myui.Context, fn func()) myui.Element {
	return myui.Row(c).AlignItems(myui.Center).Children(fn)
}

// segmented is the app's segmented switch. The mygo default fills the chosen
// segment with the window background, which is nearly indistinguishable from
// the track on light themes; here the chosen segment is filled with the accent
// color and its label in AccentText instead, so the current choice reads
// clearly in every palette. Behavior (keyboard, radio group, Changed) is the
// stock SegmentedBase.
func segmented(c *myui.Context, selected *int, labels ...string) myui.Element {
	t := c.Theme()
	parts := myui.SegmentedBase(c, selected, len(labels))
	track := parts.Track
	track.AlignItems(myui.Stretch).Padding(t.Space(0.5)).Gap(t.Space(0.5)).
		Radius(t.Radius).Background(t.Surface).Border(1, t.Border)
	segRadius := max(t.Radius-t.Space(0.5), 0)
	track.Children(func() {
		for i, label := range labels {
			chosen := i == *selected
			seg := parts.Segment(i).Padding(t.Space(1), t.Space(3)).Radius(segRadius)
			switch {
			case chosen:
				seg.Background(t.Accent)
			case seg.Hovered():
				seg.Background(t.SurfaceHover)
			}
			seg.Children(func() {
				txt := myui.Text(c, label).SingleLine()
				if chosen {
					txt.TextColor(t.AccentText).Bold()
				} else {
					txt.TextColor(t.Text)
				}
			})
		}
	})
	return track
}

// actionButton is an action button with a border and hover contrast color, matching the
// "New connection" button on the Connections page (the theme's default button style).
//
// Toolbar and ButtonBase buttons have no border by default, and some pages explicitly set a transparent
// background; routing through here ensures all action buttons have a border and contrast on hover/press.
func actionButton(c *myui.Context, label string) myui.Element {
	return styleActionButton(c, myui.Button(c, label))
}

// compactActionButton is an action button with less horizontal padding, used in toolbars
// with many controls in one row; its border and hover feedback match actionButton.
func compactActionButton(c *myui.Context, label string) myui.Element {
	return styleActionButton(c, myui.Button(c, label)).
		Padding(c.Theme().Space(1.5), c.Theme().Space(2.5))
}

// styleActionButton adds a border and hover background to an existing button (including icon buttons with empty labels),
// using a deeper pressed color when pressed. Disabled buttons keep their base appearance.
func styleActionButton(c *myui.Context, btn myui.Element) myui.Element {
	t := c.Theme()
	btn.Background(t.Surface).Border(1, t.Border)
	if !btn.IsDisabled() {
		switch {
		case btn.Pressed():
			btn.Background(t.SurfacePressed)
		case btn.Hovered():
			btn.Background(t.SurfaceHover)
		}
	}
	// Hover and press fade into place. The label color does not change, so a
	// color-only transition never washes the text out mid-fade.
	return btn.Transition(motionColor)
}

// matchesAnyTranslation reports whether sel is the display text of key in any language.
// Used for compatibility with display values saved in old configs; adding languages requires no change here.
func matchesAnyTranslation(key, sel string) bool {
	if sel == "" || sel == key {
		return true
	}
	for _, l := range i18n.Languages() {
		if text := i18n.T(l.Code, key); text != key && sel == text {
			return true
		}
	}
	return false
}

// isFollowSelection is compatible with legacy Chinese option values (options saved in old configs).
func isFollowSelection(sel string) bool {
	return matchesAnyTranslation(followOption, sel)
}

// effectiveFile resolves the "follow current file" selection to empty (meaning the current database file).
func (a *App) effectiveFile(sel string) string {
	if isFollowSelection(sel) {
		return ""
	}
	return sel
}

// dbFileNames returns the database file dropdown options (newest first).
func dbFileNames(files []DBFile) []string {
	out := make([]string, 0, len(files))
	for i := len(files) - 1; i >= 0; i-- {
		out = append(out, files[i].Name)
	}
	return out
}

func mutedText(c *myui.Context, s string) myui.Element {
	return myui.Text(c, s).TextColor(c.Theme().TextMuted)
}

func sectionTitle(c *myui.Context, s string) myui.Element {
	t := c.Theme()
	return myui.Text(c, s).FontSize(t.FontSize+3).Bold().
		Role(myui.RoleHeading).Level(2).
		Margin(t.Space(3), 0, t.Space(1), 0)
}

func card(c *myui.Context, fn func()) myui.Element {
	t := c.Theme()
	return myui.Column(c).Padding(t.Space(3)).Gap(t.Space(1)).
		Background(t.Surface).Radius(t.Radius).
		Border(1, t.Border).
		Children(fn)
}

// optionForm is the unified container for all settings forms. The native MyGo Form right-aligns labels,
// so this uses a fixed-width left-aligned label column, making controls on different rows start at the same position.
func optionForm(c *myui.Context, fn func()) myui.Element {
	return myui.Column(c).FillWidth().Gap(c.Theme().Space(2)).Children(fn)
}

// optionField builds a standard field row with "label text on the left, control on the right".
func optionField(c *myui.Context, label string, build func() myui.Element) myui.Element {
	return optionFieldStatus(c, label, "", "", build)
}

func optionFieldError(c *myui.Context, label, err string, build func() myui.Element) myui.Element {
	return optionFieldStatus(c, label, "", err, build)
}

func optionFieldDescription(c *myui.Context, label, description string, build func() myui.Element) myui.Element {
	return optionFieldStatus(c, label, description, "", build)
}

// optionFieldStatus maintains the visible label, accessible name, description, and field error at once.
// build must return the actual inline control so clicking the label focuses or toggles it.
func optionFieldStatus(c *myui.Context, label, description, err string, build func() myui.Element) myui.Element {
	t := c.Theme()
	labelWidth := t.Rem(15)
	var caption, control myui.Element
	root := myui.Column(c).FillWidth().Gap(t.Space(1))
	root.Children(func() {
		myui.Row(c).FillWidth().Gap(t.Space(3)).AlignItems(myui.Center).Children(func() {
			caption = myui.Text(c, label).Width(labelWidth).Shrink(0).
				TextAlign(myui.Start).SingleLine()
			control = build()
			control.Grow(1).Shrink(1).MinWidth(0).MaxWidth(formControlMaxWidth(c)).
				LabelledBy(caption)
		})
		if description != "" {
			desc := mutedText(c, description).FontSize(t.FontSize - 2).
				MarginStart(labelWidth + t.Space(3)).Wrap()
			control.DescribedBy(desc)
		}
		if err != "" {
			msg := myui.Text(c, err).FontSize(t.FontSize - 1).TextColor(t.Danger).
				MarginStart(labelWidth + t.Space(3)).Wrap().Role(myui.RoleAlert)
			control.Invalid(true).ErrorMessage(msg)
		}
	})
	return root
}

// optionInline is a compact field for page toolbar rows: fixed-width label on the left, control on the right,
// so side-by-side fields start their controls at the same position. Controls stretch within the field group;
// the caller sets Grow/Width on the group itself (toolbar rows do not wrap).
func optionInline(c *myui.Context, labelWidth float32, label string, build func() myui.Element) myui.Element {
	t := c.Theme()
	row := myui.Row(c).FillWidth().AlignItems(myui.Center).Gap(t.Space(1.5))
	row.Children(func() {
		caption := myui.Text(c, label).Width(labelWidth).Shrink(0).
			TextAlign(myui.Start).SingleLine()
		build().Grow(1).Shrink(1).MinWidth(0).LabelledBy(caption)
	})
	return row
}

// statCard shows one metric (title + value + description). The value uses tabular numbers,
// and sizes follow the theme font size.
func (a *App) statCard(c *myui.Context, label, value, hint string) {
	t := c.Theme()
	card(c, func() {
		mutedText(c, label).FontSize(t.FontSize - 1).SingleLine()
		a.dataText(myui.Text(c, value).FontSize(t.FontSize + 9).Bold().SingleLine()).
			ContentTransition(motionRoll)
		if hint != "" {
			mutedText(c, hint).FontSize(t.FontSize - 2).SingleLine()
		}
	})
}

// kv shows a "label: value" row. The value may wrap; the caller provides a Tooltip when it is too long.
func kv(c *myui.Context, label, value string) {
	t := c.Theme()
	myui.Row(c).Gap(t.Space(2)).AlignItems(myui.Center).Children(func() {
		myui.Text(c, label).Width(t.Rem(8)).Shrink(0).TextColor(t.TextMuted).SingleLine()
		myui.Text(c, value).Selectable().Grow(1).Wrap()
	})
}

// emptyState is the shared empty state for pages: icon + description + optional action button.
func emptyState(c *myui.Context, icon *myui.SVG, text string, actionLabel string, action func()) {
	t := c.Theme()
	root := myui.Column(c).FillWidth().Grow(1).AlignItems(myui.Center).Justify(myui.Center).
		Gap(t.Space(2)).Padding(t.Space(4)).Transition(motionFade)
	root.Children(func() {
		myui.Icon(c, icon).Size(32, 32).TextColor(t.TextMuted)
		mutedText(c, text).FontSize(t.FontSize).TextAlign(myui.Center).Wrap()
		if action != nil && actionLabel != "" {
			if actionButton(c, actionLabel).Clicked() {
				action()
			}
		}
	})
}

// contentWidth estimates the available main content width (window width minus the expanded sidebar and content padding).
func (a *App) contentWidth(c *myui.Context) float32 {
	w, _ := c.Size()
	if w <= 0 {
		return 0
	}
	if a.shell == nil || a.shell.LeftExpanded() {
		w -= 220
	}
	w -= 32
	if w < 0 {
		return 0
	}
	return w
}

// pageColumns computes the grid column count from the content width, ensuring each card is at least minCardWidth.
func (a *App) pageColumns(c *myui.Context, max int, minCardWidth float32) int {
	if max < 1 {
		max = 1
	}
	w := a.contentWidth(c)
	if w <= 0 || minCardWidth <= 0 {
		return max
	}
	n := int(w / minCardWidth)
	if n < 1 {
		n = 1
	}
	if n > max {
		n = max
	}
	return n
}

func formatCount(n int64) string {
	if n < 1000 {
		return fmt.Sprintf("%d", n)
	}
	// Group by thousands for easier reading of large numbers.
	s := fmt.Sprintf("%d", n)
	out := make([]byte, 0, len(s)+len(s)/3)
	pre := len(s) % 3
	for i := 0; i < len(s); i++ {
		if i > 0 && (i-pre)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, s[i])
	}
	return string(out)
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.Local().Format("2006-01-02T15:04:05.000")
}

func formatMB(v float64) string {
	if v < 1 {
		return fmt.Sprintf("%.0f KB", v*1024)
	}
	return fmt.Sprintf("%.1f MB", v)
}

func (a *App) formatDuration(d time.Duration) string {
	if d <= 0 {
		return "-"
	}
	if d < time.Minute {
		return fmt.Sprintf(a.t(Fmt_DurationSeconds), int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf(a.t(Fmt_DurationMinSec), int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf(a.t(Fmt_DurationHourMin), int(d.Hours()), int(d.Minutes())%60)
}
