package ui

import (
	"time"

	myui "github.com/egoist/mygo/ui"
)

// Motion is presentation only: a state change lands in the frame it is made, and
// the animation settles afterwards. Everything here is paint-time (transitions,
// content transitions, a list follow glide, a Draw highlight), so a moving frame
// runs no bindings and lays nothing out; there are no loops or always-on tickers,
// and MyGo leaves the positional part still when the desktop asks for less motion.
//
// Durations live here so the whole app is tuned in one place.
const (
	motionFast      = 110 * time.Millisecond // hover and press colors
	motionBase      = 160 * time.Millisecond // page, panel content, text
	motionPopIn     = 140 * time.Millisecond
	motionPopOut    = 90 * time.Millisecond
	motionAlertIn   = 180 * time.Millisecond
	motionFollowDur = 120 * time.Millisecond // a following log list glides between polls
	motionFlash     = 400 * time.Millisecond // a changed variable value stays lit this long
	motionRollDur   = 180 * time.Millisecond // a counter's digits
)

var (
	// motionColor fades a background or border between hover, pressed and
	// selected colors. Text colors are not part of a Color transition, so only
	// use it where the label color stays the same.
	motionColor = myui.ElementTransition{Colors: true, Duration: motionFast}

	// motionFade swaps content in place with a fade alone.
	//
	// Colors is set to choose what animates, not to fade a color: MyGo animates
	// Position, Size, Colors and Shadows together unless one of them is named,
	// and naming Colors keeps Position and Size still. Do not "simplify" it away:
	// a page or panel that animated its size would lay out every frame.
	motionFade = myui.ElementTransition{
		Duration: motionBase,
		Colors:   true,
		Enter:    &myui.Motion{},
		Exit:     &myui.Motion{},
	}

	// motionPage fades a page in as the one it replaces fades out underneath it.
	// It deliberately does not move: an entering element's pointer targets follow
	// its pose, so a page that slid in would be a few DIPs off the layout for its
	// first frames, near the window edges enough to miss a button.
	motionPage = myui.ElementTransition{
		Duration: motionBase,
		Colors:   true, // see motionFade
		Enter:    &myui.Motion{},
		Exit:     &myui.Motion{},
	}

	// motionSwap fades newly shown content in, without an Exit: the panel it
	// replaces goes at once instead of lingering over the new one. An exiting
	// copy stays in the pointer tree until its fade ends, which would swallow
	// clicks aimed at the controls that just appeared.
	motionSwap = myui.ElementTransition{
		Duration: motionBase,
		Colors:   true, // see motionFade
		Enter:    &myui.Motion{},
	}

	// motionPop opens an anchored panel from the edge nearest its anchor, and
	// closes it a little faster, as a popup does.
	motionPop = myui.ElementTransition{
		Duration:     motionPopIn,
		ExitDuration: motionPopOut,
		Colors:       true, // see motionFade
		Enter:        &myui.Motion{Y: -4, Scale: .96, Flip: true},
		Exit:         &myui.Motion{Scale: .98},
	}

	// motionAlert slides a warning block in from above and fades it out again.
	motionAlert = myui.ElementTransition{
		Duration: motionAlertIn,
		Colors:   true, // see motionFade
		Enter:    &myui.Motion{Y: -6},
		Exit:     &myui.Motion{Y: -6},
	}

	// motionFollow glides a following list to its end between data polls. A short
	// curve settles before the next poll, so a busy log does not repaint forever.
	motionFollow = myui.Animation{Duration: motionFollowDur, Ease: myui.EaseOut}

	// motionText crossfades text or an icon whose content changes in place.
	motionText = myui.ContentTransition{
		Animation: &myui.Animation{Duration: motionBase, Ease: myui.EaseOut},
	}

	// motionRoll rolls the digits of a counter that changed, keeping the ones
	// that did not, as a dashboard counter does.
	motionRoll = myui.ContentTransition{
		Numeric:   true,
		Animation: &myui.Animation{Duration: motionRollDur, Ease: myui.EaseOut},
	}
)
