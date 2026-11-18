package ui

import (
	"fmt"
	"strings"
	"testing"

	myui "github.com/egoist/mygo/ui"
)

// This file contains the prerequisite verification required by spec chapter 14,
// Phase 4: virtual lists, clipboard copy, and multi-line SQL input (including IME
// composition) can be satisfied by the native mygo UI via ui.Tester, with no window or GPU.

func TestMygoVirtualListBuildsVisibleRowsOnly(t *testing.T) {
	const rows = 10000
	var list myui.ListState
	built := 0
	view := func(c *myui.Context) {
		myui.Column(c).Fill().Padding(8).Children(func() {
			myui.List(c, &list, rows, func(i int) {
				built++
				myui.Text(c, fmt.Sprintf("row-%05d", i)).Height(18).SingleLine()
			}).Grow(1)
		})
	}
	tt := myui.NewTester(view, 480, 320)
	tt.Frame()

	if built == 0 {
		t.Fatalf("the virtual list did not build any rows")
	}
	// A 320px-high viewport shows about 18 rows; even with a little prerendering it should not exceed 300.
	if built > 300 {
		t.Fatalf("the virtual list built %d rows without clipping to the visible area (total rows %d)", built, rows)
	}
	if !tt.HasText("row-00000") {
		t.Errorf("first row was not rendered, texts=%v", tt.Texts())
	}
	if tt.HasText("row-09999") {
		t.Errorf("the last row should not appear in the initial viewport")
	}
}

func TestMygoClipboardCopy(t *testing.T) {
	const payload = "0201AB02FF"
	view := func(c *myui.Context) {
		myui.Column(c).Fill().Padding(8).Children(func() {
			myui.Text(c, "HEX")
			if myui.Button(c, "复制 HEX").Clicked() {
				c.WriteClipboard(payload)
			}
		})
	}
	tt := myui.NewTester(view, 320, 200)
	tt.Frame()
	if err := tt.Click("复制 HEX"); err != nil {
		t.Fatalf("Click: %v", err)
	}
	if got := tt.Clipboard(); got != payload {
		t.Fatalf("clipboard content = %q, want %q", got, payload)
	}
}

func TestMygoMultilineInputComposesIMEText(t *testing.T) {
	var sql string
	view := func(c *myui.Context) {
		myui.Column(c).Fill().Padding(8).Children(func() {
			myui.TextArea(c, &sql).Label("SQL 编辑器").Lines(4, 12).AutoFocus()
		})
	}
	tt := myui.NewTester(view, 520, 260)
	tt.Frame()

	if err := tt.Click("SQL 编辑器"); err != nil {
		t.Fatalf("click input: %v", err)
	}
	// The IME first shows composition text, which is written to the multi-line input on commit.
	tt.Compose("中文", 2)
	tt.Type("中文")
	if !strings.Contains(sql, "中文") {
		t.Fatalf("multi-line input did not receive IME text: %q", sql)
	}
	tt.Type(" from logs_a")
	if !strings.Contains(sql, "from logs_a") {
		t.Fatalf("multi-line input did not receive keyboard text: %q", sql)
	}
	tt.Key(0, myui.KeyEnter)
	tt.Type("where id < 10")
	if !strings.Contains(sql, "\n") {
		t.Fatalf("multi-line input did not insert a newline: %q", sql)
	}
}
