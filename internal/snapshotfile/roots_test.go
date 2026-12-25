package snapshotfile

import (
	"reflect"
	"strings"
	"testing"

	"github.com/RainerGewalt/trailsource/internal/inventory"
)

// Roots are the same place only when the namespace URI is all that differs and
// the two namespaces do not exist side by side.
func TestExchangedRoots(t *testing.T) {
	file := func(roots string, uris ...string) *File {
		f := &File{SnapshotVersion: Version, BrowseRoots: strings.Fields(roots)}
		for _, u := range uris {
			uri, folder, _ := strings.Cut(u, " below ")
			f.Items = append(f.Items, Item{Item: inventory.Item{NodeID: "ns=2;s=X", NamespaceURI: uri, NormalizedPath: "i=85/{" + folder + "}F/{" + uri + "}X"}})
		}
		return f
	}
	ab := []Exchanged{{"urn:a", "urn:b"}}
	for _, c := range []struct {
		name     string
		old, new *File
		want     []Exchanged
	}{
		{"another URI", file("nsu=urn:a;s=P", "urn:a"), file("nsu=urn:b;s=P", "urn:b"), ab},
		{"two roots in one namespace", file("nsu=urn:a;s=P nsu=urn:a;s=Q", "urn:a"), file("nsu=urn:b;s=P nsu=urn:b;s=Q", "urn:b"), ab},
		{"next to a root that stayed", file("i=2253 nsu=urn:a;s=P", "urn:a"), file("i=2253 nsu=urn:b;s=P", "urn:b"), ab},
		{"variables in a namespace that stayed", file("nsu=urn:a;s=P", "urn:c"), file("nsu=urn:b;s=P", "urn:c"), ab},
		{"two namespaces", file("nsu=urn:a;s=P nsu=urn:c;s=Q", "urn:a"), file("nsu=urn:b;s=P nsu=urn:d;s=Q", "urn:b"), []Exchanged{{"urn:a", "urn:b"}, {"urn:c", "urn:d"}}},
		{"everything below is gone", file("nsu=urn:a;s=P", "urn:a"), file("nsu=urn:b;s=P"), ab},

		{"the same roots", file("nsu=urn:a;s=P", "urn:a"), file("nsu=urn:a;s=P", "urn:a"), nil},
		{"another node as well", file("nsu=urn:a;s=P", "urn:a"), file("nsu=urn:b;s=Q", "urn:b"), nil},
		{"one more root", file("nsu=urn:a;s=P", "urn:a"), file("nsu=urn:b;s=P nsu=urn:b;s=Q", "urn:b"), nil},
		{"another order", file("nsu=urn:a;s=P nsu=urn:a;s=Q", "urn:a"), file("nsu=urn:b;s=Q nsu=urn:b;s=P", "urn:b"), nil},
		{"index against URI", file("ns=2;s=P", "urn:a"), file("nsu=urn:a;s=P", "urn:a"), nil},
		{"another index", file("ns=2;s=P", "urn:a"), file("ns=3;s=P", "urn:a"), nil},
		{"one URI for two", file("nsu=urn:a;s=P nsu=urn:c;s=Q", "urn:a"), file("nsu=urn:b;s=P nsu=urn:b;s=Q", "urn:b"), nil},
		{"two URIs for one", file("nsu=urn:a;s=P nsu=urn:a;s=Q", "urn:a"), file("nsu=urn:b;s=P nsu=urn:d;s=Q", "urn:b"), nil},
		{"two machines, swapped", file("nsu=urn:a;s=P nsu=urn:b;s=P", "urn:a"), file("nsu=urn:b;s=P nsu=urn:a;s=P", "urn:b"), nil},
		{"the old namespace is still there", file("nsu=urn:a;s=P", "urn:a"), file("nsu=urn:b;s=P", "urn:b", "urn:a"), nil},
		{"the new one was there before", file("nsu=urn:a;s=P", "urn:a", "urn:b"), file("nsu=urn:b;s=P", "urn:b"), nil},
		{"the old one is still on the way", file("nsu=urn:a;s=P", "urn:a"), file("nsu=urn:b;s=P", "urn:b below urn:a"), nil},
		{"nothing in either file", file("nsu=urn:a;s=P"), file("nsu=urn:b;s=P"), nil},
	} {
		if got := ExchangedRoots(c.old, c.new); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// A path that changed in more than the namespace keeps its own line.
func TestOnlyNamespace(t *testing.T) {
	id := IDChanged{OldNodeIDURI: "nsu=urn:a;i=1", NewNodeIDURI: "nsu=urn:b;i=1"}
	for _, c := range []struct {
		field, old, new string
		id              IDChanged
		want            bool
	}{
		{FieldNormalizedPath, "nsu=urn:a;s=P/{urn:a}F/{urn:a}X", "nsu=urn:b;s=P/{urn:b}F/{urn:b}X", id, true},
		{FieldNormalizedPath, "i=85/{urn:c}F/{urn:a}X", "i=85/{urn:c}F/{urn:b}X", id, true},
		{FieldNormalizedPath, "i=85/{urn:c}F/{urn:a}X", "i=85/{urn:d}F/{urn:b}X", id, false},
		{FieldNormalizedPath, "i=85/{urn:a}F/{urn:a}X", "i=85/{urn:b}F/{urn:a}X", id, false},
		{FieldNormalizedPath, "i=85/{urn:a}F/{urn:c}X", "i=85/{urn:b}F/{urn:c}X", IDChanged{}, false},
		{"browse_path", "F.X", "F.X", id, false},
	} {
		change := Change{Change: inventory.Change{Field: c.field, Old: c.old, New: c.new}, NodeIDURI: "nsu=urn:b;i=1"}
		if _, got := change.OnlyNamespace(c.id); got != c.want {
			t.Errorf("%s %s -> %s: %v, want %v", c.field, c.old, c.new, got, c.want)
		}
	}
}
