package ui

import (
	"fmt"
	"strconv"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"equnix.asia/purwabaya/cmd/purwabaya-gui/internal/client"
)

// parseUserID turns an optional text entry into an int32 user_id (0 if
// left blank — omitted from the request either way, see client.go's
// omitempty tags).
func parseUserID(s string) (int32, error) {
	if s == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(s, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("user_id: %w", err)
	}
	return int32(n), nil
}

// parsePort turns a text entry into a 0-65535 port (0 if left blank).
func parsePort(s string) (int, error) {
	if s == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("port: not a number: %w", err)
	}
	if n < 0 || n > 65535 {
		return 0, fmt.Errorf("port: out of range 0-65535")
	}
	return n, nil
}

// NewAssignTab builds the "Assign / Deassign" tab: one sub-form per
// assign endpoint (host-block, host-passthru, port) plus a deassign
// form, stacked vertically — these are low-frequency admin actions, not
// worth splitting into further nested tabs.
func NewAssignTab(state *AppState, win fyne.Window) fyne.CanvasObject {
	return container.NewVScroll(container.NewPadded(container.NewVBox(
		newHostAssignForm(state, win, "Assign host-block (default-deny)", state.Client.AssignHostBlock),
		widget.NewSeparator(),
		newHostAssignForm(state, win, "Assign host-passthru (default-allow)", state.Client.AssignHostPassthru),
		widget.NewSeparator(),
		newPortAssignForm(state, win),
		widget.NewSeparator(),
		newDeassignForm(state, win),
	)))
}

// hostAssignFunc matches Client.AssignHostBlock/AssignHostPassthru's
// signature — both take the same arguments, so one form builder covers
// both endpoints.
type hostAssignFunc func(publicIP, localIP string, userID int32, dryRun bool) (client.SequenceResponse, error)

func newHostAssignForm(state *AppState, win fyne.Window, title string, call hostAssignFunc) fyne.CanvasObject {
	publicIPEntry := widget.NewEntry()
	publicIPEntry.SetPlaceHolder("203.0.113.10")
	localIPEntry := widget.NewEntry()
	localIPEntry.SetPlaceHolder("10.0.0.10")
	userIDEntry := widget.NewEntry()
	userIDEntry.SetPlaceHolder("optional")

	form := widget.NewForm(
		widget.NewFormItem("Public IP", publicIPEntry),
		widget.NewFormItem("Local IP", localIPEntry),
		widget.NewFormItem("User ID", userIDEntry),
	)

	btn := widget.NewButton(title, func() {
		userID, err := parseUserID(userIDEntry.Text)
		if err != nil {
			showErr(win, err)
			return
		}
		resp, err := call(publicIPEntry.Text, localIPEntry.Text, userID, state.DryRun)
		if err != nil {
			showErr(win, err)
			return
		}
		showInfo(win, title, fmt.Sprintf("sequence=%d dry_run=%v dry_run_path=%s", resp.Sequence, resp.DryRun, resp.DryRunPath))
	})

	return container.NewVBox(widget.NewLabelWithStyle(title, fyne.TextAlignLeading, fyne.TextStyle{Bold: true}), form, btn)
}

func newPortAssignForm(state *AppState, win fyne.Window) fyne.CanvasObject {
	const title = "Assign port"

	publicIPEntry := widget.NewEntry()
	publicIPEntry.SetPlaceHolder("203.0.113.10")
	publicPortEntry := widget.NewEntry()
	publicPortEntry.SetPlaceHolder("8080")
	localIPEntry := widget.NewEntry()
	localIPEntry.SetPlaceHolder("10.0.0.10")
	localPortEntry := widget.NewEntry()
	localPortEntry.SetPlaceHolder("80")
	userIDEntry := widget.NewEntry()
	userIDEntry.SetPlaceHolder("optional")

	protoSelect := widget.NewSelect([]string{"tcp", "udp", "icmp", "any"}, func(proto string) {
		// icmp/any require ports to be 0 (dev plan / openapi.yaml
		// constraint) — disable the port fields rather than let the
		// server reject a stray value.
		disable := proto == "icmp" || proto == "any"
		if disable {
			publicPortEntry.SetText("0")
			localPortEntry.SetText("0")
			publicPortEntry.Disable()
			localPortEntry.Disable()
		} else {
			publicPortEntry.Enable()
			localPortEntry.Enable()
		}
	})
	protoSelect.SetSelected("tcp")

	form := widget.NewForm(
		widget.NewFormItem("Public IP", publicIPEntry),
		widget.NewFormItem("Public port", publicPortEntry),
		widget.NewFormItem("Local IP", localIPEntry),
		widget.NewFormItem("Local port", localPortEntry),
		widget.NewFormItem("Protocol", protoSelect),
		widget.NewFormItem("User ID", userIDEntry),
	)

	btn := widget.NewButton(title, func() {
		userID, err := parseUserID(userIDEntry.Text)
		if err != nil {
			showErr(win, err)
			return
		}
		publicPort, err := parsePort(publicPortEntry.Text)
		if err != nil {
			showErr(win, err)
			return
		}
		localPort, err := parsePort(localPortEntry.Text)
		if err != nil {
			showErr(win, err)
			return
		}
		resp, err := state.Client.AssignPort(publicIPEntry.Text, publicPort, localIPEntry.Text, localPort, protoSelect.Selected, userID, state.DryRun)
		if err != nil {
			showErr(win, err)
			return
		}
		showInfo(win, title, fmt.Sprintf("sequence=%d dry_run=%v dry_run_path=%s", resp.Sequence, resp.DryRun, resp.DryRunPath))
	})

	return container.NewVBox(widget.NewLabelWithStyle(title, fyne.TextAlignLeading, fyne.TextStyle{Bold: true}), form, btn)
}

func newDeassignForm(state *AppState, win fyne.Window) fyne.CanvasObject {
	const title = "Deassign"

	sequenceEntry := widget.NewEntry()
	sequenceEntry.SetPlaceHolder("sequence returned by an assign call")

	form := widget.NewForm(
		widget.NewFormItem("Sequence", sequenceEntry),
	)

	btn := widget.NewButton(title, func() {
		seq, err := strconv.ParseInt(sequenceEntry.Text, 10, 64)
		if err != nil {
			showErr(win, fmt.Errorf("sequence: %w", err))
			return
		}
		resp, err := state.Client.Deassign(seq, state.DryRun)
		if err != nil {
			showErr(win, err)
			return
		}
		showInfo(win, title, fmt.Sprintf("status=%s cascaded=%v dry_run=%v dry_run_path=%s", resp.Status, resp.Cascaded, resp.DryRun, resp.DryRunPath))
	})

	return container.NewVBox(widget.NewLabelWithStyle(title, fyne.TextAlignLeading, fyne.TextStyle{Bold: true}), form, btn)
}
