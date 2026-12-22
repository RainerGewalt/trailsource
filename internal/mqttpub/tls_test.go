package mqttpub

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eclipse/paho.mqtt.golang/packets"
)

// firstBytes accepts connections, hands on the first byte of each and closes
// it: 0x16 starts a TLS handshake, 0x10 an MQTT CONNECT in clear, G the
// request of a WebSocket.
func firstBytes(t *testing.T, network, address string) (addr string, first chan byte) {
	t.Helper()
	l, err := net.Listen(network, address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	first = make(chan byte, 16)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
			b := make([]byte, 1)
			_, _ = c.Read(b) // a connection that sends nothing counts as 0
			first <- b[0]
			_ = c.Close()
		}
	}()
	return l.Addr().String(), first
}

// TLS switched on and an address without TLS: refused before anything is
// dialled, with a message that holds neither login nor address.
func TestTLSWithAnUnencryptedAddressNeverConnects(t *testing.T) {
	const login = "Reader:Geheim@"
	addr, first := firstBytes(t, "tcp", "127.0.0.1:0")
	socket := filepath.Join(t.TempDir(), "m.sock")
	_, firstUnix := firstBytes(t, "unix", socket)
	_, port, _ := net.SplitHostPort(addr)
	for broker, want := range map[string]string{
		"tcp://" + login + addr:                  "(tcp://)",
		"TCP://" + login + addr:                  "(tcp://)",
		"mqtt://" + login + addr:                 "(mqtt://)",
		"ws://" + login + addr + "/mqtt?t=T0ken": "(ws://)",
		"unix://" + socket:                       "(unix://)",
		login + addr:                             "(no scheme, which means tcp://)",
		addr:                                     "(no scheme, which means tcp://)",
		":" + port:                               "(no scheme, which means tcp://)",
		"":                                       "(no scheme, which means tcp://)",
		DefaultBroker:                            "the default when it is not set",
		"Geheim://" + login + addr:               "a scheme that is not supported",
		"https://" + login + addr:                "a scheme that is not supported",
		"tcp:ssl://" + login + addr:              "(tcp://)",
		"tcp://Reader:12/ssl://Geheim@" + addr:   "(tcp://)",
	} {
		_, err := New(Options{Broker: broker, ClientID: "c", UseTLS: true, InsecureSkipVerify: true, connectWait: 300 * time.Millisecond})
		if err == nil || !strings.Contains(err.Error(), "mqtt.tls.enabled is true") || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", broker, err)
			continue
		}
		assertNoLogin(t, err.Error())
		if strings.Contains(err.Error(), addr) {
			t.Errorf("the error holds the address: %v", err)
		}
	}
	// A malformed one stays malformed, whatever its scheme.
	if err := CheckTLS("ssl://Reader:Ge/heim@h", true); err == nil || !strings.Contains(err.Error(), "not a valid address") {
		t.Errorf("%v", err)
	} else {
		assertNoLogin(t, err.Error())
	}
	select {
	case b := <-first:
		t.Errorf("a connection was made, first byte %#x", b)
	case b := <-firstUnix:
		t.Errorf("a connection was made over the socket, first byte %#x", b)
	case <-time.After(300 * time.Millisecond):
	}
}

// Every scheme of the library: with TLS switched on, each connection starts
// with a TLS handshake, the second attempt as well; without it the scheme
// decides as before.
func TestSchemeDecidesTheTransport(t *testing.T) {
	var wg sync.WaitGroup // all at once: each waits for a second attempt
	for scheme, encrypted := range brokerSchemes {
		for _, enabled := range []bool{true, false} {
			if scheme == "unix" || enabled && !encrypted {
				continue // unix has no address here; the others never connect, see above
			}
			want := byte(0x10)
			switch {
			case encrypted:
				want = 0x16
			case scheme == "ws":
				want = 'G'
			}
			addr, first := firstBytes(t, "tcp", "127.0.0.1:0")
			wg.Go(func() {
				if _, err := New(Options{Broker: scheme + "://Reader:Geheim@" + addr, ClientID: "c", UseTLS: enabled, connectWait: 2500 * time.Millisecond}); err == nil {
					t.Errorf("%s: connected", scheme)
				}
				if len(first) < 2 {
					t.Errorf("%s, enabled %t: %d connection(s), want a second attempt", scheme, enabled, len(first))
				}
				for len(first) > 0 {
					if b := <-first; b != want {
						t.Errorf("%s, enabled %t: first byte %#x, want %#x", scheme, enabled, b, want)
					}
				}
			})
		}
	}
	wg.Wait()
}

// After a loss the connection comes back with TLS, and the certificate is
// checked against ca_cert each time.
func TestReconnectKeepsTLS(t *testing.T) {
	cert, ca := selfSigned(t)
	raw, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := &recordingListener{Listener: raw, first: make(chan byte, 16)}
	logins := make(chan login, 16)
	serveMQTT(t, tls.NewListener(l, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}), packets.Accepted, 1, logins)
	p, err := New(Options{Broker: "ssl://Reader:Geheim@" + raw.Addr().String(), ClientID: "c", UseTLS: true, CACertPath: ca, connectWait: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for i := range 2 {
		select {
		case got := <-logins:
			if got != (login{"Reader", "Geheim"}) {
				t.Errorf("connection %d signed in as %+v", i, got)
			}
			if b := <-l.first; b != 0x16 {
				t.Errorf("connection %d starts with %#x", i, b)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("no connection %d", i)
		}
	}
}

// recordingListener hands on the first byte a client sends.
type recordingListener struct {
	net.Listener
	first chan byte
}

func (l *recordingListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &recordingConn{Conn: c, first: l.first}, nil
}

type recordingConn struct {
	net.Conn
	first chan byte
	seen  bool
}

func (c *recordingConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 && !c.seen {
		c.seen = true
		c.first <- p[0]
	}
	return n, err
}

func selfSigned(t *testing.T) (cert tls.Certificate, caFile string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test broker"}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	caFile = filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, caFile
}
