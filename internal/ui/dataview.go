package ui

import (
	"strings"

	myui "github.com/egoist/mygo/ui"
)

// This file centralizes data presentation styles: zebra striping, tabular numbers, and table cells,
// so the Log Viewer / SQL Explorer / Dashboard do not each maintain their own set of colors.

// dataText adds tabular digit glyphs for numeric values per user preference (MyGo ignores it automatically if the font does not support them).
func (a *App) dataText(el myui.Element) myui.Element {
	if a.currentUIPreferences().TabularNumbers {
		return el.FontFeatures("tnum")
	}
	return el
}

// dataRowColors holds the background colors for raw log rows.
type dataRowColors struct {
	normal   myui.Color
	stripe   myui.Color
	hover    myui.Color
	selected myui.Color
}

// rawRowColors computes normal/stripe/hover/selected backgrounds, all taken from Theme colors.
func (a *App) rawRowColors(t *myui.Theme) dataRowColors {
	c := dataRowColors{
		normal:   t.Surface,
		stripe:   t.Surface,
		hover:    t.SurfaceHover,
		selected: t.Selection,
	}
	if a.currentUIPreferences().ZebraRows {
		c.stripe = t.Background
	}
	return c
}

// tableCellsStyle makes native Table cell selection/zebra striping use theme colors.
// stripe is the zebra row background; it must differ from the container's background for contrast:
// the SQL Explorer result table sits inside a Surface card, so pass Background;
// the Log Viewer table sits directly on the page Background, so pass Surface.
func (a *App) tableCellsStyle(t *myui.Theme, stripe myui.Color) myui.CellsStyle {
	style := myui.CellsStyle{
		Cell:     t.Selection,
		CellText: t.Text,
		Row:      t.Selection,
	}
	if a.currentUIPreferences().ZebraRows {
		style.Stripe = stripe
	}
	return style
}

// isNumericColumnType recognizes common SQLite numeric types (including NUMERIC(10,2) with precision).
func isNumericColumnType(typ string) bool {
	u := strings.ToUpper(strings.TrimSpace(typ))
	if i := strings.IndexByte(u, '('); i >= 0 {
		u = strings.TrimSpace(u[:i])
	}
	switch u {
	case "INT", "INTEGER", "TINYINT", "SMALLINT", "MEDIUMINT", "BIGINT",
		"UNSIGNED BIG INT", "INT2", "INT8",
		"REAL", "DOUBLE", "DOUBLE PRECISION", "FLOAT",
		"NUMERIC", "DECIMAL", "DEC", "BOOLEAN", "BOOL":
		return true
	}
	return false
}

// sqlCellsStyle styles the SQL result table. Its zebra stripe is a very light neutral
// text tint rather than the accent or the page background: the table sits in a Surface
// card, where a background-colored stripe was nearly invisible and an accent tint read
// as a second selection color. Chosen rows are not painted around the block: choosing a
// column marks every row as chosen, and the row color would otherwise tint the whole
// table instead of just that column.
func (a *App) sqlCellsStyle(t *myui.Theme) myui.CellsStyle {
	style := a.tableCellsStyle(t, t.Text.Alpha(0.04))
	style.Row = myui.Transparent
	return style
}

// dataCell combines a data cell: a single text item, using tabular numbers per preference.
// Table column boundaries are expressed by the native Table's header and cell layout; the SQL
// result table adds its own separators in sqlDataCell, and no separators are overlaid here.
func (a *App) dataCell(c *myui.Context, text string, numeric bool) myui.Element {
	el := myui.Text(c, text).SingleLine().TextColor(c.Theme().Text)
	if numeric {
		el = a.dataText(el)
	}
	return el
}
