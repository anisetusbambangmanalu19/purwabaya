package ui

import (
	"fmt"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"equnix.asia/purwabaya/cmd/purwabaya-gui/internal/client"
)

// NewFirewallTab builds the "Firewall (ACL)" tab: a whitelist/blacklist
// form (POST /firewall/whitelist or /firewall/blacklist, picked by a
// dropdown) and a list-by-public-IP table (GET /firewall).
func NewFirewallTab(state *AppState, win fyne.Window) fyne.CanvasObject {
	form := newACLForm(state, win)
	list := newFirewallList(state, win)
	return container.NewBorder(container.NewPadded(form), nil, nil, nil, list)
}

func newACLForm(state *AppState, win fyne.Window) fyne.CanvasObject {
	publicIPEntry := widget.NewEntry()
	publicIPEntry.SetPlaceHolder("203.0.113.10")
	sourceIPEntry := widget.NewEntry()
	sourceIPEntry.SetPlaceHolder("optional, empty = any source")
	portEntry := widget.NewEntry()
	portEntry.SetPlaceHolder("optional, 0/empty = all ports")
	forceCheck := widget.NewCheck("force (override redundancy check)", nil)

	actionSelect := widget.NewSelect([]string{"whitelist", "blacklist"}, nil)
	actionSelect.SetSelected("whitelist")

	form := widget.NewForm(
		widget.NewFormItem("Action", actionSelect),
		widget.NewFormItem("Public IP", publicIPEntry),
		widget.NewFormItem("Source IP", sourceIPEntry),
		widget.NewFormItem("Port", portEntry),
		widget.NewFormItem("", forceCheck),
	)

	btn := widget.NewButton("Add ACL entry", func() {
		port, err := parsePort(portEntry.Text)
		if err != nil {
			showErr(win, err)
			return
		}
		var resp client.IDResponse
		if actionSelect.Selected == "whitelist" {
			resp, err = state.Client.Whitelist(publicIPEntry.Text, sourceIPEntry.Text, port, state.DryRun, forceCheck.Checked)
		} else {
			resp, err = state.Client.Blacklist(publicIPEntry.Text, sourceIPEntry.Text, port, state.DryRun, forceCheck.Checked)
		}
		if err != nil {
			showErr(win, err)
			return
		}
		showInfo(win, "Add ACL entry", fmt.Sprintf("id=%d dry_run=%v dry_run_path=%s", resp.ID, resp.DryRun, resp.DryRunPath))
	})

	return container.NewVBox(widget.NewLabelWithStyle("Add whitelist/blacklist entry", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}), form, btn)
}

// aclColumns are the ACLEntry fields shown, in order, by the list table.
var aclColumns = []string{"ID", "Public IP", "Source IP", "Port", "Action", "Auto", "Created At"}

func newFirewallList(state *AppState, win fyne.Window) fyne.CanvasObject {
	entries := []client.ACLEntry{}

	table := widget.NewTable(
		func() (int, int) { return len(entries) + 1, len(aclColumns) },
		func() fyne.CanvasObject { return widget.NewLabel("") },
		func(id widget.TableCellID, obj fyne.CanvasObject) {
			label := obj.(*widget.Label)
			if id.Row == 0 {
				label.TextStyle = fyne.TextStyle{Bold: true}
				label.SetText(aclColumns[id.Col])
				return
			}
			label.TextStyle = fyne.TextStyle{}
			e := entries[id.Row-1]
			switch id.Col {
			case 0:
				label.SetText(fmt.Sprintf("%d", e.ID))
			case 1:
				label.SetText(e.PublicIP)
			case 2:
				label.SetText(e.SourceIP)
			case 3:
				label.SetText(fmt.Sprintf("%d", e.Port))
			case 4:
				label.SetText(e.Action)
			case 5:
				label.SetText(fmt.Sprintf("%v", e.AutoCreated))
			case 6:
				label.SetText(e.CreatedAt)
			}
		},
	)
	for i := range aclColumns {
		table.SetColumnWidth(i, 110)
	}

	queryIPEntry := widget.NewEntry()
	queryIPEntry.SetPlaceHolder("public IP to list ACL entries for")

	refresh := widget.NewButton("Refresh", func() {
		if queryIPEntry.Text == "" {
			showErr(win, fmt.Errorf("public IP is required to list firewall entries"))
			return
		}
		result, err := state.Client.ListFirewall(queryIPEntry.Text)
		if err != nil {
			showErr(win, err)
			return
		}
		entries = result
		table.Refresh()
	})

	top := container.NewBorder(nil, nil, widget.NewLabel("Public IP"), refresh, queryIPEntry)
	return container.NewBorder(container.NewVBox(widget.NewSeparator(), widget.NewLabelWithStyle("Firewall entries", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}), top), nil, nil, nil, table)
}
