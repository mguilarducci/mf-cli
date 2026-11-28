package cli

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
	script        string
	scriptStatus  int
	scriptHits    atomic.Int32
	scriptHandler http.HandlerFunc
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
	h := &upgradeHarness{t: t, latestTag: latestTag, installDir: filepath.Join(home, ".local", "bin")}
	h.exe = filepath.Join(h.installDir, "mf")
	if err := os.MkdirAll(h.installDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.exe, []byte("#!/bin/sh\necho 'mf version 0.1.0 (old)'\n"), 0o755); err != nil { //nolint:gosec // test binary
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
		_, _ = w.Write([]byte(h.script))
	})
	h.server = httptest.NewServer(mux)
	t.Cleanup(h.server.Close)
	return h
}

func (h *upgradeHarness) env(currentVersion string) UpgradeEnv {
	return UpgradeEnv{
		ReleasesAPIURL: h.server.URL,
		ScriptURL:      h.server.URL + "/install.sh",
		Executable:     func() (string, error) { return h.exe, nil },
		Version:        currentVersion,
	}
}

// run executes `mf <args>` through the root command and returns stdout and
// stderr separately.
func (h *upgradeHarness) run(currentVersion string, args ...string) (stdout, stderr string, err error) {
	h.t.Helper()
	root := NewRootCmd(registry.New(registry.Env{PluginDir: h.t.TempDir()}), WithUpgradeEnv(h.env(currentVersion)))
	var out, errOut bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errOut)
	root.SetArgs(args)
	err = root.Execute()
	return out.String(), errOut.String(), err
}

func TestUpgradeWithYesRunsInstallScript(t *testing.T) {
	h := newUpgradeHarness(t, "v0.2.0")

	stdout, stderr, err := h.run("0.1.0", "upgrade", "--yes")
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
