// Package ui builds the Fyne screens for purwabaya-gui: one file per
// tab, all sharing one *AppState. Every button callback runs its HTTP
// call synchronously on Fyne's UI goroutine — deliberately simple
// (no background goroutines, no cross-goroutine widget updates to
// synchronize) since this is a low-traffic admin tool and every call
// purwabaya's API makes completes in well under a second; a fancier
// async version isn't worth the complexity here.
package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/dialog"

	"equnix.asia/purwabaya/cmd/purwabaya-gui/internal/client"
)

// DefaultBaseURL is what the Connection tab pre-fills — a local serve
// instance's default --addr (see cmd/purwabaya's cmdServe) under the
// API's own /api/v1 prefix (see openapi.yaml's servers block).
const DefaultBaseURL = "http://127.0.0.1:8080/api/v1"

// AppState is the one piece of shared, mutable state every tab reads:
// the API client (its BaseURL/SessionHeader fields are updated in place
// by the Connection tab, see connection.go) and the single global
// dry-run flag every mutating form's submit button reads live (not a
// value copied into a per-form widget at construction time — every tab
// is built once, upfront, in main.go, before the user can have touched
// this checkbox, so a copy taken then would never reflect a later
// toggle). Fyne callbacks all run on the single UI goroutine, so this
// needs no locking.
type AppState struct {
	Client *client.Client
	DryRun bool
}

// NewAppState builds an AppState pointed at DefaultBaseURL with no
// session yet — the user must use the Connection tab before anything
// else will succeed (every other endpoint requires X-Session-Id unless
// the server has session auth disabled).
func NewAppState() *AppState {
	return &AppState{Client: client.New(DefaultBaseURL)}
}

// showErr surfaces err as a Fyne error dialog. Every tab's button
// callbacks funnel failures through this one helper for a consistent
// look.
func showErr(win fyne.Window, err error) {
	if err == nil {
		return
	}
	dialog.ShowError(err, win)
}

// showInfo surfaces a successful call's result as a Fyne info dialog.
func showInfo(win fyne.Window, title, message string) {
	dialog.ShowInformation(title, message, win)
}
