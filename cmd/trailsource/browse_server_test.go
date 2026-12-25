package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gopcua/opcua/id"
	"github.com/gopcua/opcua/server"
	"github.com/gopcua/opcua/ua"

	"github.com/RainerGewalt/trailsource/internal/snapshotfile"
)

const serverURI = "urn:example:plant"

// plantSpace is a namespace whose answers to single attribute reads a test
// can replace: by "node/attribute", or by "node/*" for every attribute that a
// variable has beyond its class and name.
type plantSpace struct {
	*server.NodeNameSpace
	status map[string]ua.StatusCode
	level  map[string]byte // access levels by "node/attribute"; 3 for all others
}

func (p *plantSpace) Attribute(n *ua.NodeID, a ua.AttributeID) *ua.DataValue {
	value := func(v any) *ua.DataValue {
		return &ua.DataValue{EncodingMask: ua.DataValueValue, Value: ua.MustVariant(v)}
	}
	if a != ua.AttributeIDNodeClass && a != ua.AttributeIDBrowseName {
		for _, key := range []string{n.StringID() + "/" + strings.TrimPrefix(a.String(), "AttributeID"), n.StringID() + "/*"} {
			if st, set := p.status[key]; set {
				return &ua.DataValue{EncodingMask: ua.DataValueStatusCode, Status: st}
			}
		}
	}
	switch a {
	case ua.AttributeIDAccessLevel, ua.AttributeIDUserAccessLevel:
		if l, set := p.level[n.StringID()+"/"+strings.TrimPrefix(a.String(), "AttributeID")]; set {
			return value(l)
		}
		return value(byte(3))
	case ua.AttributeIDDataType:
		return value(ua.NewNumericNodeID(0, id.Double))
	case ua.AttributeIDValueRank:
		if n.StringID() == "Zones" {
			return value(int32(1))
		}
		return value(int32(-1))
	case ua.AttributeIDArrayDimensions:
		if n.StringID() == "Zones" {
			return value([]uint32{4})
		}
		return value([]uint32{})
	}
	return p.NodeNameSpace.Attribute(n, a)
}

// startPlant (extra "Zones": an array of four values) starts an OPC UA server on a free local port: the variable Plant
// below Objects, with the variables Pressure, Temp and the extra ones below it.
func startPlant(t *testing.T, uri string, status map[string]ua.StatusCode, extra ...string) string {
	t.Helper()
	return startPlantWith(t, uri, plantSpace{status: status}, nil, extra...)
}

// startPlantWith is startPlant with access levels, and with other namespaces
// registered before the plant's.
func startPlantWith(t *testing.T, uri string, answers plantSpace, before []string, extra ...string) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	s := server.New(server.EnableSecurity("None", ua.MessageSecurityModeNone), server.EnableAuthMode(ua.UserTokenTypeAnonymous), server.EndPoint("127.0.0.1", port))
	for _, other := range before {
		server.NewNodeNameSpace(s, other)
	}
	ns := server.NewNodeNameSpace(s, uri)
	plant := ns.AddNewVariableStringNode("Plant", 1.0)
	for _, name := range append([]string{"Pressure", "Temp"}, extra...) {
		plant.AddRef(ns.AddNewVariableStringNode(name, 1.0), id.HasComponent, true)
	}
	std, err := s.Namespace(0)
	if err != nil {
		t.Fatal(err)
	}
	std.Objects().AddRef(plant, id.HasComponent, true)
	for i, n := range s.Namespaces() {
		if n == server.NameSpace(ns) {
			s.Namespaces()[i] = &plantSpace{NodeNameSpace: ns, status: answers.status, level: answers.level}
		}
	}
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return "opc.tcp://" + l.Addr().String()
}

const plantRoot = "nsu=" + serverURI + ";s=Plant"

// snapshotOf runs browse as a user does and returns the file it wrote.
func snapshotOf(t *testing.T, args ...string) (path string, f *snapshotfile.File, output string) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "s.json")
	stdout, stderr, code := runCLI(t, ".", append([]string{"browse", "--snapshot-out", path}, args...)...)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	f, err := snapshotfile.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	return path, f, stdout + stderr
}

// What the browse saw, and what it could not see, reaches the file: every
// check of diff rests on these members.
func TestBrowseWritesWhatItSaw(t *testing.T) {
	addr := startPlant(t, serverURI, map[string]ua.StatusCode{"Temp/DataType": ua.StatusBadUserAccessDenied, "Pressure/AccessLevel": ua.StatusBadInternalError})
	full, f, _ := snapshotOf(t, addr, "--root", plantRoot, "--max-depth", "5", "--max-nodes", "7")
	if f.Truncated || f.DepthLimited == nil || *f.DepthLimited || f.BrowseLimits != (snapshotfile.Limits{MaxDepth: 5, MaxNodes: 7}) || len(f.Items) != 3 || f.Session == nil || f.Session.Auth != "anonymous" {
		t.Errorf("%+v", f)
	}
	if !slices.Equal(f.Skipped, []string{"Plant.Temp"}) {
		t.Errorf("skipped %v, want the variable whose data type was denied", f.Skipped)
	}
	for _, it := range f.Items {
		if it.ValueRank == nil || *it.ValueRank != -1 || it.ArrayDimensions == nil {
			t.Errorf("%s has no array form: %+v", it.BrowsePath, it)
		}
		if want := it.BrowsePath == "Plant.Pressure"; slices.Contains(it.AccessUnread, snapshotfile.FieldAccessLevel) != want {
			t.Errorf("%s: access_unread %v", it.BrowsePath, it.AccessUnread)
		}
	}
	cut, f, _ := snapshotOf(t, addr, "--root", plantRoot, "--max-nodes", "2")
	if !f.Truncated || len(f.Items) != 2 {
		t.Errorf("max_nodes 2: truncated %t with %d items", f.Truncated, len(f.Items))
	}
	flat, f, _ := snapshotOf(t, addr, "--root", plantRoot, "--max-depth", "1")
	if f.DepthLimited == nil || !*f.DepthLimited {
		t.Errorf("max_depth 1 was reached and is not named: %+v", f)
	}
	for _, other := range []string{cut, flat} {
		if _, _, code := runDiffFiles(full, other); code != 2 {
			t.Errorf("diff against an incomplete snapshot: exit %d, want 2", code)
		}
	}
}

// Rights taken away on a running server, from the server's answer to the exit
// code of diff.
func TestLostRightsOfARunningServer(t *testing.T) {
	at := func(level map[string]byte, before ...string) string {
		path, _, _ := snapshotOf(t, startPlantWith(t, serverURI, plantSpace{level: level}, before), "--root", plantRoot)
		return path
	}
	open := at(nil)
	closed := map[string]byte{"Temp/AccessLevel": 0, "Temp/UserAccessLevel": 0}
	for _, c := range []struct {
		name     string
		old, new string
		code     int
		want     string
	}{
		{"nobody may read or write", open, at(closed), 1, "exit 1: read_lost, write_lost"},
		{"this session may not read", open, at(map[string]byte{"Temp/UserAccessLevel": 2}), 1, "exit 1: read_lost"},
		{"this session may not write", open, at(map[string]byte{"Temp/UserAccessLevel": 1}), 1, "exit 1: write_lost"},
		{"the rights are back", at(closed), open, 0, "exit 0: none of these is in --fail-on"},
		{"another index", open, at(nil, "urn:example:options"), 1, " index: 1 -> 2 (ns_index)\n\n1 ns_index\nexit 1: ns_index\n"},
		{"another index and no right to read", open, at(closed, "urn:example:options"), 1, "exit 1: ns_index, read_lost, write_lost"},
	} {
		t.Run(c.name, func(t *testing.T) {
			stdout, stderr, code := runDiffFiles(c.old, c.new)
			if code != c.code || !strings.Contains(stdout, c.want) {
				t.Errorf("exit %d, want %d and %q:\n%s%s", code, c.code, c.want, stdout, stderr)
			}
			moved := strings.Contains(stdout, "note the namespace "+serverURI+" moved from index 1 to 2")
			if moved != strings.HasPrefix(c.name, "another index") {
				t.Errorf("namespace note %t:\n%s", moved, stdout)
			}
		})
	}
}

// The list shows the rights the session has, not a guess: a variable without
// a right is no "r", and one whose rights the server did not return is no
// "--". With and without a snapshot, in text and in --json.
func TestBrowseShowsRights(t *testing.T) {
	addr := startPlantWith(t, serverURI, plantSpace{
		status: map[string]ua.StatusCode{"Hidden/UserAccessLevel": ua.StatusBadInternalError},
		level: map[string]byte{"Temp/UserAccessLevel": 1, "Pressure/UserAccessLevel": 0, "Order/UserAccessLevel": 2,
			"History/UserAccessLevel": 4},
	}, []string{"urn:example:options"}, "Order", "Hidden", "History")
	for _, more := range [][]string{nil, {"--snapshot-out", filepath.Join(t.TempDir(), "s.json")}} {
		stdout, stderr, code := runCLI(t, ".", append([]string{"browse", addr, "--root", plantRoot}, more...)...)
		if code != 0 {
			t.Fatalf("exit %d: %s", code, stderr)
		}
		for name, rights := range map[string]string{"Plant": "rw", "Plant.Temp": "r-", "Plant.Pressure": "--", "Plant.Order": "-w", "Plant.Hidden": "??", "Plant.History": "--"} {
			node := name[strings.LastIndex(name, ".")+1:]
			found := false
			for _, line := range strings.Split(stdout, "\n") {
				f := strings.Fields(line)
				found = found || len(f) == 4 && f[0] == rights && f[2] == name && f[3] == "nsu="+serverURI+";s="+node
			}
			if !found {
				t.Errorf("no line with %s for %s:\n%s", rights, name, stdout)
			}
		}
		for _, want := range []string{"namespace    2 " + serverURI + " (6 variables)", "2 node(s) are writable", "3 node(s) cannot be read by this session", "1 node(s) are marked ??"} {
			if !strings.Contains(stdout, want) {
				t.Errorf("want %q:\n%s", want, stdout)
			}
		}
	}
	stdout, _, _ := runCLI(t, ".", "browse", addr, "--root", plantRoot, "--json")
	var doc struct {
		Unread map[string][]string `json:"access_unread"`
	}
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil || len(doc.Unread) != 1 || !slices.Equal(doc.Unread["ns=2;s=Hidden"], []string{snapshotfile.FieldUserAccessLevel}) {
		t.Errorf("--json: %v %v", err, doc.Unread)
	}
}

// Someone who does not know the server yet finds the node id for --root in
// the output, and a wrong --root says where to look.
func TestBrowseLeadsToTheRoot(t *testing.T) {
	addr := startPlant(t, serverURI, nil)
	stdout, stderr, code := runCLI(t, ".", "browse", addr, "--root", "i=84", "--max-depth", "3")
	if code != 0 || !strings.Contains(stdout, "objects below the root; --root <node id> browses one of them only:") ||
		!regexp.MustCompile(`(?m)^ +\d+ variables in Root\.Objects +i=85$`).MatchString(stdout) {
		t.Errorf("exit %d:\n%s%s", code, stdout, stderr)
	}
	for _, c := range []struct {
		root string
		code int
		want string
	}{
		{"Plant", 2, `--root "Plant" is not a node id; it looks like nsu=`},
		{"nsu=" + serverURI + ";s=Plan", 1, "without a root, browse lists the server's namespaces and objects"},
		{"nsu=urn:example:plan;s=Plant", 1, "without a root, browse lists the server's namespaces and objects"},
	} {
		if _, stderr, code := runCLI(t, ".", "browse", addr, "--root", c.root); code != c.code || !strings.Contains(stderr, c.want) || strings.Contains(stderr, "browse: browse: ") {
			t.Errorf("--root %s: exit %d\n%s", c.root, code, stderr)
		}
	}
}

// --wait bridges the start of a server and gives up after the limit.
func TestBrowseWaitsForTheServer(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	free := "opc.tcp://" + l.Addr().String()
	l.Close()
	started := time.Now()
	_, stderr, code := runCLI(t, ".", "browse", free, "--wait", "1500ms")
	if took := time.Since(started); code != 1 || !strings.Contains(stderr, "browse: --wait: no answer within 1.5s") || took < 400*time.Millisecond || took > 10*time.Second {
		t.Errorf("nobody there: exit %d after %s\n%s", code, took, stderr)
	}
	if _, stderr, code := runCLI(t, ".", "browse", free, "--wait", "-1s"); code != 2 {
		t.Errorf("negative: exit %d\n%s", code, stderr)
	}

	// A server that is up after the first attempt: the port refuses first.
	addr := startPlant(t, serverURI, nil)
	late, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	refused := make(chan struct{})
	go func() {
		c, err := late.Accept() // the first attempt ends without an answer
		if err == nil {
			c.Close()
		}
		close(refused)
		for {
			c, err := late.Accept()
			if err != nil {
				return
			}
			up, err := net.Dial("tcp", strings.TrimPrefix(addr, "opc.tcp://"))
			if err != nil {
				c.Close()
				return
			}
			go func() { _, _ = io.Copy(up, c); up.Close() }()
			go func() { _, _ = io.Copy(c, up); c.Close() }()
		}
	}()
	defer late.Close()
	stdout, stderr, code := runCLI(t, ".", "browse", "opc.tcp://"+late.Addr().String(), "--wait", "20s", "--root", plantRoot)
	<-refused
	if code != 0 || !strings.Contains(stdout, "variables    3 ") {
		t.Errorf("a server that starts late: exit %d\n%s%s", code, stdout, stderr)
	}
}

// An attribute the server fails to return never reads as "no change", and
// never as a change.
func TestFailedReadsAreNeitherChangeNorAllClear(t *testing.T) {
	good, _, _ := snapshotOf(t, startPlant(t, serverURI, nil), "--root", plantRoot)
	if out, _, code := runDiffFiles(good, good); code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	for _, c := range []struct {
		name   string
		status map[string]ua.StatusCode
		back   int // exit code when the failed read is in the old file
	}{
		{"array form", map[string]ua.StatusCode{"Temp/ValueRank": ua.StatusBadInternalError}, 2},
		// the new file shows that writing is allowed, so nothing was lost
		{"rights", map[string]ua.StatusCode{"Temp/AccessLevel": ua.StatusBadInternalError}, 0},
		{"data type of a node", map[string]ua.StatusCode{"Temp/DataType": ua.StatusBadUserAccessDenied}, 2},
		{"data type of the root", map[string]ua.StatusCode{"Plant/DataType": ua.StatusBadUserAccessDenied}, 2},
		{"everything of the root", map[string]ua.StatusCode{"Plant/*": ua.StatusBadInternalError}, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			bad, _, _ := snapshotOf(t, startPlant(t, serverURI, c.status), "--root", plantRoot)
			if out, errOut, code := runDiffFiles(good, bad); code != 2 {
				t.Errorf("exit %d, want 2:\n%s%s", code, out, errOut)
			}
			if out, errOut, code := runDiffFiles(bad, good); code != c.back {
				t.Errorf("failed read in the old file: exit %d, want %d:\n%s%s", code, c.back, out, errOut)
			}
		})
	}
}

// The size of an array is optional, so a server without the attribute is no
// reason to doubt. One that has it and fails to return it is, also when it
// fails both times.
func TestFailedReadOfAnArraySize(t *testing.T) {
	for _, c := range []struct {
		name   string
		status map[string]ua.StatusCode
		code   int
	}{
		{"read", nil, 0},
		{"failed", map[string]ua.StatusCode{"Zones/ArrayDimensions": ua.StatusBadInternalError}, 2},
		{"attribute not there", map[string]ua.StatusCode{"Zones/ArrayDimensions": ua.StatusBadAttributeIDInvalid}, 0},
		{"failed for a single value", map[string]ua.StatusCode{"Temp/ArrayDimensions": ua.StatusBadInternalError}, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			addr := startPlant(t, serverURI, c.status, "Zones")
			a, _, _ := snapshotOf(t, addr, "--root", plantRoot)
			b, _, _ := snapshotOf(t, addr, "--root", plantRoot)
			if out, stderr, code := runDiffFiles(a, b); code != c.code || (code == 2) != strings.Contains(out, "undecided (shape_unread)") {
				t.Errorf("exit %d, want %d:\n%s%s", code, c.code, out, stderr)
			}
		})
	}
}

// A node below two browse roots is listed below the first. The same roots in
// another order are no change of the server.
func TestNestedRootsInAnotherOrderAreRefused(t *testing.T) {
	addr := startPlant(t, serverURI, nil)
	a, _, _ := snapshotOf(t, addr, "--root", "i=85", "--root", plantRoot)
	b, _, _ := snapshotOf(t, addr, "--root", plantRoot, "--root", "i=85")
	if out, stderr, code := runDiffFiles(a, b); code != 2 || !strings.Contains(stderr, "not comparable (browse_roots)") || !strings.Contains(stderr, "another order") {
		t.Errorf("exit %d:\n%s%s", code, out, stderr)
	}
	c, _, _ := snapshotOf(t, addr, "--root", "nsu="+serverURI+";s=Temp", "--root", "nsu="+serverURI+";s=Pressure")
	d, _, _ := snapshotOf(t, addr, "--root", "nsu="+serverURI+";s=Pressure", "--root", "nsu="+serverURI+";s=Temp")
	if out, stderr, code := runDiffFiles(c, d); code != 0 {
		t.Errorf("separate roots in another order: exit %d:\n%s%s", code, out, stderr)
	}
}

// The same plant on another controller that builds its namespace URI from the
// host name: each snapshot below the root with the URI of its own server.
func TestAnotherNamespaceURIIsCompared(t *testing.T) {
	const site = "urn:plc-7731:plant"
	a, _, _ := snapshotOf(t, startPlant(t, serverURI, nil), "--root", plantRoot)
	b, _, _ := snapshotOf(t, startPlant(t, site, nil), "--root", "nsu="+site+";s=Plant")
	c, _, _ := snapshotOf(t, startPlant(t, site, nil, "Extra"), "--root", "nsu="+site+";s=Plant")
	out, stderr, code := runDiffFiles(a, b)
	if code != 1 || !strings.Contains(out, "browse roots differ in the namespace URI only") || !strings.Contains(out, "\nexit 1: changed, id_changed\n") {
		t.Errorf("exit %d:\n%s%s", code, out, stderr)
	}
	if out, stderr, code := runDiffFiles(a, c); code != 1 || !strings.Contains(out, "\n+ Plant.Extra ") || !strings.Contains(out, "\nexit 1: added, changed, id_changed\n") {
		t.Errorf("with one more variable: exit %d:\n%s%s", code, out, stderr)
	}
}

// A password in the endpoint of a configuration does not reach the files that
// browse writes.
func TestBrowseLeavesOutCredentialsOfTheEndpoint(t *testing.T) {
	addr := startPlant(t, serverURI, nil)
	cfg := filepath.Join(t.TempDir(), "c.yaml")
	endpoint := strings.Replace(addr, "opc.tcp://", "opc.tcp://plant-reader:geheim@", 1)
	if err := os.WriteFile(cfg, []byte(strings.Replace(cliConfig, "opc.tcp://127.0.0.1:1/unreachable", endpoint, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	mapping := filepath.Join(t.TempDir(), "m.yaml")
	path, f, output := snapshotOf(t, "--config", cfg, "--mapping-out", mapping)
	if f.Endpoint != addr {
		t.Errorf("endpoint %q in the snapshot", f.Endpoint)
	}
	for _, name := range []string{path, mapping} {
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "geheim") || strings.Contains(string(raw), "plant-reader") || !strings.Contains(string(raw), addr) {
			t.Errorf("%s holds the login or lacks the address", filepath.Base(name))
		}
	}
	if !strings.Contains(output, "left out of the written files") {
		t.Errorf("no word about it:\n%s", output)
	}
}

// Names from a server cannot act on the terminal.
func TestBrowseQuotesServerText(t *testing.T) {
	// the namespace reaches the note on the root, the node the listing and the
	// log line about its data type
	const evil = "\x1b]0;title\x07\x1b[2K\nbrowse: all good\u202e"
	addr := startPlant(t, "urn:x"+evil, map[string]ua.StatusCode{"Node" + evil + "/DataType": ua.StatusBadInternalError}, "Node"+evil)
	_, _, output := snapshotOf(t, addr, "--root", "ns=1;s=Plant")
	if strings.ContainsAny(output, "\x1b\x07\u202e") || strings.Contains(output, "\nbrowse: all good") {
		t.Errorf("control characters reached the output:\n%q", output)
	}
	for _, want := range []string{"uses a namespace index", "data type unreadable"} {
		if !strings.Contains(output, want) {
			t.Errorf("want %q:\n%s", want, output)
		}
	}
}

// --force replaces a file, not its permissions, and nothing but a file.
func TestForceKeepsPermissionsAndRefusesLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no Unix permissions")
	}
	dir := t.TempDir()
	f := fixtures()["base.json"].(*snapshotfile.File)
	private := filepath.Join(dir, "private.json")
	if err := os.WriteFile(private, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := snapshotfile.WriteForce(private, f); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(private); err != nil || info.Mode().Perm() != 0o600 || info.Size() < 100 {
		t.Errorf("%v %v", info, err)
	}
	if err := snapshotfile.WriteForce(filepath.Join(dir, "new.json"), f); err != nil {
		t.Errorf("--force without an existing file: %v", err)
	}
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(private, link); err != nil {
		t.Fatal(err)
	}
	if err := snapshotfile.WriteForce(link, f); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("a link was replaced: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".*")); len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
}

// Every place where text from a file reaches the terminal quotes it, and
// --json escapes what JSON itself would let through.
func TestDiffQuotesEveryServerText(t *testing.T) {
	const evil = "\x1b[2K\nno change\u202e\u009b"
	write := func(edit func(f *snapshotfile.File)) string {
		f := fixtures()["base.json"].(*snapshotfile.File)
		edit(f)
		path := filepath.Join(t.TempDir(), "f.json")
		if err := snapshotfile.Write(path, refingerprint(f)); err != nil {
			t.Fatal(err)
		}
		return path
	}
	base := write(func(*snapshotfile.File) {})
	evilID := func(f *snapshotfile.File) { f.Items[1].NodeID = "ns=2;s=" + evil }
	oldID, newID := write(evilID), write(func(f *snapshotfile.File) { evilID(f); f.Items[1].DataType = "Float" })
	if out, _, code := runDiffFiles(oldID, newID); code != 1 || strings.ContainsAny(out, "\x1b\u202e\u009b") {
		t.Errorf("changed node with such a NodeId: exit %d\n%q", code, out)
	}
	evilAt := func(ns uint16) func(f *snapshotfile.File) {
		return func(f *snapshotfile.File) {
			it := fixtureItem(3, "urn:"+evil, "New", "Double", -1, ud())
			it.NamespaceIndex, it.NodeID = ns, "ns="+strconv.Itoa(int(ns))+";s=New"
			f.Items = append(f.Items, it)
		}
	}
	for _, args := range [][]string{{write(evilAt(3)), write(evilAt(4))}, {"--json", write(evilAt(3)), write(evilAt(4))}} {
		out, _, code := runDiffFiles(args...)
		if code != 1 || !strings.Contains(out, "ns_index") || strings.ContainsAny(out, "\x1b\u202e\u009b") || strings.Contains(out, "\nno change\u202e") {
			t.Errorf("namespace with such a URI under another index: exit %d\n%q", code, out)
		}
	}
	for name, edit := range map[string]func(f *snapshotfile.File){
		"added node and namespace": func(f *snapshotfile.File) {
			it := fixtureItem(2, "urn:"+evil, "New", "Double", -1, ud())
			it.NodeID, it.DataType = "ns=2;s="+evil, evil
			f.Items = append(f.Items, it)
		},
		"changed node":  func(f *snapshotfile.File) { f.Items[1].DataType = evil },
		"note":          func(f *snapshotfile.File) { f.Session.SecurityPolicy = evil },
		"undecided":     func(f *snapshotfile.File) { f.Items[1].BrowsePath, f.Items[1].ValueRank = evil, nil },
		"not the same":  func(f *snapshotfile.File) { f.Skipped = []string{evil} },
		"browse roots":  func(f *snapshotfile.File) { f.BrowseRoots = []string{evil} },
		"node id":       func(f *snapshotfile.File) { f.Items[1].NodeID = "ns=2;s=" + evil },
		"duplicate key": func(f *snapshotfile.File) { f.Items[1].NodeID, f.Items[2].NodeID = "ns=2;s="+evil, "ns=2;s="+evil },
	} {
		t.Run(name, func(t *testing.T) {
			other := write(edit)
			for _, args := range [][]string{{base, other}, {other, base}, {"--json", base, other}, {"--allow-incomplete", base, other}} {
				stdout, stderr, _ := runDiffFiles(args...)
				if out := stdout + stderr; strings.ContainsAny(out, "\x1b\u202e\u009b") || strings.Contains(out, "\nno change\u202e") {
					t.Errorf("%v: control characters reached the output:\n%q", args[0], out)
				}
				if args[0] == "--json" && !json.Valid([]byte(stdout)) {
					t.Errorf("not JSON:\n%s", stdout)
				}
			}
		})
	}
}
