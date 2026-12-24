package main

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var relativeLink = regexp.MustCompile(`\]\(([^)#]+)[^)]*\)|(?:src|href)="([^"#]+)"`)

// A document in a release archive links to files that are in it too.
func TestArchiveHoldsWhatItsDocumentsLinkTo(t *testing.T) {
	root := filepath.Join("..", "..")
	raw, err := os.ReadFile(filepath.Join(root, ".goreleaser.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	_, list, _ := strings.Cut(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n    files:\n")
	var files []string
	for _, line := range strings.Split(list, "\n") {
		entry := strings.TrimSpace(line)
		if strings.HasPrefix(entry, "- ") {
			files = append(files, strings.TrimPrefix(entry, "- "))
		} else if !strings.HasPrefix(entry, "#") {
			break
		}
	}
	links := 0
	for _, file := range files {
		if found, err := filepath.Glob(filepath.Join(root, filepath.FromSlash(file))); err != nil || len(found) == 0 {
			t.Errorf(".goreleaser.yaml lists %s, which does not exist (%v)", file, err)
		}
		if path.Ext(file) != ".md" {
			continue
		}
		text, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range relativeLink.FindAllStringSubmatch(string(text), -1) {
			target := m[1] + m[2]
			if strings.Contains(target, ":") {
				continue // another site
			}
			links++
			if target = path.Join(path.Dir(file), target); !slices.Contains(files, target) {
				t.Errorf("%s links to %s, which is not in the archive", file, target)
			}
		}
	}
	if links < 8 {
		t.Errorf("only %d links found in %v", links, files)
	}
}

// The guide shows the two files as they are, and both work for a browse
// alone once the address, the login and the certificate are there.
func TestBrowseConfigurations(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	guide, err := os.ReadFile(filepath.Join(root, "docs", "COMPARE_INTERFACES.md"))
	if err != nil {
		t.Fatal(err)
	}
	for name, next := range map[string]string{
		"browse-login.yaml":   "browse: next: check the address",
		"browse-secured.yaml": "SignAndEncrypt needs a certificate of TrailSource's own, and " + filepath.Join("pki", "own", "certs", "client.der") + " does not exist; create it once: trailsource gen-cert --uri urn:trailsource:my-client --pki pki",
	} {
		raw, err := os.ReadFile(filepath.Join(root, "configs", name))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(guide), "```yaml\n"+string(raw)+"```\n") {
			t.Errorf("docs/COMPARE_INTERFACES.md does not show %s as it is", name)
		}
		t.Setenv("TRAILSOURCE_OPCUA_USERNAME", "")
		os.Unsetenv("TRAILSOURCE_OPCUA_USERNAME")
		file := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(file, []byte(strings.Replace(string(raw), "192.0.2.10:4840", "127.0.0.1:1", 1)), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, stderr, code := runCLI(t, t.TempDir(), "browse", "--config", file); code != 1 || !strings.Contains(stderr, "TRAILSOURCE_OPCUA_USERNAME is not set") {
			t.Errorf("%s without the login: exit %d\n%s", name, code, stderr)
		}
		t.Setenv("TRAILSOURCE_OPCUA_USERNAME", "reader-name")
		t.Setenv("TRAILSOURCE_OPCUA_PASSWORD", "geheim")
		_, stderr, code := runCLI(t, t.TempDir(), "browse", "--config", file)
		if code != 1 || !strings.Contains(stderr, next) || strings.Contains(stderr, "geheim") || strings.Contains(stderr, "reader-name") {
			t.Errorf("%s: exit %d, want 1 and %q\n%s", name, code, next, stderr)
		}
	}
}

// The guide shows what diff prints for a server that shifted its numbers.
func TestGuideShowsShiftedNumbers(t *testing.T) {
	root := filepath.Join("..", "..")
	const args = "diff testdata/diff/numbered.json testdata/diff/numbered-shifted.json"
	stdout, stderr, code := runCLI(t, root, strings.Fields(args)...)
	if code != 1 || stderr != "" {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	guide, err := os.ReadFile(filepath.Join(root, "docs", "COMPARE_INTERFACES.md"))
	if err != nil {
		t.Fatal(err)
	}
	if text := strings.ReplaceAll(string(guide), "\r\n", "\n"); !strings.Contains(text, "trailsource "+args+"\n") || !strings.Contains(text, "```\n"+stdout+"```\n") {
		t.Errorf("docs/COMPARE_INTERFACES.md does not show the present output:\n%s", stdout)
	}
}
