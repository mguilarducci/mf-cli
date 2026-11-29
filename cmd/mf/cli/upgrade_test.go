package cli

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/mguilarducci/mf-cli/cmd/mf/internal/registry"
)

// upgradeHarness serves the GitHub Releases API and a fake install.sh from a
// loopback server, with HOME pointing at a temporary directory that holds an
// install.sh install of mf in ~/.local/bin.
type upgradeHarness struct {
	t          *testing.T
	server     *httptest.Server
	installDir string
	exe        string

	// version is the running mf's version.
	version string
	// goos is the OS mf upgrade believes it runs on.
	goos string
	// stdin is what the user types; terminal is whether stdin is a terminal.
	stdin    string
	terminal bool

	latestTag string
	// releaseStatus, when non-zero, is the status the Releases API answers.
	releaseStatus int
	// releaseBody, when non-empty, replaces the Releases API response body.
	releaseBody string

	// script is the install.sh body the server serves, unless scriptHandler
	// is set; scriptHits counts install.sh requests.
	script        string
	scriptHandler http.HandlerFunc
	scriptHits    atomic.Int32
}

// fakeInstallScript checks it was called with --version <tag> --dir <dir>,
// then writes an mf into <dir> whose --version reports reportVersion.
func fakeInstallScript(tag, dir, reportVersion string) string {
	return fmt.Sprintf(`set -euo pipefail
if [ "$#" -ne 4 ] || [ "$1" != --version ] || [ "$2" != %[1]q ] || [ "$3" != --dir ] || [ "$4" != %[2]q ]; then
  echo "fake install.sh: unexpected arguments: $*" >&2
  exit 2
fi
mkdir -p "$4"
printf '#!/bin/sh\necho "mf version %[3]s (test)"\n' > "$4/mf.new"
chmod +x "$4/mf.new"
mv "$4/mf.new" "$4/mf"
echo "==> installed to $4/mf"
`, tag, dir, reportVersion)
}

func newUpgradeHarness(t *testing.T, latestTag string) *upgradeHarness {
	t.Helper()
	home := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(home); err == nil {
		home = resolved
	}
	t.Setenv("HOME", home)
	t.Setenv("MF_INSTALL_DIR", "")
	return newUpgradeHarnessIn(t, latestTag, filepath.Join(home, ".local", "bin"))
}

// newUpgradeHarnessIn is newUpgradeHarness with mf installed in installDir.
// HOME must already be set.
func newUpgradeHarnessIn(t *testing.T, latestTag, installDir string) *upgradeHarness {
	t.Helper()
	if runtime.GOOS == windowsGOOS {
		// mf upgrade runs install.sh with bash and supports ~/.local/bin
		// installs only; install.sh does not run on Windows.
		t.Skip("mf upgrade end-to-end tests need a Unix install.sh environment")
	}
	h := &upgradeHarness{t: t, latestTag: latestTag, version: "0.1.0", goos: "linux", installDir: installDir}
	h.exe = filepath.Join(h.installDir, "mf")
	if err := os.MkdirAll(h.installDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.exe, []byte("#!/bin/sh\necho 'mf version 0.1.0 (old)'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	h.script = fakeInstallScript(latestTag, h.installDir, strings.TrimPrefix(latestTag, "v"))

	mux := http.NewServeMux()
	mux.HandleFunc("/repos/mguilarducci/mf-cli/releases/latest", func(w http.ResponseWriter, _ *http.Request) {
		if h.releaseStatus != 0 {
			w.WriteHeader(h.releaseStatus)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if h.releaseBody != "" {
			if _, err := io.WriteString(w, h.releaseBody); err != nil {
				t.Error(err)
			}
			return
		}
		_, _ = fmt.Fprintf(w, `{"tag_name": %q}`, h.latestTag)
	})
	mux.HandleFunc("/install.sh", func(w http.ResponseWriter, r *http.Request) {
		h.scriptHits.Add(1)
		if h.scriptHandler != nil {
			h.scriptHandler(w, r)
			return
		}
		if _, err := w.Write([]byte(h.script)); err != nil {
			t.Error(err)
		}
	})
	h.server = httptest.NewServer(mux)
	t.Cleanup(h.server.Close)
	return h
}

func (h *upgradeHarness) env() UpgradeEnv {
	return UpgradeEnv{
		ReleasesAPIURL: h.server.URL,
		ScriptURL:      h.server.URL + "/install.sh",
		Executable:     func() (string, error) { return h.exe, nil },
		Version:        h.version,
		GOOS:           h.goos,
		IsTerminal:     func() bool { return h.terminal },
	}
}

// assertNoScript fails the test if install.sh was downloaded.
func (h *upgradeHarness) assertNoScript() {
	h.t.Helper()
	if n := h.scriptHits.Load(); n != 0 {
		h.t.Errorf("install.sh was requested %d times; want none", n)
	}
}

// assertOldBinary fails the test if the installed mf was replaced.
func (h *upgradeHarness) assertOldBinary() {
	h.t.Helper()
	data, err := os.ReadFile(h.exe)
	if err != nil {
		h.t.Fatal(err)
	}
	if !strings.Contains(string(data), "0.1.0 (old)") {
		h.t.Errorf("installed mf changed to %q; want it untouched", data)
	}
}

// run executes `mf <args>` through the root command and returns stdout and
// stderr separately.
func (h *upgradeHarness) run(args ...string) (stdout, stderr string, err error) {
	h.t.Helper()
	root := NewRootCmd(registry.New(registry.Env{PluginDir: h.t.TempDir()}), WithUpgradeEnv(h.env()))
	var out, errOut bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errOut)
	root.SetIn(strings.NewReader(h.stdin))
	root.SetArgs(args)
	err = root.Execute()
	return out.String(), errOut.String(), err
}

func TestUpgradeWithYesRunsInstallScript(t *testing.T) {
	h := newUpgradeHarness(t, "v0.2.0")

	stdout, stderr, err := h.run("upgrade", "--yes")
	if err != nil {
		t.Fatalf("mf upgrade --yes: %v\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
	}

	want := []string{
		"Detected mf v0.1.0 (install.sh install) at " + h.exe,
		"Latest release is v0.2.0",
		"==> installed to " + h.exe,
		"mf upgrade complete: v0.2.0 installed to " + h.exe,
		"Run `mf plugin upgrade` to update plugins.",
	}
	if got := strings.Split(strings.TrimSpace(stdout), "\n"); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("stdout:\n%s\nwant:\n%s", stdout, strings.Join(want, "\n"))
	}
	data, err := os.ReadFile(h.exe)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "mf version 0.2.0") {
		t.Errorf("installed mf = %q; want the binary the script wrote", data)
	}
}

func TestUpgradeUpToDateDownloadsNothing(t *testing.T) {
	h := newUpgradeHarness(t, "v0.1.0")

	stdout, stderr, err := h.run("upgrade", "--yes")
	if err != nil {
		t.Fatalf("mf upgrade --yes: %v\nstderr:\n%s", err, stderr)
	}
	if !strings.Contains(stdout, "up to date") {
		t.Errorf("stdout = %q; want it to say up to date", stdout)
	}
	h.assertNoScript()
	if strings.Contains(stdout, "upgrade complete") {
		t.Errorf("stdout = %q; want no upgrade", stdout)
	}
}

func TestUpgradeUpToDateWithoutTerminalNeedsNoYes(t *testing.T) {
	h := newUpgradeHarness(t, "v0.1.0")

	stdout, stderr, err := h.run("upgrade")
	if err != nil {
		t.Fatalf("mf upgrade: %v; want exit 0 without --yes when up to date\nstderr:\n%s", err, stderr)
	}
	if !strings.Contains(stdout, "mf is up to date (v0.1.0)") {
		t.Errorf("stdout = %q; want it to say up to date", stdout)
	}
	if strings.Contains(stdout, "[Y/n]") {
		t.Errorf("stdout = %q; want no prompt", stdout)
	}
	h.assertNoScript()
}

func TestUpgradeRefusesOversizedReleasesAPIResponse(t *testing.T) {
	h := newUpgradeHarness(t, "v0.2.0")
	h.releaseBody = `{"tag_name": "v0.2.0", "body": "` + strings.Repeat("x", 1<<20) + `"}`

	stdout, _, err := h.run("upgrade", "--yes")
	if err == nil || !strings.Contains(err.Error(), "larger than 1048576 bytes") {
		t.Fatalf("mf upgrade --yes error = %v; want the oversized response refused\nstdout:\n%s", err, stdout)
	}
	h.assertNoScript()
	h.assertOldBinary()
}

func TestUpgradeFailsWhenInstallScriptFails(t *testing.T) {
	h := newUpgradeHarness(t, "v0.2.0")
	h.script = "echo 'install.sh: boom' >&2\nexit 3\n"

	stdout, stderr, err := h.run("upgrade", "--yes")
	if err == nil {
		t.Fatalf("mf upgrade --yes succeeded; want an error\nstdout:\n%s", stdout)
	}
	if !strings.Contains(stderr, "install.sh: boom") {
		t.Errorf("stderr = %q; want the script's stderr passed through", stderr)
	}
	if strings.Contains(stdout, "upgrade complete") {
		t.Errorf("stdout = %q; want no success line", stdout)
	}
}

func TestUpgradeFailsWhenNewBinaryReportsWrongVersion(t *testing.T) {
	h := newUpgradeHarness(t, "v0.2.0")
	h.script = fakeInstallScript("v0.2.0", h.installDir, "0.1.9")

	stdout, _, err := h.run("upgrade", "--yes")
	if err == nil || !strings.Contains(err.Error(), "v0.2.0") {
		t.Fatalf("mf upgrade --yes error = %v; want a verification failure naming v0.2.0\nstdout:\n%s", err, stdout)
	}
	if strings.Contains(stdout, "upgrade complete") {
		t.Errorf("stdout = %q; want no success line", stdout)
	}
}

func TestUpgradeRefusesPlaintextRedirectForScript(t *testing.T) {
	h := newUpgradeHarness(t, "v0.2.0")
	h.scriptHandler = func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://mf-upgrade.invalid/install.sh", http.StatusFound)
	}

	stdout, _, err := h.run("upgrade", "--yes")
	if err == nil || !strings.Contains(err.Error(), "refusing to download http://mf-upgrade.invalid/install.sh over plaintext HTTP") {
		t.Fatalf("mf upgrade --yes error = %v; want the plaintext redirect refused\nstdout:\n%s", err, stdout)
	}
	h.assertOldBinary()
}

func TestUpgradeRefusesNonHTTPSRedirectForScript(t *testing.T) {
	h := newUpgradeHarness(t, "v0.2.0")
	h.scriptHandler = func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "ftp://mf-upgrade.invalid/install.sh", http.StatusFound)
	}

	stdout, _, err := h.run("upgrade", "--yes")
	if err == nil || !strings.Contains(err.Error(), "download install.sh") || !strings.Contains(err.Error(), "downloads must use https") {
		t.Fatalf("mf upgrade --yes error = %v; want the non-HTTPS redirect refused\nstdout:\n%s", err, stdout)
	}
	if strings.Contains(err.Error(), "plugin") {
		t.Errorf("error = %q; an mf upgrade download is not a plugin download", err)
	}
}

func TestUpgradeHelp(t *testing.T) {
	t.Parallel()
	reg := registry.New(registry.Env{PluginDir: t.TempDir(), GOOS: runtime.GOOS})

	rootHelp, err := runMF(t, reg, "--help")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rootHelp, "upgrade ") {
		t.Errorf("mf --help does not list upgrade:\n%s", rootHelp)
	}
	help, err := runMF(t, reg, "upgrade", "--help")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"install.sh", "~/.local/bin", "$MF_INSTALL_DIR", "dev build", "Windows", "--yes", "mf plugin upgrade"} {
		if !strings.Contains(help, want) {
			t.Errorf("mf upgrade --help lacks %q:\n%s", want, help)
		}
	}
	// mf upgrade installs any latest release that differs from the running
	// mf; it does not compare versions, so the help must not promise "newer".
	if strings.Contains(help, "newer") {
		t.Errorf("mf upgrade --help says newer, but the check is not a version comparison:\n%s", help)
	}
}

func TestUpgradeInstallsIntoMFInstallDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	h := newUpgradeHarnessIn(t, "v0.2.0", filepath.Join(dir, "custom-bin"))
	t.Setenv("MF_INSTALL_DIR", h.installDir)

	stdout, stderr, err := h.run("upgrade", "--yes")
	if err != nil {
		t.Fatalf("mf upgrade --yes: %v\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "mf upgrade complete: v0.2.0 installed to "+h.exe) {
		t.Errorf("stdout = %q; want the upgrade to complete in $MF_INSTALL_DIR", stdout)
	}
	data, err := os.ReadFile(h.exe)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "mf version 0.2.0") {
		t.Errorf("installed mf = %q; want the binary the script wrote", data)
	}
}

func TestUpgradeRefusesUnsupportedInstallation(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("MF_INSTALL_DIR", "")
	h := newUpgradeHarnessIn(t, "v0.2.0", filepath.Join(t.TempDir(), "usr", "local", "bin"))

	stdout, _, err := h.run("upgrade", "--yes")
	want := "unsupported installation at " + h.exe + "; reinstall with install.sh"
	if err == nil || err.Error() != want {
		t.Fatalf("mf upgrade --yes error = %v; want %q\nstdout:\n%s", err, want, stdout)
	}
	h.assertNoScript()
	h.assertOldBinary()
}

func TestUpgradeIgnoresRelativeMFInstallDir(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	parent := t.TempDir()
	h := newUpgradeHarnessIn(t, "v0.2.0", filepath.Join(parent, "custom-bin"))
	t.Chdir(parent)
	t.Setenv("MF_INSTALL_DIR", "custom-bin")

	stdout, _, err := h.run("upgrade", "--yes")
	want := "unsupported installation at " + h.exe + "; reinstall with install.sh"
	if err == nil || err.Error() != want {
		t.Fatalf("mf upgrade --yes error = %v; want %q\nstdout:\n%s", err, want, stdout)
	}
	h.assertNoScript()
}

// TestUpgradeRefusesWindows does not use upgradeHarness, which skips on a
// Windows host: the refusal needs neither bash nor an installed mf, so it
// runs on every host.
func TestUpgradeRefusesWindows(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
	}))
	t.Cleanup(server.Close)
	env := UpgradeEnv{
		ReleasesAPIURL: server.URL,
		ScriptURL:      server.URL + "/install.sh",
		Executable:     func() (string, error) { return filepath.Join(t.TempDir(), "mf"), nil },
		Version:        "0.1.0",
		GOOS:           "windows",
		IsTerminal:     func() bool { return false },
	}
	root := NewRootCmd(registry.New(registry.Env{PluginDir: t.TempDir()}), WithUpgradeEnv(env))
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(io.Discard)
	root.SetArgs([]string{"upgrade", "--yes"})

	err := root.Execute()
	want := "mf upgrade does not support Windows; download the latest release from https://github.com/mguilarducci/mf-cli/releases"
	if err == nil || err.Error() != want {
		t.Fatalf("mf upgrade --yes error = %v; want %q\nstdout:\n%s", err, want, out.String())
	}
	if n := requests.Load(); n != 0 {
		t.Errorf("mf upgrade made %d HTTP requests; want none", n)
	}
}

func TestUpgradeReinstallsDevBuild(t *testing.T) {
	h := newUpgradeHarness(t, "v0.1.0")
	h.version = "dev"

	stdout, stderr, err := h.run("upgrade", "--yes")
	if err != nil {
		t.Fatalf("mf upgrade --yes: %v\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "Detected mf an unknown version (install.sh install) at "+h.exe) {
		t.Errorf("stdout = %q; want the detected line to call dev an unknown version", stdout)
	}
	if !strings.Contains(stdout, "mf upgrade complete: v0.1.0 installed to "+h.exe) {
		t.Errorf("stdout = %q; want the release reinstalled", stdout)
	}
}

func TestUpgradePromptCallsDevBuildAnUnknownVersion(t *testing.T) {
	h := newUpgradeHarness(t, "v0.2.0")
	h.version = "dev"
	h.terminal = true
	h.stdin = "\n"

	stdout, stderr, err := h.run("upgrade")
	if err != nil {
		t.Fatalf("mf upgrade: %v\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "Upgrade mf an unknown version → v0.2.0? [Y/n]") {
		t.Errorf("stdout = %q; want the prompt to upgrade from an unknown version", stdout)
	}
	if !strings.Contains(stdout, "mf upgrade complete: v0.2.0 installed to "+h.exe) {
		t.Errorf("stdout = %q; want the upgrade to run after Enter", stdout)
	}
}

func TestUpgradeReportsReleasesAPIFailures(t *testing.T) {
	const rateLimit = "GitHub's API rate limit is exhausted (HTTP %d). Wait and re-run, or install a specific version with install.sh --version vX.Y.Z."
	for _, tc := range []struct {
		status int
		want   string
	}{
		{http.StatusForbidden, fmt.Sprintf(rateLimit, http.StatusForbidden)},
		{http.StatusTooManyRequests, fmt.Sprintf(rateLimit, http.StatusTooManyRequests)},
		{http.StatusInternalServerError, "could not resolve the latest release (HTTP 500)"},
	} {
		t.Run(strconv.Itoa(tc.status), func(t *testing.T) {
			h := newUpgradeHarness(t, "v0.2.0")
			h.releaseStatus = tc.status

			_, _, err := h.run("upgrade", "--yes")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("mf upgrade --yes error = %v; want it to contain %q", err, tc.want)
			}
			h.assertNoScript()
		})
	}
}

func TestUpgradePromptAcceptedWithEnter(t *testing.T) {
	h := newUpgradeHarness(t, "v0.2.0")
	h.terminal = true
	h.stdin = "\n"

	stdout, stderr, err := h.run("upgrade")
	if err != nil {
		t.Fatalf("mf upgrade: %v\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
	}
	command := "curl -fsSL " + h.server.URL + "/install.sh | bash -s -- --version v0.2.0 --dir " + h.installDir
	prompt := "Upgrade mf v0.1.0 → v0.2.0? [Y/n] "
	for _, want := range []string{command, prompt, "mf upgrade complete: v0.2.0 installed to " + h.exe} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, stdout)
		}
	}
	if strings.Index(stdout, prompt) > strings.Index(stdout, "==> installed") {
		t.Errorf("prompt shown after the script ran:\n%s", stdout)
	}
}

func TestUpgradePromptAcceptsYesCaseInsensitively(t *testing.T) {
	for _, answer := range []string{"y", "Y", "yes", "YES", " Yes "} {
		t.Run(answer, func(t *testing.T) {
			h := newUpgradeHarness(t, "v0.2.0")
			h.terminal = true
			h.stdin = answer + "\n"

			stdout, stderr, err := h.run("upgrade")
			if err != nil {
				t.Fatalf("mf upgrade: %v\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
			}
			if !strings.Contains(stdout, "mf upgrade complete: v0.2.0") {
				t.Errorf("stdout = %q; want the upgrade to run", stdout)
			}
		})
	}
}

func TestUpgradePromptDeclinedInstallsNothing(t *testing.T) {
	for name, stdin := range map[string]string{"n": "n\n", "no": "no\n", "other": "maybe\n", "closed stdin": ""} {
		t.Run(name, func(t *testing.T) {
			h := newUpgradeHarness(t, "v0.2.0")
			h.terminal = true
			h.stdin = stdin

			stdout, stderr, err := h.run("upgrade")
			if err != nil {
				t.Fatalf("mf upgrade: %v; want exit 0\nstderr:\n%s", err, stderr)
			}
			if !strings.Contains(stdout, "Upgrade cancelled") {
				t.Errorf("stdout = %q; want a cancellation message", stdout)
			}
			h.assertNoScript()
			h.assertOldBinary()
		})
	}
}

func TestUpgradeWithoutTerminalNeedsYes(t *testing.T) {
	h := newUpgradeHarness(t, "v0.2.0")
	h.stdin = "y\n"

	stdout, _, err := h.run("upgrade")
	if err == nil || !strings.Contains(err.Error(), "re-run with --yes") {
		t.Fatalf("mf upgrade error = %v; want it to say re-run with --yes\nstdout:\n%s", err, stdout)
	}
	h.assertNoScript()
	h.assertOldBinary()
}

func TestUpgradeYesFlagsSkipPrompt(t *testing.T) {
	for _, flag := range []string{"--yes", "-y"} {
		t.Run(flag, func(t *testing.T) {
			h := newUpgradeHarness(t, "v0.2.0")
			h.terminal = true
			h.stdin = "n\n"

			stdout, stderr, err := h.run("upgrade", flag)
			if err != nil {
				t.Fatalf("mf upgrade %s: %v\nstderr:\n%s", flag, err, stderr)
			}
			if strings.Contains(stdout, "[Y/n]") {
				t.Errorf("stdout = %q; want no prompt", stdout)
			}
			if !strings.Contains(stdout, "mf upgrade complete: v0.2.0") {
				t.Errorf("stdout = %q; want the upgrade to run", stdout)
			}
		})
	}
}

func TestUpgradePromptShellQuotesTheShownCommand(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	h := newUpgradeHarnessIn(t, "v0.2.0", filepath.Join(dir, "Jane Doe's bin"))
	t.Setenv("MF_INSTALL_DIR", h.installDir)
	h.terminal = true
	h.stdin = "\n"

	stdout, stderr, err := h.run("upgrade")
	if err != nil {
		t.Fatalf("mf upgrade: %v\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
	}
	quotedDir := "'" + dir + "/Jane Doe'\\''s bin'"
	command := "This runs: curl -fsSL " + h.server.URL + "/install.sh | bash -s -- --version v0.2.0 --dir " + quotedDir + "\n"
	if !strings.Contains(stdout, command) {
		t.Errorf("stdout lacks %q:\n%s", command, stdout)
	}
	if !strings.Contains(stdout, "mf upgrade complete: v0.2.0 installed to "+h.exe) {
		t.Errorf("stdout = %q; want the upgrade to complete in the quoted directory", stdout)
	}
}
