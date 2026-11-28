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
// this platform's archive of one plugin.
type releases struct {
	t         *testing.T
	name      string
	asset     string
	srv       *httptest.Server
	downloads atomic.Int32 // asset requests served, any tag
	mu        sync.Mutex
	byTag     map[string]servedRelease
}

type servedRelease struct {
	archive []byte
	digest  string
}

func newReleases(t *testing.T, name string) *releases {
	t.Helper()
	asset := "mf-" + name + "_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz"
	rs := &releases{t: t, name: name, asset: asset, byTag: map[string]servedRelease{}}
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
			fmt.Fprintf(w, "%s  %s\n", rel.digest, asset)
		case asset:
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

// publish serves a release of the plugin at tag whose binary prints output.
// corrupt publishes a checksum that does not match the archive.
func (rs *releases) publish(tag, output string, corrupt bool) {
	rs.t.Helper()
	body := []byte("#!/bin/sh\necho " + output + "\n")
	archive := tarGz(rs.t, registry.New(registry.Env{GOOS: runtime.GOOS}).ExecutableName(rs.name), body)
	sum := sha256.Sum256(archive)
	digest := hex.EncodeToString(sum[:])
	if corrupt {
		digest = strings.Repeat("0", 64)
	}
	rs.mu.Lock()
	rs.byTag[tag] = servedRelease{archive: archive, digest: digest}
	rs.mu.Unlock()
}

// upgradeFixture is a plugin repository outside the default owner, with
// its release server, and the registry it installs into.
type upgradeFixture struct {
	name    string
	reg     *registry.Registry
	repoDir string
	repoURL string
	rel     *releases
}

// newUpgradeFixture is a hello plugin repository with a registry rooted at
// a temp dir.
func newUpgradeFixture(t *testing.T) *upgradeFixture {
	t.Helper()
	return newPluginFixture(t, registry.New(registry.Env{PluginDir: t.TempDir(), GOOS: runtime.GOOS}), "hello")
}

// newPluginFixture is a repository for the plugin name, installing into reg,
// so several fixtures can share one registry.
func newPluginFixture(t *testing.T, reg *registry.Registry, name string) *upgradeFixture {
	t.Helper()
	t.Setenv("MF_PLUGIN_ALLOW_FILE_REMOTES", "1")
	rel := newReleases(t, name)
	repoURL := gitRepo(t, map[string]string{
		pluginMetadataFileName: "name: " + name + "\ndescription: Says " + name + "\ndownload_url: " + rel.srv.URL + "/{tag}/{asset}\n",
	})
	return &upgradeFixture{
		name:    name,
		reg:     reg,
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

// install installs the plugin through `mf plugin install --yes`.
func (f *upgradeFixture) install(t *testing.T) {
	t.Helper()
	if out, errOut, err := runMFSplit(t, f.reg, "plugin", "install", f.repoURL, "--yes"); err != nil {
		t.Fatalf("install: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
}

// listedTag is the VERSION `mf plugin list` reports for the plugin.
func (f *upgradeFixture) listedTag(t *testing.T) string {
	t.Helper()
	return listedTag(t, f.reg, f.name)
}

// listedTag is the VERSION `mf plugin list` reports for name.
func listedTag(t *testing.T, reg *registry.Registry, name string) string {
	t.Helper()
	out, _, err := runMFSplit(t, reg, "plugin", "list")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for line := range strings.SplitSeq(out, "\n") {
		if fields := strings.Fields(line); len(fields) >= 2 && fields[0] == name {
			return fields[1]
		}
	}
	t.Fatalf("plugin list has no %s:\n%s", name, out)
	return ""
}

// runPlugin runs the installed plugin and returns its output.
func (f *upgradeFixture) runPlugin(t *testing.T) string {
	t.Helper()
	p, ok := f.reg.Resolve(f.name)
	if !ok {
		t.Fatalf("%s is not installed", f.name)
	}
	out, err := exec.CommandContext(t.Context(), p.Path).Output()
	if err != nil {
		t.Fatalf("run %s: %v", f.name, err)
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
		if got := f.runPlugin(t); got != "two" {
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
		if got := f.runPlugin(t); got != "one" {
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
	for _, want := range []string{"installed from a repository", "local path", "PATH"} {
		if !strings.Contains(help, want) {
			t.Errorf("mf plugin upgrade --help lacks %q:\n%s", want, help)
		}
	}
}

func TestPluginUpgradeBareUpgradesEveryRepositoryPlugin(t *testing.T) {
	reg := registry.New(registry.Env{PluginDir: t.TempDir(), GOOS: runtime.GOOS})
	alpha, beta := newPluginFixture(t, reg, "alpha"), newPluginFixture(t, reg, "beta")
	for _, f := range []*upgradeFixture{alpha, beta} {
		f.release(t, "v0.1.0", "one", false)
		f.install(t)
		f.release(t, "v0.2.0", "two", false)
	}
	local := writeExecutable(t, filepath.Join(t.TempDir(), "mf-devlocal"))
	if out, err := runMF(t, reg, "plugin", "install", local); err != nil {
		t.Fatalf("install local: %v (%s)", err, out)
	}

	out, errOut, err := runMFSplit(t, reg, "plugin", "upgrade")
	if err != nil {
		t.Fatalf("upgrade: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	for _, want := range []string{"alpha v0.1.0 → v0.2.0", "beta v0.1.0 → v0.2.0", "2 upgraded"} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout = %q; want %q", out, want)
		}
	}
	for _, f := range []*upgradeFixture{alpha, beta} {
		if got := f.listedTag(t); got != "v0.2.0" {
			t.Errorf("%s VERSION = %q; want v0.2.0", f.name, got)
		}
	}
	if strings.Contains(out+errOut, "devlocal") {
		t.Errorf("output mentions the local-path plugin devlocal:\nstdout: %s\nstderr: %s", out, errOut)
	}
	if p, ok := reg.Resolve("devlocal"); !ok || p.Manifest != nil {
		t.Errorf("local-path plugin devlocal = %+v, %v; want it left installed from its path", p, ok)
	}
}

// installedAtV1 installs each named plugin at v0.1.0 into one registry and
// publishes a v0.2.0 release for it.
func installedAtV1(t *testing.T, names ...string) (*registry.Registry, map[string]*upgradeFixture) {
	t.Helper()
	reg := registry.New(registry.Env{PluginDir: t.TempDir(), GOOS: runtime.GOOS})
	fs := map[string]*upgradeFixture{}
	for _, name := range names {
		f := newPluginFixture(t, reg, name)
		f.release(t, "v0.1.0", "one", false)
		f.install(t)
		f.release(t, "v0.2.0", "two", false)
		fs[name] = f
	}
	return reg, fs
}

func TestPluginUpgradeNamedUpgradesOnlyThose(t *testing.T) {
	reg, fs := installedAtV1(t, "alpha", "beta", "gamma")

	out, errOut, err := runMFSplit(t, reg, "plugin", "upgrade", "alpha", "gamma")
	if err != nil {
		t.Fatalf("upgrade: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	for name, want := range map[string]string{"alpha": "v0.2.0", "beta": "v0.1.0", "gamma": "v0.2.0"} {
		if got := fs[name].listedTag(t); got != want {
			t.Errorf("%s VERSION = %q; want %s", name, got, want)
		}
	}
	if strings.Contains(out+errOut, "beta") {
		t.Errorf("output mentions beta, which was not named:\nstdout: %s\nstderr: %s", out, errOut)
	}
}

func TestPluginUpgradeContinuesPastAFailure(t *testing.T) {
	reg, fs := installedAtV1(t, "alpha", "beta", "gamma")
	fs["beta"].release(t, "v0.3.0", "three", true)

	out, errOut, err := runMFSplit(t, reg, "plugin", "upgrade")
	if err == nil {
		t.Fatalf("upgrade succeeded; want an error for beta\nstdout: %s\nstderr: %s", out, errOut)
	}
	if !strings.Contains(err.Error(), `"beta"`) || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Errorf("upgrade err = %v; want beta's checksum mismatch", err)
	}
	for name, want := range map[string]string{"alpha": "v0.2.0", "beta": "v0.1.0", "gamma": "v0.2.0"} {
		if got := fs[name].listedTag(t); got != want {
			t.Errorf("%s VERSION = %q; want %s", name, got, want)
		}
	}
	if !strings.Contains(out, "Summary: 2 upgraded, 0 up to date, 0 skipped, 1 failed") {
		t.Errorf("stdout = %q; want the summary reporting beta's failure", out)
	}
}

func TestPluginUpgradeAllSucceededOrUpToDateExitsZero(t *testing.T) {
	reg, fs := installedAtV1(t, "alpha", "beta")
	if _, _, err := runMFSplit(t, reg, "plugin", "upgrade", "alpha"); err != nil {
		t.Fatalf("upgrade alpha: %v", err)
	}

	out, errOut, err := runMFSplit(t, reg, "plugin", "upgrade")
	if err != nil {
		t.Fatalf("upgrade: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	if !strings.Contains(out, "Summary: 1 upgraded, 1 up to date, 0 skipped, 0 failed") {
		t.Errorf("stdout = %q; want one upgraded and one up to date", out)
	}
	if got := fs["beta"].listedTag(t); got != "v0.2.0" {
		t.Errorf("beta VERSION = %q; want v0.2.0", got)
	}
}

func TestPluginUpgradeNothingToUpgrade(t *testing.T) {
	t.Parallel()
	reg := registry.New(registry.Env{PluginDir: t.TempDir(), GOOS: runtime.GOOS})
	local := writeExecutable(t, filepath.Join(t.TempDir(), "mf-devlocal"))
	if out, err := runMF(t, reg, "plugin", "install", local); err != nil {
		t.Fatalf("install local: %v (%s)", err, out)
	}

	out, errOut, err := runMFSplit(t, reg, "plugin", "upgrade")
	if err != nil {
		t.Fatalf("upgrade: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	if !strings.Contains(out, "Nothing to upgrade") {
		t.Errorf("stdout = %q; want nothing to upgrade", out)
	}
	if strings.Contains(out, "Summary") {
		t.Errorf("stdout = %q; an empty run prints no summary", out)
	}
}
