package storage

import (
	"bytes"
	"context"
	"html/template"
	"slices"

	"warigari/internal/domain"
)

type TransferComparison struct {
	Workspace      string               `json:"workspaceId"`
	Package        string               `json:"package"`
	Total          int                  `json:"total"`
	Placed         int                  `json:"placed"`
	Matched        int                  `json:"matchedCommits"`
	Dirty          int                  `json:"dirtyTargets"`
	RuntimeMatches int                  `json:"runtimeMatches"`
	RuntimeCount   int                  `json:"runtimeCount"`
	Available      int                  `json:"availableCredentials"`
	Required       int                  `json:"requiredCredentials"`
	Rows           []TransferDifference `json:"rows"`
}
type TransferDifference struct {
	ID          string             `json:"repositoryId"`
	Path        string             `json:"path"`
	Action      string             `json:"placement"`
	Source      string             `json:"sourceCommit"`
	Target      string             `json:"targetCommit"`
	Original    OfflineEnvironment `json:"source"`
	Current     OfflineEnvironment `json:"target"`
	Credentials map[string]string  `json:"credentials"`
	Issues      []string           `json:"issues"`
	Next        string             `json:"next,omitempty"`
}

func (s *Store) CompareOffline(ctx context.Context, p OfflinePackage, tools EnvironmentTools, mismatches bool, html string) (TransferComparison, error) {
	c := TransferComparison{Workspace: p.WorkspaceID, Package: p.Review, Rows: []TransferDifference{}}
	rows, err := s.ReviewPinnedRestore(ctx, p.WorkspaceID, p.Pins)
	if err != nil {
		return c, err
	}
	var ids, names []string
	for _, row := range rows {
		if row.Action != "missing-entry" && row.Action != "identity-conflict" {
			ids = append(ids, row.RepositoryID)
		}
		for _, name := range p.Environments[pinID(row.RestorePin)].Names {
			if !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}
	var report EnvironmentReport
	if len(ids) > 0 {
		report, err = s.Environment(ctx, p.WorkspaceID, EnvironmentOptions{IDs: ids, Names: names}, tools)
		if err != nil {
			return c, err
		}
	} else if len(names) > 0 {
		// Credential availability belongs to the device even when no placement matches.
		for _, name := range names {
			if !vaultEntryNamePattern.MatchString(name) {
				return c, domain.Fail("INVALID_ARGUMENT", "Use the exact credential entry name, never its value.")
			}
		}
		view, _, err := s.loadRestoreReview(ctx, p.WorkspaceID, "")
		if err != nil {
			return c, err
		}
		report.Readiness.Credentials = s.credentialReadiness(ctx, view.Snapshot.Local.Sync, names)
	}
	env := offlineEnvironment(report)
	credentials := map[string]string{}
	for _, item := range report.Readiness.Credentials {
		credentials[item.Name] = item.State
	}
	for _, name := range names {
		c.Required++
		if credentials[name] == "available" {
			c.Available++
		}
	}
	for _, row := range rows {
		id := pinID(row.RestorePin)
		d := TransferDifference{ID: id, Action: row.Action, Path: row.Path, Source: row.Revision, Target: row.targetHead, Original: p.Environments[id].normalizedRuntimes(), Current: env[id], Issues: []string{}, Credentials: map[string]string{}}
		c.Total++
		if (row.Action == "reuse" || row.Action == "revision-conflict") && row.ActualPath == row.Path && env[id].Dirty != nil {
			c.Placed++
		} else {
			d.Issues = append(d.Issues, "placement: "+row.Action)
		}
		if d.Target == "" {
			d.Target = "unknown"
		}
		if d.Target == d.Source {
			c.Matched++
		} else {
			d.Issues = append(d.Issues, "commit: "+d.Target)
		}
		if d.Current.Dirty != nil && *d.Current.Dirty {
			c.Dirty++
			d.Issues = append(d.Issues, "local changes preserved")
		}
		if d.Original.Dirty != nil && *d.Original.Dirty {
			d.Issues = append(d.Issues, "source changes excluded")
		}
		for name, v := range d.Original.Tools {
			current := d.Current.Tools[name]
			c.RuntimeCount++
			if v != "" && current == v {
				c.RuntimeMatches++
				continue
			}
			if current == "" {
				current = "unknown"
			}
			if v == "" {
				v = "unknown"
			}
			d.Issues = append(d.Issues, "runtime "+name+": "+v+" -> "+current)
		}
		for _, name := range d.Original.Names {
			state := credentials[name]
			if state == "" {
				state = "unknown"
			}
			d.Credentials[name] = state
			if state != "available" {
				d.Issues = append(d.Issues, "credential "+name+": "+state)
			}
		}
		if len(d.Issues) > 0 {
			slices.Sort(d.Issues)
			if _, reviewed := env[id]; reviewed {
				d.Next = "wrgr environment verify --workspace " + p.WorkspaceID + " --repo " + id + " --json"
			}
		} else if mismatches {
			continue
		}
		c.Rows = append(c.Rows, d)
	}
	if html != "" {
		var buf bytes.Buffer
		if err = transferHTML.Execute(&buf, c); err != nil {
			return c, err
		}
		err = offlineOutput(ctx, html, &buf)
	}
	return c, err
}

var transferHTML = template.Must(template.New("comparison").Parse(`<!doctype html><html lang="en"><meta charset="utf-8"><title>Offline transfer</title>
<style>body{font:16px system-ui;margin:4%;color:#172333}td,th{text-align:left;vertical-align:top;padding:12px;border-bottom:1px solid #ddd}code{overflow-wrap:anywhere}table{width:100%;table-layout:fixed}</style>
<h1>Offline transfer</h1><p>{{.Workspace}} · {{.Package}}</p>
<p>Placed {{.Placed}}/{{.Total}} · Matching commits {{.Matched}}/{{.Total}} · Matching runtimes {{.RuntimeMatches}}/{{.RuntimeCount}} · Credentials available {{.Available}}/{{.Required}} · Dirty targets {{.Dirty}}</p>
<table><thead><tr><th>Project</th><th>Source → target</th><th>Review</th></tr></thead><tbody>
{{range .Rows}}<tr><td>{{.Path}}<br>{{.Action}}</td><td><code>{{.Source}} → {{.Target}}</code>{{$row := .}}{{range $key,$value := .Original.Tools}}<br>{{$key}} {{or $value "unknown"}} → {{or (index $row.Current.Tools $key) "unknown"}}{{end}}</td><td>{{range .Issues}}{{.}}<br>{{else}}Matched{{end}}<code>{{.Next}}</code></td></tr>{{end}}
</tbody></table></html>`))
