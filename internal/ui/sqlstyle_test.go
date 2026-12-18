package ui

import (
	"image"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"
)

// TestSQLHeaderSelectFieldsMatchConditionFields verifies the database file and
// table selectors use the same composite 36 DIP field height as the Basic
// condition fields, and that inline captions use the uppercase bold tokens.
func TestSQLHeaderSelectFieldsMatchConditionFields(t *testing.T) {
	_, tt, _, _ := newSQLAdvancedFixture(t)
	tt.Frame()

	fileSel, ok := tt.AccessByRole(myui.RolePopUpButton, "数据库文件")
	if !ok {
		t.Fatalf("database file selector not found: %v", tt.Texts())
	}
	tableSel, ok := tt.AccessByRole(myui.RolePopUpButton, "数据表")
	if !ok {
		t.Fatalf("table selector not found: %v", tt.Texts())
	}
	fields, ok := tt.Access("字段")
	if !ok {
		t.Fatalf("Basic fields condition not found")
	}
	for name, b := range map[string]myui.Rect{"database file": fileSel.Bounds, "table": tableSel.Bounds} {
		if b.H != fields.Bounds.H {
			t.Errorf("%s selector height = %.1f, want the condition field height %.1f", name, b.H, fields.Bounds.H)
		}
	}
	if fileSel.Bounds.Y != tableSel.Bounds.Y {
		t.Errorf("header selectors should share a row: file.Y=%.1f table.Y=%.1f", fileSel.Bounds.Y, tableSel.Bounds.Y)
	}
	for _, caption := range []string{"DATABASE", "TABLE", "FIELDS", "WHERE", "ORDER BY"} {
		if _, ok := tt.Find(caption); !ok {
			t.Errorf("visible caption %q not found: %v", caption, tt.Texts())
		}
	}
}

// TestSQLTopCardControlAlignment verifies the top two cards in both modes share
// one 36 DIP control height, aligned vertical centers and aligned right edges,
// and that ORDER BY takes less width than WHERE.
func TestSQLTopCardControlAlignment(t *testing.T) {
	app, tt, _, _ := newSQLAdvancedFixture(t)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	fileSel, ok := tt.AccessByRole(myui.RolePopUpButton, "数据库文件")
	if !ok {
		t.Fatalf("database file selector not found")
	}
	tableSel, ok := tt.AccessByRole(myui.RolePopUpButton, "数据表")
	if !ok {
		t.Fatalf("table selector not found")
	}
	load, ok := tt.AccessByRole(myui.RoleButton, "加载")
	if !ok {
		t.Fatalf("load button not found")
	}
	save, ok := tt.AccessByRole(myui.RoleButton, "保存查询")
	if !ok {
		t.Fatalf("save button not found")
	}
	mode, ok := tt.Access("高级")
	if !ok {
		t.Fatalf("mode switch not found")
	}
	fields, ok := tt.Access("字段")
	if !ok {
		t.Fatalf("fields condition not found")
	}
	where, ok := tt.AccessByRole(myui.RoleTextField, "WHERE")
	if !ok {
		t.Fatalf("WHERE input not found")
	}
	order, ok := tt.AccessByRole(myui.RoleTextField, "ORDER BY")
	if !ok {
		t.Fatalf("ORDER BY input not found")
	}
	query, ok := tt.AccessByRole(myui.RoleButton, "查询")
	if !ok {
		t.Fatalf("Basic Query button not found")
	}

	centerY := func(b myui.Rect) float32 { return b.Y + b.H/2 }
	headerCenter := centerY(fileSel.Bounds)
	for name, b := range map[string]myui.Rect{
		"table": tableSel.Bounds, "load": load.Bounds, "save": save.Bounds, "mode": mode.Bounds,
	} {
		if d := centerY(b) - headerCenter; d > 2 || d < -2 {
			t.Errorf("header %s center offset = %.1f", name, d)
		}
	}
	for name, b := range map[string]myui.Rect{
		"database file": fileSel.Bounds, "table": tableSel.Bounds, "load": load.Bounds, "save": save.Bounds,
	} {
		if b.H != sqlControlHeight {
			t.Errorf("header %s height = %.1f, want %.1f", name, b.H, sqlControlHeight)
		}
	}
	if fields.Bounds.H != sqlControlHeight || query.Bounds.H != sqlControlHeight {
		t.Errorf("Basic row heights: fields=%.1f query=%.1f, want %.1f", fields.Bounds.H, query.Bounds.H, sqlControlHeight)
	}
	basicCenter := centerY(fields.Bounds)
	for name, b := range map[string]myui.Rect{
		"WHERE": where.Bounds, "ORDER BY": order.Bounds, "Query": query.Bounds,
	} {
		if d := centerY(b) - basicCenter; d > 3 || d < -3 {
			t.Errorf("Basic row %s center offset = %.1f", name, d)
		}
	}
	if !(where.Bounds.W > order.Bounds.W) {
		t.Errorf("ORDER BY should be narrower than WHERE: where=%.1f order=%.1f", where.Bounds.W, order.Bounds.W)
	}
	if fields.Bounds.Y <= load.Bounds.Y {
		t.Errorf("Basic condition row should sit below the header row")
	}
	// Right edges of the two rows line up within the segmented track's padding/border.
	if d := query.Bounds.X + query.Bounds.W - (mode.Bounds.X + mode.Bounds.W); d > 4 || d < -4 {
		t.Errorf("Basic Query right edge should align with header actions: offset %.1f", d)
	}

	if err := tt.Click("高级"); err != nil {
		t.Fatalf("Click Advanced: %v", err)
	}
	tt.Frame()
	advQuery, ok := tt.AccessByRole(myui.RoleButton, "查询")
	if !ok {
		t.Fatalf("Advanced Query button not found")
	}
	queryAll, ok := tt.AccessByRole(myui.RoleButton, "查询所有")
	if !ok {
		t.Fatalf("Query all button not found")
	}
	newTab, ok := tt.AccessByRole(myui.RoleButton, "在新页面中查询")
	if !ok {
		t.Fatalf("Query in new tab button not found")
	}
	for name, b := range map[string]myui.Rect{
		"查询": advQuery.Bounds, "查询所有": queryAll.Bounds, "在新页面中查询": newTab.Bounds,
	} {
		if b.H != sqlControlHeight {
			t.Errorf("Advanced %s height = %.1f, want %.1f", name, b.H, sqlControlHeight)
		}
	}
	advCenter := centerY(advQuery.Bounds)
	for name, b := range map[string]myui.Rect{"查询所有": queryAll.Bounds, "在新页面中查询": newTab.Bounds} {
		if d := centerY(b) - advCenter; d > 2 || d < -2 {
			t.Errorf("Advanced toolbar %s center offset = %.1f", name, d)
		}
	}
	if d := advQuery.Bounds.X + advQuery.Bounds.W - (query.Bounds.X + query.Bounds.W); d > 2 || d < -2 {
		t.Errorf("Advanced Query right edge should match Basic: offset %.1f", d)
	}
	if app.sql.queryMode != sqlModeAdvanced {
		t.Errorf("mode = %d, want Advanced", app.sql.queryMode)
	}
}

// distinctPixelsInRect counts foreground-colored pixels inside a control box.
// The dominant color is treated as the background, so text and icons painted in
// the background color (the inactive primary button bug) count as zero.
func distinctPixelsInRect(img *image.RGBA, b myui.Rect) int {
	x0 := int(b.X) + 4
	y0 := int(b.Y) + 4
	x1 := int(b.X+b.W) - 4
	y1 := int(b.Y+b.H) - 4
	if x1 <= x0 || y1 <= y0 {
		return 0
	}
	counts := map[uint32]int{}
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := img.RGBAAt(x, y)
			key := uint32(c.R)<<24 | uint32(c.G)<<16 | uint32(c.B)<<8 | uint32(c.A)
			counts[key]++
		}
	}
	var dominantKey uint32
	dominant := 0
	for k, n := range counts {
		if n > dominant {
			dominantKey, dominant = k, n
		}
	}
	dr, dg, db := uint8(dominantKey>>24), uint8(dominantKey>>16), uint8(dominantKey>>8)
	distinct := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := img.RGBAAt(x, y)
			d := absInt(int(c.R)-int(dr)) + absInt(int(c.G)-int(dg)) + absInt(int(c.B)-int(db))
			if d > 60 {
				distinct++
			}
		}
	}
	return distinct
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// buttonBackgroundPixel samples the accent face near the trailing padding of a
// button, away from its centered icon and label.
func buttonBackgroundPixel(img *image.RGBA, b myui.Rect) [3]uint8 {
	c := img.RGBAAt(int(b.X+b.W)-6, int(b.Y+b.H/2))
	return [3]uint8{c.R, c.G, c.B}
}

// TestSQLQueryButtonStaysReadableWhenWindowInactive guards that the Basic and
// Advanced primary Query buttons keep their accent face and readable icon/label
// when the window loses activation.
func TestSQLQueryButtonStaysReadableWhenWindowInactive(t *testing.T) {
	app, tt, _, _ := newSQLAdvancedFixture(t)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	query, ok := tt.AccessByRole(myui.RoleButton, "查询")
	if !ok {
		t.Fatalf("Basic Query button not found: %v", tt.Texts())
	}
	activeBG := buttonBackgroundPixel(tt.Image(), query.Bounds)
	tt.SetWindowActive(false)
	tt.Frame()
	query, ok = tt.AccessByRole(myui.RoleButton, "查询")
	if !ok {
		t.Fatalf("Basic Query button not found in inactive window: %v", tt.Texts())
	}
	if n := distinctPixelsInRect(tt.Image(), query.Bounds); n < 10 {
		t.Errorf("Basic Query button label/icon is not visible in inactive window: %d foreground pixels", n)
	}
	if got := buttonBackgroundPixel(tt.Image(), query.Bounds); got != activeBG {
		t.Errorf("Basic Query button lost its accent background when inactive: got %v, want %v", got, activeBG)
	}

	tt.SetWindowActive(true)
	tt.Frame()
	if err := tt.Click("高级"); err != nil {
		t.Fatalf("Click Advanced: %v", err)
	}
	tt.Frame()
	advQuery, ok := tt.AccessByRole(myui.RoleButton, "查询")
	if !ok {
		t.Fatalf("Advanced Query button not found: %v", tt.Texts())
	}
	advActiveBG := buttonBackgroundPixel(tt.Image(), advQuery.Bounds)
	tt.SetWindowActive(false)
	tt.Frame()
	advQuery, ok = tt.AccessByRole(myui.RoleButton, "查询")
	if !ok {
		t.Fatalf("Advanced Query button not found in inactive window: %v", tt.Texts())
	}
	if n := distinctPixelsInRect(tt.Image(), advQuery.Bounds); n < 10 {
		t.Errorf("Advanced Query button label/icon is not visible in inactive window: %d foreground pixels", n)
	}
	if got := buttonBackgroundPixel(tt.Image(), advQuery.Bounds); got != advActiveBG {
		t.Errorf("Advanced Query button lost its accent background when inactive: got %v, want %v", got, advActiveBG)
	}
	if app.sql.queryMode != sqlModeAdvanced {
		t.Errorf("mode = %d, want Advanced", app.sql.queryMode)
	}
}
