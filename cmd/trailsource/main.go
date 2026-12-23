// Command trailsource runs the OPC UA source adapter, inspects a server
// before the first run, and verifies and reports on journals.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/RainerGewalt/trailsource/internal/certgen"
	"github.com/RainerGewalt/trailsource/internal/config"
	"github.com/RainerGewalt/trailsource/internal/evidence"
	"github.com/RainerGewalt/trailsource/internal/mapping"
	"github.com/RainerGewalt/trailsource/internal/opcua"
	"github.com/RainerGewalt/trailsource/internal/report"
	"github.com/RainerGewalt/trailsource/internal/snapshotfile"
	"github.com/RainerGewalt/trailsource/internal/trust"
)

// version is set at build time via -ldflags "-X main.version=...". A binary
// built with `go install ...@v0.1.0` has no ldflags; it takes the module
// version from the build info instead, so records name the real version.
// Either way the version is written without the tag's leading "v" (0.1.0),
// the same in release archives, container images and go install builds.
var version = "dev"

func init() {
	if version == "dev" {
		if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
			version = bi.Main.Version
		}
	}
	version = normalizeVersion(version)
}

// normalizeVersion drops the leading "v" of a Git tag or Go module version
// (v0.1.0 -> 0.1.0, v0.1.1-0.20261104120000-abcdef123456 ->
// 0.1.1-0.20261104120000-abcdef123456) and leaves everything else as it is.
func normalizeVersion(v string) string {
	if len(v) > 1 && v[0] == 'v' && v[1] >= '0' && v[1] <= '9' {
		return v[1:]
	}
	return v
}

func usage() {
	fmt.Fprintf(os.Stderr, `trailsource %s

Usage:
  trailsource run --config <file>                     run the OPC UA adapter
  trailsource verify [--json] <file>...               verify JSON Lines journals
  trailsource report <file> [--html out.html] [--json]
                                                      render a journal as a readable report
  trailsource endpoints [--json] [--timeout <d>] <opc.tcp://host:port/path>
                                                      list the server's endpoints and security modes
  trailsource browse <opc.tcp://host:port/path> --snapshot-out <file> [--root <node id>]... [--wait <d>]
                                                      browse once (read-only) and write a snapshot for diff;
                                                      no configuration, no MQTT
  trailsource browse --config <file> [--json] [--mapping-out <file>] [--snapshot-out <file>] [--force]
                                                      the same with a configuration (security, login);
                                                      --force replaces existing output files
  trailsource diff [--json] [--fail-on <kinds>] [--allow-incomplete] <old.json> <new.json>
                                                      compare two TrailSource snapshot files of a live server
  trailsource diff --example                          the same with two built-in snapshots; needs no server
  trailsource gen-cert --uri <urn> [--host <name>]... [--pki <dir>]
                                                      create a client certificate for Sign/SignAndEncrypt
  trailsource config-version --config <f>             print config_version of a config file
  trailsource version                                 print the build version (also --version)
`, version)
}

func main() {
	log.SetFlags(log.LstdFlags | log.Lmicroseconds | log.LUTC)
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "run":
		os.Exit(runCmd(os.Args[2:]))
	case "verify":
		os.Exit(verifyCmd(os.Args[2:]))
	case "report":
		os.Exit(reportCmd(os.Args[2:]))
	case "endpoints":
		os.Exit(endpointsCmd(os.Args[2:]))
	case "browse":
		os.Exit(browseCmd(os.Args[2:]))
	case "diff":
		os.Exit(diffCmd(os.Args[2:]))
	case "gen-cert":
		os.Exit(genCertCmd(os.Args[2:]))
	case "config-version":
		os.Exit(configVersionCmd(os.Args[2:]))
	case "version", "--version":
		fmt.Println(version)
	case "-h", "--help", "help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "trailsource: unknown command %q\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}
}

func runCmd(args []string) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	path := fs.String("config", "", "path to the YAML configuration")
	if err := fs.Parse(args); err != nil {
		return usageExit(err)
	}
	if *path == "" {
		fmt.Fprintln(os.Stderr, "run: --config is required")
		return 2
	}
	cfg, err := loadConfig(*path)
	if err != nil {
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := opcua.Run(ctx, cfg, version); err != nil {
		fmt.Fprintf(os.Stderr, "adapter: %v\n", err)
		return 1
	}
	return 0
}

func configVersionCmd(args []string) int {
	fs := flag.NewFlagSet("config-version", flag.ContinueOnError)
	path := fs.String("config", "", "path to the YAML configuration")
	if err := fs.Parse(args); err != nil {
		return usageExit(err)
	}
	if *path == "" {
		fmt.Fprintln(os.Stderr, "config-version: --config is required")
		return 2
	}
	cfg, err := loadConfig(*path)
	if err != nil {
		return 1
	}
	fmt.Println(cfg.Version)
	return 0
}

// loadConfig loads a configuration and reports unset environment variables
// first, also when loading fails: an empty value is often the cause.
func loadConfig(path string) (*config.Config, error) {
	cfg, missing, err := config.Load(path)
	for _, m := range missing {
		log.Printf("config: environment variable %s is not set, expanded to empty string", m)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %v\n", err)
		return nil, err
	}
	return cfg, nil
}

func verifyCmd(args []string) int {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print the report as JSON")
	files, err := parseInterleaved(fs, args)
	if err != nil {
		return usageExit(err)
	}
	if len(files) == 0 {
		fmt.Fprintln(os.Stderr, "verify: at least one journal file is required (use - for stdin)")
		return 2
	}
	exit := 0
	for _, f := range files {
		var r io.Reader
		if f == "-" {
			r = os.Stdin
		} else {
			fh, err := os.Open(f)
			if err != nil {
				fmt.Fprintf(os.Stderr, "%s: %v\n", f, err)
				exit = 1
				continue
			}
			r = fh
		}
		report, err := evidence.VerifyJournal(r)
		if c, isCloser := r.(io.Closer); isCloser {
			_ = c.Close()
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", f, err)
			exit = 1
			continue
		}
		if *asJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(map[string]any{"file": f, "ok": report.OK(), "empty": report.Empty(), "report": report})
		} else {
			printReport(f, report)
		}
		if !report.OK() {
			exit = 1
		}
	}
	return exit
}

func printReport(file string, rep evidence.Report) {
	if rep.Empty() {
		fmt.Printf("%s: EMPTY, 0 records: nothing to verify, an empty journal proves nothing\n", file)
		return
	}
	state := "OK"
	if !rep.OK() {
		state = "FAIL"
	}
	fmt.Printf("%s: %s, %d records, %d streams\n", file, state, rep.Records, len(rep.Streams))
	for _, s := range rep.Streams {
		fmt.Printf("  stream %-40s records=%d seq=%d..%d restarts=%d gaps=%d breaks=%d\n",
			s.StreamID, s.Records, s.FirstSeq, s.LastSeq, s.Restarts, s.Gaps, s.Breaks)
	}
	for _, i := range rep.Issues {
		level := "notice"
		if i.IsBreak() {
			level = "error"
		}
		fmt.Printf("  %-6s %-14s line=%d seq=%d %s\n", level, i.Kind, i.Line, i.Seq, i.Detail)
	}
}

// parseInterleaved parses flags that may appear before or after positional
// arguments ("report journal.jsonl --html out.html").
func parseInterleaved(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		rest := fs.Args()
		if len(rest) == 0 {
			return positional, nil
		}
		positional = append(positional, rest[0])
		args = rest[1:]
	}
}

func reportCmd(args []string) int {
	fs := flag.NewFlagSet("report", flag.ContinueOnError)
	htmlOut := fs.String("html", "", "write a self-contained HTML report to this file")
	asJSON := fs.Bool("json", false, "print the report as JSON instead of text")
	files, err := parseInterleaved(fs, args)
	if err != nil {
		return usageExit(err)
	}
	if len(files) != 1 {
		fmt.Fprintln(os.Stderr, "report: exactly one journal file is required")
		return 2
	}
	rep, err := report.FromFile(files[0])
	if err != nil {
		fmt.Fprintf(os.Stderr, "report: %v\n", err)
		return 1
	}
	rep.Generator, rep.GeneratedAt = version, evidence.FormatTime(time.Now())
	if *htmlOut != "" {
		f, err := os.Create(*htmlOut)
		if err != nil {
			fmt.Fprintf(os.Stderr, "report: %v\n", err)
			return 1
		}
		if err := rep.WriteHTML(f); err != nil {
			_ = f.Close()
			fmt.Fprintf(os.Stderr, "report: %v\n", err)
			return 1
		}
		if err := f.Close(); err != nil {
			fmt.Fprintf(os.Stderr, "report: %v\n", err)
			return 1
		}
		fmt.Fprintf(os.Stderr, "report: wrote %s\n", *htmlOut)
	}
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(rep); err != nil {
			return 1
		}
		return 0
	}
	if err := rep.WriteText(os.Stdout); err != nil {
		return 1
	}
	return 0
}

func endpointsCmd(args []string) int {
	fs := flag.NewFlagSet("endpoints", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print the endpoints as JSON")
	timeout := fs.Duration("timeout", 10*time.Second, "request timeout")
	urls, err := parseInterleaved(fs, args)
	if err != nil {
		return usageExit(err)
	}
	if len(urls) != 1 || !strings.HasPrefix(urls[0], "opc.tcp://") {
		fmt.Fprintln(os.Stderr, "endpoints: one opc.tcp:// URL is required")
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	eps, err := opcua.Endpoints(ctx, urls[0])
	if err != nil {
		fmt.Fprintf(os.Stderr, "endpoints: %v\n", err)
		return 1
	}
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(eps)
		return 0
	}
	for _, e := range eps {
		fmt.Printf("%-22s %-15s level=%-3d tokens=%-30s %s\n", safe(e.SecurityPolicy), e.SecurityMode, e.SecurityLevel, strings.Join(e.UserTokens, ","), safe(e.URL))
	}
	if len(eps) > 0 {
		fmt.Printf("server application_uri=%s product_uri=%s\n", safe(eps[0].ApplicationURI), safe(eps[0].ProductURI))
		seen := map[string]bool{}
		for _, e := range eps {
			if e.Thumbprint != "" && !seen[e.Thumbprint] {
				seen[e.Thumbprint] = true
				fmt.Printf("server certificate thumbprint (SHA-1) %s\n", e.Thumbprint)
			}
		}
	}
	return 0
}

func browseCmd(args []string) int {
	fs := flag.NewFlagSet("browse", flag.ContinueOnError)
	path := fs.String("config", "", "path to the YAML configuration (source section is used)")
	asJSON := fs.Bool("json", false, "print the inspection as JSON")
	mappingOut := fs.String("mapping-out", "", "write a mapping skeleton for the browsed nodes to this file")
	snapshotOut := fs.String("snapshot-out", "", "write a snapshot file for trailsource diff to this file (also reads ValueRank and ArrayDimensions)")
	force := fs.Bool("force", false, "with --mapping-out or --snapshot-out: replace an existing file")
	var roots multiFlag
	fs.Var(&roots, "root", `without --config: browse below this node only, e.g. "nsu=urn:plc;s=Plant" (repeatable; default the Objects folder)`)
	maxDepth := fs.Int("max-depth", 0, "without --config: levels below the root (default 16)")
	maxNodes := fs.Int("max-nodes", 0, fmt.Sprintf("without --config: stop after this many variables (default %d)", config.BrowseMaxNodes))
	timeout := fs.Duration("timeout", 0, "without --config: limit for the whole browse (default 2m)")
	wait := fs.Duration("wait", 0, "wait up to this long until the server answers, e.g. 60s for one that is still starting (default: do not wait)")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), `usage: trailsource browse <opc.tcp://host:port/path> [--root <node id>]... [--max-depth n] [--max-nodes n] [--timeout d] [options]
       trailsource browse --config <file> [options]
options: [--json] [--mapping-out <file>] [--snapshot-out <file>] [--force] [--wait d]

Browse a server once and print what the adapter would see: its namespaces,
its objects with the node ids that --root takes, and every variable with the
rights of this session (r read, w write, - not allowed, ?? the server did not
say).
Read-only: the session only reads attributes and browses references; it
never writes, calls methods or subscribes. No MQTT broker is contacted and
no journal or state is written.

With a server address the session is anonymous and not encrypted. For Sign,
SignAndEncrypt or a login use --config; trust list and pin apply as for run.`)
		fs.PrintDefaults()
	}
	targets, err := parseInterleaved(fs, args)
	if err != nil {
		return usageExit(err)
	}
	var cfg *config.Config
	switch {
	case *path != "" && len(targets) > 0:
		fmt.Fprintln(os.Stderr, "browse: give a server address or --config, not both")
		return 2
	case *path == "" && len(targets) != 1:
		fmt.Fprintln(os.Stderr, "browse: one server address (opc.tcp://host:port/path) or --config <file> is required")
		return 2
	case *path != "":
		var misplaced []string
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "root", "max-depth", "max-nodes", "timeout":
				misplaced = append(misplaced, "--"+f.Name)
			}
		})
		if len(misplaced) > 0 {
			fmt.Fprintf(os.Stderr, "browse: %s only without --config; set it in the source section of the file\n", strings.Join(misplaced, ", "))
			return 2
		}
		if cfg, err = loadConfig(*path); err != nil {
			return 1
		}
	default:
		if *maxDepth < 0 || *maxNodes < 0 || *timeout < 0 {
			fmt.Fprintln(os.Stderr, "browse: --max-depth, --max-nodes and --timeout must not be negative")
			return 2
		}
		cfg, err = config.ForBrowse(config.BrowseTarget{Endpoint: targets[0], Roots: roots, MaxDepth: *maxDepth, MaxNodes: *maxNodes, Timeout: *timeout})
		if err != nil {
			fmt.Fprintf(os.Stderr, "browse: %v\n", err)
			return 2
		}
		fmt.Fprintln(os.Stderr, "browse: anonymous session without encryption; for Sign, SignAndEncrypt or a login use --config (docs/CONNECT_YOUR_SERVER.md)")
	}
	if *wait < 0 {
		fmt.Fprintln(os.Stderr, "browse: --wait must not be negative")
		return 2
	}
	raiseNodes, raiseDepth := "source.max_nodes", "source.max_depth"
	if *path == "" {
		raiseNodes, raiseDepth = "--max-nodes", "--max-depth"
	}
	// A mapping file may hold hand-written roles, units and scaling: it is
	// replaced only on request, and that is checked before the browse.
	if *mappingOut != "" && *snapshotOut != "" && samePath(*mappingOut, *snapshotOut) {
		fmt.Fprintln(os.Stderr, "browse: --mapping-out and --snapshot-out name the same file")
		return 2
	}
	for _, out := range []string{*mappingOut, *snapshotOut} {
		if out == "" || *force {
			continue
		}
		if _, err := os.Stat(out); err == nil {
			fmt.Fprintf(os.Stderr, "browse: %s exists; it is not replaced (use --force to replace it, or choose another file)\n", out)
			return 1
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.SetOutput(safeLines{os.Stderr})
	if *wait > 0 {
		if err := opcua.WaitForServer(ctx, opcua.WithoutUserInfo(cfg.Source.Endpoint), *wait); err != nil {
			fmt.Fprintf(os.Stderr, "browse: --wait: %s\n", safe(err.Error()))
			return 1
		}
	}
	ins, err := opcua.InspectWith(ctx, cfg, opcua.InspectOptions{Snapshot: *snapshotOut != ""})
	if err != nil {
		fmt.Fprintf(os.Stderr, "browse: %s\n", safe(err.Error()))
		var noSession *opcua.ConnectError
		if *path == "" && errors.As(err, &noSession) {
			fmt.Fprintf(os.Stderr, "browse: `trailsource endpoints %s` lists the security modes and logins the server accepts\n", cfg.Source.Endpoint)
		}
		var noRoot *opcua.RootError
		if errors.As(err, &noRoot) {
			fmt.Fprintln(os.Stderr, "browse: without a root, browse lists the server's namespaces and objects with their node ids")
		}
		return 1
	}
	endpoint := opcua.WithoutUserInfo(cfg.Source.Endpoint)
	if endpoint != cfg.Source.Endpoint && *snapshotOut+*mappingOut != "" {
		fmt.Fprintln(os.Stderr, "browse: source.endpoint holds a user name or password; it is left out of the written files (a login belongs into source.auth, source.username and source.password)")
	}
	if *snapshotOut != "" {
		snap := ins.SnapshotFile(cfg.Source.ID, time.Now())
		write := snapshotfile.Write
		if *force {
			write = snapshotfile.WriteForce
		}
		if err := write(*snapshotOut, snap); err != nil {
			fmt.Fprintf(os.Stderr, "browse: snapshot: %v\n", err)
			return 1
		}
		fmt.Fprintf(os.Stderr, "browse: wrote snapshot with %d variables to %s\n", len(snap.Items), *snapshotOut)
		if ins.Truncated {
			fmt.Fprintf(os.Stderr, "browse: the snapshot is truncated at max_nodes=%d; diff refuses it without --allow-incomplete (raise %s or browse a smaller part)\n", cfg.Source.MaxNodes, raiseNodes)
		}
		for _, root := range indexRoots(ins.BrowseRoots, ins.Namespaces) {
			fmt.Fprintf(os.Stderr, "browse: the root %s uses a namespace index, which the server may renumber; %s stays the same\n", safe(root[0]), safe(root[1]))
		}
		if ins.DepthLimited {
			fmt.Fprintf(os.Stderr, "browse: the browse reached max_depth=%d; nodes below that depth are not in the snapshot (raise %s to include them)\n", cfg.Source.MaxDepth, raiseDepth)
		}
		if len(ins.Skipped) > 0 {
			fmt.Fprintf(os.Stderr, "browse: %d node(s) could not be read or browsed by this browse and are listed as skipped\n", len(ins.Skipped))
		}
	}
	if *mappingOut != "" {
		raw, err := mapping.Skeleton(ins.Items, endpoint, evidence.FormatTime(time.Now()))
		if err == nil {
			err = writeMapping(*mappingOut, raw, *force)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "browse: mapping skeleton: %v\n", err)
			return 1
		}
		fmt.Fprintf(os.Stderr, "browse: wrote mapping skeleton with %d rules to %s\n", len(ins.Items), *mappingOut)
	}
	if *asJSON {
		writeJSON(os.Stdout, ins)
		return 0
	}
	fmt.Printf("endpoint     %s\n", ins.Endpoint)
	fmt.Printf("session      auth=%s policy=%s mode=%s server_uri=%s\n", ins.Session.Auth, ins.Session.SecurityPolicy, ins.Session.SecurityMode, safe(ins.Session.ServerURI))
	fmt.Printf("roots        %s\n", strings.Join(ins.BrowseRoots, ", "))
	fmt.Printf("variables    %d (visited %d nodes with %d requests in %s)\n", len(ins.Items), ins.Visited, ins.Requests, ins.Took)
	if ins.Truncated {
		fmt.Printf("truncated    yes: max_nodes=%d reached, raise it or narrow browse_roots\n", cfg.Source.MaxNodes)
	}
	fmt.Printf("fingerprint  %s\n", ins.Fingerprint)
	printInspection(os.Stdout, ins)
	return 0
}

// printInspection lists the namespaces, the objects below the roots and the
// variables. Node ids are written with the namespace URI, as --root and
// browse_roots should have them and as diff shows them.
func printInspection(w io.Writer, ins *opcua.Inspection) {
	inNamespace := map[uint16]int{}
	for _, it := range ins.Items {
		inNamespace[it.NamespaceIndex]++
	}
	for i, uri := range ins.Namespaces {
		if n := inNamespace[uint16(i)]; n > 0 {
			fmt.Fprintf(w, "namespace    %d %s (%d variables)\n", i, safe(uri), n)
		}
	}
	const most = 20
	if len(ins.Branches) > 0 {
		fmt.Fprintln(w, "\nobjects below the root; --root <node id> browses one of them only:")
		for i, b := range ins.Branches {
			if i == most {
				fmt.Fprintf(w, "  and %d more\n", len(ins.Branches)-most)
				break
			}
			fmt.Fprintf(w, "  %6d variables in %-41s %s\n", b.Variables, safe(b.Path), safe(b.NodeID))
		}
	}
	fmt.Fprintln(w)
	writable, unreadable, unknown := 0, 0, 0
	for _, it := range ins.Items {
		rights := snapshotfile.Rights(it.UserAccessLevel)
		switch {
		case slices.Contains(ins.AccessUnread[it.NodeID], snapshotfile.FieldUserAccessLevel):
			rights = "??"
			unknown++
		case rights[0] != 'r':
			unreadable++
		}
		if it.UserWritable {
			writable++
		}
		fmt.Fprintf(w, "  %s %-12s %-60s %s\n", rights, safe(it.DataType), safe(it.BrowsePath), safe(it.Key()))
	}
	if writable+unreadable+unknown > 0 {
		fmt.Fprintln(w)
	}
	if writable > 0 {
		fmt.Fprintf(w, "%d node(s) are writable for this session. TrailSource never writes; the access level is recorded so a reviewer can see it.\n", writable)
	}
	if unreadable > 0 {
		fmt.Fprintf(w, "%d node(s) cannot be read by this session (- in the first column).\n", unreadable)
	}
	if unknown > 0 {
		fmt.Fprintf(w, "%d node(s) are marked ??: the server did not return the rights of this session.\n", unknown)
	}
}

func genCertCmd(args []string) int {
	fs := flag.NewFlagSet("gen-cert", flag.ContinueOnError)
	uri := fs.String("uri", "", "application URI written into the certificate, e.g. urn:trailsource:host01:extruder-01")
	pki := fs.String("pki", "pki", "PKI directory (source.pki_dir): writes own/certs/client.der and own/private/client.key.pem and creates trusted/, issuers/ and rejected/")
	days := fs.Int("days", 730, "validity in days")
	var hosts multiFlag
	fs.Var(&hosts, "host", "DNS name or IP address for the certificate (repeatable)")
	if _, err := parseInterleaved(fs, args); err != nil {
		return usageExit(err)
	}
	if *uri == "" {
		fmt.Fprintln(os.Stderr, "gen-cert: --uri is required")
		return 2
	}
	if len(hosts) == 0 {
		if h, err := os.Hostname(); err == nil {
			hosts = append(hosts, h)
		}
	}
	res, err := certgen.Generate(certgen.Options{ApplicationURI: *uri, Hosts: hosts, Days: *days})
	if err != nil {
		fmt.Fprintf(os.Stderr, "gen-cert: %v\n", err)
		return 1
	}
	if err := (trust.Store{Dir: *pki}).Ensure(); err != nil {
		fmt.Fprintf(os.Stderr, "gen-cert: %v\n", err)
		return 1
	}
	certPath := filepath.Join(*pki, "own", "certs", "client.der")
	keyPath := filepath.Join(*pki, "own", "private", "client.key.pem")
	for _, d := range []string{filepath.Dir(certPath), filepath.Dir(keyPath)} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			fmt.Fprintf(os.Stderr, "gen-cert: %v\n", err)
			return 1
		}
	}
	for _, f := range []struct {
		path string
		data []byte
		mode os.FileMode
	}{{certPath, res.CertDER, 0o644}, {keyPath, res.KeyPEM, 0o600}} {
		if _, err := os.Stat(f.path); err == nil {
			fmt.Fprintf(os.Stderr, "gen-cert: %s exists, not overwritten\n", f.path)
			return 1
		}
		if err := os.WriteFile(f.path, f.data, f.mode); err != nil {
			fmt.Fprintf(os.Stderr, "gen-cert: %v\n", err)
			return 1
		}
	}
	fmt.Printf("certificate  %s\nprivate key  %s\nthumbprint   %s (SHA-1, as servers show it)\napplication  %s\n", certPath, keyPath, res.Thumbprint, *uri)
	fmt.Printf("trust list   %s/trusted/certs (empty: no server is trusted yet)\n", *pki)
	fmt.Println("Trust this client certificate on the server. With source.pki_dir set to this directory the adapter uses it by default.")
	return 0
}

// writeMapping writes a mapping skeleton; without force it refuses to
// replace a file that appeared since the check before the browse.
func writeMapping(path string, raw []byte, force bool) error {
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if force {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	f, err := os.OpenFile(path, flags, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(raw); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

// indexRoots returns every browse root written with a namespace index above 0,
// with the same root in URI form. After a renumbering the index form names
// another node, or none.
func indexRoots(roots, namespaces []string) [][2]string {
	var out [][2]string
	for _, r := range roots {
		index, rest, found := strings.Cut(strings.TrimPrefix(r, "ns="), ";")
		n, err := strconv.Atoi(index)
		if !strings.HasPrefix(r, "ns=") || !found || err != nil || n <= 0 || n >= len(namespaces) {
			continue
		}
		out = append(out, [2]string{r, "nsu=" + namespaces[n] + ";" + rest})
	}
	return out
}

// samePath reports whether two output paths name the same file: after
// cleaning, or because they already exist as the same file.
func samePath(a, b string) bool {
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	if errA == nil && errB == nil && absA == absB {
		return true
	}
	infoA, errA := os.Stat(a)
	infoB, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(infoA, infoB)
}
