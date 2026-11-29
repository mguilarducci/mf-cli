package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/mguilarducci/mf-cli/cmd/mf/internal/registry"
)

// upgradeFixture is a plugin repository outside the default owner, with
// its release server, and the registry it installs into.
type upgradeFixture struct {
	name    string
	reg     *registry.Registry
	repoDir string
	repoURL string
	rel     *release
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
	rel := newRelease(t, name)
	repoURL := gitRepo(t, map[string]string{pluginMetadataFileName: rel.metadata()})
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
	f.rel.publish(tag, []byte("#!/bin/sh\necho "+output+"\n"), corrupt, false)
	git(t, f.repoDir, "tag", tag)
}

// releaseUnverified tags the repository and publishes a matching release
// with no checksums file.
func (f *upgradeFixture) releaseUnverified(t *testing.T, tag, output string) {
	t.Helper()
	f.rel.publish(tag, []byte("#!/bin/sh\necho "+output+"\n"), false, true)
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
	out, _, err := runMFSplit(t, f.reg, "plugin", "list")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for line := range strings.SplitSeq(out, "\n") {
		if fields := strings.Fields(line); len(fields) >= 2 && fields[0] == f.name {
			return fields[1]
		}
	}
	t.Fatalf("plugin list has no %s:\n%s", f.name, out)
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

	out, _, err := runMFSplit(t, f.reg, "plugin", "upgrade", "nope")
	if err == nil || !strings.Contains(err.Error(), `"nope": not installed`) {
		t.Errorf("upgrade nope err = %v; want not installed", err)
	}
	if !strings.Contains(out, "nope failed: not installed in the Plugin registry") {
		t.Errorf("stdout = %q; want a result line for nope", out)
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
	for _, want := range []string{"installed from a repository", "local path", "PATH", "--pin", "--allow-unverified", "install <source> --force", "fails before the new package"} {
		if !strings.Contains(help, want) {
			t.Errorf("mf plugin upgrade --help lacks %q:\n%s", want, help)
		}
	}
}

func TestPluginUpgradeNeverReinstallsOrDowngrades(t *testing.T) {
	t.Run("newest tag has no asset for this platform", func(t *testing.T) {
		f := newUpgradeFixture(t)
		f.release(t, "v0.0.9", "old", false)
		f.release(t, "v0.1.0", "one", false)
		f.install(t)
		git(t, f.repoDir, "tag", "v0.2.0") // tagged, but no release published yet
		before := f.rel.downloads.Load()

		out, _, err := runMFSplit(t, f.reg, "plugin", "upgrade", "hello")
		if err == nil || !strings.Contains(err.Error(), "no matching release asset") {
			t.Errorf("upgrade with no asset for v0.2.0 = %v (stdout %q); want no matching release asset", err, out)
		}
		if strings.Contains(out, "→") {
			t.Errorf("stdout = %q; want no upgrade reported", out)
		}
		if got := f.rel.downloads.Load() - before; got != 0 {
			t.Errorf("release server served %d asset request(s); want none", got)
		}
		if got := f.listedTag(t); got != "v0.1.0" {
			t.Errorf("plugin list VERSION = %q; want v0.1.0 kept", got)
		}
	})
	t.Run("installed tag is newer than every remote tag", func(t *testing.T) {
		f := newUpgradeFixture(t)
		f.release(t, "v0.1.0", "one", false)
		f.release(t, "v0.2.0", "two", false)
		f.install(t)
		git(t, f.repoDir, "tag", "-d", "v0.2.0")
		before := f.rel.downloads.Load()

		out, errOut, err := runMFSplit(t, f.reg, "plugin", "upgrade", "hello")
		if err != nil {
			t.Fatalf("upgrade: %v\nstdout: %s\nstderr: %s", err, out, errOut)
		}
		if !strings.Contains(out, "hello v0.2.0 up to date") {
			t.Errorf("stdout = %q; want up to date", out)
		}
		if got := f.rel.downloads.Load() - before; got != 0 {
			t.Errorf("release server served %d asset request(s); want none", got)
		}
		if got := f.listedTag(t); got != "v0.2.0" {
			t.Errorf("plugin list VERSION = %q; want v0.2.0 kept", got)
		}
	})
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
	if !strings.Contains(out, "beta failed: ") || !strings.Contains(out, "checksum mismatch") {
		t.Errorf("stdout = %q; want a result line for beta's failure", out)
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

func TestPluginUpgradeRepeatedNameCountsOnce(t *testing.T) {
	reg, _ := installedAtV1(t, "alpha")

	out, errOut, err := runMFSplit(t, reg, "plugin", "upgrade", "alpha", "alpha")
	if err != nil {
		t.Fatalf("upgrade: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	if !strings.Contains(out, "Summary: 1 upgraded, 0 up to date, 0 skipped, 0 failed") {
		t.Errorf("stdout = %q; want alpha counted once", out)
	}
	if strings.Contains(out, "alpha v0.2.0 up to date") {
		t.Errorf("stdout = %q; the repeated name was processed twice", out)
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
	if !strings.Contains(out, "mf plugin install "+f.repoURL+" --force") {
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

func TestPluginUpgradeBarePinnedIsSkippedWithoutHint(t *testing.T) {
	reg := registry.New(registry.Env{PluginDir: t.TempDir(), GOOS: runtime.GOOS})
	pinned, alpha := newPluginFixture(t, reg, "pinned"), newPluginFixture(t, reg, "alpha")
	pinned.release(t, "v0.1.0", "one", false)
	if out, errOut, err := runMFSplit(t, reg, "plugin", "install", pinned.repoURL, "--yes", "--pin", "v0.1.0"); err != nil {
		t.Fatalf("install --pin: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	pinned.release(t, "v0.2.0", "two", false)
	alpha.release(t, "v0.1.0", "one", false)
	alpha.install(t)
	alpha.release(t, "v0.2.0", "two", false)
	before := pinned.rel.downloads.Load()

	out, errOut, err := runMFSplit(t, reg, "plugin", "upgrade")
	if err != nil {
		t.Fatalf("upgrade: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	for _, want := range []string{"pinned pinned at v0.1.0, skipped\n", "alpha v0.1.0 → v0.2.0", "1 upgraded, 0 up to date, 1 skipped, 0 failed"} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout = %q; want %q", out, want)
		}
	}
	if strings.Contains(out, "--force") {
		t.Errorf("stdout = %q; a bare run gives no unpin hint", out)
	}
	if got := pinned.rel.downloads.Load() - before; got != 0 {
		t.Errorf("pinned release server served %d asset request(s); want none", got)
	}
	if got := pinned.listedTag(t); got != "v0.1.0" {
		t.Errorf("pinned VERSION = %q; want v0.1.0", got)
	}
}

// serveAs makes git fetch f's repository when asked for forgeURL, so a
// test can install the plugin from a GitHub source without the network.
func (f *upgradeFixture) serveAs(t *testing.T, forgeURL string) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "url."+f.repoURL+".insteadOf")
	t.Setenv("GIT_CONFIG_VALUE_0", forgeURL)
}

// unpinHint is the unpin command a named, pinned upgrade suggests.
func unpinHint(t *testing.T, out string) []string {
	t.Helper()
	_, rest, ok := strings.Cut(out, "; run '")
	hint, _, ok2 := strings.Cut(rest, "' to unpin")
	if !ok || !ok2 {
		t.Fatalf("stdout = %q; want an unpin hint", out)
	}
	return strings.Fields(hint)
}

// TestPluginUpgradePinnedHintReinstallsFromRecordedRepository checks that
// the unpin hint names the shortest source that resolves back to the
// repository the plugin was installed from, and that running it unpins.
func TestPluginUpgradePinnedHintReinstallsFromRecordedRepository(t *testing.T) {
	cases := []struct {
		name     string
		forgeURL string // "" installs from the fixture's file:// URL
		source   string // the install source; "" is the fixture's URL
		wantHint string // "" is "mf plugin install <file URL> --force"
	}{
		{"default owner", "https://github.com/" + defaultPluginOwner + "/mf-hello", "hello", "mf plugin install hello --force"},
		{"other GitHub owner", "https://github.com/someone/mf-hello", "someone/hello", "mf plugin install someone/hello --force"},
		{"other repository", "", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newUpgradeFixture(t)
			source, wantHint := tc.source, tc.wantHint
			if tc.forgeURL != "" {
				f.serveAs(t, tc.forgeURL)
			} else {
				source, wantHint = f.repoURL, "mf plugin install "+f.repoURL+" --force"
			}
			f.release(t, "v0.1.0", "one", false)
			if out, errOut, err := runMFSplit(t, f.reg, "plugin", "install", source, "--yes", "--pin", "v0.1.0"); err != nil {
				t.Fatalf("install --pin: %v\nstdout: %s\nstderr: %s", err, out, errOut)
			}
			f.release(t, "v0.2.0", "two", false)

			out, errOut, err := runMFSplit(t, f.reg, "plugin", "upgrade", "hello")
			if err != nil {
				t.Fatalf("upgrade: %v\nstdout: %s\nstderr: %s", err, out, errOut)
			}
			hint := unpinHint(t, out)
			if got := strings.Join(hint, " "); got != wantHint {
				t.Fatalf("unpin hint = %q; want %q", got, wantHint)
			}

			// Run the hint (--yes: the test is not interactive).
			if out, errOut, err := runMFSplit(t, f.reg, append(hint[1:], "--yes")...); err != nil {
				t.Fatalf("%s: %v\nstdout: %s\nstderr: %s", wantHint, err, out, errOut)
			}
			if got := f.listedTag(t); got != "v0.2.0" {
				t.Errorf("plugin list VERSION = %q; want v0.2.0 after unpinning", got)
			}
			if out, errOut, err := runMFSplit(t, f.reg, "plugin", "upgrade", "hello"); err != nil || !strings.Contains(out, "hello v0.2.0 up to date") {
				t.Errorf("upgrade after unpinning: err %v\nstdout: %s\nstderr: %s\nwant hello v0.2.0 up to date (no longer pinned)", err, out, errOut)
			}
			if runtime.GOOS != windowsGOOS {
				if got := f.runPlugin(t); got != "two" {
					t.Errorf("plugin output = %q; want two", got)
				}
			}
		})
	}
}
