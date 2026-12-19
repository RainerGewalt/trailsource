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
	Truncated    bool     `json:"truncated"`
	BrowseLimits Limits   `json:"browse_limits"`
	Session      *Session `json:"session,omitempty"`
	// Skipped lists, sorted, the browse paths the session was not allowed to
	// read or browse. Never null in a written file.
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
}

// InventoryItems returns the plain inventory items.
func (f *File) InventoryItems() []inventory.Item {
	out := make([]inventory.Item, len(f.Items))
	for i, it := range f.Items {
		out[i] = it.Item
	}
	return out
}

// Write writes f as indented JSON. An existing file is replaced only with
// force (atomically, through a temporary file next to it); without force the
// write fails when path exists.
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
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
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
	ProblemSkipped            = "skipped_differs"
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
// With allowIncomplete, truncated files and different skipped lists are
// accepted; every other problem stays.
func Comparable(oldF, newF *File, allowIncomplete bool) []Problem {
	all := append(check("old", oldF), check("new", newF)...)
	if oldF.SnapshotVersion == Version && newF.SnapshotVersion == Version {
		if !sameSet(oldF.BrowseRoots, newF.BrowseRoots) {
			all = append(all, Problem{Code: ProblemBrowseRoots, Detail: fmt.Sprintf("browse roots differ: old %v, new %v", oldF.BrowseRoots, newF.BrowseRoots)})
		}
		if !sameSet(oldF.Skipped, newF.Skipped) {
			all = append(all, Problem{Code: ProblemSkipped, Incomplete: true, Detail: fmt.Sprintf("the sessions could not see the same nodes: skipped old %v, new %v", nonNil(oldF.Skipped), nonNil(newF.Skipped))})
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
	KindShape   = "shape"
	KindAccess  = "access"
	// KindDescription is listed but never makes a comparison fail.
	KindDescription = "description"
)

// Kind returns the kind of a changed field.
func Kind(field string) string {
	switch field {
	case "value_rank", "array_dimensions":
		return KindShape
	case "access_level", "user_access_level":
		return KindAccess
	case "description":
		return KindDescription
	default:
		return KindChanged
	}
}

// Namespaces lists namespace URIs that only one of the files uses.
type Namespaces struct {
	Added   []string `json:"added"`
	Removed []string `json:"removed"`
}

// Result is the comparison of two files.
type Result struct {
	Diff       inventory.Diff `json:"diff"`
	Namespaces Namespaces     `json:"namespaces"`
	// ShapeOneSided counts nodes in both files whose array form was read in
	// only one of them; for those, a shape change cannot be seen.
	ShapeOneSided int `json:"-"`
}

// Compare compares two comparable files. Nodes are matched by NodeId in URI
// form (inventory.Compute); on top of Compute it reports a changed
// description and, when both files have read it, a changed array form.
func Compare(oldF, newF *File) Result {
	d := inventory.Compute(oldF.InventoryItems(), newF.InventoryItems())
	oldByKey := make(map[string]Item, len(oldF.Items))
	for _, it := range oldF.Items {
		oldByKey[it.Key()] = it
	}
	oneSided := 0
	for _, it := range newF.Items {
		prev, both := oldByKey[it.Key()]
		if !both {
			continue
		}
		if prev.Description != it.Description {
			d.Changed = append(d.Changed, inventory.Change{NodeID: it.NodeID, Field: "description", Old: prev.Description, New: it.Description})
		}
		if (prev.ValueRank == nil) != (it.ValueRank == nil) || (prev.ArrayDimensions == nil) != (it.ArrayDimensions == nil) {
			oneSided++
		}
		if prev.ValueRank != nil && it.ValueRank != nil && *prev.ValueRank != *it.ValueRank {
			d.Changed = append(d.Changed, inventory.Change{NodeID: it.NodeID, Field: "value_rank", Old: fmt.Sprint(*prev.ValueRank), New: fmt.Sprint(*it.ValueRank)})
		}
		if prev.ArrayDimensions != nil && it.ArrayDimensions != nil && !reflect.DeepEqual(*prev.ArrayDimensions, *it.ArrayDimensions) {
			d.Changed = append(d.Changed, inventory.Change{NodeID: it.NodeID, Field: "array_dimensions", Old: dims(*prev.ArrayDimensions), New: dims(*it.ArrayDimensions)})
		}
	}
	sort.SliceStable(d.Changed, func(i, j int) bool {
		if d.Changed[i].NodeID == d.Changed[j].NodeID {
			return d.Changed[i].Field < d.Changed[j].Field
		}
		return d.Changed[i].NodeID < d.Changed[j].NodeID
	})
	oldNS, newNS := uris(oldF.Items), uris(newF.Items)
	r := Result{Diff: d, Namespaces: Namespaces{Added: []string{}, Removed: []string{}}, ShapeOneSided: oneSided}
	for u := range newNS {
		if !oldNS[u] {
			r.Namespaces.Added = append(r.Namespaces.Added, u)
		}
	}
	for u := range oldNS {
		if !newNS[u] {
			r.Namespaces.Removed = append(r.Namespaces.Removed, u)
		}
	}
	sort.Strings(r.Namespaces.Added)
	sort.Strings(r.Namespaces.Removed)
	return r
}

func uris(items []Item) map[string]bool {
	out := map[string]bool{}
	for _, it := range items {
		if it.NamespaceURI != "" {
			out[it.NamespaceURI] = true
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
