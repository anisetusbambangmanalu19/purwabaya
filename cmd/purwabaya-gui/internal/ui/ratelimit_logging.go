package ui

import (
	"fmt"
	"strconv"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"
)

// NewRateLimitLoggingTab builds the "Rate Limit & Logging" tab: two
// independent small forms over POST /rate-limit and POST /logging.
func NewRateLimitLoggingTab(state *AppState, win fyne.Window) fyne.CanvasObject {
	return container.NewVScroll(container.NewPadded(container.NewVBox(
		newRateLimitForm(state, win),
		widget.NewSeparator(),
		newLoggingForm(state, win),
	)))
}

func newRateLimitForm(state *AppState, win fyne.Window) fyne.CanvasObject {
	const title = "Set rate limit"

	publicIPEntry := widget.NewEntry()
	publicIPEntry.SetPlaceHolder("203.0.113.10")
	rateEntry := widget.NewEntry()
	rateEntry.SetPlaceHolder("packets/second")
	burstEntry := widget.NewEntry()
	burstEntry.SetPlaceHolder("burst size")

	form := widget.NewForm(
		widget.NewFormItem("Public IP", publicIPEntry),
		widget.NewFormItem("Rate (pps)", rateEntry),
		widget.NewFormItem("Burst", burstEntry),
	)

	btn := widget.NewButton(title, func() {
		rate, err := strconv.Atoi(rateEntry.Text)
		if err != nil {
			showErr(win, fmt.Errorf("rate: %w", err))
			return
		}
		burst, err := strconv.Atoi(burstEntry.Text)
		if err != nil {
			showErr(win, fmt.Errorf("burst: %w", err))
			return
		}
		resp, err := state.Client.SetRateLimit(publicIPEntry.Text, rate, burst, state.DryRun)
		if err != nil {
			showErr(win, err)
			return
		}
		showInfo(win, title, fmt.Sprintf("status=%s dry_run=%v dry_run_path=%s", resp.Status, resp.DryRun, resp.DryRunPath))
	})

	return container.NewVBox(widget.NewLabelWithStyle(title, fyne.TextAlignLeading, fyne.TextStyle{Bold: true}), form, btn)
}

func newLoggingForm(state *AppState, win fyne.Window) fyne.CanvasObject {
	const title = "Set drop-logging"

	publicIPEntry := widget.NewEntry()
	publicIPEntry.SetPlaceHolder("203.0.113.10")
	enabledCheck := widget.NewCheck("enabled", nil)

	form := widget.NewForm(
		widget.NewFormItem("Public IP", publicIPEntry),
		widget.NewFormItem("", enabledCheck),
	)

	btn := widget.NewButton(title, func() {
		resp, err := state.Client.SetLogging(publicIPEntry.Text, enabledCheck.Checked, state.DryRun)
		if err != nil {
			showErr(win, err)
			return
		}
		showInfo(win, title, fmt.Sprintf("status=%s dry_run=%v dry_run_path=%s", resp.Status, resp.DryRun, resp.DryRunPath))
	})

	return container.NewVBox(widget.NewLabelWithStyle(title, fyne.TextAlignLeading, fyne.TextStyle{Bold: true}), form, btn)
}
