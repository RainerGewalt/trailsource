package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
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
	for _, want := range []string{"endpoints [--json] [--timeout <d>]", "browse <opc.tcp://host:port/path> --snapshot-out <file>", "browse --config <file> [--json] [--mapping-out <file>] [--snapshot-out <file>] [--force]", "diff [--json] [--fail-on <kinds>]", "compare two TrailSource snapshot files of a live server"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("help lacks %q:\n%s", want, stderr)
		}
	}
}

// Asking for help is no error; a wrong option is.
func TestHelpIsNoError(t *testing.T) {
	for _, c := range []string{"run", "verify", "report", "endpoints", "browse", "diff", "gen-cert", "config-version"} {
		for _, args := range [][]string{{c, "--help"}, {c, "-h"}} {
			if _, stderr, code := runCLI(t, t.TempDir(), args...); code != 0 || !strings.Contains(strings.ToLower(stderr), "usage") {
				t.Errorf("%v: exit %d\n%s", args, code, stderr)
			}
		}
		if _, _, code := runCLI(t, t.TempDir(), c, "--no-such-flag"); code != 2 {
			t.Errorf("%s --no-such-flag: exit %d, want 2", c, code)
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

// browse --snapshot-out does not replace an existing file without --force,
// says so before it connects, and refuses the same file for both outputs.
func TestSnapshotOutDoesNotOverwrite(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "c.yaml")
	if err := os.WriteFile(cfg, []byte(cliConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	snap := filepath.Join(dir, "baseline.json")
	kept := []byte("{\"snapshot_version\": 1}\n")
	if err := os.WriteFile(snap, kept, 0o644); err != nil {
		t.Fatal(err)
	}
	_, stderr, code := runCLI(t, dir, "browse", "--config", cfg, "--snapshot-out", snap)
	if code != 1 || !strings.Contains(stderr, "exists") || !strings.Contains(stderr, "--force") || strings.Contains(stderr, "connect") {
		t.Fatalf("exit %d, stderr:\n%s", code, stderr)
	}
	if got, _ := os.ReadFile(snap); !bytes.Equal(got, kept) {
		t.Fatalf("snapshot changed:\n%s", got)
	}
	_, stderr, code = runCLI(t, dir, "browse", "--config", cfg, "--snapshot-out", snap, "--force")
	if code != 1 || strings.Contains(stderr, "--force") {
		t.Fatalf("with --force: exit %d, stderr:\n%s", code, stderr)
	}
	for _, other := range []string{snap, "./baseline.json", filepath.Join(dir, ".", "baseline.json")} {
		_, stderr, code = runCLI(t, dir, "browse", "--config", cfg, "--snapshot-out", snap, "--mapping-out", other, "--force")
		if code != 2 || !strings.Contains(stderr, "same file") {
			t.Fatalf("same file %s: exit %d, stderr:\n%s", other, code, stderr)
		}
	}
}

// The shipped minimal configuration loads: four values, no broker settings.
func TestBrowseHelpSaysReadOnly(t *testing.T) {
	_, stderr, code := runCLI(t, t.TempDir(), "browse", "--help")
	if code != 0 || !strings.Contains(stderr, "never writes, calls methods or subscribes") || !strings.Contains(stderr, "--snapshot-out") {
		t.Fatalf("exit %d, stderr:\n%s", code, stderr)
	}
}

// browse takes a server address instead of a configuration, but no secrets,
// and does not mix the two.
func TestBrowseWithoutAConfiguration(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "c.yaml")
	if err := os.WriteFile(cfg, []byte(cliConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	const addr = "opc.tcp://127.0.0.1:1/unreachable"
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"browse"}, 2, "or --config <file> is required"},
		{[]string{"browse", addr, addr}, 2, "or --config <file> is required"},
		{[]string{"browse", addr, "--config", cfg}, 2, "not both"},
		{[]string{"browse", "--config", cfg, "--root", "Plant"}, 2, `--root "Plant" is not a node id`},
		{[]string{"browse", "--config", cfg, "--timeout", "-1s"}, 2, "must not be negative"},
		{[]string{"browse", addr, "--timeout", "30"}, 2, "write 30s for seconds or 30m for minutes"},
		{[]string{"browse", addr, "--wait", "soon"}, 2, "write a number and a unit, for example 30s, 5m or 1h"},
		{[]string{"endpoints", addr, "--timeout", "5"}, 2, "write 5s for seconds"},
		{[]string{"browse", addr, "--max-nodes", "-1"}, 2, "must not be negative"},
		{[]string{"browse", "opc.tcp://user:geheim@127.0.0.1:1"}, 2, "holds a user name or password"},
		{[]string{"browse", addr, "--snapshot-out", "s.json"}, 1, "browse: next: check the address, and that the server is running"},
	} {
		_, stderr, code := runCLI(t, dir, tc.args...)
		if code != tc.code || !strings.Contains(stderr, tc.want) || strings.Contains(stderr, "geheim") {
			t.Errorf("%v: exit %d, want %d and %q; stderr:\n%s", tc.args, code, tc.code, tc.want, stderr)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "s.json")); err == nil {
		t.Error("a failed browse left a snapshot file")
	}
}

func TestIndexRootsNamesTheURIForm(t *testing.T) {
	got := indexRoots([]string{"ns=2;s=Plant", "nsu=urn:x;s=Plant", "ns=0;i=85", "i=85", "ns=9;s=Far"}, []string{"http://opcfoundation.org/UA/", "urn:server", "urn:x"})
	if len(got) != 1 || got[0] != [2]string{"ns=2;s=Plant", "nsu=urn:x;s=Plant"} {
		t.Fatalf("%v", got)
	}
}
