package ui

import (
	myui "github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/icons/lucide"
)

// The workspace's visual language, shared by every page. One quiet surface: flat
// cards on the page background, 36 DIP controls inset into a card, a soft accent
// icon tile leading each section, uppercase-style bold captions, accent pills for
// navigation, and a single accent primary action per area.
//
// This file holds the widgets that language is made of so pages stay focused on
// what they show rather than how a card looks.

// workspaceControlHeight is the shared height of inputs, selects, buttons and the
// segmented switch inside a toolbar card, keeping their rows aligned.
const workspaceControlHeight float32 = 36

// captionText renders a field, column or metric caption: small, bold and muted.
func captionText(c *myui.Context, text string) myui.Element {
	t := c.Theme()
	return myui.Text(c, text).FontSize(max(t.FontSize-3, 10)).FontWeight(700).
		TextColor(t.TextMuted).SingleLine().Shrink(0)
}

// iconTile is a small rounded accent-tinted square carrying an icon. It leads a
// section header, a card title or a toolbar field.
func iconTile(c *myui.Context, icon *myui.SVG, size, iconSize float32) myui.Element {
	t := c.Theme()
	tile := myui.Row(c).Size(size, size).AlignItems(myui.Center).Justify(myui.Center).
		Shrink(0).Radius(t.Radius).Background(t.Accent.Alpha(0.12))
	tile.Children(func() {
		myui.Icon(c, icon).Size(iconSize, iconSize).TextColor(t.Accent)
	})
	return tile
}

// sectionHead is a card's section title: an accent icon tile and a semibold heading.
func sectionHead(c *myui.Context, icon *myui.SVG, title string) myui.Element {
	return sectionHeadTrailing(c, icon, title, nil)
}

// sectionHeadTrailing is sectionHead with optional trailing content (a count
// chip, a small action) on the same row.
func sectionHeadTrailing(c *myui.Context, icon *myui.SVG, title string, trailing func()) myui.Element {
	t := c.Theme()
	row := myui.Row(c).FillWidth().AlignItems(myui.Center).Gap(t.Space(1.25)).Shrink(0)
	row.Children(func() {
		iconTile(c, icon, 24, 13)
		myui.Text(c, title).FontSize(t.FontSize).FontWeight(600).SingleLine().
			Role(myui.RoleHeading).Level(2)
		if trailing != nil {
			myui.Spacer(c).Grow(1)
			trailing()
		}
	})
	return row
}

// statusChip is a small tinted pill with a dot and a word: a connection or
// collector state, a count, a mode.
func statusChip(c *myui.Context, label string, color myui.Color) myui.Element {
	t := c.Theme()
	dot := max(t.Space(1.25), 5)
	chip := myui.Row(c).AlignItems(myui.Center).Gap(t.Space(0.75)).
		Padding(t.Space(0.25), t.Space(1)).Radius(t.Radius).Shrink(0).
		Background(color.Alpha(0.12)).Transition(motionColor)
	chip.Children(func() {
		myui.Box(c).Size(dot, dot).Radius(dot / 2).Background(color).Shrink(0)
		myui.Text(c, label).FontSize(max(t.FontSize-3, 10)).FontWeight(600).
			TextColor(color).SingleLine()
	})
	return chip
}

// tagChip is a neutral inset label: an ID, a protocol name, a joined mode.
func tagChip(c *myui.Context, label string) myui.Element {
	t := c.Theme()
	chip := myui.Row(c).AlignItems(myui.Center).Padding(t.Space(0.25), t.Space(1)).
		Radius(t.Radius).Shrink(0).Background(t.Background).Border(1, t.Border)
	chip.Children(func() {
		myui.Text(c, label).FontSize(max(t.FontSize-3, 10)).TextColor(t.TextMuted).SingleLine()
	})
	return chip
}

// accentButton is the one filled action of an area. It keeps its accent face
// while the window is inactive, so the primary action stays the primary action.
func accentButton(c *myui.Context, label string, icon *myui.SVG) myui.Element {
	t := c.Theme()
	btn := myui.ButtonBase(c).Label(label).
		Padding(t.Space(1), t.Space(2.5)).Gap(t.Space(1)).
		Radius(t.Radius).AlignItems(myui.Center).Height(workspaceControlHeight)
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
	btn.Children(func() {
		if icon != nil {
			myui.Icon(c, icon).Size(14, 14).Shrink(0)
		}
		myui.Text(c, label).FontSize(t.FontSize - 1).SingleLine()
	})
	return btn
}

// secondaryButton is a bordered action: the room of a toolbar, not its focus.
func secondaryButton(c *myui.Context, label string, icon *myui.SVG) myui.Element {
	t := c.Theme()
	btn := myui.ButtonBase(c).Label(label).
		Padding(t.Space(1), t.Space(2.25)).Gap(t.Space(1)).
		Radius(t.Radius).AlignItems(myui.Center).Height(workspaceControlHeight).
		Border(1, t.Border).Background(t.Surface)
	if !btn.IsDisabled() {
		switch {
		case btn.Pressed():
			btn.Background(t.SurfacePressed)
		case btn.Hovered():
			btn.Background(t.SurfaceHover)
		}
	}
	btn.Transition(motionColor)
	btn.Children(func() {
		if icon != nil {
			myui.Icon(c, icon).Size(14, 14).Shrink(0)
		}
		myui.Text(c, label).FontSize(t.FontSize - 1).SingleLine()
	})
	return btn
}

// dangerButton is a bordered action whose label and hover read as destructive;
// it is not a filled button, so Save stays the only filled action.
func dangerButton(c *myui.Context, label string, icon *myui.SVG) myui.Element {
	t := c.Theme()
	btn := myui.ButtonBase(c).Label(label).
		Padding(t.Space(1), t.Space(2.25)).Gap(t.Space(1)).
		Radius(t.Radius).AlignItems(myui.Center).Height(workspaceControlHeight).
		Border(1, t.Danger.Alpha(0.35)).Background(t.Surface)
	btn.TextColor(t.Danger)
	if !btn.IsDisabled() {
		switch {
		case btn.Pressed():
			btn.Background(t.Danger.Alpha(0.16))
		case btn.Hovered():
			btn.Background(t.Danger.Alpha(0.08))
		}
	}
	btn.Transition(motionColor)
	btn.Children(func() {
		if icon != nil {
			myui.Icon(c, icon).Size(14, 14).Shrink(0)
		}
		myui.Text(c, label).FontSize(t.FontSize - 1).SingleLine()
	})
	return btn
}

// ghostButton is an action without a face, for Cancel and inline secondary
// choices that must not compete with the card's controls.
func ghostButton(c *myui.Context, label string, icon *myui.SVG) myui.Element {
	t := c.Theme()
	btn := myui.ButtonBase(c).Label(label).
		Padding(t.Space(1), t.Space(2)).Gap(t.Space(1)).
		Radius(t.Radius).AlignItems(myui.Center).Height(workspaceControlHeight)
	btn.TextColor(t.TextMuted)
	if !btn.IsDisabled() && btn.Hovered() {
		btn.Background(t.SurfaceHover).TextColor(t.Text)
	}
	btn.Transition(motionColor)
	btn.Children(func() {
		if icon != nil {
			myui.Icon(c, icon).Size(14, 14).Shrink(0)
		}
		myui.Text(c, label).FontSize(t.FontSize - 1).SingleLine()
	})
	return btn
}

// compactButton is a bordered action for a table row or a dense strip: same
// language as secondaryButton at a smaller size.
func compactButton(c *myui.Context, label string, icon *myui.SVG) myui.Element {
	t := c.Theme()
	btn := myui.ButtonBase(c).Label(label).
		Padding(t.Space(0.5), t.Space(1.5)).Gap(t.Space(0.75)).
		Radius(max(t.Radius-2, 4)).AlignItems(myui.Center).Height(max(t.Space(7), 28)).
		Border(1, t.Border).Background(t.Surface)
	if !btn.IsDisabled() {
		switch {
		case btn.Pressed():
			btn.Background(t.SurfacePressed)
		case btn.Hovered():
			btn.Background(t.SurfaceHover)
		}
	}
	btn.Transition(motionColor)
	btn.Children(func() {
		if icon != nil {
			myui.Icon(c, icon).Size(12, 12).Shrink(0)
		}
		myui.Text(c, label).FontSize(max(t.FontSize-2, 10)).SingleLine()
	})
	return btn
}

// progressTrack is a thin rounded bar filled to ratio (0–1) in color. The fill
// is flex-weighted rather than fixed, so it follows the card width.
func progressTrack(c *myui.Context, ratio float64, color myui.Color) myui.Element {
	t := c.Theme()
	switch {
	case ratio < 0:
		ratio = 0
	case ratio > 1:
		ratio = 1
	}
	h := max(t.Space(1.5), 6)
	track := myui.Row(c).FillWidth().Height(h).Radius(h / 2).Clip().
		Background(t.Border.Alpha(0.55)).Shrink(0)
	track.Children(func() {
		if ratio <= 0 {
			return
		}
		myui.Box(c).Height(h).Grow(float32(ratio)).Background(color)
		if ratio < 1 {
			myui.Box(c).Grow(float32(1 - ratio))
		}
	})
	return track
}

// sparkline draws a value history as a filled accent line: a faint line at the
// baseline, a soft area below the curve, and the curve itself. values are drawn
// left to right; an empty or one-point history draws only the baseline.
func sparkline(c *myui.Context, values []float64, height float32, color myui.Color) myui.Element {
	t := c.Theme()
	// Copy the sample so a paint can never read a slice the view appends to.
	pts := append([]float64(nil), values...)
	box := myui.Box(c).FillWidth().Height(height).Shrink(0)
	box.Draw(func(p *myui.Painter, r myui.Rect) {
		base := r.Y + r.H
		p.Line(r.X, base-0.5, r.X+r.W, base-0.5, 1, t.Border)
		if len(pts) < 2 || r.W <= 0 || r.H <= 2 {
			return
		}
		peak := 0.0
		for _, v := range pts {
			if v > peak {
				peak = v
			}
		}
		if peak <= 0 {
			peak = 1
		}
		n := len(pts)
		line := make([][2]float32, n)
		for i, v := range pts {
			x := r.X + r.W*float32(i)/float32(n-1)
			y := base - 1 - (r.H-2)*float32(v/peak)
			line[i] = [2]float32{x, y}
		}
		var area myui.Path
		area.MoveTo(line[0][0], base)
		for _, pt := range line {
			area.LineTo(pt[0], pt[1])
		}
		area.LineTo(line[n-1][0], base)
		area.Close()
		p.FillPath(&area, color.Alpha(0.10))
		p.StrokePolyline(line, 1.5, color)
	})
	return box
}

// definition is one read-only fact in a card: a caption above its value, which
// may wrap and be selected.
func definition(c *myui.Context, caption, value string) {
	t := c.Theme()
	myui.Column(c).Gap(t.Space(0.5)).Children(func() {
		captionText(c, caption)
		myui.Text(c, value).Selectable().Wrap()
	})
}

// metric is one compact number in a card: a caption above a tabular value.
func (a *App) metric(c *myui.Context, caption, value string) {
	t := c.Theme()
	myui.Column(c).Gap(t.Space(0.25)).Children(func() {
		captionText(c, caption)
		a.dataText(myui.Text(c, value).FontSize(t.FontSize + 1).FontWeight(600).SingleLine()).
			ContentTransition(motionRoll)
	})
}

// noticeStrip reports an outcome inside a card: a success line or an error,
// with the icon and tint that go with it.
func noticeStrip(c *myui.Context, text string, danger bool) myui.Element {
	t := c.Theme()
	fg, bg, border := t.Success, t.Success.Alpha(0.08), t.Success.Alpha(0.22)
	icon := lucide.CircleCheck()
	if danger {
		fg, bg, border = t.Danger, t.Danger.Alpha(0.08), t.Danger.Alpha(0.25)
		icon = lucide.CircleAlert()
	}
	row := myui.Row(c).FillWidth().AlignItems(myui.Center).Gap(t.Space(1)).
		Padding(t.Space(1), t.Space(1.5)).Radius(t.Radius).
		Background(bg).Border(1, border)
	row.Children(func() {
		myui.Icon(c, icon).Size(13, 13).TextColor(fg).Shrink(0)
		msg := myui.Text(c, text).FontSize(t.FontSize - 2).TextColor(fg).
			Wrap().Grow(1).Shrink(1).MinWidth(0)
		if danger {
			msg.Role(myui.RoleAlert)
		}
	})
	return row
}
