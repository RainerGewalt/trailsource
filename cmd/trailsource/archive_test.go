package main

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var relativeLink = regexp.MustCompile(`\]\(([^)#]+)[^)]*\)|(?:src|href)="([^"#]+)"`)

// archiveInfo is the owner, the permissions and the time of an entry of a
// release archive, as .goreleaser.yaml sets them.
type archiveInfo struct {
	Owner string `yaml:"owner"`
	Group string `yaml:"group"`
	Mode  int    `yaml:"mode"`
	MTime string `yaml:"mtime"`
}

// releaseArchive is what .goreleaser.yaml puts into the release archives.
type releaseArchive struct {
	Program archiveInfo `yaml:"builds_info"`
	Files   []struct {
		Src  string      `yaml:"src"`
		Info archiveInfo `yaml:"info"`
	} `yaml:"files"`
}

func releaseArchives(t *testing.T) []releaseArchive {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", ".goreleaser.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Archives []releaseArchive `yaml:"archives"`
	}
	if err := yaml.Unmarshal(raw, &config); err != nil {
		t.Fatalf(".goreleaser.yaml: %v\nevery entry of files needs src and info", err)
	}
	if len(config.Archives) == 0 {
		t.Fatal(".goreleaser.yaml names no archive")
	}
	return config.Archives
}

// A release archive holds nothing of the machine that built it: owner,
// permissions and time of every entry are set in .goreleaser.yaml. 0.1.5
// took them from the checkout; its files had the user and the times of the
// build host, and nobody else could read them.
func TestArchiveEntriesDoNotComeFromTheBuildHost(t *testing.T) {
	const commit = "{{ .CommitDate }}"
	for _, archive := range releaseArchives(t) {
		if want := (archiveInfo{"root", "root", 0o755, commit}); archive.Program != want {
			t.Errorf("builds_info is %+v, want %+v", archive.Program, want)
		}
		if len(archive.Files) == 0 {
			t.Error("an archive without files")
		}
		for _, file := range archive.Files {
			if want := (archiveInfo{"root", "root", 0o644, commit}); file.Info != want {
				t.Errorf("%s: info is %+v, want %+v", file.Src, file.Info, want)
			}
		}
	}
}

// A document in a release archive links to files that are in it too.
func TestArchiveHoldsWhatItsDocumentsLinkTo(t *testing.T) {
	root := filepath.Join("..", "..")
	var files []string
	for _, archive := range releaseArchives(t) {
		for _, file := range archive.Files {
			files = append(files, file.Src)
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
