package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RainerGewalt/trailsource/internal/snapshotfile"
)

const sdkDiagnosticsURI = "http://opcfoundation.org/UA/Diagnostics"

// serverItem is a variable of the server's own administration as the OPC UA
// .NET Standard stack creates it: below the Server object, in the namespace of
// that stack, numbered from another value at every start.
func serverItem(number int, name string) snapshotfile.Item {
	const seg = "/{http://opcfoundation.org/UA/}"
	it := fixtureItem(2, sdkDiagnosticsURI, name, "Boolean", -1, ud())
	it.NodeID = fmt.Sprintf("ns=2;i=%d", number)
	it.BrowsePath = "Objects.Server.ServerConfiguration." + name
	it.NormalizedPath = "i=85" + seg + "Server" + seg + "ServerConfiguration" + seg + name
	return it
}

func diffItems(t *testing.T, oldItems, newItems []snapshotfile.Item, args ...string) (diffOutput, int) {
	t.Helper()
	dir := t.TempDir()
	for name, items := range map[string][]snapshotfile.Item{"old.json": oldItems, "new.json": newItems} {
		if err := snapshotfile.Write(filepath.Join(dir, name), fixtureFile(items...)); err != nil {
			t.Fatal(err)
		}
	}
	var stdout, stderr bytes.Buffer
	code := runDiff(append(append([]string{"--json"}, args...), filepath.Join(dir, "old.json"), filepath.Join(dir, "new.json")), &stdout, &stderr)
	var out diffOutput
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil || out.Diff == nil {
		t.Fatalf("exit %d, no comparison: %v %s %s", code, err, stdout.String(), stderr.String())
	}
	return out, code
}

// A restart gives these variables other numbers, by chance also one that
// another of them had. That is no change of the interface, but it is named.
func TestDiffServerNumbersItsOwnNodesAnew(t *testing.T) {
	plant := baseItems(3, plantURI)
	before := append(plant, serverItem(5000, "HasSecureElement"), serverItem(5001, "SupportsTransactions"), serverItem(5002, "ProductUri"))
	cases := []struct {
		name    string
		after   []snapshotfile.Item
		code    int
		added   int
		removed int
		fields  string
		noted   string
	}{
		{"other numbers", []snapshotfile.Item{serverItem(7000, "HasSecureElement"), serverItem(7001, "SupportsTransactions"), serverItem(7002, "ProductUri")}, 0, 0, 0, "", "3 variable(s)"},
		{"overlapping numbers", []snapshotfile.Item{serverItem(5001, "HasSecureElement"), serverItem(5002, "SupportsTransactions"), serverItem(5003, "ProductUri")}, 0, 0, 0, "", "3 variable(s)"},
		{"the same numbers", []snapshotfile.Item{serverItem(5000, "HasSecureElement"), serverItem(5001, "SupportsTransactions"), serverItem(5002, "ProductUri")}, 0, 0, 0, "", ""},
		{"one gone", []snapshotfile.Item{serverItem(7000, "HasSecureElement"), serverItem(7001, "SupportsTransactions")}, 1, 0, 1, "", "2 variable(s)"},
		{"one new", []snapshotfile.Item{serverItem(7000, "HasSecureElement"), serverItem(7001, "SupportsTransactions"), serverItem(7002, "ProductUri"), serverItem(7003, "ApplicationUri")}, 1, 1, 0, "", "3 variable(s)"},
		{"one gone, one new with its number", []snapshotfile.Item{serverItem(5001, "HasSecureElement"), serverItem(5003, "SupportsTransactions"), serverItem(5002, "ApplicationUri")}, 1, 1, 1, "", "2 variable(s)"},
		{"another data type", func() []snapshotfile.Item {
			it := serverItem(7001, "SupportsTransactions")
			it.DataType = "String"
			return []snapshotfile.Item{serverItem(7000, "HasSecureElement"), it, serverItem(7002, "ProductUri")}
		}(), 1, 0, 0, "data_type", "3 variable(s)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, code := diffItems(t, before, append(baseItems(3, plantURI), c.after...))
			if code != c.code {
				t.Fatalf("exit %d, want %d: %+v", code, c.code, out.Counts)
			}
			var fields []string
			for _, ch := range out.Diff.Changed {
				fields = append(fields, ch.Field)
			}
			if len(out.Diff.Added) != c.added || len(out.Diff.Removed) != c.removed || strings.Join(fields, ",") != c.fields || len(out.Diff.IDChanged)+len(out.Diff.IDReused)+len(out.Diff.Unresolved) != 0 {
				t.Errorf("want %d added, %d removed, fields %q and no node ids: %+v", c.added, c.removed, c.fields, out.Diff)
			}
			note := ""
			for _, n := range out.Notes {
				if strings.Contains(n, sdkDiagnosticsURI) {
					note = n
				}
			}
			if (note == "") != (c.noted == "") || !strings.Contains(note, c.noted) {
				t.Errorf("note %q, want one with %q", note, c.noted)
			}
		})
	}
}

// Negative control: the same new numbers anywhere else stay a change, also
// below the Server object. A client may have stored those node ids.
func TestDiffOtherNodesKeepIDChanged(t *testing.T) {
	items := func(uri string, first int) []snapshotfile.Item {
		a, b := serverItem(first, "HasSecureElement"), serverItem(first+1, "SupportsTransactions")
		a.NamespaceURI, b.NamespaceURI = uri, uri
		return []snapshotfile.Item{a, b}
	}
	for _, uri := range []string{plantURI, "http://opcfoundation.org/UA/", sdkDiagnosticsURI + "/Vendor"} {
		out, code := diffItems(t, items(uri, 5000), items(uri, 7000))
		if code != 1 || len(out.Diff.IDChanged) != 2 {
			t.Errorf("%s: exit %d, %d id_changed, want 1 and 2", uri, code, len(out.Diff.IDChanged))
		}
	}
	// elsewhere in the address space, and with names instead of numbers
	elsewhere, named := items(sdkDiagnosticsURI, 7000), items(sdkDiagnosticsURI, 7000)
	elsewhereBefore, namedBefore := items(sdkDiagnosticsURI, 5000), items(sdkDiagnosticsURI, 5000)
	for i := range elsewhere {
		for _, it := range []*snapshotfile.Item{&elsewhere[i], &elsewhereBefore[i]} {
			it.BrowsePath = strings.Replace(it.BrowsePath, "Objects.Server.", "Objects.Plant.", 1)
			it.NormalizedPath = strings.Replace(it.NormalizedPath, "}Server/", "}Plant/", 1)
		}
		named[i].NodeID, namedBefore[i].NodeID = fmt.Sprintf("ns=2;s=new.%d", i), fmt.Sprintf("ns=2;s=old.%d", i)
	}
	for name, c := range map[string][2][]snapshotfile.Item{
		// the standard's own node ids are known to clients
		"into the namespace":   {items("http://opcfoundation.org/UA/", 5000), items(sdkDiagnosticsURI, 7000)},
		"out of the namespace": {items(sdkDiagnosticsURI, 5000), items("http://opcfoundation.org/UA/", 7000)},
		"not below Server":     {elsewhereBefore, elsewhere},
		"names, not numbers":   {namedBefore, named},
	} {
		out, code := diffItems(t, c[0], c[1])
		if code != 1 || len(out.Diff.IDChanged) != 2 {
			t.Errorf("%s: exit %d, %d id_changed, want 1 and 2", name, code, len(out.Diff.IDChanged))
		}
	}
}
