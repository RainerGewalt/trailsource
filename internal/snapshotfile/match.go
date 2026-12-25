package snapshotfile

import (
	"cmp"
	"fmt"
	"slices"
	"sort"
	"strings"
)

// pair is a variable of the old file and the one of the new file that it is
// compared with.
type pair struct{ old, new Item }

// matching says which variable of the new file each one of the old file is
// compared with. It rests on what the server states, node ids and paths. That
// two variables are paired does not mean that the same sensor is behind them.
type matching struct {
	pairs          []pair
	added, removed []Item
	reused         []pair // the same node id with another path, and not paired
	unresolved     []Unresolved
}

// match pairs the variables of two files:
//
//  1. the same node id and the same path;
//  2. the same path, if exactly one variable has it in either file: the
//     variable got another node id;
//  3. the same node id, if none of the two paths found a partner: the variable
//     was renamed or moved. In a namespace whose node ids the server hands out
//     anew this proves nothing. It does so when (2) found a numeric node id
//     replaced, or any node id given to another path.
//
// Numbers that a server gives its own administration (see isServerNumbered) do
// not count for (3) once they were given out anew.
//
// What (2) and (3) cannot decide is unresolved. The rest was added or removed:
// neither its path nor its node id leads to a variable of the other file.
func match(oldItems, newItems []Item) matching {
	var m matching
	oldKeys, newByKey := map[string]bool{}, make(map[string]int, len(newItems))
	for _, it := range oldItems {
		oldKeys[it.Key()] = true
	}
	for j, it := range newItems {
		newByKey[it.Key()] = j
	}
	oldDone, newDone := make([]bool, len(oldItems)), make([]bool, len(newItems))
	together := map[string]bool{} // node ids that need no word on reuse
	take := func(i, j int) {
		m.pairs = append(m.pairs, pair{oldItems[i], newItems[j]})
		oldDone[i], newDone[j] = true, true
	}
	for i, it := range oldItems {
		if j, both := newByKey[it.Key()]; both && samePath(it, newItems[j]) {
			take(i, j)
			together[it.Key()] = true
		}
	}

	handedOut := map[string]bool{} // namespaces
	replaced := func(items ...Item) {
		for _, it := range items {
			if _, still := newByKey[it.Key()]; still && oldKeys[it.Key()] || strings.HasPrefix(strings.TrimPrefix(it.Key(), "nsu="+it.NamespaceURI+";"), "i=") {
				handedOut[it.NamespaceURI] = true
			}
		}
	}
	for _, path := range []func(Item) string{
		func(it Item) string { return it.NormalizedPath },
		func(it Item) string { return it.BrowsePath }, // another namespace URI on the way
	} {
		inOld, inNew := unique(oldItems, path), unique(newItems, path)
		for i, it := range oldItems {
			p := path(it)
			j, both := inNew[p]
			if _, one := inOld[p]; !one || !both || oldDone[i] || newDone[j] {
				continue
			}
			take(i, j)
			if it.Key() != newItems[j].Key() {
				replaced(it, newItems[j])
			}
		}
	}

	// Several variables with one path, of which no node id stayed.
	oldAt, newAt := left(oldItems, oldDone), left(newItems, newDone)
	for i, it := range oldItems {
		if oldDone[i] || len(newAt[it.BrowsePath]) == 0 {
			continue
		}
		u := Unresolved{Reason: ReasonSamePath}
		for _, i := range oldAt[it.BrowsePath] {
			u.Old = append(u.Old, nodeOf(oldItems[i]))
			oldDone[i] = true
			replaced(oldItems[i])
		}
		for _, j := range newAt[it.BrowsePath] {
			u.New = append(u.New, nodeOf(newItems[j]))
			newDone[j] = true
			replaced(newItems[j])
		}
		m.unresolved = append(m.unresolved, u)
	}

	for i, it := range oldItems {
		j, both := newByKey[it.Key()]
		if !both || oldDone[i] || newDone[j] {
			continue
		}
		if handedOut[it.NamespaceURI] && isServerNumbered(it) && isServerNumbered(newItems[j]) {
			continue // the number was given out anew: one is gone, the other new
		}
		together[it.Key()] = true
		if !handedOut[it.NamespaceURI] {
			take(i, j)
			continue
		}
		oldDone[i], newDone[j] = true, true
		m.unresolved = append(m.unresolved, Unresolved{Reason: ReasonSameNodeID, Old: []Node{nodeOf(it)}, New: []Node{nodeOf(newItems[j])}})
	}

	for i, it := range oldItems {
		if !oldDone[i] {
			m.removed = append(m.removed, it)
		}
		if j, both := newByKey[it.Key()]; both && !together[it.Key()] {
			m.reused = append(m.reused, pair{it, newItems[j]})
		}
	}
	for j, it := range newItems {
		if !newDone[j] {
			m.added = append(m.added, it)
		}
	}
	byPath := func(a, b Item) int {
		return strings.Compare(a.BrowsePath+"\x00"+a.Key(), b.BrowsePath+"\x00"+b.Key())
	}
	slices.SortFunc(m.removed, byPath)
	slices.SortFunc(m.added, byPath)
	slices.SortFunc(m.pairs, func(a, b pair) int { return byPath(a.new, b.new) })
	slices.SortFunc(m.reused, func(a, b pair) int { // i=999 before i=1000
		x, y := a.new.Key(), b.new.Key()
		return cmp.Or(cmp.Compare(len(x), len(y)), cmp.Compare(x, y))
	})
	sort.SliceStable(m.unresolved, func(i, j int) bool {
		return m.unresolved[i].New[0].BrowsePath < m.unresolved[j].New[0].BrowsePath
	})
	return m
}

// samePath reports whether two variables stand at the same place. A path that
// reads the same may differ in a namespace on the way; that is a change of the
// variable (normalized_path), not another variable.
func samePath(a, b Item) bool {
	return a.BrowsePath == b.BrowsePath || a.NormalizedPath != "" && a.NormalizedPath == b.NormalizedPath
}

// unique returns the paths that exactly one of the items has.
func unique(items []Item, path func(Item) string) map[string]int {
	out, seen := map[string]int{}, map[string]bool{}
	for i, it := range items {
		p := path(it)
		if p == "" {
			continue
		}
		if seen[p] {
			delete(out, p)
			continue
		}
		seen[p], out[p] = true, i
	}
	return out
}

// left groups the items that have no partner yet by browse path.
func left(items []Item, done []bool) map[string][]int {
	out := map[string][]int{}
	for i, it := range items {
		if !done[i] {
			out[it.BrowsePath] = append(out[it.BrowsePath], i)
		}
	}
	return out
}

// Node names a variable of one file: its node id as the server wrote it then,
// the same with the namespace URI, and its path.
type Node struct {
	NodeID     string `json:"node_id"`
	NodeIDURI  string `json:"node_id_uri"`
	BrowsePath string `json:"browse_path"`
}

func nodeOf(it Item) Node { return Node{it.NodeID, it.Key(), it.BrowsePath} }

// IDChanged is a variable that has the same path in both files and another
// node id.
type IDChanged struct {
	BrowsePath   string `json:"browse_path"`
	OldNodeID    string `json:"old_node_id"`
	NewNodeID    string `json:"new_node_id"`
	OldNodeIDURI string `json:"old_node_id_uri"`
	NewNodeIDURI string `json:"new_node_id_uri"`
}

// IDReused is a node id that names a variable with another path now.
type IDReused struct {
	NodeID        string `json:"node_id"` // as the new file writes it
	NodeIDURI     string `json:"node_id_uri"`
	OldBrowsePath string `json:"old_browse_path"`
	NewBrowsePath string `json:"new_browse_path"`
}

// Reasons of an Unresolved.
const (
	ReasonSamePath   = "same_path"    // several variables have the path, and their node ids are new
	ReasonSameNodeID = "same_node_id" // renamed, or the node id was given to another variable
)

// Unresolved are variables of both files of which it cannot be told which
// became which. That something changed is certain.
type Unresolved struct {
	Reason string `json:"reason"`
	Old    []Node `json:"old"`
	New    []Node `json:"new"`
}

// String says what is open, without the names of a sensor or a guess.
func (u Unresolved) String() string {
	if u.Reason == ReasonSameNodeID {
		return fmt.Sprintf("%s was %s, now %s: renamed, or the node id went to another variable", u.New[0].NodeID, u.Old[0].BrowsePath, u.New[0].BrowsePath)
	}
	ids := func(nodes []Node) string {
		var out []string
		for _, n := range nodes {
			out = append(out, n.NodeID)
		}
		return some(out)
	}
	return fmt.Sprintf("%s: %s -> %s: several variables have this path, so it cannot be told which got which node id", u.New[0].BrowsePath, ids(u.Old), ids(u.New))
}
