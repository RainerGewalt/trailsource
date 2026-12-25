package snapshotfile

import (
	"fmt"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/RainerGewalt/trailsource/internal/inventory"
)

// server builds a file from "node id=path" entries, in this order.
func server(entries ...string) *File {
	f := &File{SnapshotVersion: Version}
	for _, e := range entries {
		id, path, _ := strings.Cut(e, "=")
		kind := "s"
		if strings.Trim(id, "0123456789") == "" {
			kind = "i"
		}
		name := path[strings.LastIndex(path, ".")+1:]
		f.Items = append(f.Items, Item{Item: inventory.Item{NodeID: "ns=2;" + kind + "=" + id, NamespaceIndex: 2, NamespaceURI: "urn:t",
			BrowsePath: path, BrowseName: name, NormalizedPath: "i=85/{urn:t}" + strings.ReplaceAll(path, ".", "/{urn:t}"), DataType: "float64", AccessLevel: 1, UserAccessLevel: 1}})
	}
	return f
}

// brief writes a result in the notation of server.
func brief(d Diff) string {
	id := func(s string) string { return s[strings.LastIndex(s, "=")+1:] }
	ids := func(nodes []Node) string {
		var out []string
		for _, n := range nodes {
			out = append(out, id(n.NodeID))
		}
		slices.Sort(out)
		return strings.Join(out, ",")
	}
	var out []string
	for _, it := range d.Added {
		out = append(out, "+"+it.BrowsePath)
	}
	for _, it := range d.Removed {
		out = append(out, "-"+it.BrowsePath)
	}
	for _, c := range d.IDChanged {
		out = append(out, fmt.Sprintf("%s:%s>%s", c.BrowsePath, id(c.OldNodeID), id(c.NewNodeID)))
	}
	for _, r := range d.IDReused {
		out = append(out, fmt.Sprintf("!%s:%s>%s", id(r.NodeID), r.OldBrowsePath, r.NewBrowsePath))
	}
	for _, u := range d.Unresolved {
		out = append(out, fmt.Sprintf("?%s:%s>%s", u.Reason, ids(u.Old), ids(u.New)))
	}
	for _, c := range d.Changed {
		out = append(out, fmt.Sprintf("~%s.%s", id(c.NodeID), c.Field))
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

func TestMatch(t *testing.T) {
	for _, c := range []struct {
		name     string
		old, new []string
		want     string
	}{
		{"one more in front, numbered in order", []string{"1=A", "2=B", "3=C"}, []string{"1=N", "2=A", "3=B", "4=C"},
			"!1:A>N !2:B>A !3:C>B +N A:1>2 B:2>3 C:3>4"},
		{"the first one gone, numbered in order", []string{"1=N", "2=A", "3=B"}, []string{"1=A", "2=B"},
			"!1:N>A !2:A>B -N A:2>1 B:3>2"},
		{"two swapped", []string{"1=A", "2=B"}, []string{"1=B", "2=A"}, "!1:A>B !2:B>A A:1>2 B:2>1"},
		{"all new numbers, none reused", []string{"1=A", "2=B"}, []string{"11=A", "12=B"}, "A:1>11 B:2>12"},
		{"renamed, node ids kept", []string{"1=A", "2=B"}, []string{"1=A", "2=X"}, "~2.browse_name ~2.browse_path"},
		{"a folder renamed", []string{"1=F.A", "2=F.B"}, []string{"1=G.A", "2=G.B"}, "~1.browse_path ~2.browse_path"},
		// 2 was B and is A, so 3 proves nothing about C and X.
		{"another name while the numbers moved", []string{"1=A", "2=B", "3=C"}, []string{"1=N", "2=A", "3=X"},
			"!1:A>N !2:B>A +N -B ?same_node_id:3>3 A:1>2"},
		{"another name next to a new number", []string{"1=A", "2=B"}, []string{"2=X", "3=A"}, "?same_node_id:2>2 A:1>3"},
		// A string node id that was replaced says nothing about the others.
		{"another name next to a new string id", []string{"a=A", "b=B"}, []string{"b=X", "c=A"}, "A:a>c ~b.browse_name ~b.browse_path"},
		{"another name next to a reused string id", []string{"a=A", "b=B", "c=C"}, []string{"b=A", "c=X"}, "!b:B>A -B ?same_node_id:c>c A:a>b"},
		{"the old name on a new variable", []string{"a=A"}, []string{"a=B", "b=A"}, "!a:A>B +B A:a>b"},
		{"two with one path, both ids new", []string{"1=A", "2=A"}, []string{"3=A", "4=A"}, "?same_path:1,2>3,4"},
		{"two with one path, one id kept", []string{"1=A", "2=A"}, []string{"1=A", "5=A"}, "?same_path:2>5"},
		{"one path twice now", []string{"1=A"}, []string{"3=A", "4=A"}, "?same_path:1>3,4"},
		{"two with one path, one gone", []string{"1=A", "2=A"}, []string{"1=A"}, "-A"},
		{"two with one path, node ids kept", []string{"1=A", "2=A"}, []string{"2=A", "1=A"}, ""},
		{"one path twice, its number given on", []string{"1=A", "2=A"}, []string{"1=B", "3=A", "4=A"}, "!1:A>B +B ?same_path:1,2>3,4"},
		{"nothing in common", []string{"1=A"}, []string{"2=B"}, "+B -A"},
	} {
		if got := brief(Compare(server(c.old...), server(c.new...)).Diff); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
	}
}

// Whatever a server does with its names and node ids: every variable of either
// file stands in the result exactly once, the order of the files' items does
// not matter, and read backwards it is the same comparison.
func TestMatchLosesNoVariable(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	random := func() []string {
		var out []string
		for _, id := range rnd.Perm(6)[:1+rnd.Intn(5)] {
			out = append(out, fmt.Sprintf("%d=%c", id, 'A'+rune(rnd.Intn(5))))
		}
		return out
	}
	shuffled := func(in []string) []string {
		out := slices.Clone(in)
		rnd.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
		return out
	}
	kinds := map[string]int{}
	for n := 0; n < 5000; n++ {
		a, b := random(), random()
		oldF, newF := server(a...), server(b...)
		m := match(oldF.Items, newF.Items)
		var oldIDs, newIDs []string
		for _, p := range m.pairs {
			oldIDs, newIDs = append(oldIDs, p.old.Key()), append(newIDs, p.new.Key())
		}
		for _, it := range m.removed {
			oldIDs = append(oldIDs, it.Key())
		}
		for _, it := range m.added {
			newIDs = append(newIDs, it.Key())
		}
		for _, u := range m.unresolved {
			for _, x := range u.Old {
				oldIDs = append(oldIDs, x.NodeIDURI)
			}
			for _, x := range u.New {
				newIDs = append(newIDs, x.NodeIDURI)
			}
		}
		if !sameSet(oldIDs, keys(oldF)) || !sameSet(newIDs, keys(newF)) {
			t.Fatalf("%v -> %v: old %v, new %v", a, b, oldIDs, newIDs)
		}
		d := Compare(oldF, newF).Diff
		if again := Compare(server(shuffled(a)...), server(shuffled(b)...)).Diff; brief(again) != brief(d) {
			t.Fatalf("%v -> %v depends on the order:\n%s\n%s", a, b, brief(d), brief(again))
		}
		// Every node id with another path is named, one way or the other.
		for _, o := range oldF.Items {
			for _, w := range newF.Items {
				if o.Key() == w.Key() && o.BrowsePath != w.BrowsePath {
					named := slices.ContainsFunc(d.IDReused, func(r IDReused) bool { return r.NodeIDURI == o.Key() }) ||
						slices.ContainsFunc(d.Unresolved, func(u Unresolved) bool { return u.Reason == ReasonSameNodeID && u.Old[0].NodeIDURI == o.Key() }) ||
						slices.ContainsFunc(d.Changed, func(c Change) bool { return c.NodeIDURI == o.Key() && c.Field == "browse_path" })
					if !named {
						t.Fatalf("%v -> %v: %s is not named: %s", a, b, o.Key(), brief(d))
					}
				}
			}
		}
		back := Compare(newF, oldF).Diff
		if len(back.Added) != len(d.Removed) || len(back.Removed) != len(d.Added) || len(back.IDChanged) != len(d.IDChanged) || len(back.IDReused) != len(d.IDReused) || len(back.Unresolved) != len(d.Unresolved) || len(back.Changed) != len(d.Changed) {
			t.Fatalf("%v -> %v is another comparison backwards:\n%s\n%s", a, b, brief(d), brief(back))
		}
		for kind, n := range d.Counts() {
			kinds[kind] += n
		}
	}
	for _, kind := range []string{KindAdded, KindRemoved, KindIDChanged, KindIDReused, KindUnresolved, KindChanged} {
		if kinds[kind] == 0 {
			t.Errorf("the random servers never showed %s", kind)
		}
	}
}

func keys(f *File) []string {
	var out []string
	for _, it := range f.Items {
		out = append(out, it.Key())
	}
	return out
}

// The fields are those of the variable with the same path, not of the one that
// has the node id now. The rights as well: whether a loss is certain is
// decided for the same pairs.
func TestFieldsFollowThePath(t *testing.T) {
	oldF, newF := server("1=A", "2=B"), server("1=N", "2=A", "3=B")
	set := func(f *File, path string, edit func(*Item)) {
		for i := range f.Items {
			if f.Items[i].BrowsePath == path {
				edit(&f.Items[i])
			}
		}
	}
	set(oldF, "B", func(it *Item) { it.AccessLevel, it.UserAccessLevel = 3, 3 })
	set(newF, "A", func(it *Item) { it.DataType = "float32" })
	r := Compare(oldF, newF)
	want := []Change{
		{inventory.Change{NodeID: "ns=2;i=2", Field: "data_type", Old: "float64", New: "float32"}, "nsu=urn:t;i=2", "A", []string{KindChanged}},
		{inventory.Change{NodeID: "ns=2;i=3", Field: "access_level", Old: "3", New: "1"}, "nsu=urn:t;i=3", "B", []string{KindWriteLost}},
		{inventory.Change{NodeID: "ns=2;i=3", Field: "user_access_level", Old: "3", New: "1"}, "nsu=urn:t;i=3", "B", []string{KindWriteLost}},
	}
	if !reflect.DeepEqual(r.Diff.Changed, want) {
		t.Errorf("got %+v", r.Diff.Changed)
	}
	if n := r.Diff.Counts()[KindWriteLost]; n != 1 {
		t.Errorf("one variable lost write access, counted %d", n)
	}
	// Only the session lost it, by user name: it may have been another user.
	set(newF, "B", func(it *Item) { it.AccessLevel = 3 })
	oldF.Session, newF.Session = &Session{Auth: "username"}, &Session{Auth: "username"}
	open := LeftOpen(oldF, newF, []string{KindWriteLost})
	if len(open.Problems) != 1 || !strings.HasSuffix(open.Problems[0].Detail, ": B") || open.Unattributed[KindWriteLost] != 1 {
		t.Errorf("want B in question, and only B: %+v", open)
	}
}

// A namespace that both files use under another index changes no variable
// and is counted once, however many variables it holds.
func TestMovedNamespaceIsCountedOnce(t *testing.T) {
	at := func(index uint16, f *File) *File {
		for i := range f.Items {
			it := &f.Items[i]
			_, id, _ := strings.Cut(it.NodeID, ";")
			it.NodeID, it.NamespaceIndex = fmt.Sprintf("ns=%d;%s", index, id), index
		}
		return f
	}
	r := Compare(server("a=A", "b=B", "c=C"), at(5, server("c=C", "b=B", "a=A")))
	want := []Renumbered{{URI: "urn:t", OldIndex: 2, NewIndex: 5}}
	if !r.Diff.Empty() || !reflect.DeepEqual(r.Namespaces.Renumbered, want) || r.Counts()[KindNSIndex] != 1 {
		t.Errorf("want no changed variable and one moved namespace: %s, %+v, counted %d", brief(r.Diff), r.Namespaces, r.Counts()[KindNSIndex])
	}
	same := Compare(server("a=A", "b=B", "c=C"), server("c=C", "b=B", "a=A"))
	if n, listed := same.Counts()[KindNSIndex]; n != 0 || !listed || len(same.Namespaces.Renumbered) != 0 {
		t.Errorf("another order alone: counted %d (listed: %v), %+v", n, listed, same.Namespaces)
	}
}
