package ui

import (
	myui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/oneo-me/onevra/source/icons/lucide"

	protocoldocs "tcp-log-collector/internal/protocols/docs"
)

// protocolsState is the session state of the Protocols page: one tab per registered protocol,
// with content rendered read-only from the embedded md documentation in the current language.
type protocolsState struct {
	loaded bool
	tab    int
	opts   markdown.Options
}

// protocolsView builds the protocol documentation page: tab names match the protocol dropdown
// names on the Connections page, and each tab shows the definition document for that protocol
// (Markdown, read-only).
func (a *App) protocolsView(c *myui.Context) {
	s := &a.proto
	if !s.loaded {
		s.loaded = true
		s.opts = markdown.Options{WrapCode: true}
	}

	t := c.Theme()
	names := a.ctrl.Protocols()
	if len(names) == 0 {
		emptyState(c, lucide.BookOpenText(), a.t(Hint_NoProtocols), "", nil)
		return
	}
	if s.tab < 0 || s.tab >= len(names) {
		s.tab = 0
	}

	myui.Column(c).Fill().Grow(1).Gap(t.Space(2)).Children(func() {
		myui.Tabs(c, &s.tab, names...)
		myui.Scroll(c).Fill().Grow(1).Children(func() {
			// Keyed by tab: another protocol's document crossfades in.
			body := myui.Column(c).Key(s.tab).FillWidth().Transition(motionFade)
			body.Children(func() {
				src, ok := protocoldocs.Markdown(names[s.tab], string(a.lang))
				if !ok {
					mutedText(c, a.t(Hint_NoProtocolDoc)).FontSize(t.FontSize)
					return
				}
				markdown.View(c, src, &s.opts)
			})
		})
	})
}
