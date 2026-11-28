package cli

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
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
	latestTag  string
	// script is the install.sh body the server serves.
	script     string
	scriptHits atomic.Int32
	// version is the running mf's version.
	version       string
	scriptHandler http.HandlerFunc
	// stdin is what the user types; terminal is whether stdin is a terminal.
	stdin    string
	terminal bool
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
	if runtime.GOOS == windowsGOOS {
		// mf upgrade runs install.sh with bash and supports ~/.local/bin
		// installs only; install.sh does not run on Windows.
		t.Skip("mf upgrade end-to-end tests need a Unix install.sh environment")
	}
	home := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(home); err == nil {
		home = resolved
	}
	t.Setenv("HOME", home)
	t.Setenv("MF_INSTALL_DIR", "")
	h := &upgradeHarness{t: t, latestTag: latestTag, version: "0.1.0", installDir: filepath.Join(home, ".local", "bin")}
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
		w.Header().Set("Content-Type", "application/json")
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
		IsTerminal:     func() bool { return h.terminal },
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
		"Detected mf 0.1.0 (install.sh install) at " + h.exe,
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
	if n := h.scriptHits.Load(); n != 0 {
		t.Errorf("install.sh was requested %d times; want none", n)
	}
	if strings.Contains(stdout, "upgrade complete") {
		t.Errorf("stdout = %q; want no upgrade", stdout)
	}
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
	data, readErr := os.ReadFile(h.exe)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if !strings.Contains(string(data), "0.1.0 (old)") {
		t.Errorf("installed mf changed to %q; want it untouched", data)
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
	for _, want := range []string{"install.sh", "~/.local/bin", "--yes", "mf plugin upgrade"} {
		if !strings.Contains(help, want) {
			t.Errorf("mf upgrade --help lacks %q:\n%s", want, help)
		}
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
			if n := h.scriptHits.Load(); n != 0 {
				t.Errorf("install.sh was requested %d times; want none", n)
			}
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
	if n := h.scriptHits.Load(); n != 0 {
		t.Errorf("install.sh was requested %d times; want none", n)
	}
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
