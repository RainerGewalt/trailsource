package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gopcua/opcua/ua"

	"github.com/RainerGewalt/trailsource/internal/config"
	"github.com/RainerGewalt/trailsource/internal/opcua"
	"github.com/RainerGewalt/trailsource/internal/trust"
)

// One line says whose certificate or which login was refused. An address
// that does not answer gets no hint at "endpoints", which would fail as well.
func TestNextStep(t *testing.T) {
	dir := t.TempDir()
	own := filepath.Join(dir, "own", "certs", "client.der")
	if err := os.MkdirAll(filepath.Dir(own), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(own, []byte("certificate"), 0o600); err != nil {
		t.Fatal(err)
	}
	source := func(mode, auth string) *config.Config {
		var c config.Config
		c.Source.Endpoint, c.Source.SecurityMode, c.Source.Auth = "opc.tcp://reader:geheim@plc:4840", mode, auth
		c.Source.Username, c.Source.Password = "reader", "geheim"
		c.Source.PKIDir, c.Source.CertificateFile = dir, own
		return &c
	}
	connect := func(err error) error { return &opcua.ConnectError{Err: fmt.Errorf("session: %w", err)} }
	const list = "trailsource endpoints opc.tcp://plc:4840"
	for name, c := range map[string]struct {
		source *config.Config
		err    error
		want   []string
		not    string
	}{
		"server certificate not trusted": {source("SignAndEncrypt", "anonymous"),
			connect(&trust.Rejection{Check: trust.CheckUntrusted, Thumbprint: "ab", RejectedFile: "pki/rejected/ab.der"}),
			[]string{"certificate of the server", "Compare the thumbprint", "move pki/rejected/ab.der to " + filepath.Join(dir, "trusted", "certs")}, "own certificate"},
		"server certificate expired": {source("Sign", "anonymous"),
			connect(&trust.Rejection{Check: trust.CheckExpired, RejectedFile: "pki/rejected/ab.der"}),
			[]string{"docs/CONNECT_YOUR_SERVER.md", "expired"}, "move"},
		"own certificate refused": {source("SignAndEncrypt", "username"), connect(ua.StatusBadCertificateUntrusted),
			[]string{"TrailSource's own certificate", own + ", thumbprint " + trust.Thumbprint([]byte("certificate")), "on the server"}, "the certificate of the server"},
		"own certificate refused without a reason": {source("Sign", "anonymous"), connect(ua.StatusBadSecurityChecksFailed),
			[]string{"TrailSource's own certificate"}, "login"},
		"login refused":      {source("None", "username"), connect(ua.StatusBadUserAccessDenied), []string{"refused the login", "source.password", list}, "certificate"},
		"anonymous refused":  {source("None", "anonymous"), connect(ua.StatusBadIdentityTokenRejected), []string{"does not accept an anonymous session", "configs/browse-login.yaml", list}, "source.password"},
		"no open session":    {source("None", "anonymous"), connect(ua.StatusBadSecurityPolicyRejected), []string{"without encryption", "configs/browse-secured.yaml", list}, "login:"},
		"another policy":     {source("Sign", "anonymous"), connect(ua.StatusBadSecurityPolicyRejected), []string{list}, "without encryption"},
		"connection refused": {source("None", "anonymous"), connect(&net.OpError{Op: "dial", Err: errors.New("refused")}), []string{"check the address", "--wait 60s"}, "endpoints"},
		"unknown host":       {source("None", "anonymous"), connect(&net.DNSError{Err: "no such host"}), []string{"check the address"}, "endpoints"},
		"timeout":            {source("None", "anonymous"), connect(context.DeadlineExceeded), []string{"check the address"}, "endpoints"},
		"unknown root":       {source("None", "anonymous"), &opcua.RootError{Err: ua.StatusBadNodeIDUnknown}, []string{"without a root, browse lists"}, "endpoints"},
	} {
		got := nextStep(c.source, c.err)
		for _, want := range c.want {
			if !strings.Contains(got, want) {
				t.Errorf("%s: %q does not say %q", name, got, want)
			}
		}
		if got == "" || strings.Contains(got, c.not) || strings.Contains(got, "geheim") || strings.Contains(got, "reader") {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got := nextStep(source("None", "anonymous"), errors.New("read failed")); got != "" {
		t.Errorf("an error after the connection: %q", got)
	}
}
