// Command purwabaya-gui is a Fyne desktop front-end for purwabaya's
// assignment/ACL management HTTP endpoints (openapi.yaml) — a separate
// Go module from equnix.asia/purwabaya on purpose, so the root module
// stays pure-stdlib/zero-external-deps (see CLAUDE.md); this binary is
// the one place that dependency (Fyne) is allowed to live.
package main

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"

	"equnix.asia/purwabaya/cmd/purwabaya-gui/internal/ui"
)

func main() {
	a := app.New()
	a.Settings().SetTheme(ui.NewTheme())
	win := a.NewWindow("purwabaya — assignment/ACL manager")

	state := ui.NewAppState()

	tabs := container.NewAppTabs(
		container.NewTabItem("Connection", ui.NewConnectionTab(state, win)),
		container.NewTabItem("Assign / Deassign", ui.NewAssignTab(state, win)),
		container.NewTabItem("Firewall (ACL)", ui.NewFirewallTab(state, win)),
		container.NewTabItem("Assigned IPs", ui.NewAssignedTab(state, win)),
		container.NewTabItem("Rate Limit & Logging", ui.NewRateLimitLoggingTab(state, win)),
	)

	win.SetContent(tabs)
	win.Resize(fyne.NewSize(900, 600))
	win.ShowAndRun()
}
