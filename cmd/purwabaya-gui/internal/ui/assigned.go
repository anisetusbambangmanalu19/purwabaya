package ui

import (
	"fmt"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"equnix.asia/purwabaya/cmd/purwabaya-gui/internal/client"
)

// assignedRow flattens one AssignedIPSummary.Assignments entry (plus its
// parent IP's mode/settings) into a single table row — simpler than a
// nested/expandable tree widget for what's meant to be a quick glance,
// not a drill-down UI.
type assignedRow struct {
	publicIP     string
	mode         string
	assignType   string
	publicPort   int
	localIP      string
	localPort    int
	proto        string
	userID       int32
	rateLimitPPS int
	rateBurst    int
	loggingOn    bool
}

var assignedColumns = []string{"Public IP", "Mode", "Type", "Public Port", "Local IP", "Local Port", "Proto", "User ID", "Rate PPS", "Rate Burst", "Logging"}

func flattenAssigned(summaries []client.AssignedIPSummary) []assignedRow {
	var rows []assignedRow
	for _, s := range summaries {
		if len(s.Assignments) == 0 {
			rows = append(rows, assignedRow{
				publicIP: s.PublicIP, mode: s.Mode,
				rateLimitPPS: s.Settings.RateLimitPPS, rateBurst: s.Settings.RateBurst, loggingOn: s.Settings.LoggingOn,
			})
			continue
		}
		for _, a := range s.Assignments {
			rows = append(rows, assignedRow{
				publicIP: s.PublicIP, mode: s.Mode,
				assignType: a.Type, publicPort: a.PublicPort, localIP: a.LocalIP, localPort: a.LocalPort, proto: a.Proto, userID: a.UserID,
				rateLimitPPS: s.Settings.RateLimitPPS, rateBurst: s.Settings.RateBurst, loggingOn: s.Settings.LoggingOn,
			})
		}
	}
	return rows
}

// NewAssignedTab builds the "Assigned IPs" tab: a refresh button and a
// table of every managed public IP's assignments (GET /assigned).
func NewAssignedTab(state *AppState, win fyne.Window) fyne.CanvasObject {
	rows := []assignedRow{}
	count := widget.NewLabel("No managed IPs loaded")

	table := widget.NewTable(
		func() (int, int) { return len(rows) + 1, len(assignedColumns) },
		func() fyne.CanvasObject { return widget.NewLabel("") },
		func(id widget.TableCellID, obj fyne.CanvasObject) {
			label := obj.(*widget.Label)
			if id.Row == 0 {
				label.TextStyle = fyne.TextStyle{Bold: true}
				label.SetText(assignedColumns[id.Col])
				return
			}
			label.TextStyle = fyne.TextStyle{}
			r := rows[id.Row-1]
			switch id.Col {
			case 0:
				label.SetText(r.publicIP)
			case 1:
				label.SetText(r.mode)
			case 2:
				label.SetText(r.assignType)
			case 3:
				label.SetText(fmt.Sprintf("%d", r.publicPort))
			case 4:
				label.SetText(r.localIP)
			case 5:
				label.SetText(fmt.Sprintf("%d", r.localPort))
			case 6:
				label.SetText(r.proto)
			case 7:
				label.SetText(fmt.Sprintf("%d", r.userID))
			case 8:
				label.SetText(fmt.Sprintf("%d", r.rateLimitPPS))
			case 9:
				label.SetText(fmt.Sprintf("%d", r.rateBurst))
			case 10:
				label.SetText(fmt.Sprintf("%v", r.loggingOn))
			}
		},
	)
	columnWidths := []float32{130, 95, 105, 105, 120, 105, 70, 75, 85, 85, 80}
	for i, width := range columnWidths {
		table.SetColumnWidth(i, width)
	}

	refresh := widget.NewButton("Refresh", func() {
		summaries, err := state.Client.ListAssigned()
		if err != nil {
			showErr(win, err)
			return
		}
		rows = flattenAssigned(summaries)
		count.SetText(fmt.Sprintf("%d managed IP(s), %d assignment row(s)", len(summaries), len(rows)))
		table.Refresh()
	})

	summary := container.NewBorder(nil, nil, nil, refresh, count)
	header := widget.NewCard("Assigned IPs", "Live NAT and firewall assignments", summary)
	top := container.NewPadded(header)
	return container.NewBorder(top, nil, nil, nil, table)
}
