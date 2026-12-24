package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gopcua/opcua/ua"

	"github.com/RainerGewalt/trailsource/internal/config"
	"github.com/RainerGewalt/trailsource/internal/opcua"
	"github.com/RainerGewalt/trailsource/internal/trust"
)

// missingCertificate says how to get TrailSource's own certificate when a
// secured session needs one that is not there. It is asked before the server
// is, whose certificate would otherwise be the first thing to be refused.
func missingCertificate(cfg *config.Config) string {
	src := cfg.Source
	if src.SecurityMode == "None" {
		return ""
	}
	for _, file := range []string{src.CertificateFile, src.PrivateKeyFile} {
		if _, err := os.Stat(file); errors.Is(err, os.ErrNotExist) {
			out := fmt.Sprintf("%s needs a certificate of TrailSource's own, and %s does not exist", src.SecurityMode, file)
			if strings.HasPrefix(file, filepath.Join(src.PKIDir, "own")) {
				out += fmt.Sprintf("; create it once: trailsource gen-cert --uri urn:trailsource:my-client --pki %s", src.PKIDir)
			}
			return out
		}
	}
	return ""
}

// nextStep says what to do about an error of a browse, in one line; "" when
// the error says it already. It names neither user name nor password.
func nextStep(cfg *config.Config, err error) string {
	src := cfg.Source
	var noRoot *opcua.RootError
	if errors.As(err, &noRoot) {
		return fmt.Sprintf("the root was given as %s; without a root, browse lists the server's namespaces and objects with their node ids", strings.Join(src.BrowseRoots, ", "))
	}
	var noSession *opcua.ConnectError
	if !errors.As(err, &noSession) {
		return ""
	}
	endpoints := fmt.Sprintf("`trailsource endpoints %s` lists the security modes and logins the server accepts", opcua.WithoutUserInfo(src.Endpoint))
	var refused *trust.Rejection
	if errors.As(err, &refused) {
		if refused.Check == trust.CheckUntrusted && refused.RejectedFile != "" {
			return fmt.Sprintf("this is the certificate of the server. Compare the thumbprint with the one its administrator sees; if it is the same, move %s to %s and run the command again", refused.RejectedFile, filepath.Join(src.PKIDir, "trusted", "certs"))
		}
		return fmt.Sprintf("docs/CONNECT_YOUR_SERVER.md, \"When it does not work\", explains %s", refused.Check)
	}
	is := func(codes ...ua.StatusCode) bool {
		for _, code := range codes {
			if errors.Is(err, code) {
				return true
			}
		}
		return false
	}
	switch {
	case src.SecurityMode != "None" && is(ua.StatusBadCertificateUntrusted, ua.StatusBadSecurityChecksFailed):
		own := src.CertificateFile
		if raw, err := os.ReadFile(own); err == nil {
			own += ", thumbprint " + trust.Thumbprint(raw)
		}
		return fmt.Sprintf("this is TrailSource's own certificate, and the server refuses it (%s). Have it trusted on the server, which usually lists it as rejected now, and run the command again", own)
	case is(ua.StatusBadIdentityTokenRejected, ua.StatusBadIdentityTokenInvalid, ua.StatusBadUserAccessDenied):
		if src.Auth == "anonymous" {
			return "the server does not accept an anonymous session. configs/browse-login.yaml and docs/COMPARE_INTERFACES.md show a login; " + endpoints
		}
		return "the server refused the login: check source.username and source.password; " + endpoints
	case src.SecurityMode == "None" && is(ua.StatusBadSecurityPolicyRejected, ua.StatusBadSecurityModeRejected, ua.StatusBadSecurityModeInsufficient):
		return "the server does not accept a session without encryption. configs/browse-secured.yaml and docs/COMPARE_INTERFACES.md show one with it; " + endpoints
	}
	var network net.Error
	if errors.As(err, &network) || errors.Is(err, context.DeadlineExceeded) {
		return "check the address, and that the server is running and can be reached from here; --wait 60s waits for one that is still starting"
	}
	return endpoints
}

// duration is a time on the command line. The message of flag.Duration for a
// missing unit is "parse error".
type duration time.Duration

func (d *duration) String() string { return time.Duration(*d).String() }

func (d *duration) Set(s string) error {
	v, err := time.ParseDuration(s)
	if err != nil {
		if _, number := strconv.ParseFloat(s, 64); number == nil {
			return fmt.Errorf("the unit is missing: write %ss for seconds or %sm for minutes", s, s)
		}
		return errors.New("write a number and a unit, for example 30s, 5m or 1h")
	}
	*d = duration(v)
	return nil
}
