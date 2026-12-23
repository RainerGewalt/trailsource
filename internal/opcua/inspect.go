package opcua

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/gopcua/opcua"
	"github.com/gopcua/opcua/ua"

	"github.com/RainerGewalt/trailsource/internal/config"
	"github.com/RainerGewalt/trailsource/internal/evidence"
	"github.com/RainerGewalt/trailsource/internal/inventory"
	"github.com/RainerGewalt/trailsource/internal/snapshotfile"
)

// Inspection is the result of a one-shot browse without MQTT, journal or
// state: what the adapter would see on its first browse.
type Inspection struct {
	Endpoint    string           `json:"endpoint"`
	Session     sessionInfo      `json:"session"`
	Namespaces  []string         `json:"namespaces"`
	BrowseRoots []string         `json:"browse_roots"`
	Fingerprint string           `json:"fingerprint"`
	Truncated   bool             `json:"truncated"`
	Visited     int              `json:"visited"`
	Requests    int              `json:"requests"`
	Took        string           `json:"took"`
	Items       []inventory.Item `json:"items"`
	// AccessUnread names, by NodeId, the access levels the server did not
	// return; Items hold 0 for them, which says nothing about the rights.
	AccessUnread map[string][]string `json:"access_unread,omitempty"`

	// Branches are the objects directly below the roots.
	Branches []Branch `json:"-"`
	// Skipped lists the browse paths this browse could not read or browse.
	// Filled only by InspectWith with Snapshot set; not part of the browse
	// --json output, which stays as in 0.1.5.
	Skipped []string `json:"-"`
	// Shape holds ValueRank and ArrayDimensions by NodeId (as in Items), read
	// only by InspectWith with Snapshot set.
	Shape map[string]Shape `json:"-"`
	// MaxDepth and MaxNodes are the browse limits the inspection used.
	MaxDepth int `json:"-"`
	MaxNodes int `json:"-"`
	// DepthLimited is set when the browse reached MaxDepth; deeper nodes may
	// be missing. Like Skipped, it is not part of the browse --json output.
	DepthLimited bool `json:"-"`
}

// Shape is the array form of a variable: nil fields were not read.
type Shape struct {
	ValueRank       *int32
	ArrayDimensions *[]uint32
	ShapeUnread     []string // array attributes the server failed to return
}

// ConnectError says that no session was opened, as opposed to a browse that
// failed on an open one.
type ConnectError struct{ Err error }

func (e *ConnectError) Error() string { return "connect: " + e.Err.Error() }
func (e *ConnectError) Unwrap() error { return e.Err }

// InspectOptions select optional parts of an inspection.
type InspectOptions struct {
	// Snapshot also reads ValueRank and ArrayDimensions and collects the
	// nodes the session may not read or browse (browse --snapshot-out).
	Snapshot bool
}

// SnapshotFile builds the snapshot file of this inspection (browse
// --snapshot-out). It carries how the session was secured but nothing it was
// secured with (no user name, password, certificate or key path) and nothing
// about the machine that ran the browse.
func (in *Inspection) SnapshotFile(sourceID string, takenAt time.Time) *snapshotfile.File {
	s := in.SessionSummary()
	depthLimited := in.DepthLimited
	endpoint := WithoutUserInfo(in.Endpoint)
	f := &snapshotfile.File{
		SnapshotVersion: snapshotfile.Version, SourceID: sourceID, Endpoint: endpoint, BrowseRoots: in.BrowseRoots,
		FingerprintVersion: inventory.FingerprintVersion, TakenAt: evidence.FormatTime(takenAt), Fingerprint: in.Fingerprint,
		Truncated: in.Truncated, DepthLimited: &depthLimited, BrowseLimits: snapshotfile.Limits{MaxDepth: in.MaxDepth, MaxNodes: in.MaxNodes},
		Session: &snapshotfile.Session{Auth: s.Auth, SecurityPolicy: s.SecurityPolicy, SecurityMode: s.SecurityMode},
		Skipped: append([]string{}, in.Skipped...), Items: make([]snapshotfile.Item, 0, len(in.Items)),
	}
	for _, it := range in.Items {
		sh := in.Shape[it.NodeID]
		f.Items = append(f.Items, snapshotfile.Item{Item: it, ValueRank: sh.ValueRank, ArrayDimensions: sh.ArrayDimensions, AccessUnread: in.AccessUnread[it.NodeID], ShapeUnread: sh.ShapeUnread})
	}
	return f
}

// WithoutUserInfo returns an endpoint URL without a user name and password. A
// URL that cannot be read is left out as a whole, since it may hold them.
func WithoutUserInfo(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil {
		return ""
	}
	if u.User == nil {
		return endpoint
	}
	u.User = nil
	return u.String()
}

// SessionSummary is the part of the session description that a snapshot
// file carries: how the session was secured, never with what.
type SessionSummary struct {
	Auth           string
	SecurityPolicy string
	SecurityMode   string
}

// SessionSummary returns how the inspection's session was secured.
func (in *Inspection) SessionSummary() SessionSummary {
	return SessionSummary{Auth: in.Session.Auth, SecurityPolicy: in.Session.SecurityPolicy, SecurityMode: in.Session.SecurityMode}
}

// Inspect connects as configured, browses once and closes the session. It
// reads attributes and references only; it never writes and never subscribes.
func Inspect(ctx context.Context, cfg *config.Config) (*Inspection, error) {
	return InspectWith(ctx, cfg, InspectOptions{})
}

// InspectWith is Inspect with optional parts. With the zero options it is
// exactly Inspect.
func InspectWith(ctx context.Context, cfg *config.Config, opts InspectOptions) (*Inspection, error) {
	client, info, err := dial(ctx, cfg)
	if err != nil {
		return nil, &ConnectError{Err: err}
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = client.Close(closeCtx)
	}()
	nsCtx, cancelNS := context.WithTimeout(ctx, cfg.RequestTimeout())
	namespaces, err := client.NamespaceArray(nsCtx)
	cancelNS()
	if err != nil {
		namespaces = client.Namespaces()
	}
	roots, err := resolveRoots(cfg.Source.BrowseRoots, namespaces)
	if err != nil {
		return nil, &RootError{Err: err}
	}
	browseCtx, cancel := context.WithTimeout(ctx, cfg.BrowseTimeout())
	defer cancel()
	started := time.Now()
	res, err := BrowseVariablesWith(browseCtx, client, roots, cfg.Source.MaxDepth, cfg.Source.MaxNodes, namespaces, BrowseOptions{Shape: opts.Snapshot})
	if err != nil {
		return nil, fmt.Errorf("browse: %w", err)
	}
	return inspection(cfg, info, namespaces, res, opts, time.Since(started)), nil
}

func inspection(cfg *config.Config, info sessionInfo, namespaces []string, res BrowseResult, opts InspectOptions, took time.Duration) *Inspection {
	items := inventoryItems(cfg.Source.ID, res.Nodes)
	in := &Inspection{Endpoint: cfg.Source.Endpoint, Session: info, Namespaces: namespaces, BrowseRoots: cfg.Source.BrowseRoots,
		Fingerprint: inventory.Fingerprint(items), Truncated: res.Truncated, Visited: res.Visited, Requests: res.Requests,
		Took: took.Round(time.Millisecond).String(), Items: items, MaxDepth: cfg.Source.MaxDepth, MaxNodes: cfg.Source.MaxNodes, DepthLimited: res.DepthLimited, Branches: res.Branches}
	for _, n := range res.Nodes {
		if len(n.AccessUnread) > 0 {
			if in.AccessUnread == nil {
				in.AccessUnread = map[string][]string{}
			}
			in.AccessUnread[n.Item.NodeID] = n.AccessUnread
		}
	}
	if opts.Snapshot {
		in.Skipped = res.Skipped
		in.Shape = make(map[string]Shape, len(res.Nodes))
		for _, n := range res.Nodes {
			in.Shape[n.Item.NodeID] = Shape{ValueRank: n.ValueRank, ArrayDimensions: n.ArrayDimensions, ShapeUnread: n.ShapeUnread}
		}
	}
	return in
}

// WaitForServer asks for the server's endpoint list, about once a second,
// until it answers or limit has passed. It opens no session, so a server that
// is still starting sees neither a login nor a certificate.
func WaitForServer(ctx context.Context, endpoint string, limit time.Duration) error {
	deadline := time.Now().Add(limit)
	for {
		tryCtx, cancel := context.WithTimeout(ctx, min(5*time.Second, max(time.Until(deadline), 100*time.Millisecond)))
		_, err := opcua.GetEndpoints(tryCtx, endpoint)
		cancel()
		switch {
		case err == nil:
			return nil
		case ctx.Err() != nil:
			return ctx.Err()
		case time.Until(deadline) <= time.Second:
			return fmt.Errorf("no answer within %s: %w", limit, err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// Endpoint is one entry of a server's endpoint list.
type Endpoint struct {
	URL            string   `json:"url"`
	SecurityPolicy string   `json:"security_policy"`
	SecurityMode   string   `json:"security_mode"`
	SecurityLevel  uint8    `json:"security_level"`
	UserTokens     []string `json:"user_tokens"`
	ApplicationURI string   `json:"application_uri,omitempty"`
	Thumbprint     string   `json:"server_certificate_thumbprint,omitempty"`
	ProductURI     string   `json:"product_uri,omitempty"`
}

// Endpoints asks the server for its endpoint list (GetEndpoints, no session).
func Endpoints(ctx context.Context, url string) ([]Endpoint, error) {
	eps, err := opcua.GetEndpoints(ctx, url)
	if err != nil {
		return nil, err
	}
	out := make([]Endpoint, 0, len(eps))
	for _, ep := range eps {
		e := Endpoint{URL: ep.EndpointURL, SecurityPolicy: strings.TrimPrefix(ep.SecurityPolicyURI, ua.SecurityPolicyURIPrefix),
			SecurityMode: modeName(ep.SecurityMode), SecurityLevel: ep.SecurityLevel}
		if ep.Server != nil {
			e.ApplicationURI, e.ProductURI = ep.Server.ApplicationURI, ep.Server.ProductURI
		}
		if len(ep.ServerCertificate) > 0 {
			e.Thumbprint = Thumbprint(ep.ServerCertificate)
		}
		for _, t := range ep.UserIdentityTokens {
			if t != nil {
				e.UserTokens = append(e.UserTokens, tokenName(t.TokenType))
			}
		}
		out = append(out, e)
	}
	return out, nil
}

func modeName(m ua.MessageSecurityMode) string {
	switch m {
	case ua.MessageSecurityModeNone:
		return "None"
	case ua.MessageSecurityModeSign:
		return "Sign"
	case ua.MessageSecurityModeSignAndEncrypt:
		return "SignAndEncrypt"
	default:
		return fmt.Sprintf("Invalid(%d)", m)
	}
}

func tokenName(t ua.UserTokenType) string {
	switch t {
	case ua.UserTokenTypeAnonymous:
		return "anonymous"
	case ua.UserTokenTypeUserName:
		return "username"
	case ua.UserTokenTypeCertificate:
		return "certificate"
	case ua.UserTokenTypeIssuedToken:
		return "issued"
	default:
		return fmt.Sprintf("unknown(%d)", t)
	}
}
