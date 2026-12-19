package opcua

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gopcua/opcua/ua"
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
