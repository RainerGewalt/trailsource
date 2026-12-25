package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	interfacediff "github.com/RainerGewalt/trailsource/examples/interface-diff"
	"github.com/RainerGewalt/trailsource/internal/snapshotfile"
	"github.com/RainerGewalt/trailsource/internal/status"
)

// defaultFailOn is the snapshot-test semantics of E-05: every difference from
// the baseline fails, except descriptions and access levels that lost neither
// read nor write access. A namespace under another index is among them: it
// changes no variable, but a client that stored the index reaches other
// nodes or none.
const defaultFailOn = "added,removed,id_changed,id_reused,unresolved,ns_index,changed,shape,read_lost,write_lost"

var failKinds = []string{snapshotfile.KindAdded, snapshotfile.KindRemoved, snapshotfile.KindIDChanged, snapshotfile.KindIDReused, snapshotfile.KindUnresolved, snapshotfile.KindNSIndex, snapshotfile.KindChanged, snapshotfile.KindShape, snapshotfile.KindReadLost, snapshotfile.KindWriteLost, snapshotfile.KindAccess}

// diffOutput is the --json document of diff.
type diffOutput struct {
	Comparable     bool                     `json:"comparable"`
	Problems       []snapshotfile.Problem   `json:"problems,omitempty"`
	OldFingerprint string                   `json:"old_fingerprint"`
	NewFingerprint string                   `json:"new_fingerprint"`
	ReasonCode     string                   `json:"reason_code,omitempty"`
	Diff           *snapshotfile.Diff       `json:"diff,omitempty"`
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
	failOn := fs.String("fail-on", defaultFailOn, "kinds of change that make diff exit 1: any of "+strings.Join(failKinds, ",")+"; access includes read_lost and write_lost")
	allowIncomplete := fs.Bool("allow-incomplete", false, "compare snapshots that are truncated or differ in depth, skipped lists or login, or lack access rights or array forms")
	example := fs.Bool("example", false, "compare two built-in snapshots of a made-up machine instead of files; ends with exit status 1, as they differ")
	fs.Usage = func() {
		fmt.Fprintln(stderr, `usage: trailsource diff [--json] [--fail-on kinds] [--allow-incomplete] <old.json> <new.json>
       trailsource diff --example

Compare two TrailSource snapshot files of a live server (written by
browse --snapshot-out; state files of run are read as well). Variables are
matched by node id and by browse path. Another order is no change. A
namespace under another index changes no variable and is listed once
(ns_index): a client that stored the index reaches other nodes or none.
Another node id for the same path is a change:

  + -  the variable is new, or gone
  ~    a field of it changed; node_id: it has another node id (id_changed),
       except for variables of the server's own administration that it numbers
       anew at every start; a note counts those
  !    this node id names another variable now (id_reused)
  ?    it cannot be told which variable became which (unresolved)

A path is a name. That it stayed does not prove that the same sensor is
behind it.

Exit status: 0 no change of the kinds in --fail-on, 1 such a change,
2 usage error, unreadable file, files that cannot be compared, or no such
change found but undecided whether there is one (rights of another user,
rights or array form that could not be read)
(unlike verify, which exits 1 for an unreadable file).`)
		fs.PrintDefaults()
	}
	files, err := parseInterleaved(fs, args)
	if err != nil {
		return usageExit(err)
	}
	builtIn := map[string][]byte{}
	if *example && len(files) == 0 {
		files = []string{"example: before.json", "example: after.json"}
		builtIn[files[0]], builtIn[files[1]] = interfacediff.Before, interfacediff.After
	} else if *example || len(files) != 2 {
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
		read := snapshotfile.Read
		if raw, is := builtIn[name]; is {
			read = func(string) (*snapshotfile.File, error) { return snapshotfile.Parse(raw) }
		}
		f, err := read(name)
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
	// What stays open does not hide the comparison: a change that is certain
	// still counts, and only without one is it exit 2.
	open := snapshotfile.LeftOpen(oldF, newF, kinds)
	switch {
	case len(open.Problems) > 0 && *allowIncomplete:
		for _, p := range open.Problems {
			out.Notes = append(out.Notes, "compared despite: "+p.Detail)
		}
		open = snapshotfile.Undecided{}
	case len(open.Problems) > 0:
		out.Problems, out.Undecided = open.Problems, open.Kinds
	}
	if open.AssumesSameUser != "" {
		out.Notes = append(out.Notes, "the files do not record the user name; that "+open.AssumesSameUser+" holds only if both logins were the same user")
	}
	res := snapshotfile.Compare(oldF, newF)
	for _, n := range res.Namespaces.Renumbered {
		out.Notes = append(out.Notes, fmt.Sprintf("the namespace %s moved from index %d to %d: a client that stored node ids with ns=%d now reaches other nodes or none; with the namespace URI (nsu=...) they still fit", n.URI, n.OldIndex, n.NewIndex, n.OldIndex))
	}
	uriOnly := 0
	for _, c := range res.Diff.IDChanged {
		if c.OldNodeID == c.NewNodeID {
			uriOnly++
		}
	}
	if n := len(res.Diff.IDChanged) - uriOnly; n > 0 {
		out.Notes = append(out.Notes, fmt.Sprintf("%d variable(s) have the same path and another node id: a client that stored the old one gets an error or, where it is reused, another variable's value without an error. The path is a name; it does not prove that the same sensor is behind it", n))
	}
	if uriOnly > 0 {
		out.Notes = append(out.Notes, fmt.Sprintf("%d variable(s) have the same path and a node id that differs in the namespace URI only: a client that stored it with the URI (nsu=...) no longer reaches them, one that stored the index (ns=...) does. The path is a name; it does not prove that the same sensor is behind it", uriOnly))
	}
	if res.AccessUnread > 0 {
		out.Notes = append(out.Notes, fmt.Sprintf("the access rights of %d variable(s) could not be read by at least one of the browses; changes there are not listed", res.AccessUnread))
	}
	if res.WriteGained > 0 {
		out.Notes = append(out.Notes, fmt.Sprintf("%d variable(s) can now be written that could not be written before", res.WriteGained))
	}
	if res.ShapeUnread > 0 && !oldF.FromState && !newF.FromState {
		out.Notes = append(out.Notes, fmt.Sprintf("the array form of %d node(s) could not be read fully by at least one of the browses; changes there are not listed", res.ShapeUnread))
	}
	if res.DiagnosticsDiffer {
		out.Notes = append(out.Notes, "the server's own diagnostics (Server.ServerDiagnostics: connected sessions, subscriptions) differ; they change with every client and are not compared")
	}
	if res.ServerNumbered > 0 {
		out.Notes = append(out.Notes, fmt.Sprintf("%d variable(s) of the server's own administration (namespace http://opcfoundation.org/UA/Diagnostics) have the same path and another node id; a server may number them anew at every start, so this is no change. Everything else about them is compared", res.ServerNumbered))
	}
	d := res.Diff
	out.Diff, out.Namespaces, out.Counts = &d, &res.Namespaces, res.Counts()
	if !d.Empty() {
		changed := len(d.IDChanged) + len(d.IDReused) + len(d.Unresolved) + len(d.Changed)
		out.ReasonCode = status.Inventory(false, len(d.Added), len(d.Removed), changed)
	}
	for _, k := range kinds {
		if out.Counts[k]-open.Unattributed[k] > 0 {
			out.Failed = append(out.Failed, k)
		}
	}
	if *asJSON {
		writeJSON(stdout, out)
	} else {
		printDiff(stdout, out, files, loaded)
	}
	return out.exit()
}

func (out diffOutput) exit() int {
	switch {
	case len(out.Failed) > 0:
		return 1
	case len(out.Undecided) > 0:
		return 2
	}
	return 0
}

// usageExit is the exit status after an argument error: asking for the help
// text is none.
func usageExit(err error) int {
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	return 2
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
	for _, k := range []string{snapshotfile.KindReadLost, snapshotfile.KindWriteLost} {
		if seen[snapshotfile.KindAccess] && !seen[k] {
			out = append(out, k)
		}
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
	for _, x := range snapshotfile.ExchangedRoots(oldF, newF) {
		out = append(out, fmt.Sprintf("the browse roots differ in the namespace URI only (%s, now %s) and are compared as the same place; if they are two different objects, the changes are the differences between those two", x.Old, x.New))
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
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return
	}
	// JSON allows these characters in strings, a terminal acts on them. They
	// can only stand inside a string, where an escape means the same.
	var b strings.Builder
	for _, r := range string(raw) {
		if r != '\n' && unsafeRune(r) {
			fmt.Fprintf(&b, "\\u%04x", r)
		} else {
			b.WriteRune(r)
		}
	}
	fmt.Fprintln(w, b.String())
}

func printDiff(w io.Writer, out diffOutput, files []string, loaded [2]*snapshotfile.File) {
	for i, label := range []string{"old", "new"} {
		fmt.Fprintf(w, "%s  %s  (taken %s, %d variables)\n", label, safe(files[i]), safe(loaded[i].TakenAt), len(loaded[i].Items))
	}
	for _, n := range out.Notes {
		fmt.Fprintf(w, "note %s\n", safe(n))
	}
	d := out.Diff
	changed := !d.Empty() || len(out.Namespaces.Added)+len(out.Namespaces.Removed)+len(out.Namespaces.Renumbered) > 0
	switch {
	case changed:
		fmt.Fprintln(w)
		printChanges(w, out)
	case len(out.Undecided) > 0:
		fmt.Fprintln(w, "\nno change found")
	default:
		fmt.Fprintln(w, "\nno change")
	}
	for _, p := range out.Problems {
		fmt.Fprintf(w, "undecided (%s): %s\n", p.Code, safe(p.Detail))
	}
	switch out.exit() {
	case 1:
		fmt.Fprintf(w, "exit 1: %s\n", strings.Join(out.Failed, ", "))
	case 2:
		fmt.Fprintf(w, "exit 2: undecided whether %s\n", strings.Join(out.Undecided, ", "))
	default:
		if changed {
			fmt.Fprintf(w, "exit 0: none of these is in --fail-on %s\n", strings.Join(out.FailOn, ","))
		}
	}
}

func printChanges(w io.Writer, out diffOutput) {
	d := out.Diff
	line := func(mark, what, text string) { fmt.Fprintf(w, "%s %-60s %s\n", mark, safe(what), text) }
	for _, it := range d.Removed {
		line("-", it.BrowsePath, safe(it.DataType)+" "+safe(it.Key()))
	}
	for _, it := range d.Added {
		line("+", it.BrowsePath, safe(it.DataType)+" "+safe(it.Key()))
	}
	// Both lists are sorted by path and node id: the node id of a variable
	// comes before its fields.
	ids := d.IDChanged
	idsBefore := func(path, id string) {
		for len(ids) > 0 && ids[0].BrowsePath+"\x00"+ids[0].NewNodeIDURI <= path+"\x00"+id {
			if c := ids[0]; c.OldNodeID == c.NewNodeID { // the difference is in the namespace URI
				line("~", c.BrowsePath, fmt.Sprintf("node_id: %s -> %s (%s)", safe(c.OldNodeIDURI), safe(c.NewNodeIDURI), snapshotfile.KindIDChanged))
			} else {
				line("~", c.BrowsePath, fmt.Sprintf("node_id: %s -> %s (%s) %s", safe(c.OldNodeID), safe(c.NewNodeID), snapshotfile.KindIDChanged, safe(c.NewNodeIDURI)))
			}
			ids = ids[1:]
		}
	}
	byID := make(map[string]snapshotfile.IDChanged, len(d.IDChanged))
	for _, c := range d.IDChanged {
		byID[c.NewNodeIDURI] = c
	}
	var exchanged []snapshotfile.Exchanged    // namespaces, each with
	paths := map[snapshotfile.Exchanged]int{} // the paths that changed with it alone
	for _, c := range d.Changed {
		if x, only := c.OnlyNamespace(byID[c.NodeIDURI]); only {
			if paths[x] == 0 {
				exchanged = append(exchanged, x)
			}
			paths[x]++
			continue
		}
		idsBefore(c.BrowsePath, c.NodeIDURI)
		values := fmt.Sprintf("%q -> %q", c.Old, c.New)
		if before, after, ok := snapshotfile.Levels(c.Change); ok {
			values = fmt.Sprintf("%d %s -> %d %s", before, snapshotfile.Rights(before), after, snapshotfile.Rights(after))
		}
		line("~", c.BrowsePath, fmt.Sprintf("%s: %s (%s) %s", c.Field, values, strings.Join(c.Kinds, ","), safe(c.NodeIDURI)))
	}
	if len(ids) > 0 {
		last := ids[len(ids)-1]
		idsBefore(last.BrowsePath, last.NewNodeIDURI)
	}
	for _, x := range exchanged {
		line("~", fmt.Sprintf("%d variable(s)", paths[x]), fmt.Sprintf("%s: {%s} -> {%s} (%s)", snapshotfile.FieldNormalizedPath, safe(x.Old), safe(x.New), snapshotfile.KindChanged))
	}
	for _, r := range d.IDReused {
		line("!", r.NodeID, fmt.Sprintf("was %s, now %s (%s) %s", safe(r.OldBrowsePath), safe(r.NewBrowsePath), snapshotfile.KindIDReused, safe(r.NodeIDURI)))
	}
	for _, u := range d.Unresolved {
		fmt.Fprintf(w, "? %s (%s)\n", safe(u.String()), snapshotfile.KindUnresolved)
	}
	for _, u := range out.Namespaces.Removed {
		fmt.Fprintf(w, "- namespace %s\n", safe(u))
	}
	for _, u := range out.Namespaces.Added {
		fmt.Fprintf(w, "+ namespace %s\n", safe(u))
	}
	for _, n := range out.Namespaces.Renumbered {
		fmt.Fprintf(w, "~ %-60s index: %d -> %d (%s)\n", "namespace "+safe(n.URI), n.OldIndex, n.NewIndex, snapshotfile.KindNSIndex)
	}
	var counts []string
	for _, kind := range append(slices.Clone(failKinds), snapshotfile.KindDescription) {
		if n := out.Counts[kind]; n > 0 {
			counts = append(counts, fmt.Sprintf("%d %s", n, kind))
		}
	}
	fmt.Fprintf(w, "\n%s\n", strings.Join(counts, ", "))
}

// safe quotes a string that comes from a server or a file when it holds
// control characters, so it cannot move the cursor, recolour the terminal,
// reorder the line or fake further lines of the output.
func safe(s string) string {
	if utf8.ValidString(s) && strings.IndexFunc(s, unsafeRune) < 0 {
		return s
	}
	return strconv.Quote(s)
}

// unsafeRune reports whether a terminal acts on r instead of showing it:
// control characters, direction marks, line and paragraph separators.
func unsafeRune(r rune) bool {
	return unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control, unicode.Zl, unicode.Zp)
}

// safeLines passes log lines on with everything unsafe in them quoted: they
// may name nodes of a server.
type safeLines struct{ w io.Writer }

func (s safeLines) Write(p []byte) (int, error) {
	line, end := strings.CutSuffix(string(p), "\n")
	line = safe(line)
	if end {
		line += "\n"
	}
	if _, err := io.WriteString(s.w, line); err != nil {
		return 0, err
	}
	return len(p), nil
}

func sorted(s []string) []string {
	out := append([]string{}, s...)
	sort.Strings(out)
	return out
}
