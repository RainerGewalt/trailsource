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

// BrowseTarget is what "trailsource browse" takes from the command line. Zero
// values take what the configuration file says, or the defaults.
type BrowseTarget struct {
	Endpoint string // without a file only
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
	if err := t.Check(); err != nil {
		return nil, err
	}
	var c Config
	c.Source.Endpoint = t.Endpoint
	t.prepare(&c)
	c.applyDefaults()
	if err := c.validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

// LoadForBrowse is Load for a one-shot browse. The values of the command line
// go before those of the file. site, line and device may be missing, as a
// browse writes no record; such a file holds the server alone and takes the
// limit of a browse without a file.
func LoadForBrowse(path string, t BrowseTarget) (*Config, []string, error) {
	return load(path, t.prepare)
}

// Check refuses values that cannot be meant.
func (t BrowseTarget) Check() error {
	if t.MaxDepth < 0 || t.MaxNodes < 0 || t.Timeout < 0 {
		return errors.New("--max-depth, --max-nodes and --timeout must not be negative")
	}
	for _, r := range t.Roots {
		if !nodeID.MatchString(r) {
			return fmt.Errorf("--root %q is not a node id; it looks like nsu=<namespace URI>;s=<identifier> or i=85. Without --root, browse lists the server's objects with their node ids", r)
		}
	}
	return nil
}

func (t BrowseTarget) prepare(c *Config) {
	if c.Site == "" || c.Line == "" || c.Device == "" {
		for _, name := range []*string{&c.Site, &c.Line, &c.Device} {
			if *name == "" {
				*name = "browse"
			}
		}
		if u, err := url.Parse(c.Source.Endpoint); err == nil && c.Source.ID == "" {
			c.Source.ID = tok(u.Host)
		}
		if c.Source.MaxNodes <= 0 {
			c.Source.MaxNodes = BrowseMaxNodes
		}
	}
	if len(t.Roots) > 0 {
		c.Source.BrowseRoots = t.Roots
	}
	if t.MaxDepth > 0 {
		c.Source.MaxDepth = t.MaxDepth
	}
	if t.MaxNodes > 0 {
		c.Source.MaxNodes = t.MaxNodes
	}
	if t.Timeout > 0 {
		c.Source.BrowseTimeoutS = max(1, int((t.Timeout+time.Second-1)/time.Second))
	}
}
