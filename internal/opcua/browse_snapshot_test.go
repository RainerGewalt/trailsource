package opcua

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gopcua/opcua/ua"

	"github.com/RainerGewalt/trailsource/internal/config"
	"github.com/RainerGewalt/trailsource/internal/inventory"
	"github.com/RainerGewalt/trailsource/internal/snapshotfile"
)

func TestSkippedListsOnlyAccessDeniedNodes(t *testing.T) {
	f := newFakeSpace()
	f.fail["shared"] = ua.StatusBadUserAccessDenied // read denied: listed
	f.fail["b1"] = ua.StatusBadNodeIDUnknown        // vanished: not listed
	f.childDeny = map[string]bool{"deep": true}     // browse denied: listed
	res, err := browseTree(context.Background(), f, []*ua.NodeID{ua.NewStringNodeID(1, "root")}, 5, 100, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := "root.a.deep,root.a.shared"
	if got := strings.Join(res.Skipped, ","); got != want {
		t.Fatalf("skipped = %q, want %q", got, want)
	}
}

// A browse that entered a node at max_depth says so: it never looked below.
func TestDepthLimitIsNamed(t *testing.T) {
	for _, tc := range []struct {
		depth   int
		limited bool
	}{{1, true}, {2, true}, {20, false}} {
		res, err := browseTree(context.Background(), newFakeSpace(), []*ua.NodeID{ua.NewStringNodeID(1, "root")}, tc.depth, 100, nil)
		if err != nil {
			t.Fatal(err)
		}
		if res.DepthLimited != tc.limited {
			t.Errorf("max_depth %d: depth limited %v, want %v", tc.depth, res.DepthLimited, tc.limited)
		}
		cfg, err := config.Parse([]byte("site: s\nline: l\ndevice: d\nsource:\n  endpoint: opc.tcp://plc.example:4840\n"))
		if err != nil {
			t.Fatal(err)
		}
		f := inspection(cfg, sessionInfo{}, nil, res, InspectOptions{Snapshot: true}, 0).SnapshotFile("s", time.Now())
		if f.DepthLimited == nil || *f.DepthLimited != tc.limited {
			t.Errorf("max_depth %d: the snapshot file must say %v, got %v", tc.depth, tc.limited, f.DepthLimited)
		}
	}
}

// failingClient fails every read of one node, or its data type only, with a
// status that is neither "gone" nor "access denied".
type failingClient struct {
	recordingClient
	node, dataType string
	status         ua.StatusCode
}

func (c *failingClient) Read(ctx context.Context, req *ua.ReadRequest) (*ua.ReadResponse, error) {
	res, _ := c.recordingClient.Read(ctx, req)
	for i, r := range req.NodesToRead {
		if r.NodeID.StringID() == c.node {
			return nil, c.status
		}
		if r.NodeID.StringID() == c.dataType && r.AttributeID == ua.AttributeIDDataType {
			res.Results[i] = &ua.DataValue{Status: c.status}
		}
	}
	return res, nil
}

// A node that exists but could not be read is listed as skipped, whatever the
// reason: otherwise diff would report a failed read as a removed node or as a
// changed data type.
func TestFailedReadsAreMarkedOnTheSnapshotPath(t *testing.T) {
	ids := []*ua.NodeID{ua.NewStringNodeID(1, "a"), ua.NewStringNodeID(1, "b")}
	for _, tc := range []struct {
		name               string
		client             *failingClient
		denied, unreadable bool
	}{
		{"node read fails", &failingClient{node: "b", status: ua.StatusBadTooManyOperations}, true, true},
		{"node is gone", &failingClient{node: "b", status: ua.StatusBadNodeIDUnknown}, false, true},
		{"data type fails", &failingClient{dataType: "b", status: ua.StatusBadInternalError}, true, false},
		{"data type gone", &failingClient{dataType: "b", status: ua.StatusBadNodeIDUnknown}, false, true},
		{"data type not supported", &failingClient{dataType: "b", status: ua.StatusBadAttributeIDInvalid}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := (&sessionSpace{client: tc.client, shape: true}).VariableAttributes(context.Background(), ids)
			if err != nil {
				t.Fatal(err)
			}
			if got[0].Denied || got[0].Unreadable || got[1].Denied != tc.denied || got[1].Unreadable != tc.unreadable {
				t.Fatalf("a %+v, b %+v; want b denied %v unreadable %v", got[0], got[1], tc.denied, tc.unreadable)
			}
		})
	}
}

// accessClient answers the access levels of one node with a status.
type accessClient struct {
	recordingClient
	node   string
	status ua.StatusCode
}

func (c *accessClient) Read(ctx context.Context, req *ua.ReadRequest) (*ua.ReadResponse, error) {
	res, err := c.recordingClient.Read(ctx, req)
	for i, r := range req.NodesToRead {
		if r.AttributeID != ua.AttributeIDAccessLevel && r.AttributeID != ua.AttributeIDUserAccessLevel {
			continue
		}
		res.Results[i] = &ua.DataValue{EncodingMask: ua.DataValueValue, Value: ua.MustVariant(uint8(3))}
		if r.NodeID.StringID() == c.node {
			res.Results[i] = &ua.DataValue{Status: c.status}
		}
	}
	return res, err
}

// The inventory records an unread access level as 0. On the snapshot path it
// is named as unread, or diff would report a lost write access; run does not
// ask and gets nothing new.
func TestUnreadAccessLevelsAreNamed(t *testing.T) {
	ids := []*ua.NodeID{ua.NewStringNodeID(1, "a"), ua.NewStringNodeID(1, "b")}
	for _, shape := range []bool{true, false} {
		got, err := (&sessionSpace{client: &accessClient{node: "b", status: ua.StatusBadInternalError}, shape: shape}).VariableAttributes(context.Background(), ids)
		if err != nil {
			t.Fatal(err)
		}
		want := ""
		if shape {
			want = "access_level,user_access_level"
		}
		if len(got[0].AccessUnread) != 0 || strings.Join(got[1].AccessUnread, ",") != want {
			t.Errorf("shape %v: a %v, b %v, want %q", shape, got[0].AccessUnread, got[1].AccessUnread, want)
		}
	}
	res := BrowseResult{Nodes: []VariableNode{{NodeID: ids[1], Item: inventory.Item{NodeID: "ns=1;s=b"}, AccessUnread: []string{"access_level"}}}}
	cfg, err := config.Parse([]byte("site: s\nline: l\ndevice: d\nsource:\n  endpoint: opc.tcp://plc.example:4840\n"))
	if err != nil {
		t.Fatal(err)
	}
	f := inspection(cfg, sessionInfo{}, nil, res, InspectOptions{Snapshot: true}, 0).SnapshotFile("s", time.Now())
	if len(f.Items[0].AccessUnread) != 1 {
		t.Errorf("the snapshot file does not name the unread level: %+v", f.Items[0])
	}
}

func TestSkippedIsEmptyForAFullBrowse(t *testing.T) {
	res, err := browseTree(context.Background(), newFakeSpace(), []*ua.NodeID{ua.NewStringNodeID(1, "root")}, 5, 100, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Skipped != nil {
		t.Fatalf("nothing denied, got %v", res.Skipped)
	}
}

func TestShapeIsCarriedOnlyWhenRead(t *testing.T) {
	root := []*ua.NodeID{ua.NewStringNodeID(1, "root")}
	res, err := browseTree(context.Background(), newFakeSpace(), root, 5, 100, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range res.Nodes {
		if n.ValueRank != nil || n.ArrayDimensions != nil {
			t.Fatalf("%s: shape set without being read", n.Item.BrowsePath)
		}
	}
	f := newFakeSpace()
	f.shape = map[string]int32{"b1": 1}
	res, err = browseTree(context.Background(), f, root, 5, 100, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range res.Nodes {
		if n.ValueRank == nil || n.ArrayDimensions == nil {
			t.Fatalf("%s: shape missing", n.Item.BrowsePath)
		}
		want := int32(-1)
		if n.Item.BrowseName == "b1" {
			want = 1
		}
		if *n.ValueRank != want || len(*n.ArrayDimensions) != max(int(want), 0) {
			t.Fatalf("%s: rank %d dims %v", n.Item.BrowsePath, *n.ValueRank, *n.ArrayDimensions)
		}
	}
}

// recordingClient answers reads with fixed values and records every request.
type recordingClient struct {
	reads    [][]ua.AttributeID
	browses  int
	denyRead bool
}

func (c *recordingClient) Read(_ context.Context, req *ua.ReadRequest) (*ua.ReadResponse, error) {
	var ids []ua.AttributeID
	res := &ua.ReadResponse{}
	for _, r := range req.NodesToRead {
		ids = append(ids, r.AttributeID)
		dv := &ua.DataValue{Status: ua.StatusOK}
		if c.denyRead {
			dv.Status = ua.StatusBadUserAccessDenied
		}
		switch r.AttributeID {
		case ua.AttributeIDValueRank:
			dv.Value = ua.MustVariant(int32(1))
		case ua.AttributeIDArrayDimensions:
			dv.Value = ua.MustVariant([]uint32{4})
		case ua.AttributeIDAccessLevel, ua.AttributeIDUserAccessLevel:
			dv.Value = ua.MustVariant(uint8(1))
		case ua.AttributeIDDataType:
			dv.Value = ua.MustVariant(ua.NewNumericNodeID(0, 11))
		default:
			dv.Value = ua.MustVariant(&ua.LocalizedText{Text: "d"})
		}
		res.Results = append(res.Results, dv)
	}
	c.reads = append(c.reads, ids)
	return res, nil
}

func (c *recordingClient) Browse(context.Context, *ua.BrowseRequest) (*ua.BrowseResponse, error) {
	c.browses++
	return nil, errors.New("not used")
}

func (c *recordingClient) BrowseNext(context.Context, *ua.BrowseNextRequest) (*ua.BrowseNextResponse, error) {
	return nil, errors.New("not used")
}

func TestShapeAttributesAreReadOnlyOnRequest(t *testing.T) {
	ids := []*ua.NodeID{ua.NewStringNodeID(1, "x")}
	plain := &recordingClient{}
	got, err := (&sessionSpace{client: plain}).VariableAttributes(context.Background(), ids)
	if err != nil {
		t.Fatal(err)
	}
	if len(plain.reads) != 1 || len(plain.reads[0]) != len(variableAttributeIDs) || got[0].ValueRank != nil {
		t.Fatalf("a browse without shape must send the unchanged read: %v", plain.reads)
	}
	shaped := &recordingClient{}
	got, err = (&sessionSpace{client: shaped, shape: true}).VariableAttributes(context.Background(), ids)
	if err != nil {
		t.Fatal(err)
	}
	if len(shaped.reads[0]) != len(variableAttributeIDs)+2 {
		t.Fatalf("shape read: %v", shaped.reads)
	}
	if got[0].ValueRank == nil || *got[0].ValueRank != 1 || got[0].ArrayDimensions == nil || len(*got[0].ArrayDimensions) != 1 || (*got[0].ArrayDimensions)[0] != 4 {
		t.Fatalf("shape decoded wrong: %+v", got[0])
	}
}

func TestAccessDeniedClassification(t *testing.T) {
	for _, err := range []error{ua.StatusBadUserAccessDenied, ua.StatusBadNotReadable, ua.StatusBadSecurityModeInsufficient} {
		if !accessDenied(err) {
			t.Errorf("%v: want access denied", err)
		}
	}
	for _, err := range []error{nil, ua.StatusBadNodeIDUnknown, ua.StatusBadTimeout, errors.New("x")} {
		if accessDenied(err) {
			t.Errorf("%v: not access denied", err)
		}
	}
}

// A URL that cannot be read may still hold a password.
func TestEndpointWithoutUserInfo(t *testing.T) {
	for in, want := range map[string]string{
		"opc.tcp://plc:4840/a@b":           "opc.tcp://plc:4840/a@b",
		"opc.tcp://user:pw@plc:4840/x":     "opc.tcp://plc:4840/x",
		"opc.tcp://user@plc:4840":          "opc.tcp://plc:4840",
		"opc.tcp://user:p%40w@[fe80::1]:1": "opc.tcp://[fe80::1]:1",
		"opc.tcp://user:p/w@plc:4840":      "",
		"opc.tcp://user:p w%@plc:4840":     "",
	} {
		if got := withoutUserInfo(in); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}

// The snapshot file names how the session was secured, never with what, and
// nothing about the machine that took it.
func TestSnapshotFileCarriesNoSecrets(t *testing.T) {
	dir := t.TempDir()
	cfg, err := config.Parse([]byte("site: s\nline: l\ndevice: d\nsource:\n  id: src\n  endpoint: opc.tcp://plc.example:4840\n" +
		"  auth: username\n  username: plant-reader\n  password: very-secret-pw\n  security_policy: Basic256Sha256\n  security_mode: SignAndEncrypt\n" +
		"  certificate_file: " + dir + "/client-cert.der\n  private_key_file: " + dir + "/client-key.pem\n  pki_dir: " + dir + "/pki-dir\n"))
	if err != nil {
		t.Fatal(err)
	}
	a := &Adapter{cfg: cfg}
	info := a.configuredSession()
	info.ServerURI, info.ServerThumbprint = "urn:plc:server", "fa2042bc09ab10367af1d193405c3f25759ba023"
	f := newFakeSpace()
	f.shape = map[string]int32{}
	res, err := browseTree(context.Background(), f, []*ua.NodeID{ua.NewStringNodeID(1, "root")}, 5, 100, nil)
	if err != nil {
		t.Fatal(err)
	}
	in := inspection(cfg, info, []string{"http://opcfoundation.org/UA/"}, res, InspectOptions{Snapshot: true}, time.Second)
	raw, err := json.Marshal(in.SnapshotFile(cfg.Source.ID, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	host, _ := os.Hostname()
	for _, secret := range []string{"plant-reader", "very-secret-pw", "client-cert.der", "client-key.pem", "pki-dir", dir, host} {
		if secret != "" && strings.Contains(string(raw), secret) {
			t.Errorf("snapshot contains %q:\n%s", secret, raw)
		}
	}
	for _, want := range []string{`"auth":"username"`, `"security_mode":"SignAndEncrypt"`, `"value_rank":-1`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("snapshot lacks %s:\n%s", want, raw)
		}
	}
}

// sessionSpace can only reach the readClient methods (no Write, Call or
// subscription); this pins that the interface stays this narrow.
func TestSessionSpaceReachesOnlyReadAndBrowse(t *testing.T) {
	typ := reflect.TypeOf((*readClient)(nil)).Elem()
	var names []string
	for i := 0; i < typ.NumMethod(); i++ {
		names = append(names, typ.Method(i).Name)
	}
	if strings.Join(names, ",") != "Browse,BrowseNext,Read" {
		t.Fatalf("the browse client interface grew: %v", names)
	}
	field, _ := reflect.TypeOf(sessionSpace{}).FieldByName("client")
	if field.Type != typ {
		t.Fatalf("sessionSpace.client is %v, want the read-only interface", field.Type)
	}
}

func TestShapeOfRejectsImplausibleDimensions(t *testing.T) {
	good := func(v any) *ua.DataValue { return &ua.DataValue{Status: ua.StatusOK, Value: ua.MustVariant(v)} }
	huge := make([]uint32, maxArrayDimensions+1)
	if _, ad := shapeOf(good(int32(-1)), good(huge)); ad != nil {
		t.Fatal("an overlong dimension list must be recorded as not read")
	}
	if _, ad := shapeOf(good(int32(2)), good([]uint32{3})); ad != nil {
		t.Fatal("a dimension list that contradicts the value rank must be recorded as not read")
	}
	if _, ad := shapeOf(good(int32(1)), good([]int32{3})); ad != nil {
		t.Fatal("a dimension list of another type must be recorded as not read, not as empty")
	}
	if vr, _ := shapeOf(good(uint32(1)), nil); vr != nil {
		t.Fatal("a value rank of another type must be recorded as not read")
	}
	vr, ad := shapeOf(good(int32(2)), good([]uint32{3, 4}))
	if vr == nil || *vr != 2 || ad == nil || len(*ad) != 2 {
		t.Fatalf("a plausible shape is kept: %v %v", vr, ad)
	}
	if _, ad := shapeOf(good(int32(-1)), &ua.DataValue{Status: ua.StatusOK}); ad == nil || len(*ad) != 0 {
		t.Fatal("a good read without dimensions is an empty list")
	}
}

// shapeClient answers reads per node (value rank = length of the string id)
// and can deny single attributes or browsing, as real servers do.
type shapeClient struct {
	recordingClient
	denyAttr  ua.AttributeID
	denyNodes map[string]bool
	browseErr ua.StatusCode
}

func (c *shapeClient) Read(ctx context.Context, req *ua.ReadRequest) (*ua.ReadResponse, error) {
	res, _ := c.recordingClient.Read(ctx, req)
	for i, r := range req.NodesToRead {
		name := r.NodeID.StringID()
		switch {
		case c.denyNodes[name] && r.AttributeID == c.denyAttr:
			res.Results[i] = &ua.DataValue{Status: ua.StatusBadUserAccessDenied}
		case r.AttributeID == ua.AttributeIDValueRank:
			res.Results[i].Value = ua.MustVariant(int32(len(name)))
		case r.AttributeID == ua.AttributeIDArrayDimensions:
			res.Results[i].Value = ua.MustVariant(make([]uint32, len(name)))
		}
	}
	return res, nil
}

func (c *shapeClient) Browse(_ context.Context, req *ua.BrowseRequest) (*ua.BrowseResponse, error) {
	c.browses++
	res := &ua.BrowseResponse{}
	for range req.NodesToBrowse {
		res.Results = append(res.Results, &ua.BrowseResult{StatusCode: c.browseErr})
	}
	return res, nil
}

func TestShapeIsDecodedPerNodeInABatch(t *testing.T) {
	ids := []*ua.NodeID{ua.NewStringNodeID(1, "a"), ua.NewStringNodeID(1, "bb"), ua.NewStringNodeID(1, "ccc")}
	got, err := (&sessionSpace{client: &shapeClient{}, shape: true}).VariableAttributes(context.Background(), ids)
	if err != nil {
		t.Fatal(err)
	}
	for i, a := range got {
		if a.ValueRank == nil || int(*a.ValueRank) != i+1 || a.ArrayDimensions == nil || len(*a.ArrayDimensions) != i+1 || a.DataType == "" {
			t.Fatalf("node %d decoded from the wrong slot: %+v", i, a)
		}
	}
}

func TestPerAttributeDenialIsSkippedOnlyOnTheSnapshotPath(t *testing.T) {
	ids := []*ua.NodeID{ua.NewStringNodeID(1, "a"), ua.NewStringNodeID(1, "bb")}
	c := &shapeClient{denyAttr: ua.AttributeIDDataType, denyNodes: map[string]bool{"bb": true}}
	got, err := (&sessionSpace{client: c, shape: true}).VariableAttributes(context.Background(), ids)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Denied || !got[1].Denied || got[1].Unreadable {
		t.Fatalf("snapshot path: want bb denied but recorded: %+v", got)
	}
	got, err = (&sessionSpace{client: c}).VariableAttributes(context.Background(), ids)
	if err != nil {
		t.Fatal(err)
	}
	if got[1].Denied || got[1].Unreadable || got[1].DataType != "" {
		t.Fatalf("run path must stay as in 0.1.5 (recorded without data type): %+v", got[1])
	}
}

func TestBrowseFailureMarksTheNode(t *testing.T) {
	for _, tc := range []struct {
		status ua.StatusCode
		listed bool
	}{{ua.StatusBadUserAccessDenied, true}, {ua.StatusBadNoContinuationPoints, true}, {ua.StatusBadNodeIDUnknown, false}} {
		s := &sessionSpace{client: &shapeClient{browseErr: tc.status}}
		if _, err := s.Children(context.Background(), []*ua.NodeID{ua.NewStringNodeID(1, "obj")}); err != nil {
			t.Fatal(err)
		}
		if got := len(s.deniedBrowse()) == 1; got != tc.listed {
			t.Errorf("%v: listed %v, want %v", tc.status, got, tc.listed)
		}
	}
}

func TestPartlyDeniedVariableIsRecordedAndSkipped(t *testing.T) {
	f := newFakeSpace()
	f.partDeny = map[string]bool{"b1": true}
	res, err := browseTree(context.Background(), f, []*ua.NodeID{ua.NewStringNodeID(1, "root")}, 5, 100, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(res.Skipped, ",") != "root.b.b1" || !strings.Contains(strings.Join(paths(res), ","), "root.b.b1") {
		t.Fatalf("skipped %v, nodes %v", res.Skipped, paths(res))
	}
}

// A browse root is recorded also when its attributes could not be read, but
// it is listed as skipped, and its rights are named as unread.
func TestUnreadableRootVariableIsNamed(t *testing.T) {
	for name, err := range map[string]error{"denied": ua.StatusBadUserAccessDenied, "failed": ua.StatusBadNotSupported} {
		f := &fakeSpace{class: map[string]ua.NodeClass{"v": ua.NodeClassVariable}, fail: map[string]error{"v": err}, shape: map[string]int32{}}
		res, browseErr := browseTree(context.Background(), f, []*ua.NodeID{ua.NewStringNodeID(1, "v")}, 5, 100, []string{"http://opcfoundation.org/UA/", "urn:x"})
		if browseErr != nil || len(res.Nodes) != 1 {
			t.Fatalf("%s: %v %+v", name, browseErr, res)
		}
		if !reflect.DeepEqual(res.Skipped, []string{"nsu=urn:x;s=v"}) {
			t.Errorf("%s: skipped %v", name, res.Skipped)
		}
		if want := []string{snapshotfile.FieldAccessLevel, snapshotfile.FieldUserAccessLevel}; !reflect.DeepEqual(res.Nodes[0].AccessUnread, want) {
			t.Errorf("%s: access_unread %v", name, res.Nodes[0].AccessUnread)
		}
	}
}
