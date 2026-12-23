package opcua

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"

	"github.com/gopcua/opcua"
	"github.com/gopcua/opcua/id"
	"github.com/gopcua/opcua/ua"

	"github.com/RainerGewalt/trailsource/internal/inventory"
	"github.com/RainerGewalt/trailsource/internal/snapshotfile"
)

// VariableNode is a browsed Variable node with the attributes the adapter needs.
type VariableNode struct {
	NodeID *ua.NodeID
	Item   inventory.Item
	// ValueRank and ArrayDimensions are read only when BrowseOptions.Shape is
	// set (browse --snapshot-out). nil means "not read", which is not the same
	// as a scalar (-1) or an empty dimension list. They are not part of
	// inventory.Item, so run, its records and its state files stay unchanged.
	ValueRank       *int32
	ArrayDimensions *[]uint32
	// AccessUnread names the access attributes the server did not return
	// ("access_level", "user_access_level"); Item then holds 0 for them.
	AccessUnread []string
	// ShapeUnread names the array attributes the server failed to return.
	// Filled only with BrowseOptions.Shape, like the first two.
	ShapeUnread []string
}

// BrowseOptions are optional parts of a browse that run never asks for.
type BrowseOptions struct {
	// Shape additionally reads ValueRank and ArrayDimensions of every variable.
	Shape bool
}

// BrowseResult is the outcome of one browse.
type BrowseResult struct {
	Nodes []VariableNode
	// Truncated is true when max_nodes stopped the walk. The inventory is
	// then a deterministic prefix of the address space, not all of it.
	Truncated bool
	// DepthLimited is true when the walk entered a node at max_depth: it did
	// not look below that node, so deeper nodes may be missing.
	DepthLimited bool
	// Visited counts every node entered, objects and variables.
	Visited int
	// Requests counts Browse, BrowseNext and Read service calls.
	Requests int
	// Skipped lists the browse paths (sorted, without duplicates) of nodes this
	// browse could not read or browse, because the session was not allowed to or
	// because the server answered with another error for that node. A node that
	// vanished during the browse is not listed: it is simply no longer part of
	// the address space.
	Skipped []string
	// Branches are the objects directly below the roots with the variables
	// found in them, in the order of the walk.
	Branches []Branch
}

// Branch is an object directly below a browse root.
type Branch struct {
	NodeID    string // in URI form, as --root takes it
	Path      string
	Variables int
}

// RootError says that a browse root does not name a node of the server.
type RootError struct{ Err error }

func (e *RootError) Error() string { return e.Err.Error() }
func (e *RootError) Unwrap() error { return e.Err }

// BrowseVariables walks the address space from each root along HasComponent,
// Organizes and HasProperty references and returns all Variable nodes sorted
// by browse path. The browse path is the dot-joined chain of BrowseNames
// below the root (namespace prefixes stripped).
//
// The walk is depth-first. A node at depth d is entered when d <= maxDepth;
// a node reachable on several paths keeps the path it was first entered on;
// the walk stops when maxNodes variables were collected. Requests are
// batched: the children of all siblings are browsed in one Browse call and
// the attributes of all sibling variables are read in one Read call, so the
// number of round trips grows with the number of parents, not of nodes.
//
// A browse never produces a partial inventory by accident: an unreadable root
// or any transport or session error aborts it with an error, so a dying
// connection cannot be mistaken for an address space that lost its nodes.
// Errors that concern a single node (unknown node, access denied) skip that
// node only.
func BrowseVariables(ctx context.Context, client *opcua.Client, roots []*ua.NodeID, maxDepth, maxNodes int, namespaces []string) (BrowseResult, error) {
	return BrowseVariablesWith(ctx, client, roots, maxDepth, maxNodes, namespaces, BrowseOptions{})
}

// BrowseVariablesWith is BrowseVariables with optional parts. With the zero
// BrowseOptions it sends exactly the requests BrowseVariables sends.
func BrowseVariablesWith(ctx context.Context, client *opcua.Client, roots []*ua.NodeID, maxDepth, maxNodes int, namespaces []string, opts BrowseOptions) (BrowseResult, error) {
	return browseTree(ctx, &sessionSpace{client: client, namespaces: namespaces, shape: opts.Shape}, roots, maxDepth, maxNodes, namespaces)
}

// nodeRef is a node as a parent's Browse result describes it.
type nodeRef struct {
	ID     *ua.NodeID
	Name   string
	NameNS uint16 // namespace index of the BrowseName
	Class  ua.NodeClass
}

// varAttrs are the attributes read for a Variable node.
type varAttrs struct {
	Unreadable      bool // the read failed for this node; it is skipped
	Denied          bool // it exists but could not be read (or some of its attributes, snapshot path)
	Description     string
	AccessLevel     *uint8
	UserAccessLevel *uint8
	DataType        string
	ValueRank       *int32    // only when shape attributes were requested
	ArrayDimensions *[]uint32 // only when shape attributes were requested; empty list = read, none given
	AccessUnread    []string
	ShapeUnread     []string // only when shape attributes were requested
}

// addressSpace is what the walker needs from a session. sessionSpace
// implements it with batched service calls; tests use an in-memory tree.
type addressSpace interface {
	// Describe reads NodeClass and BrowseName of a root node.
	Describe(ctx context.Context, id *ua.NodeID) (nodeRef, error)
	// Children returns the forward HasComponent, Organizes and HasProperty
	// targets of each node, in that reference order.
	Children(ctx context.Context, ids []*ua.NodeID) ([][]nodeRef, error)
	// VariableAttributes reads description, access levels and data type
	// (and ValueRank and ArrayDimensions when the space was asked for them).
	VariableAttributes(ctx context.Context, ids []*ua.NodeID) ([]varAttrs, error)
}

// browseDenier is implemented by an address space that can tell which nodes it
// was not allowed to browse. Only the snapshot path looks at the answer.
type browseDenier interface {
	deniedBrowse() []string // node ids (ua.NodeID.String()) whose references were refused
}

func browseTree(ctx context.Context, as addressSpace, roots []*ua.NodeID, maxDepth, maxNodes int, namespaces []string) (BrowseResult, error) {
	if maxDepth <= 0 {
		maxDepth = 10
	}
	if maxNodes <= 0 {
		maxNodes = 1000
	}
	w := &walker{as: as, maxDepth: maxDepth, maxNodes: maxNodes, visited: map[string]bool{}, namespaces: namespaces, pathOf: map[string]string{}, skipped: map[string]string{}}
	for _, root := range roots {
		if w.truncated {
			break
		}
		key := root.String()
		if w.visited[key] {
			continue
		}
		w.visited[key] = true
		ref, err := as.Describe(ctx, root)
		if err != nil {
			err = fmt.Errorf("browse root %s unreadable: %w", key, err)
			if gone(err) {
				err = &RootError{Err: err}
			}
			return BrowseResult{}, err
		}
		var attrs varAttrs
		if ref.Class == ua.NodeClassVariable {
			a, err := as.VariableAttributes(ctx, []*ua.NodeID{root})
			if err != nil {
				return BrowseResult{}, fmt.Errorf("browse root %s unreadable: %w", key, err)
			}
			attrs = a[0]
		}
		var kids []nodeRef
		if maxDepth >= 1 {
			k, err := as.Children(ctx, []*ua.NodeID{root})
			if err != nil {
				return BrowseResult{}, fmt.Errorf("browse root %s: %w", key, err)
			}
			kids = k[0]
		}
		w.rootNorm = inventory.NormalizeNodeID(root.String(), w.uri(root.Namespace()))
		w.pathOf[key] = w.rootNorm // a root has no browse path; its NodeId in URI form survives a renumber
		if attrs.Unreadable || attrs.Denied {
			// Recorded all the same (a root is never dropped), but not fully
			// seen: name it, like any other variable. Snapshot path only.
			w.skipped[key] = w.rootNorm
		}
		if attrs.Unreadable {
			attrs.AccessUnread = []string{snapshotfile.FieldAccessLevel, snapshotfile.FieldUserAccessLevel}
		}
		if err := w.enter(ctx, ref, "", "", 0, attrs, kids); err != nil {
			return BrowseResult{}, err
		}
	}
	out := w.out
	sort.Slice(out, func(i, j int) bool {
		if out[i].Item.BrowsePath == out[j].Item.BrowsePath {
			return out[i].Item.NodeID < out[j].Item.NodeID
		}
		return out[i].Item.BrowsePath < out[j].Item.BrowsePath
	})
	requests := 0
	if c, isCounter := as.(interface{ requestCount() int }); isCounter {
		requests = c.requestCount()
	}
	return BrowseResult{Nodes: out, Truncated: w.truncated, DepthLimited: w.depthLimited, Visited: len(w.visited), Requests: requests, Skipped: w.skippedPaths(), Branches: w.branches}, nil
}

// skippedPaths returns the sorted, de-duplicated paths of nodes the session
// was not allowed to read (collected during the walk) or to browse (reported
// by the address space).
func (w *walker) skippedPaths() []string {
	set := map[string]bool{}
	for _, p := range w.skipped {
		set[p] = true
	}
	if d, can := w.as.(browseDenier); can {
		for _, key := range d.deniedBrowse() {
			// Only nodes the walk actually entered count; a prefetch for a
			// node that was later cut off by maxNodes is not a gap.
			if p, known := w.pathOf[key]; known && p != "" {
				set[p] = true
			}
		}
	}
	if len(set) == 0 {
		return nil
	}
	out := make([]string, 0, len(set))
	for p := range set {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

type walker struct {
	as         addressSpace
	maxDepth   int
	maxNodes   int
	visited    map[string]bool
	namespaces []string
	out        []VariableNode
	branches   []Branch
	truncated  bool
	// depthLimited is set when a node was entered at maxDepth, whose children
	// are never asked for.
	depthLimited bool
	rootNorm     string            // NodeId of the current browse root in URI form
	pathOf       map[string]string // browse path of every entered node, by node id
	skipped      map[string]string // path of every variable that could not be read, by node id
}

func (w *walker) uri(ns uint16) string {
	if int(ns) < len(w.namespaces) {
		return w.namespaces[ns]
	}
	return ""
}

// segment is one level of a normalized path: the BrowseName qualified with
// its namespace URI (or index, when the server did not name the URI).
func (w *walker) segment(ref nodeRef) string {
	u := w.uri(ref.NameNS)
	if u == "" {
		u = fmt.Sprintf("ns%d", ref.NameNS)
	}
	return "/{" + u + "}" + ref.Name
}

// canonicalOrder sorts children by BrowseName (with namespace URI) and then
// by NodeId in URI form. The walk therefore visits nodes in an order that
// depends on the address space, not on the order in which the server
// returns references: which path a node with several parents keeps, and
// which variables a truncated browse contains, stay the same when the server
// only reorders.
func (w *walker) canonicalOrder(kids []nodeRef) []nodeRef {
	type keyed struct {
		ref      nodeRef
		name, id string
	}
	ks := make([]keyed, len(kids))
	for i, k := range kids {
		ks[i] = keyed{k, w.segment(k), inventory.NormalizeNodeID(k.ID.String(), w.uri(k.ID.Namespace()))}
	}
	sort.SliceStable(ks, func(i, j int) bool {
		if ks[i].name != ks[j].name {
			return ks[i].name < ks[j].name
		}
		return ks[i].id < ks[j].id
	})
	out := make([]nodeRef, len(ks))
	for i, k := range ks {
		out[i] = k.ref
	}
	return out
}

// enter processes a node that was just marked visited at depth level. kids
// are its prefetched children (nil when they would lie beyond maxDepth).
// parentNorm is the parent's normalized path, empty for a browse root.
func (w *walker) enter(ctx context.Context, ref nodeRef, parentPath, parentNorm string, level int, attrs varAttrs, kids []nodeRef) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if level >= w.maxDepth {
		w.depthLimited = true
	}
	path := joinPath(parentPath, ref.Name)
	norm := w.rootNorm
	if parentNorm != "" {
		norm = parentNorm + w.segment(ref)
	}
	if ref.Class == ua.NodeClassVariable {
		w.out = append(w.out, w.variable(ref, path, norm, attrs))
		if len(w.out) >= w.maxNodes {
			w.truncated = true
			return nil
		}
	}
	if len(kids) == 0 {
		return nil
	}

	// Prefetch for the children that are not visited yet: their own
	// children (when still within maxDepth) and their variable attributes.
	childLevel := level + 1
	pending := make([]nodeRef, 0, len(kids))
	seen := map[string]bool{}
	for _, k := range w.canonicalOrder(kids) {
		key := k.ID.String()
		if w.visited[key] || seen[key] {
			continue
		}
		seen[key] = true
		pending = append(pending, k)
	}
	var grandkids [][]nodeRef
	if childLevel+1 <= w.maxDepth && len(pending) > 0 {
		ids := make([]*ua.NodeID, len(pending))
		for i, k := range pending {
			ids[i] = k.ID
		}
		var err error
		if grandkids, err = w.as.Children(ctx, ids); err != nil {
			return fmt.Errorf("browse below %s: %w", path, err)
		}
	}
	attrsByKey := map[string]varAttrs{}
	var varIDs []*ua.NodeID
	for _, k := range pending {
		if k.Class == ua.NodeClassVariable {
			varIDs = append(varIDs, k.ID)
		}
	}
	if len(varIDs) > 0 {
		got, err := w.as.VariableAttributes(ctx, varIDs)
		if err != nil {
			return fmt.Errorf("read below %s: %w", path, err)
		}
		for i, id := range varIDs {
			attrsByKey[id.String()] = got[i]
		}
	}

	for i, k := range pending {
		key := k.ID.String()
		if w.visited[key] {
			continue // entered meanwhile through an earlier sibling's subtree
		}
		a := attrsByKey[key]
		if a.Unreadable {
			log.Printf("browse: skip unreadable node=%s", key)
			if _, listed := w.skipped[key]; a.Denied && !listed {
				w.skipped[key] = joinPath(path, k.Name) // first path wins, like for visited nodes
			}
			continue
		}
		if _, listed := w.skipped[key]; a.Denied && !listed {
			w.skipped[key] = joinPath(path, k.Name) // recorded, but partly hidden from this session
		}
		w.visited[key] = true
		w.pathOf[key] = joinPath(path, k.Name)
		var next []nodeRef
		if grandkids != nil {
			next = grandkids[i]
		}
		before := len(w.out)
		if err := w.enter(ctx, k, path, norm, childLevel, a, next); err != nil {
			return err
		}
		if n := len(w.out) - before; level == 0 && n > 0 && k.Class != ua.NodeClassVariable {
			w.branches = append(w.branches, Branch{NodeID: inventory.NormalizeNodeID(key, w.uri(k.ID.Namespace())), Path: w.pathOf[key], Variables: n})
		}
		if w.truncated {
			return nil
		}
	}
	return nil
}

func (w *walker) variable(ref nodeRef, path, norm string, a varAttrs) VariableNode {
	item := inventory.Item{
		NodeID:         ref.ID.String(),
		NamespaceIndex: ref.ID.Namespace(),
		NodeClass:      ref.Class.String(),
		BrowseName:     ref.Name,
		BrowsePath:     path,
		NormalizedPath: norm,
		Description:    a.Description,
		DataType:       a.DataType,
	}
	if int(item.NamespaceIndex) < len(w.namespaces) {
		item.NamespaceURI = w.namespaces[item.NamespaceIndex]
	}
	if a.AccessLevel != nil {
		item.AccessLevel = *a.AccessLevel
		item.Writable = ua.AccessLevelType(*a.AccessLevel)&ua.AccessLevelTypeCurrentWrite != 0
	}
	if a.UserAccessLevel != nil {
		item.UserAccessLevel = *a.UserAccessLevel
		item.UserWritable = ua.AccessLevelType(*a.UserAccessLevel)&ua.AccessLevelTypeCurrentWrite != 0
	}
	return VariableNode{NodeID: ref.ID, Item: item, ValueRank: a.ValueRank, ArrayDimensions: a.ArrayDimensions, AccessUnread: a.AccessUnread, ShapeUnread: a.ShapeUnread}
}

// Batch sizes stay well below common server operation limits
// (MaxNodesPerBrowse, MaxNodesPerRead); three browse descriptions and four
// read values are sent per node.
const (
	browseBatch = 32
	readBatch   = 64
)

var childReferenceTypes = []uint32{id.HasComponent, id.Organizes, id.HasProperty}

// sessionSpace implements addressSpace on an OPC UA session.
type sessionSpace struct {
	client     readClient
	namespaces []string
	requests   int
	shape      bool            // also read ValueRank and ArrayDimensions
	denied     map[string]bool // nodes whose references the server refused for this session
}

// readClient is the part of an OPC UA client a browse uses: attribute reads
// and reference browsing. Nothing else (no Write, Call or subscription) is
// reachable from sessionSpace.
type readClient interface {
	Read(ctx context.Context, req *ua.ReadRequest) (*ua.ReadResponse, error)
	Browse(ctx context.Context, req *ua.BrowseRequest) (*ua.BrowseResponse, error)
	BrowseNext(ctx context.Context, req *ua.BrowseNextRequest) (*ua.BrowseNextResponse, error)
}

func (s *sessionSpace) requestCount() int { return s.requests }

func (s *sessionSpace) deniedBrowse() []string {
	out := make([]string, 0, len(s.denied))
	for k := range s.denied {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// incomplete records a node whose references could not be browsed, unless it
// simply no longer exists: its subtree is missing from this browse.
func (s *sessionSpace) incomplete(id *ua.NodeID, err error) {
	if !gone(err) {
		s.deny(id)
	}
}

// gone reports whether an error says that the node does not exist (any more).
func gone(err error) bool {
	var code ua.StatusCode
	return errors.As(err, &code) && NodeGone(code)
}

func (s *sessionSpace) deny(id *ua.NodeID) {
	if s.denied == nil {
		s.denied = map[string]bool{}
	}
	s.denied[id.String()] = true
}

// accessDenied reports whether a status means "this session may not", as
// opposed to a node that does not exist or a transport problem.
func accessDenied(err error) bool {
	var code ua.StatusCode
	if !errors.As(err, &code) {
		return false
	}
	switch code {
	case ua.StatusBadUserAccessDenied, ua.StatusBadNotReadable, ua.StatusBadSecurityModeInsufficient:
		return true
	}
	return false
}

func (s *sessionSpace) Describe(ctx context.Context, nid *ua.NodeID) (nodeRef, error) {
	s.requests++
	res, err := s.client.Read(ctx, &ua.ReadRequest{
		NodesToRead: []*ua.ReadValueID{
			{NodeID: nid, AttributeID: ua.AttributeIDNodeClass},
			{NodeID: nid, AttributeID: ua.AttributeIDBrowseName},
		},
		TimestampsToReturn: ua.TimestampsToReturnNeither,
	})
	if err != nil {
		return nodeRef{}, err
	}
	if len(res.Results) != 2 {
		return nodeRef{}, fmt.Errorf("read returned %d results for 2 attributes", len(res.Results))
	}
	if res.Results[0].Status != ua.StatusOK {
		return nodeRef{}, res.Results[0].Status
	}
	ref := nodeRef{ID: nid, Name: nid.String()}
	if v, isInt := variantUint(res.Results[0].Value); isInt {
		ref.Class = ua.NodeClass(v)
	}
	if ok(res.Results[1]) {
		if qn, isQN := res.Results[1].Value.Value().(*ua.QualifiedName); isQN && qn != nil {
			ref.Name, ref.NameNS = qn.Name, qn.NamespaceIndex
		} else {
			ref.Name = stripNamespacePrefix(res.Results[1].Value.String())
		}
	}
	return ref, nil
}

func (s *sessionSpace) Children(ctx context.Context, ids []*ua.NodeID) ([][]nodeRef, error) {
	out := make([][]nodeRef, len(ids))
	for start := 0; start < len(ids); start += browseBatch {
		end := min(start+browseBatch, len(ids))
		if err := s.browseChunk(ctx, ids[start:end], out[start:end]); err != nil {
			if IsConnectionError(err) || end-start == 1 {
				if IsConnectionError(err) {
					return nil, err
				}
				log.Printf("browse: children failed node=%s err=%v", ids[start], err)
				s.incomplete(ids[start], err)
				continue
			}
			// A service error that is not about the connection (for example
			// too many operations): retry node by node rather than lose a
			// whole batch of subtrees.
			for i := start; i < end; i++ {
				if err := s.browseChunk(ctx, ids[i:i+1], out[i:i+1]); err != nil {
					if IsConnectionError(err) {
						return nil, err
					}
					log.Printf("browse: children failed node=%s err=%v", ids[i], err)
					s.incomplete(ids[i], err)
				}
			}
		}
	}
	return out, nil
}

func (s *sessionSpace) browseChunk(ctx context.Context, ids []*ua.NodeID, out [][]nodeRef) error {
	descs := make([]*ua.BrowseDescription, 0, len(ids)*len(childReferenceTypes))
	for _, nid := range ids {
		for _, rt := range childReferenceTypes {
			descs = append(descs, &ua.BrowseDescription{
				NodeID:          nid,
				BrowseDirection: ua.BrowseDirectionForward,
				ReferenceTypeID: ua.NewNumericNodeID(0, rt),
				IncludeSubtypes: true,
				NodeClassMask:   uint32(ua.NodeClassAll),
				ResultMask:      uint32(ua.BrowseResultMaskAll),
			})
		}
	}
	s.requests++
	resp, err := s.client.Browse(ctx, &ua.BrowseRequest{
		View:                          &ua.ViewDescription{ViewID: ua.NewTwoByteNodeID(0)},
		RequestedMaxReferencesPerNode: 0,
		NodesToBrowse:                 descs,
	})
	if err != nil {
		return err
	}
	if len(resp.Results) != len(descs) {
		return fmt.Errorf("browse returned %d results for %d descriptions", len(resp.Results), len(descs))
	}
	for i, r := range resp.Results {
		n := i / len(childReferenceTypes)
		if r.StatusCode != ua.StatusOK {
			log.Printf("browse: children failed node=%s ref=%d status=%s", ids[n], childReferenceTypes[i%len(childReferenceTypes)], r.StatusCode)
			s.incomplete(ids[n], r.StatusCode)
			continue
		}
		refs := r.References
		cp := r.ContinuationPoint
		for len(cp) > 0 {
			s.requests++
			next, err := s.client.BrowseNext(ctx, &ua.BrowseNextRequest{ContinuationPoints: [][]byte{cp}})
			if err != nil {
				return err
			}
			if len(next.Results) != 1 || next.Results[0].StatusCode != ua.StatusOK {
				return fmt.Errorf("browse next for %s failed", ids[n])
			}
			refs = append(refs, next.Results[0].References...)
			cp = next.Results[0].ContinuationPoint
		}
		for _, ref := range refs {
			if ref == nil || ref.NodeID == nil || ref.NodeID.NodeID == nil || ref.NodeID.ServerIndex != 0 {
				continue
			}
			name, nameNS := ref.NodeID.NodeID.String(), uint16(0)
			if ref.BrowseName != nil {
				name, nameNS = ref.BrowseName.Name, ref.BrowseName.NamespaceIndex
			}
			out[n] = append(out[n], nodeRef{ID: ref.NodeID.NodeID, Name: name, NameNS: nameNS, Class: ref.NodeClass})
		}
	}
	return nil
}

var variableAttributeIDs = []ua.AttributeID{ua.AttributeIDDescription, ua.AttributeIDAccessLevel, ua.AttributeIDUserAccessLevel, ua.AttributeIDDataType}

// shapeAttributeIDs are appended per node only when the shape is requested,
// so a browse without it sends exactly the same Read requests as before.
var shapeAttributeIDs = []ua.AttributeID{ua.AttributeIDValueRank, ua.AttributeIDArrayDimensions}

func (s *sessionSpace) attributeIDs() []ua.AttributeID {
	if !s.shape {
		return variableAttributeIDs
	}
	return append(append([]ua.AttributeID{}, variableAttributeIDs...), shapeAttributeIDs...)
}

func (s *sessionSpace) VariableAttributes(ctx context.Context, ids []*ua.NodeID) ([]varAttrs, error) {
	out := make([]varAttrs, len(ids))
	batch := readBatch
	if s.shape {
		// Same number of operations per Read as without the shape
		// attributes, so a server's operation limit is met the same way.
		batch = readBatch * len(variableAttributeIDs) / len(s.attributeIDs())
	}
	for start := 0; start < len(ids); start += batch {
		end := min(start+batch, len(ids))
		if err := s.readChunk(ctx, ids[start:end], out[start:end]); err != nil {
			if IsConnectionError(err) {
				return nil, err
			}
			for i := start; i < end; i++ {
				if err := s.readChunk(ctx, ids[i:i+1], out[i:i+1]); err != nil {
					if IsConnectionError(err) {
						return nil, err
					}
					log.Printf("browse: attributes failed node=%s err=%v", ids[i], err)
					out[i].Unreadable = true
					// Whatever the reason, the variable is missing from this
					// browse although it exists: name it, so that diff does
					// not take a failed read for a removed node.
					out[i].Denied = !gone(err)
				}
			}
		}
	}
	return out, nil
}

func (s *sessionSpace) readChunk(ctx context.Context, ids []*ua.NodeID, out []varAttrs) error {
	req := &ua.ReadRequest{TimestampsToReturn: ua.TimestampsToReturnNeither}
	attrIDs := s.attributeIDs()
	for _, nid := range ids {
		for _, a := range attrIDs {
			req.NodesToRead = append(req.NodesToRead, &ua.ReadValueID{NodeID: nid, AttributeID: a})
		}
	}
	s.requests++
	res, err := s.client.Read(ctx, req)
	if err != nil {
		return err
	}
	if len(res.Results) != len(req.NodesToRead) {
		return fmt.Errorf("read returned %d results for %d attributes", len(res.Results), len(req.NodesToRead))
	}
	for i := range ids {
		r := res.Results[i*len(attrIDs):]
		a := varAttrs{}
		if ok(r[0]) {
			if lt, isLT := r[0].Value.Value().(*ua.LocalizedText); isLT && lt != nil {
				a.Description = strings.TrimSpace(lt.Text)
			} else {
				a.Description = strings.TrimSpace(r[0].Value.String())
			}
		}
		if ok(r[1]) {
			if v, isInt := variantUint(r[1].Value); isInt {
				b := uint8(v)
				a.AccessLevel = &b
			}
		}
		if ok(r[2]) {
			if v, isInt := variantUint(r[2].Value); isInt {
				b := uint8(v)
				a.UserAccessLevel = &b
			}
		}
		if ok(r[3]) {
			if nid, isNID := r[3].Value.Value().(*ua.NodeID); isNID {
				a.DataType = DataTypeName(nid, s.namespaces...)
			}
		} else if r[3] != nil {
			if NodeGone(r[3].Status) {
				// Deleted between Browse and Read: it is not part of the
				// address space any more, so it is not part of the inventory.
				log.Printf("browse: node=%s vanished during the browse (%s), skipped", ids[i], StatusName(r[3].Status))
				a.Unreadable = true
			} else {
				log.Printf("browse: node=%s data type unreadable (%s), recorded without data type", ids[i], StatusName(r[3].Status))
			}
		}
		// The inventory records an unread access level as 0, which reads
		// like "no access": name it, so that nobody takes a failed read for
		// a missing right.
		if a.AccessLevel == nil {
			a.AccessUnread = append(a.AccessUnread, snapshotfile.FieldAccessLevel)
		}
		if a.UserAccessLevel == nil {
			a.AccessUnread = append(a.AccessUnread, snapshotfile.FieldUserAccessLevel)
		}
		if s.shape {
			a.ValueRank, a.ArrayDimensions = shapeOf(r[4], r[5])
			if a.ValueRank == nil {
				a.ShapeUnread = append(a.ShapeUnread, snapshotfile.FieldValueRank)
			}
			// ArrayDimensions is optional: only this status says that the
			// variable does not have it. Everything else is a failed read.
			if a.ArrayDimensions == nil && (r[5] == nil || r[5].Status != ua.StatusBadAttributeIDInvalid) {
				a.ShapeUnread = append(a.ShapeUnread, snapshotfile.FieldArrayDimensions)
			}
			// Snapshot path only: a node whose attributes the session may not
			// read, or whose data type the server failed to return, is still
			// recorded (as run records it), but it is listed as skipped, so
			// diff does not compare what one browse could not see. A server
			// without the attribute always answers BadAttributeIdInvalid;
			// that is no failed read.
			if dt := r[3]; dt != nil && dt.Status != ua.StatusOK && dt.Status != ua.StatusBadAttributeIDInvalid && !a.Unreadable {
				a.Denied = true
			}
			for _, dv := range r[:len(attrIDs)] {
				if dv != nil && accessDenied(dv.Status) && !a.Unreadable {
					a.Denied = true
				}
			}
		}
		out[i] = a
	}
	return nil
}

// maxArrayDimensions bounds the ArrayDimensions list a server may report. OPC
// UA servers in practice use a handful of dimensions; a longer list (or one
// that contradicts ValueRank) is treated as not read rather than stored, so a
// hostile server cannot inflate memory and the snapshot file through it.
const maxArrayDimensions = 32

// shapeOf decodes ValueRank (Int32) and ArrayDimensions (UInt32 array). A
// failed read, a value of another type or an implausible list leaves the
// value nil ("not read"); a good read without dimensions is an empty list.
func shapeOf(rank, dims *ua.DataValue) (*int32, *[]uint32) {
	var vr *int32
	if rank != nil && rank.Status == ua.StatusOK && rank.Value != nil {
		if v, isInt := rank.Value.Value().(int32); isInt {
			vr = &v
		}
	}
	var ad *[]uint32
	if dims != nil && dims.Status == ua.StatusOK {
		var raw any
		if dims.Value != nil {
			raw = dims.Value.Value()
		}
		switch v := raw.(type) {
		case nil:
			ad = &[]uint32{}
		case []uint32:
			plausible := len(v) <= maxArrayDimensions && (vr == nil || *vr <= 0 || len(v) == 0 || int(*vr) == len(v))
			if plausible {
				list := append([]uint32{}, v...)
				ad = &list
			} else {
				log.Printf("browse: implausible ArrayDimensions (%d entries, value rank %v), recorded as not read", len(v), vr)
			}
		}
	}
	return vr, ad
}

// nodeLevelStatus lists service results that concern one node only. Every
// other error during a browse (transport, secure channel, session, timeout)
// means the browse as a whole cannot be trusted.
var nodeLevelStatus = map[ua.StatusCode]bool{
	ua.StatusBadNodeIDUnknown:            true,
	ua.StatusBadNodeIDInvalid:            true,
	ua.StatusBadAttributeIDInvalid:       true,
	ua.StatusBadUserAccessDenied:         true,
	ua.StatusBadNotReadable:              true,
	ua.StatusBadNotSupported:             true,
	ua.StatusBadReferenceTypeIDInvalid:   true,
	ua.StatusBadBrowseDirectionInvalid:   true,
	ua.StatusBadNoContinuationPoints:     true,
	ua.StatusBadContinuationPointInvalid: true,
	ua.StatusBadViewIDUnknown:            true,
	ua.StatusBadNodeClassInvalid:         true,
	ua.StatusBadIndexRangeInvalid:        true,
	ua.StatusBadDataEncodingInvalid:      true,
	ua.StatusBadDataEncodingUnsupported:  true,
	ua.StatusBadTooManyOperations:        true,
	ua.StatusBadEncodingLimitsExceeded:   true,
	ua.StatusBadResponseTooLarge:         true,
	ua.StatusBadDecodingError:            true,
}

// IsConnectionError reports whether err means the session or transport is no
// longer usable, as opposed to a problem with one node.
func IsConnectionError(err error) bool {
	if err == nil {
		return false
	}
	var code ua.StatusCode
	if errors.As(err, &code) {
		return !nodeLevelStatus[code]
	}
	return true
}

func ok(dv *ua.DataValue) bool {
	return dv != nil && dv.Status == ua.StatusOK && dv.Value != nil
}

func stripNamespacePrefix(name string) string {
	if i := strings.Index(name, ":"); i > 0 && i < 4 {
		allDigits := true
		for _, c := range name[:i] {
			if c < '0' || c > '9' {
				allDigits = false
			}
		}
		if allDigits {
			return name[i+1:]
		}
	}
	return name
}

func joinPath(parent, name string) string {
	if parent == "" {
		return name
	}
	if name == "" {
		return parent
	}
	return parent + "." + name
}

func variantUint(v *ua.Variant) (uint32, bool) {
	if v == nil {
		return 0, false
	}
	switch value := v.Value().(type) {
	case uint32:
		return value, true
	case int32:
		return uint32(value), true
	case uint16:
		return uint32(value), true
	case int16:
		return uint32(value), true
	case uint8:
		return uint32(value), true
	case int8:
		return uint32(value), true
	case int:
		return uint32(value), true
	case uint:
		return uint32(value), true
	default:
		return 0, false
	}
}

// DataTypeName maps the builtin OPC UA data type NodeIds to short names and
// every other type to its NodeId string, in URI form ("nsu=...;i=3004") when
// the namespace array is given, so that a renumbered namespace does not
// change it.
func DataTypeName(nodeID *ua.NodeID, namespaces ...string) string {
	if nodeID == nil {
		return ""
	}
	if ns := nodeID.Namespace(); ns != 0 {
		if int(ns) < len(namespaces) {
			return inventory.NormalizeNodeID(nodeID.String(), namespaces[ns])
		}
		return nodeID.String()
	}
	switch nodeID.IntID() {
	case id.Boolean:
		return "bool"
	case id.SByte:
		return "int8"
	case id.Byte:
		return "uint8"
	case id.Int16:
		return "int16"
	case id.UInt16:
		return "uint16"
	case id.Int32:
		return "int32"
	case id.UInt32:
		return "uint32"
	case id.Int64:
		return "int64"
	case id.UInt64:
		return "uint64"
	case id.Float:
		return "float32"
	case id.Double:
		return "float64"
	case id.String:
		return "string"
	case id.DateTime, id.UtcTime:
		return "datetime"
	case id.ByteString:
		return "bytestring"
	case id.LocalizedText:
		return "localizedtext"
	case id.NodeID:
		return "nodeid"
	case id.GUID:
		return "guid"
	case id.XMLElement:
		return "xmlelement"
	case id.ExpandedNodeID:
		return "expandednodeid"
	case id.StatusCode:
		return "statuscode"
	case id.QualifiedName:
		return "qualifiedname"
	case id.Structure:
		return "structure"
	case id.DataValue:
		return "datavalue"
	case id.BaseDataType:
		return "variant"
	case id.DiagnosticInfo:
		return "diagnosticinfo"
	case id.Number:
		return "number"
	case id.Integer:
		return "integer"
	case id.UInteger:
		return "uinteger"
	case id.Enumeration:
		return "enumeration"
	case id.Decimal:
		return "decimal"
	default:
		return nodeID.String()
	}
}

// ResolveNodeID parses a NodeId string. Besides the usual forms ("ns=2;s=X",
// "i=85") it accepts "nsu=<namespace uri>;<identifier>", resolved against the
// server's namespace array, so a configuration survives a server that
// renumbers its namespaces.
func ResolveNodeID(s string, namespaces []string) (*ua.NodeID, error) {
	if !strings.HasPrefix(s, "nsu=") {
		return ua.ParseNodeID(s)
	}
	semi := strings.Index(s, ";")
	if semi < 0 {
		return nil, fmt.Errorf("%q: nsu= needs ;<identifier>", s)
	}
	uri, rest := s[len("nsu="):semi], s[semi+1:]
	for i, u := range namespaces {
		if u == uri {
			if i == 0 {
				return ua.ParseNodeID(rest)
			}
			return ua.ParseNodeID(fmt.Sprintf("ns=%d;%s", i, rest))
		}
	}
	return nil, fmt.Errorf("%q: namespace %s is not in the server's namespace array", s, uri)
}
