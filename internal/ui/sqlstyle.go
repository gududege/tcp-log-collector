package ui

import (
	myui "github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/icons/lucide"
)

// Shared visual building blocks for the SQL Explorer workspace. The page uses one
// quiet surface language: flat cards on the page background, inset wells for the
// SQL editor and generated statements, soft accent icon tiles for the leading
// glyphs, and one accent primary action per mode.

// sqlControlHeight is the shared height of the input boxes, selects, buttons and
// segmented switch in the two top cards, keeping their rows aligned. It is the
// same height every workspace toolbar uses.
const sqlControlHeight float32 = workspaceControlHeight

// sqlCardCaption renders an inline field caption in the shared bold caption style.
func sqlCardCaption(c *myui.Context, text string) myui.Element {
	return captionText(c, text)
}

// sqlIconTile is the workspace icon tile as the SQL cards use it.
func sqlIconTile(c *myui.Context, icon *myui.SVG, size, iconSize float32) myui.Element {
	return iconTile(c, icon, size, iconSize)
}

// sqlTextButton builds a compact action button with a leading icon and a label.
// primary uses the accent face; secondary uses the shared bordered action style.
// A primary button keeps its accent face while the window is inactive, so the SQL
// Query action stays prominent; children inherit the button's own text color.
func sqlTextButton(c *myui.Context, label string, icon *myui.SVG, primary bool) myui.Element {
	t := c.Theme()
	var btn myui.Element
	if primary {
		btn = myui.ButtonBase(c).Label(label).
			Padding(t.Space(1.5), t.Space(3)).Gap(t.Space(1)).
			Radius(t.Radius).AlignItems(myui.Center)
		btn.Background(t.Accent).TextColor(t.AccentText)
		if !btn.IsDisabled() {
			switch {
			case btn.Pressed():
				btn.Background(t.AccentPressed)
			case btn.Hovered():
				btn.Background(t.AccentHover)
			}
		}
		btn.Transition(motionColor)
	} else {
		btn = myui.Button(c, "").Label(label).
			Padding(t.Space(1.5), t.Space(2.25)).Gap(t.Space(1)).
			Radius(t.Radius).AlignItems(myui.Center)
		styleActionButton(c, btn)
	}
	btn.Children(func() {
		if icon != nil {
			myui.Icon(c, icon).Size(14, 14).Shrink(0)
		}
		myui.Text(c, label).FontSize(t.FontSize - 1).SingleLine()
	})
	return btn
}

// sqlNotice renders an inline hint or error strip inside a card.
func sqlNotice(c *myui.Context, text string, danger bool) myui.Element {
	t := c.Theme()
	fg, bg, border := t.TextMuted, t.Background, t.Border
	icon := lucide.Info()
	if danger {
		fg, bg, border = t.Danger, t.Danger.Alpha(0.08), t.Danger.Alpha(0.25)
		icon = lucide.CircleAlert()
	}
	row := myui.Row(c).FillWidth().AlignItems(myui.Center).Gap(t.Space(1)).
		Padding(t.Space(1), t.Space(1.5)).Radius(t.Radius).
		Background(bg).Border(1, border)
	row.Children(func() {
		myui.Icon(c, icon).Size(13, 13).TextColor(fg).Shrink(0)
		txt := myui.Text(c, text).FontSize(t.FontSize - 2).TextColor(fg).Wrap().Grow(1).Shrink(1).MinWidth(0)
		if danger {
			txt.Role(myui.RoleAlert)
		}
	})
	return row
}

// sqlVerticalRule is a short vertical divider between control groups.
func sqlVerticalRule(c *myui.Context, height float32) myui.Element {
	t := c.Theme()
	return myui.Box(c).Width(1).Height(height).Background(t.Border).Shrink(0)
}

// sqlKeycap renders a small keyboard-shortcut hint such as "Ctrl Enter".
func sqlKeycap(c *myui.Context, text, tooltip string) myui.Element {
	t := c.Theme()
	cap := myui.Row(c).AlignItems(myui.Center).Padding(t.Space(0.5), t.Space(1)).
		Radius(max(t.Radius-4, 3)).Background(t.Background).Border(1, t.Border).Shrink(0)
	cap.Children(func() {
		size := t.FontSize - 4
		if size < 10 {
			size = 10
		}
		myui.Text(c, text).FontSize(size).TextColor(t.TextMuted).SingleLine()
	})
	if tooltip != "" {
		cap.Tooltip(tooltip)
	}
	return cap
}

// sqlEmptyState is the SQL result area's empty state: a soft accent icon tile, a
// short title and an optional hint, centered in the available space.
func sqlEmptyState(c *myui.Context, icon *myui.SVG, title, hint string) myui.Element {
	t := c.Theme()
	root := myui.Column(c).FillWidth().Grow(1).AlignItems(myui.Center).Justify(myui.Center).
		Gap(t.Space(1.25)).Padding(t.Space(4)).Transition(motionSwap)
	root.Children(func() {
		myui.Row(c).Size(52, 52).AlignItems(myui.Center).Justify(myui.Center).
			Radius(26).Background(t.Accent.Alpha(0.10)).Children(func() {
			myui.Icon(c, icon).Size(24, 24).TextColor(t.Accent)
		})
		myui.Text(c, title).FontSize(t.FontSize).FontWeight(600).TextColor(t.Text).
			TextAlign(myui.Center).Wrap()
		if hint != "" {
			mutedText(c, hint).FontSize(t.FontSize - 1).TextAlign(myui.Center).Wrap()
		}
	})
	return root
}
