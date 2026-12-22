package snapshotfile

import (
	"testing"

	"github.com/RainerGewalt/trailsource/internal/inventory"
)

// Only CurrentWrite decides; the history, status and timestamp bits do not.
func TestKindOfAccessChanges(t *testing.T) {
	for _, tc := range []struct {
		field, old, new, want string
	}{
		{FieldAccessLevel, "3", "1", KindWriteLost},
		{FieldUserAccessLevel, "3", "1", KindWriteLost},
		{FieldAccessLevel, "3", "0", KindWriteLost},
		{FieldAccessLevel, "3", "5", KindWriteLost}, // history gained, write lost
		{FieldAccessLevel, "7", "3", KindAccess},    // history lost, write kept
		{FieldAccessLevel, "11", "3", KindAccess},   // HistoryWrite is not CurrentWrite
		{FieldAccessLevel, "1", "3", KindAccess},
		{FieldAccessLevel, "1", "0", KindAccess},
		{"data_type", "3", "1", KindChanged},
	} {
		if got := Kind(inventory.Change{Field: tc.field, Old: tc.old, New: tc.new}); got != tc.want {
			t.Errorf("%s %s -> %s: %s, want %s", tc.field, tc.old, tc.new, got, tc.want)
		}
	}
}

func TestSomeShortensLongLists(t *testing.T) {
	if got := some([]string{"a", "b", "c", "d", "e", "f", "g"}); got != "a, b, c, d, e and 2 more" {
		t.Errorf("%q", got)
	}
}

// The diagnostics are left out also when the Server object itself is the root.
func TestServerDiagnosticsAreRecognised(t *testing.T) {
	const ua = "/{http://opcfoundation.org/UA/}"
	for path, want := range map[string]bool{
		"i=85" + ua + "Server" + ua + "ServerDiagnostics" + ua + "EnabledFlag": true,
		"i=2253" + ua + "ServerDiagnostics" + ua + "EnabledFlag":               true,
		"i=2253" + ua + "ServerStatus" + ua + "State":                          false,
		"i=85/{urn:plant}Server/{urn:plant}ServerDiagnostics/{urn:plant}On":    false,
	} {
		if got := isServerDiagnostics(Item{Item: inventory.Item{NormalizedPath: path}}); got != want {
			t.Errorf("%s: %t, want %t", path, got, want)
		}
	}
}
