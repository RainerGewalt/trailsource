package snapshotfile

import (
	"strings"
	"testing"

	"github.com/RainerGewalt/trailsource/internal/inventory"
)

// Only CurrentRead and CurrentWrite decide; the history, status and timestamp
// bits do not. A level can lose both rights at once.
func TestKindOfAccessChanges(t *testing.T) {
	for _, tc := range []struct {
		field, old, new, want string
	}{
		{FieldAccessLevel, "3", "1", KindWriteLost},
		{FieldUserAccessLevel, "3", "1", KindWriteLost},
		{FieldAccessLevel, "3", "0", KindReadLost + "," + KindWriteLost},
		{FieldAccessLevel, "1", "0", KindReadLost},
		{FieldUserAccessLevel, "1", "0", KindReadLost},
		{FieldAccessLevel, "3", "2", KindReadLost},  // write kept
		{FieldAccessLevel, "1", "2", KindReadLost},  // write gained
		{FieldAccessLevel, "5", "4", KindReadLost},  // HistoryRead is not CurrentRead
		{FieldAccessLevel, "5", "1", KindAccess},    // history lost, read kept
		{FieldAccessLevel, "0", "1", KindAccess},    // read gained
		{FieldAccessLevel, "3", "5", KindWriteLost}, // history gained, write lost
		{FieldAccessLevel, "7", "3", KindAccess},    // history lost, write kept
		{FieldAccessLevel, "11", "3", KindAccess},   // HistoryWrite is not CurrentWrite
		{FieldAccessLevel, "1", "3", KindAccess},
		{"data_type", "3", "1", KindChanged},
	} {
		if got := strings.Join(Kinds(inventory.Change{Field: tc.field, Old: tc.old, New: tc.new}), ","); got != tc.want {
			t.Errorf("%s %s -> %s: %s, want %s", tc.field, tc.old, tc.new, got, tc.want)
		}
	}
}

func TestRights(t *testing.T) {
	for level, want := range map[uint8]string{0: "--", 1: "r-", 2: "-w", 3: "rw", 4: "--", 5: "r-", 8: "--", 0x7f: "rw"} {
		if got := Rights(level); got != want {
			t.Errorf("%d: %s, want %s", level, got, want)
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
