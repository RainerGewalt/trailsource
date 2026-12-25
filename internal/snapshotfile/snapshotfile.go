// Package snapshotfile is the file that "trailsource browse --snapshot-out"
// writes and "trailsource diff" compares: one browse of a live server's
// address space, with what the comparison needs to tell whether two such
// browses can be compared at all.
//
// The format is a public interface, versioned by snapshot_version (see
// docs/RECORD_MAPPING.md, "Snapshot files"). It is separate from the state
// files of run (inventory.Snapshot), which it can read as well, and from the
// record payloads, which it does not change.
package snapshotfile

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/RainerGewalt/trailsource/internal/inventory"
)

// Version is the snapshot_version this build writes and reads.
const Version = 1

// File is one snapshot file.
type File struct {
	SnapshotVersion    int      `json:"snapshot_version"`
	SourceID           string   `json:"source_id"`
	Endpoint           string   `json:"endpoint"`
	BrowseRoots        []string `json:"browse_roots"`
	FingerprintVersion int      `json:"fingerprint_version"`
	TakenAt            string   `json:"taken_at"`
	Fingerprint        string   `json:"fingerprint"`
	// Truncated is set when the browse stopped at max_nodes: the file then
	// does not hold the whole address space below the roots.
	Truncated bool `json:"truncated"`
	// DepthLimited is set when the browse reached max_depth: it did not look
	// below the nodes at that depth. Always written; missing means unknown.
	DepthLimited *bool    `json:"depth_limited,omitempty"`
	BrowseLimits Limits   `json:"browse_limits"`
	Session      *Session `json:"session,omitempty"`
	// Skipped lists, sorted, the browse paths that could not be read or
	// browsed. Never null in a written file.
	Skipped []string `json:"skipped"`
	Items   []Item   `json:"items"`

	// FromState is set when the file was read from a state file of run
	// (inventory.Snapshot) rather than written by browse --snapshot-out.
	FromState bool `json:"-"`
}

// Limits are the browse limits the snapshot was taken with.
type Limits struct {
	MaxDepth int `json:"max_depth"`
	MaxNodes int `json:"max_nodes"`
}

// Session says how the session was secured; never with what (no user name,
// password, certificate or key path).
type Session struct {
	Auth           string `json:"auth"`
	SecurityPolicy string `json:"security_policy"`
	SecurityMode   string `json:"security_mode"`
}

// Item is an inventory item with its array form. A missing value_rank or
// array_dimensions means "not read"; value_rank 0 and -1 are real values and
// are written.
type Item struct {
	inventory.Item
	ValueRank       *int32    `json:"value_rank,omitempty"`
	ArrayDimensions *[]uint32 `json:"array_dimensions,omitempty"`
	// AccessUnread names the access members the server did not return; they
	// hold 0, which is no statement about the rights.
	AccessUnread []string `json:"access_unread,omitempty"`
	// ShapeUnread names the array members the server has but failed to return,
	// or returned with an implausible value. A missing array_dimensions that is
	// not named here means that the server does not have the attribute.
	ShapeUnread []string `json:"shape_unread,omitempty"`
}

// The access members of an item, as Change.Field and AccessUnread name them.
const (
	FieldAccessLevel     = "access_level"      // what the server allows in general
	FieldUserAccessLevel = "user_access_level" // what it allowed this session
)

// The array members of an item, as Change.Field and ShapeUnread name them.
const (
	FieldValueRank       = "value_rank"
	FieldArrayDimensions = "array_dimensions"
)

// FieldNormalizedPath is the path in URI form, as Change.Field names it.
const FieldNormalizedPath = "normalized_path"

// InventoryItems returns the plain inventory items.
func (f *File) InventoryItems() []inventory.Item { return plain(f.Items) }

func plain(items []Item) []inventory.Item {
	out := make([]inventory.Item, len(items))
	for i, it := range items {
		out[i] = it.Item
	}
	return out
}

// Write writes f as indented JSON. An existing file is replaced only with
// force (atomically, through a temporary file next to it, with the same
// permissions); without force the write fails when path exists. Links, devices
// and pipes are never replaced.
func Write(path string, f *File) error { return write(path, f, false) }

// WriteForce is Write that replaces an existing file.
func WriteForce(path string, f *File) error { return write(path, f, true) }

func write(path string, f *File, force bool) error {
	if f.Skipped == nil {
		f.Skipped = []string{}
	}
	if f.Items == nil {
		f.Items = []Item{}
	}
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	if !force {
		out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			if errors.Is(err, os.ErrExist) {
				return fmt.Errorf("%s exists; use --force to replace it", path)
			}
			return err
		}
		_, err = out.Write(raw)
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(path) // ours (O_EXCL): leave no partial file that blocks the next run
		}
		return err
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return write(path, f, false)
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file and is not replaced", path)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(info.Mode().Perm()); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Read reads a snapshot file or a state file of run. A file with a
// snapshot_version is a snapshot file (members this build does not know are
// ignored, so later additions within version 1 stay readable); without one it
// must be a state file of run (it has a generation).
func Read(path string) (*File, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(raw)
}

// Parse is Read on bytes.
func Parse(raw []byte) (*File, error) {
	var head map[string]json.RawMessage
	if err := json.Unmarshal(raw, &head); err != nil {
		return nil, fmt.Errorf("not a JSON object: %w", err)
	}
	if v, isSnapshot := head["snapshot_version"]; isSnapshot {
		var version int
		if err := json.Unmarshal(v, &version); err != nil {
			return nil, fmt.Errorf("snapshot_version: %w", err)
		}
		if version != Version {
			// Returned so that the comparison can name the cause.
			return &File{SnapshotVersion: version}, nil
		}
		var f File
		if err := json.Unmarshal(raw, &f); err != nil {
			return nil, fmt.Errorf("snapshot file: %w", err)
		}
		return &f, nil
	}
	if _, isState := head["generation"]; !isState {
		return nil, errors.New("neither a snapshot file (snapshot_version) nor a TrailSource state file (generation)")
	}
	var s inventory.Snapshot
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, fmt.Errorf("state file: %w", err)
	}
	f := &File{SnapshotVersion: Version, SourceID: s.SourceID, Endpoint: s.Endpoint, BrowseRoots: s.BrowseRoots,
		FingerprintVersion: s.FingerprintVersion, TakenAt: s.TakenAt, Fingerprint: s.Fingerprint, FromState: true}
	if f.FingerprintVersion == 0 {
		f.FingerprintVersion = 1 // state files before version 2 do not name it
	}
	for _, it := range s.Items {
		f.Items = append(f.Items, Item{Item: it})
	}
	return f, nil
}

// Problem is one reason two files cannot be compared.
type Problem struct {
	Code   string `json:"code"`
	Detail string `json:"detail"`
	// Incomplete problems are lifted by --allow-incomplete.
	Incomplete bool `json:"incomplete,omitempty"`
}

// Problem codes.
const (
	ProblemSnapshotVersion    = "snapshot_version"
	ProblemFingerprintVersion = "fingerprint_version"
	ProblemFingerprint        = "fingerprint_mismatch"
	ProblemDuplicate          = "duplicate_node"
	ProblemBrowseRoots        = "browse_roots"
	ProblemTruncated          = "truncated"
	ProblemBrowseDepth        = "browse_depth"
	ProblemSkipped            = "skipped_differs"
	ProblemUserContext        = "user_context"
	ProblemAccessUnread       = "access_unread"
	ProblemShapeUnread        = "shape_unread"
	ProblemUnresolved         = "unresolved"
)

// check returns the problems of one file on its own.
func check(name string, f *File) []Problem {
	if f.SnapshotVersion != Version {
		return []Problem{{Code: ProblemSnapshotVersion, Detail: fmt.Sprintf("%s has snapshot_version %d; this build reads %d", name, f.SnapshotVersion, Version)}}
	}
	if f.FingerprintVersion != inventory.FingerprintVersion {
		return []Problem{{Code: ProblemFingerprintVersion, Detail: fmt.Sprintf("%s has fingerprint_version %d; this build compares version %d (take a new snapshot)", name, f.FingerprintVersion, inventory.FingerprintVersion)}}
	}
	var out []Problem
	seen := map[string]bool{}
	for _, it := range f.Items {
		if seen[it.Key()] {
			out = append(out, Problem{Code: ProblemDuplicate, Detail: fmt.Sprintf("%s lists node %s more than once", name, it.Key())})
			break
		}
		seen[it.Key()] = true
	}
	if got := inventory.Fingerprint(f.InventoryItems()); got != f.Fingerprint {
		out = append(out, Problem{Code: ProblemFingerprint, Detail: fmt.Sprintf("%s: stored fingerprint %s does not match its items (%s); the file was edited or is damaged (the check covers the fingerprinted fields only)", name, f.Fingerprint, got)})
	}
	if f.Truncated {
		out = append(out, Problem{Code: ProblemTruncated, Incomplete: true, Detail: fmt.Sprintf("%s is truncated at max_nodes %d: it does not hold the whole address space", name, f.BrowseLimits.MaxNodes)})
	}
	return out
}

// Comparable returns why old and new cannot be compared; none means they can.
// With allowIncomplete, truncated files, different browse depths and different
// skipped lists are accepted; every other problem stays.
func Comparable(oldF, newF *File, allowIncomplete bool) []Problem {
	all := append(check("old", oldF), check("new", newF)...)
	if oldF.SnapshotVersion == Version && newF.SnapshotVersion == Version {
		if !sameSet(oldF.BrowseRoots, newF.BrowseRoots) {
			if len(ExchangedRoots(oldF, newF)) == 0 {
				all = append(all, Problem{Code: ProblemBrowseRoots, Detail: fmt.Sprintf("browse roots differ: old %v, new %v", oldF.BrowseRoots, newF.BrowseRoots)})
			}
		} else if node := underAnotherRoot(oldF, newF); node != "" {
			all = append(all, Problem{Code: ProblemBrowseRoots, Detail: fmt.Sprintf("the browse roots are the same in another order (old %v, new %v), and a node below more than one of them is listed below the first, so its path would look changed (%s); use the same order", oldF.BrowseRoots, newF.BrowseRoots, node)})
		}
		if depthsDiffer(oldF, newF) {
			all = append(all, Problem{Code: ProblemBrowseDepth, Incomplete: true, Detail: fmt.Sprintf("the browses stopped at different depths (max_depth old %d, new %d): a node below the smaller one would look added or removed; take both snapshots with the same max_depth", oldF.BrowseLimits.MaxDepth, newF.BrowseLimits.MaxDepth)})
		}
		oldSkipped, newSkipped := InterfaceSkipped(oldF), InterfaceSkipped(newF)
		if !sameSet(oldSkipped, newSkipped) {
			all = append(all, Problem{Code: ProblemSkipped, Incomplete: true, Detail: fmt.Sprintf("the browses could not see the same nodes: skipped old %v, new %v", nonNil(oldSkipped), nonNil(newSkipped))})
		}
	}
	var out []Problem
	for _, p := range all {
		if allowIncomplete && p.Incomplete {
			continue
		}
		out = append(out, p)
	}
	return out
}

// underAnotherRoot returns a node that the two files list below different
// browse roots although the roots are only ordered differently; "" if there is
// none. A normalized path starts with the NodeId of its root.
func underAnotherRoot(oldF, newF *File) string {
	if slices.Equal(oldF.BrowseRoots, newF.BrowseRoots) {
		return ""
	}
	rootOf := func(it Item) string {
		root, _, _ := strings.Cut(it.NormalizedPath, "/{")
		return root
	}
	oldRoot := make(map[string]string, len(oldF.Items))
	for _, it := range oldF.Items {
		oldRoot[it.Key()] = rootOf(it)
	}
	for _, it := range newF.Items {
		if root, both := oldRoot[it.Key()]; both && root != rootOf(it) {
			return it.Key()
		}
	}
	return ""
}

// Exchanged is a namespace URI of the old file and the one in its place in the
// new file.
type Exchanged struct{ Old, New string }

// ExchangedRoots returns the namespace URIs in which the browse roots of two
// files differ, if nothing else does: the same identifiers in the same order,
// and one new URI for each old one. Such roots come from a server that builds
// the URI from its host name, or that got another one with an update. It
// returns nil when a file uses a URI of the other one as well: the namespaces
// then exist side by side, and the roots are different nodes. It also does
// when neither file holds a variable, as nothing would show the difference.
func ExchangedRoots(oldF, newF *File) []Exchanged {
	if len(oldF.BrowseRoots) != len(newF.BrowseRoots) || len(oldF.Items)+len(newF.Items) == 0 {
		return nil
	}
	var out []Exchanged
	byOld, byNew := map[string]string{}, map[string]string{}
	for i, was := range oldF.BrowseRoots {
		now := newF.BrowseRoots[i]
		oldURI, oldID, okOld := splitURI(was)
		newURI, newID, okNew := splitURI(now)
		if !okOld || !okNew {
			if was != now {
				return nil
			}
			continue
		}
		to, knownOld := byOld[oldURI]
		from, knownNew := byNew[newURI]
		if oldID != newID || knownOld && to != newURI || knownNew && from != oldURI {
			return nil
		}
		byOld[oldURI], byNew[newURI] = newURI, oldURI
		if oldURI != newURI && !knownOld {
			out = append(out, Exchanged{Old: oldURI, New: newURI})
		}
	}
	for _, x := range out {
		_, oldRootHasNew := byOld[x.New]
		_, newRootHasOld := byNew[x.Old]
		if oldRootHasNew || newRootHasOld || uses(oldF, x.New) || uses(newF, x.Old) {
			return nil
		}
	}
	return out
}

// splitURI splits a node id of the form nsu=<uri>;<identifier>.
func splitURI(nodeID string) (uri, id string, ok bool) {
	rest, ok := strings.CutPrefix(nodeID, "nsu=")
	if !ok {
		return "", "", false
	}
	return strings.Cut(rest, ";")
}

// uses reports whether a variable of f, or a node on the way to it, is in the
// namespace.
func uses(f *File, uri string) bool {
	return slices.ContainsFunc(f.Items, func(it Item) bool {
		return it.NamespaceURI == uri || strings.Contains(it.NormalizedPath, "/{"+uri+"}")
	})
}

// depthsDiffer reports whether two snapshots were taken with a different
// max_depth and at least one of them reached it (or does not say). Two
// browses that both ended above their limit saw everything, whatever the
// limits were. State files of run do not record their limits; diff says so
// in a note.
func depthsDiffer(oldF, newF *File) bool {
	if oldF.FromState || newF.FromState || oldF.BrowseLimits.MaxDepth == newF.BrowseLimits.MaxDepth {
		return false
	}
	return mayBeDepthLimited(oldF) || mayBeDepthLimited(newF)
}

func mayBeDepthLimited(f *File) bool { return f.DepthLimited == nil || *f.DepthLimited }

// The diagnostics object of the server (OPC 10000-5) holds one object per
// connected client and entries per subscription, with NodeIds and names the
// server makes up for each session. The browse that takes a snapshot is such a
// client itself, so these nodes differ between any two snapshots of an
// unchanged server. They describe who is connected, not the interface.
const (
	uaSegment             = "/{http://opcfoundation.org/UA/}"
	diagnosticsBelow      = uaSegment + "Server" + uaSegment + "ServerDiagnostics/" // from a root above the Server object
	diagnosticsServerRoot = "i=2253" + uaSegment + "ServerDiagnostics/"             // with the Server object as root
)

func isServerDiagnostics(it Item) bool {
	return strings.Contains(it.NormalizedPath, diagnosticsBelow) || strings.HasPrefix(it.NormalizedPath, diagnosticsServerRoot)
}

// InterfaceSkipped returns the skipped paths of f without those below the
// server's diagnostics object (see isServerDiagnostics): a server commonly
// denies parts of it to an ordinary session, under a name it makes up for
// that session.
func InterfaceSkipped(f *File) []string {
	var out []string
	for _, p := range f.Skipped {
		if strings.HasPrefix(p, "Objects.Server.ServerDiagnostics.") || strings.HasPrefix(p, "Root.Objects.Server.ServerDiagnostics.") ||
			strings.HasPrefix(p, "Server.ServerDiagnostics.") {
			continue
		}
		out = append(out, p)
	}
	return out
}

// serverNumberedURI is the namespace in which the OPC UA .NET Standard stack
// creates variables of the server's own administration, such as
// Server.ServerConfiguration and Server.Namespaces. It may number them from
// another value at every start, so their node ids say nothing beyond that
// start. Variables of the plant are not in it.
const serverNumberedURI = "http://opcfoundation.org/UA/Diagnostics"

// isServerNumbered reports whether it is such a variable: in that namespace,
// with a number as identifier, and below the Server object.
func isServerNumbered(it Item) bool {
	return strings.HasPrefix(it.Key(), "nsu="+serverNumberedURI+";i=") &&
		(strings.Contains(it.NormalizedPath, uaSegment+"Server/") || strings.HasPrefix(it.NormalizedPath, "i=2253/"))
}

// split separates the items that describe the interface from the server's
// diagnostics.
func split(items []Item) (iface, diagnostics []Item) {
	for _, it := range items {
		if isServerDiagnostics(it) {
			diagnostics = append(diagnostics, it)
		} else {
			iface = append(iface, it)
		}
	}
	return iface, diagnostics
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func sameSet(a, b []string) bool {
	x, y := append([]string{}, a...), append([]string{}, b...)
	sort.Strings(x)
	sort.Strings(y)
	return reflect.DeepEqual(nonNil(x), nonNil(y))
}

// Kinds of change, as --fail-on names them.
const (
	KindAdded   = "added"
	KindRemoved = "removed"
	KindChanged = "changed"
	// KindIDChanged is another node id for the same path, KindIDReused a node
	// id that names another path, KindUnresolved what may be either.
	KindIDChanged  = "id_changed"
	KindIDReused   = "id_reused"
	KindUnresolved = "unresolved"
	// KindNSIndex is a namespace of the variables under another index. The
	// variables stay the same; a node id stored with the index does not.
	KindNSIndex = "ns_index"
	KindShape   = "shape"
	// KindReadLost and KindWriteLost are an access level that no longer holds
	// CurrentRead or CurrentWrite; KindAccess is every other change of one.
	KindReadLost  = "read_lost"
	KindWriteLost = "write_lost"
	KindAccess    = "access"
	// KindDescription is listed but never makes a comparison fail.
	KindDescription = "description"
)

// Kinds returns the kinds of a changed field: one, except for an access level
// that lost both rights.
func Kinds(c inventory.Change) []string {
	switch c.Field {
	case FieldValueRank, FieldArrayDimensions:
		return []string{KindShape}
	case FieldAccessLevel, FieldUserAccessLevel:
		var out []string
		if before, after, ok := Levels(c); ok {
			for _, r := range rights {
				if before&r.bit != 0 && after&r.bit == 0 {
					out = append(out, r.lost)
				}
			}
		}
		if len(out) == 0 {
			out = []string{KindAccess}
		}
		return out
	case "description":
		return []string{KindDescription}
	default:
		return []string{KindChanged}
	}
}

// Namespaces lists namespace URIs that only one of the files uses, and those
// that both use under another index.
type Namespaces struct {
	Added   []string `json:"added"`
	Removed []string `json:"removed"`
	// Renumbered changes no variable, since nodes are matched by URI. It is a
	// change of its own kind (KindNSIndex): a client that stored the index
	// reaches other nodes or none.
	Renumbered []Renumbered `json:"renumbered"`
}

// Renumbered is a namespace that has another index in the new file.
type Renumbered struct {
	URI      string `json:"uri"`
	OldIndex uint16 `json:"old_index"`
	NewIndex uint16 `json:"new_index"`
}

// Change is a changed field of a variable that is in both files. The node id is
// the one of the new file.
type Change struct {
	inventory.Change
	NodeIDURI  string   `json:"node_id_uri"`
	BrowsePath string   `json:"browse_path"`
	Kinds      []string `json:"kinds"`
}

// OnlyNamespace reports whether c, a change of the variable that id names, says
// no more than that id has another namespace URI: the path in URI form holds the
// new one wherever it held the old one, and is the same otherwise.
func (c Change) OnlyNamespace(id IDChanged) (Exchanged, bool) {
	oldURI, _, okOld := splitURI(id.OldNodeIDURI)
	newURI, _, okNew := splitURI(id.NewNodeIDURI)
	if c.Field != FieldNormalizedPath || c.NodeIDURI != id.NewNodeIDURI || !okOld || !okNew || oldURI == newURI {
		return Exchanged{}, false
	}
	path := strings.ReplaceAll(c.Old, "/{"+oldURI+"}", "/{"+newURI+"}")
	if rest, is := strings.CutPrefix(path, "nsu="+oldURI+";"); is {
		path = "nsu=" + newURI + ";" + rest
	}
	return Exchanged{Old: oldURI, New: newURI}, path == c.New
}

// Diff is what differs between two files.
type Diff struct {
	Added      []inventory.Item `json:"added"`
	Removed    []inventory.Item `json:"removed"`
	IDChanged  []IDChanged      `json:"id_changed"`
	IDReused   []IDReused       `json:"id_reused"`
	Unresolved []Unresolved     `json:"unresolved"`
	Changed    []Change         `json:"changed"`
}

// Empty reports whether nothing differs.
func (d Diff) Empty() bool {
	return len(d.Added)+len(d.Removed)+len(d.IDChanged)+len(d.IDReused)+len(d.Unresolved)+len(d.Changed) == 0
}

// Counts returns how many variables show each kind of change; for
// KindIDReused how many node ids, for KindUnresolved how many entries.
func (d Diff) Counts() map[string]int {
	out := map[string]int{KindAdded: len(d.Added), KindRemoved: len(d.Removed), KindIDChanged: len(d.IDChanged), KindIDReused: len(d.IDReused), KindUnresolved: len(d.Unresolved),
		KindChanged: 0, KindShape: 0, KindReadLost: 0, KindWriteLost: 0, KindAccess: 0, KindDescription: 0}
	seen := map[string]bool{}
	for _, c := range d.Changed {
		for _, kind := range c.Kinds {
			if id := kind + "\x00" + c.NodeIDURI; !seen[id] {
				seen[id] = true
				out[kind]++
			}
		}
	}
	return out
}

// Result is the comparison of two files.
type Result struct {
	Diff       Diff       `json:"diff"`
	Namespaces Namespaces `json:"namespaces"`
	// ShapeUnread counts nodes in both files whose array form at least one of
	// the browses did not fully read; a change of it is not reported.
	ShapeUnread int `json:"-"`
	// AccessUnread counts nodes in both files with an access level that one of
	// the browses could not read; a change of it is not reported.
	AccessUnread int `json:"-"`
	// WriteGained counts nodes with an access level that now holds
	// CurrentWrite and did not before.
	WriteGained int `json:"-"`
	// DiagnosticsDiffer is set when the server's own diagnostics (sessions,
	// subscriptions) differ. They are not part of Diff.
	DiagnosticsDiffer bool `json:"-"`
	// ServerNumbered counts variables of the server's own administration that
	// have the same path and another node id (see serverNumberedURI). Neither
	// that nor a reused node id among them is part of Diff.
	ServerNumbered int `json:"-"`
}

// Counts returns the counts of Diff and, as KindNSIndex, how many namespaces
// have another index.
func (r Result) Counts() map[string]int {
	out := r.Diff.Counts()
	out[KindNSIndex] = len(r.Namespaces.Renumbered)
	return out
}

// Compare compares two comparable files. The variables are paired by node id in
// URI form and by path (see match). Of a pair it reports the fields of
// inventory.Changes, a changed description and, when both files have read it, a
// changed array form. The server's diagnostics object is left out (see
// isServerDiagnostics).
func Compare(oldF, newF *File) Result {
	oldItems, oldDiagnostics := split(oldF.Items)
	newItems, newDiagnostics := split(newF.Items)
	m := match(oldItems, newItems)
	d := Diff{Added: plain(m.added), Removed: plain(m.removed), IDChanged: []IDChanged{}, IDReused: []IDReused{}, Unresolved: append([]Unresolved{}, m.unresolved...), Changed: []Change{}}
	serverNumbered := 0
	for _, p := range m.reused {
		if isServerNumbered(p.old) && isServerNumbered(p.new) {
			continue
		}
		d.IDReused = append(d.IDReused, IDReused{NodeID: p.new.NodeID, NodeIDURI: p.new.Key(), OldBrowsePath: p.old.BrowsePath, NewBrowsePath: p.new.BrowsePath})
	}
	shapeUnread, accessUnread, writeGained := 0, 0, 0
	for _, p := range m.pairs {
		prev, it := p.old, p.new
		if prev.Key() != it.Key() && isServerNumbered(prev) && isServerNumbered(it) {
			serverNumbered++
		} else if prev.Key() != it.Key() {
			d.IDChanged = append(d.IDChanged, IDChanged{BrowsePath: it.BrowsePath, OldNodeID: prev.NodeID, NewNodeID: it.NodeID, OldNodeIDURI: prev.Key(), NewNodeIDURI: it.Key()})
		}
		changes := inventory.Changes(prev.Item, it.Item)
		if prev.Description != it.Description {
			changes = append(changes, inventory.Change{NodeID: it.NodeID, Field: "description", Old: prev.Description, New: it.Description})
		}
		if shapeUnknown(prev, it) || (prev.ArrayDimensions == nil) != (it.ArrayDimensions == nil) {
			shapeUnread++
		}
		if prev.ValueRank != nil && it.ValueRank != nil && *prev.ValueRank != *it.ValueRank {
			changes = append(changes, inventory.Change{NodeID: it.NodeID, Field: FieldValueRank, Old: fmt.Sprint(*prev.ValueRank), New: fmt.Sprint(*it.ValueRank)})
		}
		if prev.ArrayDimensions != nil && it.ArrayDimensions != nil && !reflect.DeepEqual(*prev.ArrayDimensions, *it.ArrayDimensions) {
			changes = append(changes, inventory.Change{NodeID: it.NodeID, Field: FieldArrayDimensions, Old: dims(*prev.ArrayDimensions), New: dims(*it.ArrayDimensions)})
		}
		sort.SliceStable(changes, func(i, j int) bool { return changes[i].Field < changes[j].Field })
		unread, gained := false, false
		for _, field := range []string{FieldAccessLevel, FieldUserAccessLevel} {
			if !readAccess(oldF, prev, field) || !readAccess(newF, it, field) {
				unread = true
				changes = slices.DeleteFunc(changes, func(c inventory.Change) bool { return c.Field == field })
			}
		}
		if unread {
			accessUnread++
		}
		for _, c := range changes {
			if before, after, ok := Levels(c); ok && before&currentWrite == 0 && after&currentWrite != 0 {
				gained = true
			}
			d.Changed = append(d.Changed, Change{Change: c, NodeIDURI: it.Key(), BrowsePath: it.BrowsePath, Kinds: Kinds(c)})
		}
		if gained {
			writeGained++
		}
	}
	oldNS, newNS := indexes(oldItems), indexes(newItems)
	r := Result{Diff: d, Namespaces: Namespaces{Added: []string{}, Removed: []string{}, Renumbered: []Renumbered{}}, ShapeUnread: shapeUnread, AccessUnread: accessUnread, WriteGained: writeGained, ServerNumbered: serverNumbered,
		DiagnosticsDiffer: !inventory.Compute(plain(oldDiagnostics), plain(newDiagnostics)).Empty()}
	for u, now := range newNS {
		was, both := oldNS[u]
		switch {
		case !both:
			r.Namespaces.Added = append(r.Namespaces.Added, u)
		case was != now:
			r.Namespaces.Renumbered = append(r.Namespaces.Renumbered, Renumbered{URI: u, OldIndex: was, NewIndex: now})
		}
	}
	for u := range oldNS {
		if _, both := newNS[u]; !both {
			r.Namespaces.Removed = append(r.Namespaces.Removed, u)
		}
	}
	sort.Strings(r.Namespaces.Added)
	sort.Strings(r.Namespaces.Removed)
	sort.Slice(r.Namespaces.Renumbered, func(i, j int) bool { return r.Namespaces.Renumbered[i].URI < r.Namespaces.Renumbered[j].URI })
	return r
}

// indexes returns the index of every namespace URI that the items use.
func indexes(items []Item) map[string]uint16 {
	out := map[string]uint16{}
	for _, it := range items {
		if _, known := out[it.NamespaceURI]; it.NamespaceURI != "" && !known {
			out[it.NamespaceURI] = it.NamespaceIndex
		}
	}
	return out
}

func dims(d []uint32) string {
	parts := make([]string, len(d))
	for i, v := range d {
		parts[i] = fmt.Sprint(v)
	}
	return "[" + strings.Join(parts, ",") + "]"
}
