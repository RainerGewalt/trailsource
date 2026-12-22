package mqttpub

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// DefaultBroker is the address used when mqtt.broker is not set.
const DefaultBroker = "tcp://localhost:1883"

// brokerSchemes are the schemes the MQTT library connects with, and whether
// it encrypts the connection. Only the scheme decides that (openConnection):
// for the others the library ignores a TLS configuration without a word.
var brokerSchemes = map[string]bool{
	"tcp": false, "mqtt": false, "ws": false, "unix": false,
	"ssl": true, "tls": true, "mqtts": true, "mqtt+ssl": true, "tcps": true, "wss": true,
}

// CheckTLS refuses an address that would connect without TLS although TLS is
// switched on. The address is not rewritten: the port usually differs as
// well, and only the operator knows it. The error names the scheme at most.
func CheckTLS(broker string, enabled bool) error {
	if !enabled {
		return nil
	}
	u, err := parseBroker(broker)
	if err != nil {
		return err
	}
	encrypted, known := brokerSchemes[u.Scheme]
	if encrypted {
		return nil
	}
	scheme := u.Scheme + "://"
	switch {
	case broker == DefaultBroker:
		scheme = DefaultBroker + ", the default when it is not set"
	case !strings.Contains(broker, "://"):
		scheme = "no scheme, which means tcp://"
	case !known:
		scheme = "a scheme that is not supported"
	}
	return fmt.Errorf("mqtt.tls.enabled is true, but mqtt.broker (%s) connects without TLS, login included; refusing to connect. "+
		"Use ssl://, tls://, mqtts://, mqtt+ssl://, tcps:// or wss:// and the TLS port of the broker", scheme)
}

// addressNotShown stands for an address that could hold a login in a place
// where url.Parse does not look for one.
const addressNotShown = "the address in mqtt.broker (not shown: it may hold a login)"

// parseBroker reads the address the way the MQTT library does (AddBroker).
// Its error never quotes the address, unlike the one of url.Parse.
func parseBroker(broker string) (*url.URL, error) {
	if strings.HasPrefix(broker, ":") {
		broker = "127.0.0.1" + broker
	}
	if !strings.Contains(broker, "://") {
		broker = "tcp://" + broker
	}
	u, err := url.Parse(broker)
	if err != nil {
		return nil, errors.New("mqtt.broker is not a valid address; expected <scheme>://<host>:<port>")
	}
	return u, nil
}

// redactor keeps the login and the parameters of the broker address out of
// everything this package logs or returns. The address itself, with them,
// goes to the MQTT library only.
type redactor struct {
	address string   // scheme, host and port, for the log
	secrets []string // what no text of the library may hold, in lower case
}

func newRedactor(o Options) redactor {
	r := redactor{address: addressNotShown}
	r.add(o.Username, o.Password)
	u, err := parseBroker(o.Broker)
	if err != nil {
		return r
	}
	if u.User != nil {
		password, _ := u.User.Password()
		r.add(u.User.Username(), password, u.User.String())
		// As written in the configuration, which can encode other characters
		// than the library does.
		authority := o.Broker
		if _, rest, ok := strings.Cut(authority, "://"); ok {
			authority = rest
		}
		if i := strings.IndexAny(authority, "/?#"); i >= 0 {
			authority = authority[:i]
		}
		if i := strings.LastIndex(authority, "@"); i >= 0 {
			rawUser, rawPassword, _ := strings.Cut(authority[:i], ":")
			r.add(rawUser, rawPassword)
		}
	}
	r.add(u.RawQuery, u.Fragment)
	for _, values := range u.Query() {
		r.add(values...)
	}
	// Query leaves out what it cannot decode.
	for _, pair := range strings.FieldsFunc(u.RawQuery, func(c rune) bool { return c == '&' || c == ';' }) {
		_, value, _ := strings.Cut(pair, "=")
		r.add(value)
	}
	if u.Scheme != "unix" && len(u.Path) > 1 {
		r.add(u.Path, u.EscapedPath())
	}
	// With an unencoded /, ? or # in the password the address ends there for
	// url.Parse: the user name looks like the host, the rest like a path. An
	// address encoded twice leaves a % in the host; in brackets it belongs to
	// an IPv6 zone.
	misread := strings.Contains(u.Path+u.RawQuery+u.Fragment+u.Opaque, "@") ||
		strings.Contains(u.Host, "%") && !strings.HasPrefix(u.Host, "[")
	switch {
	case misread:
	case u.Scheme == "unix":
		r.address = "unix://" + u.Host + u.Path
	case u.Host != "":
		if _, known := brokerSchemes[u.Scheme]; known {
			r.address = u.Scheme + "://" + u.Host
		}
	}
	return r
}

// add records values with the spellings an error text may give them.
func (r *redactor) add(values ...string) {
	for _, v := range values {
		if v == "" {
			continue
		}
		quoted := strconv.Quote(v)
		for _, s := range []string{v, url.QueryEscape(v), url.PathEscape(v), quoted[1 : len(quoted)-1]} {
			r.secrets = append(r.secrets, strings.ToLower(s))
		}
	}
}

// clean returns an error of the MQTT library, of the network or of the
// broker for the log. One that holds a secret is withheld as a whole:
// blanking out the part alone would let a short secret be guessed from the
// words around it. Without an address to show, it is not known what is
// secret, and every text is withheld. The original is not wrapped, so it
// cannot be printed further up.
func (r redactor) clean(err error) error {
	if err == nil {
		return nil
	}
	if r.address == addressNotShown {
		return fmt.Errorf("error of type %T, text not shown: the address in mqtt.broker may hold a login that cannot be told apart", err)
	}
	text := err.Error()
	lower := strings.ToLower(text)
	for _, s := range r.secrets {
		if strings.Contains(lower, s) {
			return fmt.Errorf("error of type %T, text not shown: it holds a part of the login or of the parameters of the broker address", err)
		}
	}
	return errors.New(text)
}
