package main

import (
	"bytes"
	"errors"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// The command line is tested as a user runs it: the test binary re-executes
// itself with TRAILSOURCE_TEST_MAIN=1 and the arguments, and main runs.
func TestMain(m *testing.M) {
	if os.Getenv("TRAILSOURCE_TEST_MAIN") == "1" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func runCLI(t *testing.T, dir string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	cmd := exec.Command(os.Args[0], args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TRAILSOURCE_TEST_MAIN=1")
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exit):
		code = exit.ExitCode()
	default:
		t.Fatal(err)
	}
	return out.String(), errOut.String(), code
}

func TestUnknownCommandIsNamed(t *testing.T) {
	_, stderr, code := runCLI(t, t.TempDir(), "frobnicate")
	if code != 2 || !strings.Contains(stderr, `unknown command "frobnicate"`) {
		t.Fatalf("exit %d, stderr:\n%s", code, stderr)
	}
}

func TestHelpNamesTheEndpointsFlags(t *testing.T) {
	_, stderr, _ := runCLI(t, t.TempDir(), "help")
	for _, want := range []string{"endpoints [--json] [--timeout <d>]", "browse --config <file> [--json] [--mapping-out <file> [--force]]"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("help lacks %q:\n%s", want, stderr)
		}
	}
}

const cliConfig = "site: s\nline: l\ndevice: d\nsource:\n  endpoint: opc.tcp://127.0.0.1:1/unreachable\n  request_timeout_s: 1\n"

// Unset variables are named also when the configuration does not load.
func TestMissingVariablesAreNamedWhenTheConfigFails(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "c.yaml")
	if err := os.WriteFile(cfg, []byte(cliConfig+"mqtt:\n  password: ${TS_CLI_UNSET}\n broken: indentation\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"run", "browse", "config-version"} {
		_, stderr, code := runCLI(t, dir, cmd, "--config", cfg)
		if code != 1 || !strings.Contains(stderr, "TS_CLI_UNSET") || !strings.Contains(stderr, "parse yaml") {
			t.Errorf("%s: exit %d, want 1 with the parse error and the unset variable; stderr:\n%s", cmd, code, stderr)
		}
	}
}

// A misspelt security mode stops before any connection attempt.
func TestBrowseWithAnUnknownSecurityModeStopsBeforeConnecting(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "c.yaml")
	if err := os.WriteFile(cfg, []byte(cliConfig+"  security_mode: signandencrypt\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, stderr, code := runCLI(t, dir, "browse", "--config", cfg)
	if code != 1 || !strings.Contains(stderr, `did you mean "SignAndEncrypt"`) || strings.Contains(stderr, "connect") {
		t.Fatalf("exit %d, stderr:\n%s", code, stderr)
	}
}

// browse --mapping-out does not replace an existing mapping file, which
// may hold hand-written roles, units and scaling, unless --force is given;
// it says so before it connects.
func TestMappingOutDoesNotOverwrite(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "c.yaml")
	if err := os.WriteFile(cfg, []byte(cliConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	mapping := filepath.Join(dir, "mapping.yaml")
	edited := []byte("# edited by hand\nrules: []\n")
	if err := os.WriteFile(mapping, edited, 0o644); err != nil {
		t.Fatal(err)
	}
	_, stderr, code := runCLI(t, dir, "browse", "--config", cfg, "--mapping-out", mapping)
	if code != 1 || !strings.Contains(stderr, "exists") || !strings.Contains(stderr, "--force") {
		t.Fatalf("exit %d, stderr:\n%s", code, stderr)
	}
	if got, _ := os.ReadFile(mapping); !bytes.Equal(got, edited) {
		t.Fatalf("mapping file changed:\n%s", got)
	}
	// With --force the check is passed and browse goes on to the server,
	// which is unreachable here.
	_, stderr, code = runCLI(t, dir, "browse", "--config", cfg, "--mapping-out", mapping, "--force")
	if code != 1 || strings.Contains(stderr, "--force") {
		t.Fatalf("with --force: exit %d, stderr:\n%s", code, stderr)
	}
}

// verify does not pass an empty journal.
func TestVerifyRefusesAnEmptyJournal(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "empty.jsonl"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	stdout, _, code := runCLI(t, dir, "verify", "empty.jsonl")
	if code != 1 || !strings.Contains(stdout, "EMPTY") || strings.Contains(stdout, ": OK") {
		t.Fatalf("exit %d, stdout:\n%s", code, stdout)
	}
}

// Every command that takes a configuration refuses a login in
// source.endpoint before it connects or writes anything, and prints no part
// of it. One address is malformed: url.Parse quotes such an address in full.
func TestLoginInTheEndpointStopsEveryCommand(t *testing.T) {
	for name, endpoint := range map[string]string{
		"plain":     "opc.tcp://Reader:Geheim@127.0.0.1:1/x",
		"encoded":   "opc.tcp://Reader%40dom:%47eheim@127.0.0.1:1/x",
		"malformed": "opc.tcp://Reader:Geheim%40127.0.0.1:1/x",
	} {
		for _, args := range [][]string{
			{"run"}, {"config-version"}, {"browse"}, {"browse", "--json"}, {"browse", "--mapping-out", "m.yaml"},
		} {
			t.Run(name+" "+strings.Join(args, " "), func(t *testing.T) {
				dir := t.TempDir()
				cfg := "site: a\nline: b\ndevice: c\nsource:\n  endpoint: " + endpoint + "\nmqtt:\n  broker: tcp://127.0.0.1:1\njournal:\n  enabled: true\n"
				if err := os.WriteFile(filepath.Join(dir, "c.yaml"), []byte(cfg), 0o600); err != nil {
					t.Fatal(err)
				}
				stdout, stderr, code := runCLI(t, dir, append(args, "--config", "c.yaml")...)
				if code != 1 || stdout != "" || !strings.Contains(stderr, "source.endpoint") {
					t.Errorf("exit %d\n%s%s", code, stdout, stderr)
				}
				for _, part := range []string{"Reader", "Geheim", "eheim", "127.0.0.1"} {
					if strings.Contains(stdout+stderr, part) {
						t.Errorf("the output holds %q:\n%s%s", part, stdout, stderr)
					}
				}
				files, err := os.ReadDir(dir)
				if err != nil || len(files) != 1 {
					t.Errorf("files left behind: %v %v", files, err)
				}
			})
		}
	}
}

// A broker address that cannot be read stops run, and no part of it is
// printed or written.
func TestMalformedBrokerAddressIsNotPrinted(t *testing.T) {
	for _, broker := range []string{"tcp://Reader:Ge/heim@127.0.0.1:1", "tcp://Reader%3AGeheim%40127.0.0.1:1", "ssl://Reader:Geheim%zz@127.0.0.1:1"} {
		dir := t.TempDir()
		cfg := "site: a\nline: b\ndevice: c\nsource:\n  endpoint: opc.tcp://127.0.0.1:1\nmqtt:\n  broker: '" + broker + "'\njournal:\n  enabled: true\n"
		if err := os.WriteFile(filepath.Join(dir, "c.yaml"), []byte(cfg), 0o600); err != nil {
			t.Fatal(err)
		}
		stdout, stderr, code := runCLI(t, dir, "run", "--config", "c.yaml")
		if code != 1 || !strings.Contains(stderr, "mqtt.broker is not a valid address") {
			t.Errorf("exit %d\n%s%s", code, stdout, stderr)
		}
		all := stdout + stderr
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || d.Name() == "c.yaml" {
				return err
			}
			raw, err := os.ReadFile(path)
			all += string(raw)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, part := range []string{"Reader", "Geheim", "heim", "127.0.0.1"} {
			if strings.Contains(all, part) {
				t.Errorf("%q is printed or written:\n%s", part, all)
			}
		}
	}
}

// TLS switched on with an address without TLS stops every command before
// the broker sees a connection, and nothing is written.
func TestTLSWithoutATLSAddressStopsBeforeConnecting(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	var connections atomic.Int32
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			connections.Add(1)
			_ = c.Close()
		}
	}()
	for _, scheme := range []string{"tcp://", "mqtt://", "ws://", ""} {
		for _, command := range []string{"run", "browse", "config-version"} {
			dir := t.TempDir()
			cfg := "site: a\nline: b\ndevice: c\nsource:\n  endpoint: opc.tcp://" + l.Addr().String() + "\nmqtt:\n  broker: " + scheme + "Reader:Geheim@" + l.Addr().String() +
				"\n  tls:\n    enabled: true\njournal:\n  enabled: true\n"
			if err := os.WriteFile(filepath.Join(dir, "c.yaml"), []byte(cfg), 0o600); err != nil {
				t.Fatal(err)
			}
			stdout, stderr, code := runCLI(t, dir, command, "--config", "c.yaml")
			if code != 1 || stdout != "" || !strings.Contains(stderr, "mqtt.tls.enabled is true") {
				t.Errorf("%s %s: exit %d\n%s%s", command, scheme, code, stdout, stderr)
			}
			if strings.Contains(stderr, "Reader") || strings.Contains(stderr, "Geheim") {
				t.Errorf("%s %s prints the login:\n%s", command, scheme, stderr)
			}
			if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
				t.Errorf("files left behind: %v %v", files, err)
			}
		}
	}
	time.Sleep(100 * time.Millisecond)
	if n := connections.Load(); n != 0 {
		t.Errorf("%d connection(s) were made", n)
	}
}
