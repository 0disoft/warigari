package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"warigari/internal/adapters/storage"
)

var scopeAdvice = map[string]string{
	"operation":  "Finish the Git operation and check again.",
	"layout":     "Special Git layout. Inspect manually.",
	"missing":    "Compare checkout locations before reconnecting.",
	"unverified": "Check the folder, access and repository identity manually.",
}

func formatHumanOutput(w io.Writer, command string, data any) (bool, error) {
	raw, err := json.Marshal(data)
	if err != nil {
		return false, nil
	}
	switch command {
	case "profile.restore-overview":
		var overview storage.RestoreOverview
		if json.Unmarshal(raw, &overview) != nil {
			return false, nil
		}
		return true, formatProfileOverview(w, overview)
	case "sync.recovery":
		var status struct {
			OperationID  string `json:"operationId"`
			CommitIntent string `json:"commitIntent"`
			Error        *struct{ Code, Message string }
			Recovery     struct {
				Phase           string
				NextAction      string
				InspectionError *struct{ Code, Message string }
			}
		}
		if json.Unmarshal(raw, &status) != nil {
			return false, nil
		}
		if _, err = fmt.Fprintf(w, "Catalog transfer %s · %s\nNext action: %s\n", status.OperationID, status.Recovery.Phase, status.Recovery.NextAction); err != nil {
			return true, err
		}
		if status.CommitIntent != "" {
			if _, err = fmt.Fprintf(w, "Commit intent: %s\n", status.CommitIntent); err != nil {
				return true, err
			}
		}
		for _, detail := range []*struct{ Code, Message string }{status.Error, status.Recovery.InspectionError} {
			if detail != nil {
				if _, err = fmt.Fprintf(w, "[%s] %s\n", detail.Code, detail.Message); err != nil {
					return true, err
				}
			}
		}
		return true, nil
	case "version":
		var v struct {
			Version  string `json:"version"`
			Platform string `json:"platform"`
			Arch     string `json:"architecture"`
			API      int    `json:"apiVersion"`
		}
		if json.Unmarshal(raw, &v) != nil || v.Version == "" {
			return false, nil
		}
		_, err = fmt.Fprintf(w, "warigari %s (%s/%s, API v%d)\n", v.Version, v.Platform, v.Arch, v.API)
		return true, err

	case "doctor":
		var d struct {
			Version     string            `json:"version"`
			Platform    string            `json:"platform"`
			Arch        string            `json:"architecture"`
			Ready       bool              `json:"ready"`
			Directories map[string]string `json:"directories"`
			Checks      []struct {
				Name    string `json:"name"`
				Status  string `json:"status"`
				Path    string `json:"path"`
				Message string `json:"message"`
			} `json:"checks"`
		}
		if json.Unmarshal(raw, &d) != nil || d.Version == "" {
			return false, nil
		}
		state := "ready"
		if !d.Ready {
			state = "attention needed"
		}
		if _, err = fmt.Fprintf(w, "Warigari %s (%s/%s) — %s\n\nTools & checks:\n", d.Version, d.Platform, d.Arch, state); err != nil {
			return true, err
		}
		tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
		for _, c := range d.Checks {
			detail := c.Path
			if detail == "" {
				detail = c.Message
			}
			_, _ = fmt.Fprintf(tw, "  [%s]\t%s\t%s\n", c.Status, c.Name, detail)
		}
		if err = tw.Flush(); err != nil {
			return true, err
		}
		if len(d.Directories) > 0 {
			if _, err = fmt.Fprintln(w, "\nDirectories:"); err != nil {
				return true, err
			}
			for _, name := range []string{"config", "data", "cache"} {
				if p, ok := d.Directories[name]; ok {
					if _, err = fmt.Fprintf(w, "  %-7s %s\n", name+":", p); err != nil {
						return true, err
					}
				}
			}
		}
		return true, nil

	case "setup.progress", "setup.plan", "setup.resume", "setup.verify", "setup.cancel":
		var r struct {
			Batches []struct {
				State, ProfileID      string
				Done, Failed, Waiting int
			}
			SetupID, Stage, Approval, Review string
			Ready                            bool
			Manual, Pending                  []string
			Items                            []struct{ Action, Path, Remote, Commit string }
			Tools                            []struct{ Tool, Version, State string }
		}
		if json.Unmarshal(raw, &r) != nil {
			return false, nil
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%s · %s · ready: %t\nPending: %s\nManual: %s\n", r.SetupID, r.Stage, r.Ready, strings.Join(r.Pending, ", "), strings.Join(r.Manual, ", "))
		for i, batch := range r.Batches {
			fmt.Fprintf(&b, "Batch %d %s %s · %d complete · %d failed · %d waiting\n", i+1, batch.ProfileID, batch.State, batch.Done, batch.Failed, batch.Waiting)
		}
		for _, row := range r.Items {
			fmt.Fprintf(&b, "%s %q %q %s\n", row.Action, row.Path, row.Remote, row.Commit)
		}
		for _, tool := range r.Tools {
			fmt.Fprintf(&b, "%s %s %s\n", tool.State, tool.Tool, tool.Version)
		}
		if r.Review != "" {
			fmt.Fprintf(&b, "Approval (%s): %s\n", r.Approval, r.Review)
		}
		_, err = io.WriteString(w, b.String())
		return true, err
	case "workspace.update":
		var r struct {
			storage.WorkspaceUpdate
			RunningVersion, LatestVersion, AppState string
		}
		if json.Unmarshal(raw, &r) != nil {
			return false, nil
		}
		fmt.Fprintf(w, "Warigari %s (%s %s) | Catalog %s | %s %s\n", r.RunningVersion, r.AppState, r.LatestVersion, r.Catalog, r.State, r.ID)
		if r.RetryOf != "" {
			fmt.Fprintf(w, "Retry of %s\n", r.RetryOf)
		}
		if r.Concurrency > 0 {
			fmt.Fprintf(w, "Parallel repositories: %d\n", r.Concurrency)
		}
		if r.AppState == "available" {
			fmt.Fprintln(w, "Review with wrgr upgrade --check.")
		}
		if r.Catalog == "review" {
			fmt.Fprintln(w, "Review catalog changes with wrgr sync download --plan before fetching.")
		}
		failed := 0
		for _, row := range r.Projects {
			if row.State == "failed" {
				failed++
			}
			branch := ""
			if row.Branch != nil {
				branch = *row.Branch
			}
			fmt.Fprintf(w, "%s [%s] %s %s %s\n", row.Path, branch, row.State, row.Reason, row.Target)
		}
		if failed > 0 && r.State == "complete" {
			fmt.Fprintf(w, "%d failed. Review a fresh plan with wrgr workspace update -w %s --retry-failed %s\n", failed, r.Workspace, r.ID)
		}
		if r.State == "planned" {
			fmt.Fprintf(w, "wrgr workspace update -w %s --apply %s --yes\n", r.Workspace, r.ID)
		}
		return true, nil
	case "workspace.update-scope":
		var report storage.UpdateScope
		if json.Unmarshal(raw, &report) != nil {
			return false, nil
		}
		fmt.Fprintf(w, "Registered: %d · Linked: %d · Not linked: %d · Excluded: %d · Review: %d\n", report.Total, report.Linked, report.Unlinked, report.Excluded, report.Review)
		for _, p := range report.Projects {
			if p.State == "review" {
				fmt.Fprintf(w, "%s  %s  %s\n", p.Path, p.Reason, scopeAdvice[p.Reason])
			}
		}
		return true, nil
	case "workspace.health":
		var report struct {
			Catalog, CheckedAt string
			Total, Linked      int
			Counts             map[string]int
			Projects           []struct{ Path, State, Next string }
			Locations          *storage.LocationReport
		}
		if json.Unmarshal(raw, &report) != nil {
			return false, nil
		}
		when := report.CheckedAt
		if when == "" {
			when = "recorded only"
		}
		if _, err = fmt.Fprintf(w, "Catalog %s · %s · %d/%d linked\nReady %d · Restore %d · Environment %d · Review %d · Unchecked %d\n", report.Catalog, when, report.Linked, report.Total, report.Counts["ready"], report.Counts["restore"], report.Counts["environment"], report.Counts["review"], report.Counts["unchecked"]); err != nil {
			return true, err
		}
		if l := report.Locations; l != nil {
			var buf strings.Builder
			fmt.Fprintf(&buf, "Location scan complete: %t (local tracking refs only)\n", l.Complete)
			for _, row := range l.Projects {
				fmt.Fprintf(&buf, "%s · %s · %s · recorded %s\n", row.Path, row.State, row.Remote, row.Actual)
				for _, path := range row.Paths {
					c := l.Checkouts[path]
					if c == nil {
						continue
					}
					fmt.Fprintf(&buf, "  %s  %s", path, c.Head)
					if c.Branch != nil {
						fmt.Fprintf(&buf, "  %s", *c.Branch)
					}
					if c.Upstream != nil {
						fmt.Fprintf(&buf, " -> %s", *c.Upstream)
					}
					if c.Incoming != nil && c.Outgoing != nil {
						fmt.Fprintf(&buf, "  behind %d ahead %d", *c.Incoming, *c.Outgoing)
					}
					if c.Dirty != nil && *c.Dirty {
						buf.WriteString("  modified")
					}
					fmt.Fprintln(&buf, " ", c.Problem, c.Blocked)
				}
				for _, path := range row.Reconnect {
					fmt.Fprintln(&buf, "  Review binding:", path)
				}
			}
			for _, t := range l.Linked {
				fmt.Fprintln(&buf, "Linked worktree (read only):", t.Path, t.Main, t.Branch, t.Head)
			}
			_, err = io.WriteString(w, buf.String())
			return true, err
		}
		for _, p := range report.Projects {
			if _, err = fmt.Fprintf(w, "%s\t%s\t%s\n", p.Path, p.State, p.Next); err != nil {
				return true, err
			}
		}
		return true, nil

	case "workspace.list":
		var l struct {
			ActiveWorkspaceID *string `json:"activeWorkspaceId"`
			Workspaces        []struct {
				ID              string `json:"id"`
				Name            string `json:"name"`
				Root            string `json:"root"`
				CategoryCount   int    `json:"categoryCount"`
				RepositoryCount int    `json:"repositoryCount"`
			} `json:"workspaces"`
		}
		if json.Unmarshal(raw, &l) != nil {
			return false, nil
		}
		if len(l.Workspaces) == 0 {
			_, err = fmt.Fprintln(w, "No workspaces configured. Run `wrgr workspace create --root <folder> --yes` or `wrgr ui`.")
			return true, err
		}
		active := ""
		if l.ActiveWorkspaceID != nil {
			active = *l.ActiveWorkspaceID
		}
		tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
		_, _ = fmt.Fprintln(tw, "DEFAULT\tNAME\tREPOS\tROOT\tID")
		for _, ws := range l.Workspaces {
			mark := ""
			if ws.ID == active {
				mark = "*"
			}
			root := ws.Root
			if root == "" {
				root = "(unassigned)"
			}
			_, _ = fmt.Fprintf(tw, "%s\t%s\t%d\t%s\t%s\n", mark, ws.Name, ws.RepositoryCount, root, ws.ID)
		}
		return true, tw.Flush()

	case "repo.status":
		var s struct {
			Repositories []struct {
				RepositoryID string  `json:"repositoryId"`
				Branch       *string `json:"branch"`
				Incoming     *int    `json:"incoming"`
				Outgoing     *int    `json:"outgoing"`
				State        string  `json:"state"`
				Dirty        bool    `json:"dirty"`
			} `json:"repositories"`
			Totals struct {
				RepositoryCount int `json:"repositoryCount"`
				IncomingKnown   int `json:"incomingKnown"`
				OutgoingKnown   int `json:"outgoingKnown"`
				UnknownCount    int `json:"unknownCount"`
			} `json:"totals"`
		}
		if json.Unmarshal(raw, &s) != nil {
			return false, nil
		}
		if len(s.Repositories) == 0 {
			_, err = fmt.Fprintln(w, "No repositories registered in this workspace.")
			return true, err
		}
		tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
		_, _ = fmt.Fprintln(tw, "REPOSITORY\tBRANCH\tIN\tOUT\tDIRTY\tSTATE")
		for _, r := range s.Repositories {
			branch, in, out, dirty := "-", "-", "-", ""
			if r.Branch != nil {
				branch = *r.Branch
			}
			if r.Incoming != nil {
				in = fmt.Sprintf("%d", *r.Incoming)
			}
			if r.Outgoing != nil {
				out = fmt.Sprintf("%d", *r.Outgoing)
			}
			if r.Dirty {
				dirty = "dirty"
			}
			_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", r.RepositoryID, branch, in, out, dirty, r.State)
		}
		if err = tw.Flush(); err != nil {
			return true, err
		}
		_, err = fmt.Fprintf(w, "\nTotal: %d repositories · incoming %d · outgoing %d · unknown %d\n",
			s.Totals.RepositoryCount, s.Totals.IncomingKnown, s.Totals.OutgoingKnown, s.Totals.UnknownCount)
		return true, err

	case "sync.status":
		var s struct {
			Connected     bool `json:"connected"`
			Configuration *struct {
				Repository struct {
					Owner string `json:"owner"`
					Name  string `json:"name"`
				} `json:"repository"`
				Branch    string `json:"branch"`
				Transport string `json:"transport"`
			} `json:"configuration"`
			PendingPlacements      []any `json:"pendingPlacements"`
			UnconfiguredWorkspaces []any `json:"unconfiguredWorkspaces"`
			OrphanBindings         []any `json:"orphanBindings"`
		}
		if json.Unmarshal(raw, &s) != nil {
			return false, nil
		}
		if !s.Connected || s.Configuration == nil {
			_, err = fmt.Fprintln(w, "Catalog sync: not connected. Run `wrgr sync connect --repository owner/repo --plan` or open `wrgr ui`.")
			return true, err
		}
		_, err = fmt.Fprintf(w, "Catalog sync: %s/%s (branch %s, %s)\nPending placements: %d · Unconfigured workspaces: %d · Orphans: %d\n",
			s.Configuration.Repository.Owner, s.Configuration.Repository.Name, s.Configuration.Branch, s.Configuration.Transport,
			len(s.PendingPlacements), len(s.UnconfiguredWorkspaces), len(s.OrphanBindings))
		return true, err

	case "ui.status":
		var u struct {
			Running bool   `json:"running"`
			URL     string `json:"url"`
			PID     int    `json:"pid"`
			Version string `json:"version"`
		}
		if json.Unmarshal(raw, &u) != nil {
			return false, nil
		}
		if !u.Running {
			_, err = fmt.Fprintln(w, "Local UI server is not running. Start it with `wrgr ui`.")
			return true, err
		}
		_, err = fmt.Fprintf(w, "Local UI server is running at %s (PID %d, v%s)\n", u.URL, u.PID, u.Version)
		return true, err
	}
	return false, nil
}

func sanitizeFlagError(cmd *cobra.Command, err error) string {
	usageHint := "Run `" + cmd.CommandPath() + " --help`."
	if err == nil {
		return "Invalid command arguments. " + usageHint
	}
	text := err.Error()
	switch {
	case strings.HasPrefix(text, "required flag(s) "):
		return text + ". " + usageHint
	case strings.HasPrefix(text, "if any flags in the group ["):
		return text + ". " + usageHint
	case strings.HasPrefix(text, "unknown flag: "), strings.HasPrefix(text, "unknown shorthand flag: "):
		// Never echo the flag name/value in case it contains a secret token.
		return "An unrecognized flag was provided. " + usageHint
	default:
		return "Invalid command arguments. " + usageHint
	}
}

func formatProfileOverview(w io.Writer, overview storage.RestoreOverview) error {
	var out strings.Builder
	fmt.Fprintf(&out, "Profile %s · revision %s\n", overview.ProfileID, overview.ProfileRevision)
	if h := overview.Handoff; h != nil {
		fmt.Fprintf(&out, "Batch %s · matched %d · mismatched %d · unlinked %d · excluded %d · unverified %d\n", h.BatchID, h.Counts["matched"], h.Counts["mismatched"], h.Counts["unlinked"], h.Counts["excluded"], h.Counts["unverified"])
		if h.SetupID != "" {
			fmt.Fprintf(&out, "Setup %s · %s\n", h.SetupID, h.SetupState)
		}
	}
	if overview.SessionProblem != nil {
		fmt.Fprintf(&out, "Session metadata unavailable: %s\n", overview.SessionProblem.Message)
	}
	for _, row := range overview.Rows {
		state := row.State
		if row.HandoffState != "" {
			state = row.HandoffState
		}
		fmt.Fprintf(&out, "[%s] %s · %s · %s\n", state, row.WorkspaceID, row.Path, row.Key)
		fmt.Fprintf(&out, "  Saved: %s %s\n", row.Revision, row.SavedBranch)
		if row.CurrentHead != "" {
			branch, changes := "unknown", "unknown"
			if len(row.Checkouts) == 1 {
				c := row.Checkouts[0]
				if c.Branch != nil {
					branch = *c.Branch
				} else if c.Dirty != nil {
					branch = "detached"
				}
				if c.Dirty != nil {
					changes = "clean"
					if *c.Dirty {
						changes = "local changes"
					}
				}
			}
			fmt.Fprintf(&out, "  Local: %s %s · %s\n", row.CurrentHead, branch, changes)
		}
		if d := row.Comparison; d != nil {
			fmt.Fprintf(&out, "  Local vs saved: %s", d.Relation)
			if d.LocalOnly != nil && d.SavedOnly != nil {
				fmt.Fprintf(&out, " · local only %d · saved only %d", *d.LocalOnly, *d.SavedOnly)
			}
			out.WriteByte('\n')
		}
		if row.Problem != nil {
			fmt.Fprintf(&out, "  %s: %s\n", row.Problem.Code, row.Problem.Message)
		}
		fmt.Fprintf(&out, "  Next: %s\n", row.Next.Kind)
	}
	if overview.Handoff != nil {
		fmt.Fprintf(&out, "Read-only comparison. Review before restoring: wrgr session review %s\n", overview.ProfileID)
	} else if overview.Review != "" {
		fmt.Fprintf(&out, "Review: %s\n", overview.Review)
	}
	_, err := io.WriteString(w, out.String())
	return err
}
