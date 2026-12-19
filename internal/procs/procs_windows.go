//go:build windows

package procs

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

func snapshotOS() *Table {
	t := &Table{OpenIncomplete: true}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if out, err := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command",
		"Get-CimInstance Win32_Process | Select-Object ProcessId,Name,CommandLine | ConvertTo-Json -Compress").Output(); err == nil && len(out) > 0 {
		var rows []struct {
			ProcessID   int    `json:"ProcessId"`
			Name        string `json:"Name"`
			CommandLine string `json:"CommandLine"`
		}
		if json.Unmarshal(out, &rows) == nil {
			for _, row := range rows {
				if row.ProcessID <= 0 || row.Name == "" {
					continue
				}
				t.Procs = append(t.Procs, Proc{
					PID:     row.ProcessID,
					Command: row.Name,
					Args:    row.CommandLine,
				})
			}
			if len(t.Procs) > 0 {
				t.OpenIncomplete = false
				return t
			}
		}
	}

	out, err := exec.CommandContext(ctx, "tasklist", "/FO", "CSV", "/NH").Output()
	if err != nil {
		return t
	}
	r := csv.NewReader(strings.NewReader(string(out)))
	recs, _ := r.ReadAll()
	for _, rec := range recs {
		if len(rec) < 2 {
			continue
		}
		pid, err := strconv.Atoi(strings.TrimSpace(rec[1]))
		if err != nil {
			continue
		}
		t.Procs = append(t.Procs, Proc{PID: pid, Command: strings.TrimSpace(rec[0])})
	}
	return t
}
