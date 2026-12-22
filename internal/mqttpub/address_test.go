package mqttpub

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eclipse/paho.mqtt.golang/packets"
)

// The parts of the test login. None of them occurs in an ordinary message.
var loginParts = []string{"Reader", "Geheim", "eheim", "dom", "T0ken", "tenant7"}

func assertNoLogin(t *testing.T, text string) {
	t.Helper()
	for _, part := range loginParts {
		if strings.Contains(text, part) {
			t.Errorf("the output holds %q:\n%s", part, text)
		}
	}
}

// logBuffer collects what the package logs, from several goroutines.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func captureLog(t *testing.T) *logBuffer {
	b := &logBuffer{}
	log.SetOutput(b)
	t.Cleanup(func() { log.SetOutput(io.Discard) })
	return b
}

type login struct{ user, password string }

// testBroker answers every CONNECT with code and hands on the login it got.
// It drops the first connections, as many as drop says, right after the
// answer; with a negative drop it never answers.
func testBroker(t *testing.T, code byte, drop int) (addr string, logins chan login) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	logins = make(chan login, 16)
	serveMQTT(t, l, code, drop, logins)
	return l.Addr().String(), logins
}

func serveMQTT(t *testing.T, l net.Listener, code byte, drop int, logins chan login) {
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for n := 0; ; n++ {
			c, err := l.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { _ = c.Close() })
			go func(n int) {
				for {
					p, err := packets.ReadPacket(c)
					if err != nil {
						return
					}
					switch p := p.(type) {
					case *packets.ConnectPacket:
						select {
						case logins <- login{p.Username, string(p.Password)}:
						default:
						}
						if drop < 0 {
							continue
						}
						ack := packets.NewControlPacket(packets.Connack).(*packets.ConnackPacket)
						ack.ReturnCode = code
						_ = ack.Write(c)
						if n < drop {
							time.Sleep(50 * time.Millisecond)
							_ = c.Close()
						}
					case *packets.PingreqPacket:
						_ = packets.NewControlPacket(packets.Pingresp).Write(c)
					}
				}
			}(n)
		}
	}()
}

// A login in mqtt.broker keeps working, decoded, and wins over the separate
// settings as before. The log of the first connection, of the loss and of
// the reconnect names the broker without it.
func TestLoginInTheBrokerAddressWorksAndIsNotLogged(t *testing.T) {
	for _, tc := range []struct {
		name, userinfo, user, password string
		want                           login
	}{
		{"plain", "Reader:Geheim@", "", "", login{"Reader", "Geheim"}},
		{"encoded", "Reader%40dom:%47eheim%2F1%3A%40@", "", "", login{"Reader@dom", "Geheim/1:@"}},
		{"wins over the settings", "Reader:Geheim@", "tenant7", "T0ken", login{"Reader", "Geheim"}},
		{"user only", "Reader@", "tenant7", "T0ken", login{"Reader", "T0ken"}},
		{"separate settings", "", "Reader", "Geheim", login{"Reader", "Geheim"}},
		{"none", "", "", "", login{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := captureLog(t)
			addr, logins := testBroker(t, packets.Accepted, 1)
			p, err := New(Options{Broker: "tcp://" + tc.userinfo + addr, ClientID: "c", Username: tc.user, Password: tc.password, HealthTopic: "health"})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			for i := range 2 {
				select {
				case got := <-logins:
					if got != tc.want {
						t.Errorf("connection %d signed in as %+v, want %+v", i, got, tc.want)
					}
				case <-time.After(10 * time.Second):
					t.Fatalf("no connection %d; log:\n%s", i, out)
				}
			}
			eventually(t, func() bool { return strings.Count(out.String(), "mqtt connected broker=tcp://"+addr+" ") == 2 })
			if !strings.Contains(out.String(), "mqtt connection lost: EOF") {
				t.Errorf("the loss and its reason are not logged:\n%s", out)
			}
			assertNoLogin(t, out.String())
		})
	}
}

// No connection: the message names host and port, not the login, whether
// the broker is silent, refuses the login or is not there.
func TestTimeoutDoesNotShowTheLogin(t *testing.T) {
	silent, _ := testBroker(t, 0, -1)
	refusing, _ := testBroker(t, packets.ErrRefusedBadUsernameOrPassword, 0)
	for name, addr := range map[string]string{"silent": silent, "refusing": refusing, "not there": "127.0.0.1:1"} {
		t.Run(name, func(t *testing.T) {
			out := captureLog(t)
			_, err := New(Options{Broker: "tcp://Reader%40dom:%47eheim@" + addr + "/T0ken?key=T0ken", ClientID: "c", connectWait: 200 * time.Millisecond})
			if err == nil || !strings.Contains(err.Error(), "no connection to tcp://"+addr+" within") {
				t.Fatalf("%v", err)
			}
			assertNoLogin(t, err.Error()+out.String())
		})
	}
}

func TestAddressShownForTheBroker(t *testing.T) {
	for broker, want := range map[string]string{
		"tcp://plc-broker:1883":                         "tcp://plc-broker:1883",
		"plc-broker:1883":                               "tcp://plc-broker:1883",
		":1883":                                         "tcp://127.0.0.1:1883",
		"tcp://[fe80::1%25eth0]:1883":                   "tcp://[fe80::1%eth0]:1883",
		"unix:///run/mosquitto.sock":                    "unix:///run/mosquitto.sock",
		"unix://Reader:Geheim@/run/m.sock":              "unix:///run/m.sock",
		"ssl://Reader:Geheim@h:8883":                    "ssl://h:8883",
		"Reader:Geheim@h:1883":                          "tcp://h:1883",
		"tcp://Reader@h:1883":                           "tcp://h:1883",
		"tcp://:Geheim@h:1883":                          "tcp://h:1883",
		"tcp://Reader:Ge@heim@h:1883":                   "tcp://h:1883",
		"tcp://Reader%40dom:%47eheim@h:1883":            "tcp://h:1883",
		"wss://Reader:Geheim@h/mqtt?access_token=T0ken": "wss://h",
		"wss://h:443/T0ken#T0ken":                       "wss://h:443",
		// Read by url.Parse as host "Reader" with a path.
		"tcp://Reader:12/Geheim@h:1883":      addressNotShown,
		"tcp://Reader:12?Geheim@h:1883":      addressNotShown,
		"tcp://Reader:12#Geheim@h:1883":      addressNotShown,
		"tcp://Reader:12/Geheim%40h:1883":    addressNotShown,
		"tcp://Reader%253AGeheim%2540h:1883": addressNotShown,
		"Geheim://Reader@h":                  addressNotShown,
		// Not an address at all.
		"tcp://Reader:Geheim":            addressNotShown,
		"tcp://Reader:Ge/heim@h:1883":    addressNotShown,
		"tcp://Reader%3AGeheim%40h:1883": addressNotShown,
		"tcp://Reader:Geheim%zz@h:1883":  addressNotShown,
		"tcp://Reader:Geheim@h:1883\n":   addressNotShown,
		"tcp://Reader:Geheim@h:Geheim":   addressNotShown,
	} {
		if got := newRedactor(Options{Broker: broker}).address; got != want {
			t.Errorf("%q is shown as %q, want %q", broker, got, want)
		}
	}
}

// An address that cannot be read stops the start at once, and neither the
// error nor the TLS server name falls back to it.
func TestMalformedBrokerAddressIsNotRepeated(t *testing.T) {
	for _, broker := range []string{
		"tcp://Reader:Geheim", "tcp://Reader:Ge/heim@h:1883", "tcp://Reader%3AGeheim%40h:1883",
		"ssl://Reader:Geheim%zz@h:8883", "Reader:Geheim", "tcp://Reader:Geheim@h:1883\n", "tcp://Reader Geheim@h",
	} {
		out := captureLog(t)
		started := time.Now()
		_, err := New(Options{Broker: broker, ClientID: "c", UseTLS: true})
		if err == nil || !strings.Contains(err.Error(), "mqtt.broker is not a valid address") || time.Since(started) > 5*time.Second {
			t.Errorf("%q: %v", broker, err)
			continue
		}
		assertNoLogin(t, err.Error()+out.String())
		if host := hostFromBrokerURL(broker); host != "" {
			t.Errorf("TLS server name %q", host)
		}
	}
	for broker, want := range map[string]string{
		"ssl://Reader:Geheim@h.example:8883": "h.example", "Reader:Geheim@h.example:8883": "h.example",
		"h.example:8883": "h.example", "h.example": "h.example", "ssl://[::1]:8883": "::1",
	} {
		cfg, err := createTLSConfig(Options{Broker: broker})
		if got := hostFromBrokerURL(broker); got != want || err != nil || (net.ParseIP(want) == nil) != (cfg.ServerName == want) {
			t.Errorf("%s: host %q, server name %q", broker, got, cfg.ServerName)
		}
	}
}

// Errors of the library can quote the address, or a text of the broker that
// repeats a part of it. Such a text is withheld as a whole; others pass.
func TestLibraryErrorsDoNotCarryTheLogin(t *testing.T) {
	broker := `wss://Reader%40dom:Geheim%22%2F1@h:443/T0kenpath/x%20y?access_token=T0ken%2F2&bad=%zzT0ken3`
	hide := newRedactor(Options{Broker: broker, Username: "tenant7", Password: "Geheim/2"})
	_, parseErr := url.Parse(broker + "\n")
	for _, err := range []error{
		parseErr,
		fmt.Errorf("dial: %w", &url.Error{Op: "Get", URL: broker, Err: io.EOF}),
		errors.New("refused for Reader@dom"),
		errors.New("refused for Reader%40dom"),
		errors.New(`password Geheim"/1`),
		errors.New(`"password Geheim\"/1 refused"`),
		errors.New("password Geheim%22%2F1"),
		errors.New("separate password Geheim/2"),
		errors.New("separate password Geheim%2F2"),
		errors.New("close 1008: token T0ken/2"),
		errors.New("close 1008: token T0ken%2F2"),
		errors.New("close 1008: token %zzT0ken3"),
		errors.New("no handler for /T0kenpath/x y"),
		errors.New("no handler for /T0kenpath/x%20y"),
		errors.New("not allowed: tenant7"),
		errors.New("refused for READER@DOM"),
	} {
		got := hide.clean(err)
		assertNoLogin(t, got.Error())
		assertNoLogin(t, fmt.Sprintf("%+v %#v", got, got))
		if !strings.Contains(got.Error(), "text not shown") || errors.Unwrap(got) != nil {
			t.Errorf("%v", got)
		}
	}
	// The spelling of the configuration, here with ! and ' encoded, which the
	// library writes plainly.
	got := newRedactor(Options{Broker: "tcp://:Geheim%21%2F'@h:1883"}).clean(errors.New("bad address :Geheim%21%2F'@h"))
	assertNoLogin(t, got.Error())
	if got := hide.clean(io.EOF); got.Error() != "EOF" {
		t.Errorf("an ordinary error became %q", got)
	}
	if hide.clean(nil) != nil {
		t.Error("no error became one")
	}
	// Misread addresses: the library looks up the user name as the host.
	for _, broker := range []string{"tcp://Reader:12/Geheim@h", "tcp:Reader://Geheim@h", "tcp://Reader:Ge/heim@h"} {
		got := newRedactor(Options{Broker: broker}).clean(&net.DNSError{Err: "no such host", Name: "Reader"})
		if assertNoLogin(t, got.Error()); !strings.Contains(got.Error(), "text not shown") {
			t.Errorf("%v", got)
		}
	}
}

// Publishing goes through the same check: records and the health message.
func TestPublishErrorsDoNotCarryTheLogin(t *testing.T) {
	out := captureLog(t)
	f := newFake()
	f.err = errors.New("broken pipe to tcp://Reader:Geheim@h:1883")
	p := newPublisher(f, 1, "health", 4, time.Second, newRedactor(Options{Broker: "tcp://Reader:Geheim@h:1883"}))
	if err := p.Publish("t", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := p.PublishHealth(map[string]any{"status": "up"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool {
		return strings.Contains(out.String(), "record delivery unconfirmed: ") && strings.Contains(out.String(), "health publish failed: ")
	})
	p.Close()
	assertNoLogin(t, out.String())
}
