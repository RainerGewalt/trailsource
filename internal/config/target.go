package config

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"time"
)

// nodeID is the written form of a NodeId: i=, s=, g= or b=, with a namespace
// in front unless it is namespace 0.
var nodeID = regexp.MustCompile(`^(ns=\d+;|nsu=[^;]+;)?[isgb]=.`)

// BrowseMaxNodes is max_nodes of a browse without a configuration file. It is
// above the default of a file because nothing is subscribed: the only cost of
// a larger address space is a longer browse.
const BrowseMaxNodes = 10000

// BrowseTarget is what "trailsource browse <opc.tcp://...>" takes from the
// command line instead of a configuration file. Zero values take the defaults.
type BrowseTarget struct {
	Endpoint string
	Roots    []string
	MaxDepth int
	MaxNodes int
	Timeout  time.Duration // of the whole browse
}

// ForBrowse builds the configuration of a one-shot browse without a file:
// an anonymous session with security policy None, as a file without security
// settings gives. A secured session or a login needs a file, so that no
// password, key or trust decision is ever taken from the command line.
//
// The result is good for browse only: it names no real site, line or device
// and has no config_version.
func ForBrowse(t BrowseTarget) (*Config, error) {
	u, err := url.Parse(t.Endpoint)
	if err != nil || u.Scheme != "opc.tcp" || u.Host == "" {
		// Without the URL: it may hold a password.
		return nil, errors.New("the server address must have the form opc.tcp://host:port/path")
	}
	if u.User != nil {
		return nil, errors.New("the server address holds a user name or password; it would be written into the snapshot file. Use --config with source.auth: username")
	}
	for _, r := range t.Roots {
		if !nodeID.MatchString(r) {
			return nil, fmt.Errorf("--root %q is not a node id; it looks like nsu=<namespace URI>;s=<identifier> or i=85. Without --root, browse lists the server's objects with their node ids", r)
		}
	}
	var c Config
	c.Site, c.Line, c.Device = "browse", "browse", "browse"
	c.Source.ID = tok(u.Host)
	c.Source.Endpoint = t.Endpoint
	c.Source.BrowseRoots = t.Roots
	c.Source.MaxDepth = t.MaxDepth
	c.Source.MaxNodes = t.MaxNodes
	if c.Source.MaxNodes <= 0 {
		c.Source.MaxNodes = BrowseMaxNodes
	}
	if t.Timeout > 0 {
		c.Source.BrowseTimeoutS = max(1, int((t.Timeout+time.Second-1)/time.Second))
	}
	c.applyDefaults()
	if err := c.validate(); err != nil {
		return nil, err
	}
	return &c, nil
}
