package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestForBrowseTakesTheDefaultsOfAFile(t *testing.T) {
	c, err := ForBrowse(BrowseTarget{Endpoint: "opc.tcp://192.0.2.10:4840/plc"})
	if err != nil {
		t.Fatal(err)
	}
	file, err := Parse([]byte("site: s\nline: l\ndevice: d\nsource:\n  endpoint: opc.tcp://192.0.2.10:4840/plc\n"))
	if err != nil {
		t.Fatal(err)
	}
	a, b := c.Source, file.Source
	if a.Endpoint != b.Endpoint || a.Auth != b.Auth || a.SecurityPolicy != b.SecurityPolicy || a.SecurityMode != b.SecurityMode ||
		a.MaxDepth != b.MaxDepth || strings.Join(a.BrowseRoots, ",") != strings.Join(b.BrowseRoots, ",") || a.BrowseTimeoutS != b.BrowseTimeoutS {
		t.Fatalf("command line %+v\nfile         %+v", a, b)
	}
	if a.ID != "192-0-2-10-4840" || a.MaxNodes != BrowseMaxNodes {
		t.Fatalf("id %q max_nodes %d", a.ID, a.MaxNodes)
	}
}

func TestForBrowseTakesTheLimits(t *testing.T) {
	c, err := ForBrowse(BrowseTarget{Endpoint: "opc.tcp://plc:4840", Roots: []string{"nsu=urn:x;s=Plant"}, MaxDepth: 4, MaxNodes: 7, Timeout: 1500 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if s := c.Source; s.MaxDepth != 4 || s.MaxNodes != 7 || s.BrowseTimeoutS != 2 || s.BrowseRoots[0] != "nsu=urn:x;s=Plant" {
		t.Fatalf("%+v", s)
	}
}

// The endpoint is written into the snapshot file, so a password in it is
// refused, and no message repeats it.
func TestForBrowseRefusesCredentialsAndOtherAddresses(t *testing.T) {
	for _, endpoint := range []string{"opc.tcp://user:geheim@plc:4840", "opc.tcp://user:geheim@plc:bad port", "http://user:geheim@plc", "opc.tcp://", "plc:4840", ""} {
		_, err := ForBrowse(BrowseTarget{Endpoint: endpoint})
		if err == nil {
			t.Errorf("%q is accepted", endpoint)
		} else if strings.Contains(err.Error(), "geheim") {
			t.Errorf("the message repeats the password: %v", err)
		}
	}
}

func write(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// A browse needs the server only. A recording also needs the names that every
// record carries, so run still refuses such a file.
func TestLoadForBrowseNeedsTheSourceOnly(t *testing.T) {
	short := write(t, "source:\n  endpoint: opc.tcp://192.0.2.10:4840\n")
	c, _, err := LoadForBrowse(short, BrowseTarget{})
	if err != nil {
		t.Fatal(err)
	}
	if c.Source.ID != "192-0-2-10-4840" || c.Source.MaxNodes != BrowseMaxNodes || c.Source.MaxDepth != 16 {
		t.Errorf("id %q max_nodes %d max_depth %d", c.Source.ID, c.Source.MaxNodes, c.Source.MaxDepth)
	}
	if _, _, err := Load(short); err == nil || !strings.Contains(err.Error(), "site") {
		t.Errorf("Load accepts a file without site: %v", err)
	}
	if _, _, err := LoadForBrowse(write(t, "source:\n  auth: username\n"), BrowseTarget{}); err == nil {
		t.Error("a file without an endpoint is accepted")
	}
}

func TestLoadForBrowseTakesTheCommandLineFirst(t *testing.T) {
	file := write(t, "site: s\nline: l\ndevice: d\nsource:\n  endpoint: opc.tcp://192.0.2.10:4840\n  browse_roots: [\"i=85\"]\n  max_depth: 5\n")
	c, _, err := LoadForBrowse(file, BrowseTarget{})
	if err != nil {
		t.Fatal(err)
	}
	run, _, err := Load(file)
	if err != nil {
		t.Fatal(err)
	}
	if c.Source.MaxDepth != 5 || c.Source.MaxNodes != run.Source.MaxNodes || c.Source.ID != run.Source.ID {
		t.Errorf("a complete file: browse %+v\nrun %+v", c.Source, run.Source)
	}
	c, _, err = LoadForBrowse(file, BrowseTarget{Roots: []string{"ns=2;s=Plant"}, MaxDepth: 3, MaxNodes: 7, Timeout: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if s := c.Source; s.MaxDepth != 3 || s.MaxNodes != 7 || s.BrowseTimeoutS != 60 || strings.Join(s.BrowseRoots, ",") != "ns=2;s=Plant" {
		t.Errorf("%+v", s)
	}
}
