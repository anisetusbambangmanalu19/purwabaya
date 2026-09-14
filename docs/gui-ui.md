# cmd/purwabaya-gui/internal/ui

```text
package ui // import "equnix.asia/purwabaya/cmd/purwabaya-gui/internal/ui"

Package ui builds the Fyne screens for purwabaya-gui: one file per tab, all
sharing one *AppState. Every button callback runs its HTTP call synchronously
on Fyne's UI goroutine — deliberately simple (no background goroutines, no
cross-goroutine widget updates to synchronize) since this is a low-traffic admin
tool and every call purwabaya's API makes completes in well under a second;
a fancier async version isn't worth the complexity here.

CONSTANTS

const DefaultBaseURL = "http://127.0.0.1:8080/api/v1"
    DefaultBaseURL is what the Connection tab pre-fills — a local serve
    instance's default --addr (see cmd/purwabaya's cmdServe) under the API's own
    /api/v1 prefix (see openapi.yaml's servers block).


FUNCTIONS

func NewAssignTab(state *AppState, win fyne.Window) fyne.CanvasObject
    NewAssignTab builds the "Assign / Deassign" tab: one sub-form per assign
    endpoint (host-block, host-passthru, port) plus a deassign form, stacked
    vertically — these are low-frequency admin actions, not worth splitting into
    further nested tabs.

func NewAssignedTab(state *AppState, win fyne.Window) fyne.CanvasObject
    NewAssignedTab builds the "Assigned IPs" tab: a refresh button and a table
    of every managed public IP's assignments (GET /assigned).

func NewConnectionTab(state *AppState, win fyne.Window) fyne.CanvasObject
    NewConnectionTab builds the "Connection" tab: base URL, the global dry-run
    flag (see AppState.DryRun's doc comment for why it's read live rather
    than copied into each form), and the two ways to bootstrap X-Session-Id
    (see internal/sessionauth on the server side and internal/session here) —
    state.Client.BaseURL/SessionHeader are mutated in place so every other tab's
    already-built widgets pick up the change on their next click.

func NewFirewallTab(state *AppState, win fyne.Window) fyne.CanvasObject
    NewFirewallTab builds the "Firewall (ACL)" tab: a whitelist/blacklist form
    (POST /firewall/whitelist or /firewall/blacklist, picked by a dropdown) and
    a list-by-public-IP table (GET /firewall).

func NewRateLimitLoggingTab(state *AppState, win fyne.Window) fyne.CanvasObject
    NewRateLimitLoggingTab builds the "Rate Limit & Logging" tab: two
    independent small forms over POST /rate-limit and POST /logging.


TYPES

type AppState struct {
	Client *client.Client
	DryRun bool
}
    AppState is the one piece of shared, mutable state every tab reads:
    the API client (its BaseURL/SessionHeader fields are updated in place by the
    Connection tab, see connection.go) and the single global dry-run flag every
    mutating form's submit button reads live (not a value copied into a per-form
    widget at construction time — every tab is built once, upfront, in main.go,
    before the user can have touched this checkbox, so a copy taken then would
    never reflect a later toggle). Fyne callbacks all run on the single UI
    goroutine, so this needs no locking.

func NewAppState() *AppState
    NewAppState builds an AppState pointed at DefaultBaseURL with no session
    yet — the user must use the Connection tab before anything else will succeed
    (every other endpoint requires X-Session-Id unless the server has session
    auth disabled).

```
