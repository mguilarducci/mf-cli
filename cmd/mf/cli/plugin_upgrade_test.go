package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/mguilarducci/mf-cli/cmd/mf/internal/registry"
)

// runMFSplit runs the mf command tree against reg and returns stdout and
// stderr separately.
func runMFSplit(t *testing.T, reg *registry.Registry, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	root := NewRootCmd(reg)
	var out, errOut bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errOut)
	root.SetArgs(args)
	err = root.Execute()
	return out.String(), errOut.String(), err
}

// releases serves one release per tag, each with its own checksums.txt and
// this platform's archive of the hello plugin.
type releases struct {
	t         *testing.T
	srv       *httptest.Server
	downloads atomic.Int32 // asset requests served, any tag
	mu        sync.Mutex
	byTag     map[string]servedRelease
}

type servedRelease struct {
	archive     []byte
	digest      string
	noChecksums bool // publish no checksums file: the release is unverified
}

const helloAsset = "mf-hello_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz"

func newReleases(t *testing.T) *releases {
	t.Helper()
	rs := &releases{t: t, byTag: map[string]servedRelease{}}
	rs.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tag := filepath.Base(filepath.Dir(r.URL.Path))
		rs.mu.Lock()
		rel, ok := rs.byTag[tag]
		rs.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		switch filepath.Base(r.URL.Path) {
		case checksumsFileName:
			if rel.noChecksums {
				http.NotFound(w, r)
				return
			}
			fmt.Fprintf(w, "%s  %s\n", rel.digest, helloAsset)
		case helloAsset:
			rs.downloads.Add(1)
			if _, err := w.Write(rel.archive); err != nil {
				t.Errorf("serve asset: %v", err)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(rs.srv.Close)
	return rs
}

// publish serves a release of hello at tag whose binary prints output.
// corrupt publishes a checksum that does not match the archive.
func (rs *releases) publish(tag, output string, corrupt bool) {
	rs.t.Helper()
	body := []byte("#!/bin/sh\necho " + output + "\n")
	archive := tarGz(rs.t, registry.New(registry.Env{GOOS: runtime.GOOS}).ExecutableName("hello"), body)
	sum := sha256.Sum256(archive)
	digest := hex.EncodeToString(sum[:])
	if corrupt {
		digest = strings.Repeat("0", 64)
	}
	rs.mu.Lock()
	rs.byTag[tag] = servedRelease{archive: archive, digest: digest}
	rs.mu.Unlock()
}

// upgradeFixture is a hello plugin repository outside the default owner,
// with its release server, and a registry rooted at a temp dir.
type upgradeFixture struct {
	reg     *registry.Registry
	repoDir string
	repoURL string
	rel     *releases
}

func newUpgradeFixture(t *testing.T) *upgradeFixture {
	t.Helper()
	t.Setenv("MF_PLUGIN_ALLOW_FILE_REMOTES", "1")
	rel := newReleases(t)
	repoURL := gitRepo(t, map[string]string{
		pluginMetadataFileName: "name: hello\ndescription: Says hello\ndownload_url: " + rel.srv.URL + "/{tag}/{asset}\n",
	})
	return &upgradeFixture{
		reg:     registry.New(registry.Env{PluginDir: t.TempDir(), GOOS: runtime.GOOS}),
		repoDir: filepath.FromSlash(strings.TrimPrefix(repoURL, "file://")),
		repoURL: repoURL,
		rel:     rel,
	}
}

// release tags the repository and publishes a matching release.
func (f *upgradeFixture) release(t *testing.T, tag, output string, corrupt bool) {
	t.Helper()
	f.rel.publish(tag, output, corrupt)
	git(t, f.repoDir, "tag", tag)
}

// releaseUnverified tags the repository and publishes a matching release
// with no checksums file.
func (f *upgradeFixture) releaseUnverified(t *testing.T, tag, output string) {
	t.Helper()
	f.rel.publish(tag, output, false)
	f.rel.mu.Lock()
	rel := f.rel.byTag[tag]
	rel.noChecksums = true
	f.rel.byTag[tag] = rel
	f.rel.mu.Unlock()
	git(t, f.repoDir, "tag", tag)
}

// install installs hello through `mf plugin install --yes`.
func (f *upgradeFixture) install(t *testing.T) {
	t.Helper()
	if out, errOut, err := runMFSplit(t, f.reg, "plugin", "install", f.repoURL, "--yes"); err != nil {
		t.Fatalf("install: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
}

// listedTag is the VERSION `mf plugin list` reports for hello.
func (f *upgradeFixture) listedTag(t *testing.T) string {
	t.Helper()
	out, _, err := runMFSplit(t, f.reg, "plugin", "list")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for line := range strings.SplitSeq(out, "\n") {
		if fields := strings.Fields(line); len(fields) >= 2 && fields[0] == "hello" {
			return fields[1]
		}
	}
	t.Fatalf("plugin list has no hello:\n%s", out)
	return ""
}

// runHello runs the installed hello plugin and returns its output.
func (f *upgradeFixture) runHello(t *testing.T) string {
	t.Helper()
	p, ok := f.reg.Resolve("hello")
	if !ok {
		t.Fatal("hello is not installed")
	}
	out, err := exec.CommandContext(t.Context(), p.Path).Output()
	if err != nil {
		t.Fatalf("run hello: %v", err)
	}
	return strings.TrimSpace(string(out))
}

func TestPluginUpgradeMovesToLatestTag(t *testing.T) {
	f := newUpgradeFixture(t)
	f.release(t, "v0.1.0", "one", false)
	f.install(t)
	f.release(t, "v0.2.0", "two", false)

	// The repository is outside the default owner and stdin is not a
	// terminal: a confirmation prompt would fail the run.
	out, errOut, err := runMFSplit(t, f.reg, "plugin", "upgrade", "hello")
	if err != nil {
		t.Fatalf("upgrade: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	if !strings.Contains(out, "hello v0.1.0 → v0.2.0") {
		t.Errorf("stdout = %q; want the result line naming the old and new tag", out)
	}
	if strings.Contains(out, "==>") {
		t.Errorf("stdout = %q; progress belongs on stderr", out)
	}
	if !strings.Contains(errOut, "==> Downloading mf-hello v0.2.0") {
		t.Errorf("stderr = %q; want download progress", errOut)
	}
	if strings.Contains(errOut, "→") {
		t.Errorf("stderr = %q; the result line belongs on stdout", errOut)
	}
	if got := f.listedTag(t); got != "v0.2.0" {
		t.Errorf("plugin list VERSION = %q; want v0.2.0", got)
	}
	if runtime.GOOS != windowsGOOS {
		if got := f.runHello(t); got != "two" {
			t.Errorf("upgraded hello prints %q; want two", got)
		}
	}
}

func TestPluginUpgradeUpToDateDownloadsNothing(t *testing.T) {
	f := newUpgradeFixture(t)
	f.release(t, "v0.1.0", "one", false)
	f.install(t)
	before := f.rel.downloads.Load()

	out, errOut, err := runMFSplit(t, f.reg, "plugin", "upgrade", "hello")
	if err != nil {
		t.Fatalf("upgrade: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	if !strings.Contains(out, "up to date") {
		t.Errorf("stdout = %q; want up to date", out)
	}
	if got := f.rel.downloads.Load() - before; got != 0 {
		t.Errorf("release server served %d asset request(s); want none", got)
	}
	if got := f.listedTag(t); got != "v0.1.0" {
		t.Errorf("plugin list VERSION = %q; want v0.1.0", got)
	}
}

func TestPluginUpgradeUnknownNameErrors(t *testing.T) {
	f := newUpgradeFixture(t)
	f.release(t, "v0.1.0", "one", false)
	f.install(t)

	_, _, err := runMFSplit(t, f.reg, "plugin", "upgrade", "nope")
	if err == nil || !strings.Contains(err.Error(), `"nope" is not installed`) {
		t.Errorf("upgrade nope err = %v; want not installed", err)
	}
}

func TestPluginUpgradeChecksumMismatchKeepsPreviousVersion(t *testing.T) {
	f := newUpgradeFixture(t)
	f.release(t, "v0.1.0", "one", false)
	f.install(t)
	f.release(t, "v0.2.0", "two", true)

	_, _, err := runMFSplit(t, f.reg, "plugin", "upgrade", "hello")
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("upgrade err = %v; want checksum mismatch", err)
	}
	if got := f.listedTag(t); got != "v0.1.0" {
		t.Errorf("plugin list VERSION = %q; want v0.1.0 kept", got)
	}
	if runtime.GOOS != windowsGOOS {
		if got := f.runHello(t); got != "one" {
			t.Errorf("kept hello prints %q; want one", got)
		}
	}
}

func TestPluginUpgradeHelp(t *testing.T) {
	t.Parallel()
	reg := registry.New(registry.Env{PluginDir: t.TempDir(), GOOS: runtime.GOOS})

	group, _, err := runMFSplit(t, reg, "plugin", "--help")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(group, "upgrade") {
		t.Errorf("mf plugin --help does not list upgrade:\n%s", group)
	}
	root, _, err := runMFSplit(t, reg, "--help")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(root, "Manage mf plugins (install, list, upgrade, remove)") {
		t.Errorf("mf --help plugin short description:\n%s", root)
	}

	help, _, err := runMFSplit(t, reg, "plugin", "upgrade", "--help")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"installed from a repository", "local path", "PATH", "--pin", "--allow-unverified"} {
		if !strings.Contains(help, want) {
			t.Errorf("mf plugin upgrade --help lacks %q:\n%s", want, help)
		}
	}
}

func TestPluginUpgradeNamedPinnedIsSkipped(t *testing.T) {
	f := newUpgradeFixture(t)
	f.release(t, "v0.1.0", "one", false)
	if out, errOut, err := runMFSplit(t, f.reg, "plugin", "install", f.repoURL, "--yes", "--pin", "v0.1.0"); err != nil {
		t.Fatalf("install --pin: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	f.release(t, "v0.2.0", "two", false)
	before := f.rel.downloads.Load()

	out, errOut, err := runMFSplit(t, f.reg, "plugin", "upgrade", "hello")
	if err != nil {
		t.Fatalf("upgrade: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	if !strings.Contains(out, "hello pinned at v0.1.0, skipped") {
		t.Errorf("stdout = %q; want pinned at v0.1.0, skipped", out)
	}
	if !strings.Contains(out, "mf plugin install hello --force") {
		t.Errorf("stdout = %q; want how to unpin", out)
	}
	if got := f.rel.downloads.Load() - before; got != 0 {
		t.Errorf("release server served %d asset request(s); want none", got)
	}
	if got := f.listedTag(t); got != "v0.1.0" {
		t.Errorf("plugin list VERSION = %q; want v0.1.0", got)
	}
}

func TestPluginUpgradeNamedLocalPathErrors(t *testing.T) {
	t.Parallel()
	reg := registry.New(registry.Env{PluginDir: t.TempDir(), GOOS: runtime.GOOS})
	src := writeExecutable(t, filepath.Join(t.TempDir(), "mf-hello"))
	if out, _, err := runMFSplit(t, reg, "plugin", "install", src); err != nil {
		t.Fatalf("install: %v (%s)", err, out)
	}

	_, _, err := runMFSplit(t, reg, "plugin", "upgrade", "hello")
	if err == nil || !strings.Contains(err.Error(), "installed from a local path; rebuild it instead") {
		t.Errorf("upgrade err = %v; want local path, rebuild it", err)
	}
}

func TestPluginUpgradeUnverifiedReleaseNeedsAllowUnverified(t *testing.T) {
	f := newUpgradeFixture(t)
	f.release(t, "v0.1.0", "one", false)
	f.install(t)
	f.releaseUnverified(t, "v0.2.0", "two")

	_, _, err := runMFSplit(t, f.reg, "plugin", "upgrade", "hello")
	if err == nil || !strings.Contains(err.Error(), "--allow-unverified") {
		t.Fatalf("upgrade err = %v; want refusal naming --allow-unverified", err)
	}
	if got := f.listedTag(t); got != "v0.1.0" {
		t.Errorf("plugin list VERSION = %q; want v0.1.0 kept", got)
	}

	out, errOut, err := runMFSplit(t, f.reg, "plugin", "upgrade", "hello", "--allow-unverified")
	if err != nil {
		t.Fatalf("upgrade --allow-unverified: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	if !strings.Contains(out, "hello v0.1.0 → v0.2.0") {
		t.Errorf("stdout = %q; want the result line naming the old and new tag", out)
	}
	if got := f.listedTag(t); got != "v0.2.0" {
		t.Errorf("plugin list VERSION = %q; want v0.2.0", got)
	}
}

func TestPluginUpgradeUnverifiedInstallDoesNotCarryPermission(t *testing.T) {
	f := newUpgradeFixture(t)
	f.releaseUnverified(t, "v0.1.0", "one")
	if out, errOut, err := runMFSplit(t, f.reg, "plugin", "install", f.repoURL, "--yes", "--allow-unverified"); err != nil {
		t.Fatalf("install --allow-unverified: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	f.releaseUnverified(t, "v0.2.0", "two")

	_, _, err := runMFSplit(t, f.reg, "plugin", "upgrade", "hello")
	if err == nil || !strings.Contains(err.Error(), "--allow-unverified") {
		t.Fatalf("upgrade err = %v; want refusal naming --allow-unverified", err)
	}
	if got := f.listedTag(t); got != "v0.1.0" {
		t.Errorf("plugin list VERSION = %q; want v0.1.0 kept", got)
	}
}
