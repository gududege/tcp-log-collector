package ui

import _ "embed"

import myui "github.com/egoist/mygo/ui"

// The app icon uses the in-package copy of the root icon.png uniformly; the window title bar and taskbar no longer switch with light/dark appearance.

//go:embed assets/app-icon.png
var appIconPNG []byte

var appIconSource myui.ImageSource

// AppIconSource returns the bitmap source used by the title bar image control; no icon is shown if decoding fails.
func AppIconSource() myui.ImageSource {
	if appIconSource == nil {
		appIconSource, _ = myui.DecodeImage(appIconPNG)
	}
	return appIconSource
}
