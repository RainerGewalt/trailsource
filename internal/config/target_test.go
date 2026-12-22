package config

import (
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
