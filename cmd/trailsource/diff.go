package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/RainerGewalt/trailsource/internal/inventory"
	"github.com/RainerGewalt/trailsource/internal/snapshotfile"
	"github.com/RainerGewalt/trailsource/internal/status"
)

// defaultFailOn is the snapshot-test semantics of E-05: every difference from
// the baseline fails, except descriptions and access levels that did not lose
// write access.
const defaultFailOn = "added,removed,changed,shape,write_lost"

var failKinds = []string{snapshotfile.KindAdded, snapshotfile.KindRemoved, snapshotfile.KindChanged, snapshotfile.KindShape, snapshotfile.KindWriteLost, snapshotfile.KindAccess}

// diffOutput is the --json document of diff.
type diffOutput struct {
	Comparable     bool                     `json:"comparable"`
	Problems       []snapshotfile.Problem   `json:"problems,omitempty"`
	OldFingerprint string                   `json:"old_fingerprint"`
	NewFingerprint string                   `json:"new_fingerprint"`
	ReasonCode     string                   `json:"reason_code,omitempty"`
	Diff           *inventory.Diff          `json:"diff,omitempty"`
	Namespaces     *snapshotfile.Namespaces `json:"namespaces,omitempty"`
	Counts         map[string]int           `json:"counts,omitempty"`
	FailOn         []string                 `json:"fail_on"`
	Failed         []string                 `json:"failed"`
	Undecided      []string                 `json:"undecided,omitempty"` // kinds in FailOn that Problems leave open
	Notes          []string                 `json:"notes,omitempty"`
}

func diffCmd(args []string) int {
	return runDiff(args, os.Stdout, os.Stderr)
}

func runDiff(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("diff", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "print the comparison as JSON")
	failOn := fs.String("fail-on", defaultFailOn, "kinds of change that make diff exit 1: any of "+strings.Join(failKinds, ",")+"; access includes write_lost")
	allowIncomplete := fs.Bool("allow-incomplete", false, "compare snapshots that are truncated or differ in depth, skipped lists or login, or lack access rights")
	fs.Usage = func() {
		fmt.Fprintln(stderr, `usage: trailsource diff [--json] [--fail-on kinds] [--allow-incomplete] <old.json> <new.json>

Compare two TrailSource snapshot files of a live server (written by
browse --snapshot-out; state files of run are read as well). Nodes are
matched by NodeId with the namespace URI, so a reordered or renumbered
server is no change.

Exit status: 0 no change of the kinds in --fail-on, 1 such a change,
2 usage error, unreadable file, files that cannot be compared, or no such
change found but undecided whether a user lost write access
(unlike verify, which exits 1 for an unreadable file).`)
		fs.PrintDefaults()
	}
	files, err := parseInterleaved(fs, args)
	if err != nil {
		return 2
	}
	if len(files) != 2 {
		fs.Usage()
		return 2
	}
	kinds, err := parseFailOn(*failOn)
	if err != nil {
		fmt.Fprintf(stderr, "diff: %v\n", err)
		return 2
	}
	var loaded [2]*snapshotfile.File
	for i, name := range files {
		f, err := snapshotfile.Read(name)
		if err != nil {
			fmt.Fprintf(stderr, "diff: %s: %v\n", safe(name), safe(err.Error()))
			if *asJSON {
				writeJSON(stdout, diffOutput{FailOn: kinds, Failed: []string{}, Problems: []snapshotfile.Problem{{Code: "unreadable", Detail: name + ": " + err.Error()}}})
			}
			return 2
		}
		loaded[i] = f
	}
	oldF, newF := loaded[0], loaded[1]
	out := diffOutput{OldFingerprint: oldF.Fingerprint, NewFingerprint: newF.Fingerprint, FailOn: kinds, Failed: []string{}}
	if problems := snapshotfile.Comparable(oldF, newF, *allowIncomplete); len(problems) > 0 {
		out.Problems = problems
		if *asJSON {
			writeJSON(stdout, out)
		}
		for _, p := range problems {
			fmt.Fprintf(stderr, "diff: not comparable (%s): %s\n", p.Code, safe(p.Detail))
		}
		return 2
	}
	out.Comparable = true
	out.Notes = notes(oldF, newF, *allowIncomplete)
	// What stays open about lost write access does not hide the comparison: a
	// change that is certain still counts, and only without one is it exit 2.
	var access snapshotfile.Access
	if slices.Contains(kinds, snapshotfile.KindWriteLost) {
		access = snapshotfile.WriteAccess(oldF, newF)
	}
	switch {
	case len(access.Problems) > 0 && *allowIncomplete:
		for _, p := range access.Problems {
			out.Notes = append(out.Notes, "compared despite: "+p.Detail)
		}
		access = snapshotfile.Access{}
	case len(access.Problems) > 0:
		out.Problems, out.Undecided = access.Problems, []string{snapshotfile.KindWriteLost}
	}
	if access.AssumesSameUser {
		out.Notes = append(out.Notes, "the files do not record the user name; that no user lost write access holds only if both logins were the same user")
	}
	res := snapshotfile.Compare(oldF, newF)
	if res.AccessUnread > 0 {
		out.Notes = append(out.Notes, fmt.Sprintf("the access rights of %d variable(s) could not be read by at least one of the browses; changes there are not listed", res.AccessUnread))
	}
	if res.WriteGained > 0 {
		out.Notes = append(out.Notes, fmt.Sprintf("%d variable(s) can now be written that could not be written before", res.WriteGained))
	}
	if res.ShapeOneSided > 0 && !oldF.FromState && !newF.FromState {
		out.Notes = append(out.Notes, fmt.Sprintf("the array form of %d node(s) was read in only one file; shape changes of those nodes are not compared", res.ShapeOneSided))
	}
	if res.DiagnosticsDiffer {
		out.Notes = append(out.Notes, "the server's own diagnostics (Server.ServerDiagnostics: connected sessions, subscriptions) differ; they change with every client and are not compared")
	}
	d := res.Diff
	if d.Added == nil {
		d.Added = []inventory.Item{}
	}
	if d.Removed == nil {
		d.Removed = []inventory.Item{}
	}
	if d.Changed == nil {
		d.Changed = []inventory.Change{}
	}
	out.Diff, out.Namespaces = &d, &res.Namespaces
	out.Counts = map[string]int{snapshotfile.KindAdded: len(d.Added), snapshotfile.KindRemoved: len(d.Removed)}
	changedNodes := map[string]bool{}
	for _, c := range d.Changed {
		out.Counts[snapshotfile.Kind(c)]++
		changedNodes[c.NodeID] = true
	}
	if !d.Empty() {
		out.ReasonCode = status.Inventory(false, len(d.Added), len(d.Removed), len(changedNodes))
	}
	for _, k := range kinds {
		n := out.Counts[k]
		if k == snapshotfile.KindWriteLost {
			n -= access.Unattributed
		}
		if n > 0 {
			out.Failed = append(out.Failed, k)
		}
	}
	if *asJSON {
		writeJSON(stdout, out)
	} else {
		printDiff(stdout, out, files)
	}
	switch {
	case len(out.Failed) > 0:
		return 1
	case len(out.Undecided) > 0:
		return 2
	}
	return 0
}

func parseFailOn(s string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	for _, part := range strings.Split(s, ",") {
		k := strings.TrimSpace(part)
		if k == "" || seen[k] {
			continue
		}
		valid := false
		for _, v := range failKinds {
			valid = valid || v == k
		}
		if !valid {
			return nil, fmt.Errorf("--fail-on: unknown kind %q (use %s; description never fails)", k, strings.Join(failKinds, ","))
		}
		seen[k] = true
		out = append(out, k)
	}
	if seen[snapshotfile.KindAccess] && !seen[snapshotfile.KindWriteLost] {
		out = append(out, snapshotfile.KindWriteLost)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("--fail-on names no kind; an empty list would never fail (use %s)", strings.Join(failKinds, ","))
	}
	sort.Strings(out)
	return out, nil
}

func notes(oldF, newF *snapshotfile.File, allowIncomplete bool) []string {
	var out []string
	oldSkipped, newSkipped := sorted(snapshotfile.InterfaceSkipped(oldF)), sorted(snapshotfile.InterfaceSkipped(newF))
	if len(oldSkipped) > 0 && strings.Join(oldSkipped, "\n") == strings.Join(newSkipped, "\n") {
		out = append(out, fmt.Sprintf("both browses skipped the same %d node(s) they could not see; changes there are not covered", len(oldSkipped)))
	}
	if a, b := oldF.Session, newF.Session; a != nil && b != nil && *a != *b {
		out = append(out, fmt.Sprintf("the sessions differ (old %s %s/%s, new %s %s/%s): a server may show a session only the nodes and rights meant for it, so a node can look added or removed without a change", a.Auth, a.SecurityPolicy, a.SecurityMode, b.Auth, b.SecurityPolicy, b.SecurityMode))
	}
	if allowIncomplete {
		for _, p := range snapshotfile.Comparable(oldF, newF, false) {
			out = append(out, "compared despite: "+p.Detail)
		}
	}
	for name, f := range map[string]*snapshotfile.File{"old": oldF, "new": newF} {
		if f.FromState {
			out = append(out, name+" is a state file of run: it has no array form (shape changes are not compared), lists no skipped nodes and records neither its max_depth nor whether its browse was truncated; a node only one of the browses reached looks added or removed")
		}
		if f.DepthLimited != nil && *f.DepthLimited {
			out = append(out, fmt.Sprintf("%s reached max_depth %d: nodes below that depth are not in it, and a node that moved there looks removed", name, f.BrowseLimits.MaxDepth))
		}
	}
	sort.Strings(out)
	return out
}

func writeJSON(w io.Writer, v any) {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func printDiff(w io.Writer, out diffOutput, files []string) {
	fmt.Fprintf(w, "old  %s  %s\n", safe(files[0]), safe(out.OldFingerprint))
	fmt.Fprintf(w, "new  %s  %s\n", safe(files[1]), safe(out.NewFingerprint))
	for _, n := range out.Notes {
		fmt.Fprintf(w, "note %s\n", safe(n))
	}
	defer func() {
		for _, p := range out.Problems {
			fmt.Fprintf(w, "undecided (%s): %s\n", p.Code, safe(p.Detail))
		}
	}()
	d := out.Diff
	if d.Empty() && len(out.Namespaces.Added) == 0 && len(out.Namespaces.Removed) == 0 {
		if len(out.Undecided) > 0 {
			fmt.Fprintln(w, "\nno change found")
		} else {
			fmt.Fprintln(w, "\nno change")
		}
		return
	}
	fmt.Fprintln(w)
	for _, it := range d.Removed {
		fmt.Fprintf(w, "- %-60s %s %s\n", safe(it.BrowsePath), safe(it.DataType), safe(it.Key()))
	}
	for _, it := range d.Added {
		fmt.Fprintf(w, "+ %-60s %s %s\n", safe(it.BrowsePath), safe(it.DataType), safe(it.Key()))
	}
	for _, c := range d.Changed {
		fmt.Fprintf(w, "~ %-60s %s: %q -> %q (%s)\n", safe(c.NodeID), c.Field, c.Old, c.New, snapshotfile.Kind(c))
	}
	for _, u := range out.Namespaces.Removed {
		fmt.Fprintf(w, "- namespace %s\n", safe(u))
	}
	for _, u := range out.Namespaces.Added {
		fmt.Fprintf(w, "+ namespace %s\n", safe(u))
	}
	fmt.Fprintf(w, "\n%d added, %d removed, %d changed, %d shape, %d write_lost, %d access, %d description; reason %s\n",
		out.Counts[snapshotfile.KindAdded], out.Counts[snapshotfile.KindRemoved], out.Counts[snapshotfile.KindChanged],
		out.Counts[snapshotfile.KindShape], out.Counts[snapshotfile.KindWriteLost], out.Counts[snapshotfile.KindAccess], out.Counts[snapshotfile.KindDescription], out.ReasonCode)
	if len(out.Failed) > 0 {
		fmt.Fprintf(w, "fails on: %s\n", strings.Join(out.Failed, ","))
	}
}

// safe quotes a string that comes from a server or a file when it holds
// control characters, so it cannot move the cursor, recolour the terminal or
// fake further lines of the output.
func safe(s string) string {
	if strings.IndexFunc(s, unicode.IsControl) < 0 {
		return s
	}
	return strconv.Quote(s)
}

func sorted(s []string) []string {
	out := append([]string{}, s...)
	sort.Strings(out)
	return out
}
