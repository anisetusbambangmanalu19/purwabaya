package ui

import (
	"fmt"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"equnix.asia/purwabaya/cmd/purwabaya-gui/internal/session"
)

// NewConnectionTab builds the "Connection" tab: base URL, the global
// dry-run flag (see AppState.DryRun's doc comment for why it's read
// live rather than copied into each form), and the two ways to
// bootstrap X-Session-Id (see internal/sessionauth on the server side
// and internal/session here) — state.Client.BaseURL/SessionHeader are
// mutated in place so every other tab's already-built widgets pick up
// the change on their next click.
func NewConnectionTab(state *AppState, win fyne.Window) fyne.CanvasObject {
	status := widget.NewLabel("not connected")

	baseURLEntry := widget.NewEntry()
	baseURLEntry.SetText(state.Client.BaseURL)
	baseURLEntry.OnChanged = func(s string) { state.Client.BaseURL = s }

	dryRunCheck := widget.NewCheck("Dry-run (preview only — every action on every tab is checked against this)", func(b bool) {
		state.DryRun = b
	})

	// Mode 1: session auth disabled on the server — a bare POST /session
	// returns a convenience opaque id.
	disabledBtn := widget.NewButton("Get session (auth disabled)", func() {
		id, err := state.Client.NewSessionDisabled()
		if err != nil {
			showErr(win, err)
			return
		}
		state.Client.SessionHeader = id
		status.SetText("connected: session_id=" + id)
	})

	// Mode 2: session auth enabled (purwabaya's actual default) — the
	// caller supplies the server's RSA public key (obtained out of band,
	// e.g. `purwabaya session-pubkey` — there is deliberately no HTTP
	// endpoint for it) and a self-chosen session id.
	pubkeyEntry := widget.NewMultiLineEntry()
	pubkeyEntry.SetPlaceHolder("-----BEGIN PUBLIC KEY-----\n...\n-----END PUBLIC KEY-----")
	pubkeyEntry.Wrapping = fyne.TextWrapOff
	pubkeyEntry.SetMinRowsVisible(6)

	sessionIDEntry := widget.NewEntry()
	sessionIDEntry.SetPlaceHolder("a session id of your choosing, e.g. a UUID")

	encryptedBtn := widget.NewButton("Create session (auth enabled)", func() {
		if pubkeyEntry.Text == "" || sessionIDEntry.Text == "" {
			showErr(win, fmt.Errorf("public key and session id are both required"))
			return
		}
		encrypted, err := session.EncryptSessionPayload(pubkeyEntry.Text, sessionIDEntry.Text)
		if err != nil {
			showErr(win, err)
			return
		}
		nodeID, err := state.Client.NewSessionEncrypted(encrypted)
		if err != nil {
			showErr(win, err)
			return
		}
		// The same base64 ciphertext just sent is what gets reused as
		// X-Session-Id from here on — see internal/sessionauth's doc
		// comment (the server re-decrypts it fresh every request rather
		// than trusting a plaintext id).
		state.Client.SessionHeader = encrypted
		status.SetText(fmt.Sprintf("connected: encrypted session, node_id=%d", nodeID))
	})

	form := container.NewVBox(
		widget.NewLabelWithStyle("Server", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		widget.NewForm(widget.NewFormItem("Base URL", baseURLEntry)),
		dryRunCheck,
		widget.NewSeparator(),
		widget.NewLabelWithStyle("Session — auth disabled", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		disabledBtn,
		widget.NewSeparator(),
		widget.NewLabelWithStyle("Session — auth enabled", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		widget.NewForm(
			widget.NewFormItem("Server public key (PEM)", pubkeyEntry),
			widget.NewFormItem("Session id", sessionIDEntry),
		),
		encryptedBtn,
		widget.NewSeparator(),
		status,
	)

	return container.NewVScroll(container.NewPadded(form))
}
