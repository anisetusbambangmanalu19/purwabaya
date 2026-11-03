package ui

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
)

// purwabayaTheme keeps Fyne's platform-aware fonts and icons while giving the
// operator screens a restrained blue/green visual identity.
type purwabayaTheme struct {
	base fyne.Theme
}

// NewTheme returns the application's visual theme while retaining Fyne's
// default fonts, icons, and sizing metrics.
func NewTheme() fyne.Theme {
	return &purwabayaTheme{base: theme.DefaultTheme()}
}

func (t *purwabayaTheme) Color(name fyne.ThemeColorName, variant fyne.ThemeVariant) color.Color {
	switch name {
	case theme.ColorNamePrimary:
		return color.NRGBA{R: 24, G: 116, B: 150, A: 255}
	case theme.ColorNameHeaderBackground:
		return color.NRGBA{R: 24, G: 116, B: 150, A: 255}
	case theme.ColorNameForegroundOnPrimary:
		return color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	case theme.ColorNameForeground:
		return color.NRGBA{R: 30, G: 42, B: 48, A: 255}
	case theme.ColorNameButton:
		return color.NRGBA{R: 236, G: 243, B: 246, A: 255}
	case theme.ColorNameHover:
		return color.NRGBA{R: 220, G: 238, B: 244, A: 255}
	case theme.ColorNamePressed:
		return color.NRGBA{R: 190, G: 220, B: 230, A: 255}
	case theme.ColorNameBackground:
		return color.NRGBA{R: 247, G: 249, B: 250, A: 255}
	case theme.ColorNameInputBackground:
		return color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	default:
		return t.base.Color(name, variant)
	}
}

func (t *purwabayaTheme) Font(style fyne.TextStyle) fyne.Resource {
	return t.base.Font(style)
}

func (t *purwabayaTheme) Icon(name fyne.ThemeIconName) fyne.Resource {
	return t.base.Icon(name)
}

func (t *purwabayaTheme) Size(name fyne.ThemeSizeName) float32 {
	return t.base.Size(name)
}
