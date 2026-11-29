package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/spf13/cobra"

	"github.com/mguilarducci/mf-cli/cmd/mf/cli/versioninfo"
)

const (
	mfRepo             = "mguilarducci/mf-cli"
	githubAPIURL       = "https://api.github.com"
	installScriptURL   = "https://raw.githubusercontent.com/" + mfRepo + "/main/scripts/install.sh"
	maxReleaseAPISize  = 1 << 20
	maxInstallScript   = 1 << 20
	installScriptShell = "/bin/bash"
	releasesPageURL    = "https://github.com/" + mfRepo + "/releases"
	devVersion         = "dev"
)

// UpgradeEnv is what `mf upgrade` depends on from the outside world, so tests
// can point it at a local server and a temporary install.
type UpgradeEnv struct {
	// ReleasesAPIURL is the GitHub API base URL; the latest release is read
	// from <ReleasesAPIURL>/repos/mguilarducci/mf-cli/releases/latest.
	ReleasesAPIURL string
	// ScriptURL is where install.sh is downloaded from.
	ScriptURL string
	// Executable returns the path of the running mf, symlinks resolved.
	Executable func() (string, error)
	// Version is the running mf's version, as `mf --version` prints it.
	Version string
	// GOOS is the operating system mf runs on.
	GOOS string
	// IsTerminal reports whether stdin is a terminal a user can answer the
	// confirmation prompt from.
	IsTerminal func() bool
}

// DefaultUpgradeEnv is the production UpgradeEnv.
func DefaultUpgradeEnv() UpgradeEnv {
	return UpgradeEnv{
		ReleasesAPIURL: githubAPIURL,
		ScriptURL:      installScriptURL,
		Executable:     resolvedExecutable,
		Version:        versioninfo.Version,
		GOOS:           runtime.GOOS,
		IsTerminal:     stdinIsTerminal,
	}
}

func resolvedExecutable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("find the running mf: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", exe, err)
	}
	return resolved, nil
}

func newUpgradeCmd(env UpgradeEnv) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "upgrade",
		Short: "Upgrade mf to the latest release",
		Long: `Upgrade mf to the latest GitHub release.

mf upgrade works on an mf installed by install.sh into ~/.local/bin, or
into $MF_INSTALL_DIR when that variable is set to an absolute path. An mf
anywhere else is refused; reinstall it with install.sh. A dev build counts
as an unknown version and is always offered the latest release. Windows is
not supported; download the release from
https://github.com/mguilarducci/mf-cli/releases.

It checks the latest release. When the running mf is already on it, mf
upgrade prints "up to date" and stops. Otherwise it downloads install.sh over
HTTPS and runs it with the release tag and the directory of the running mf,
then checks that the new binary reports that release.

Before installing, it shows the equivalent shell command and asks
"Upgrade mf <from> → <to>? [Y/n]". Press Enter or answer y or yes to
upgrade; any other answer cancels. When stdin is not a terminal, pass --yes
(-y) to upgrade without asking.

Plugins are upgraded separately, with mf plugin upgrade.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runUpgrade(cmd, env, yes)
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "upgrade without asking for confirmation")
	return cmd
}

func runUpgrade(cmd *cobra.Command, env UpgradeEnv, yes bool) error {
	ctx := cmd.Context()
	out := cmd.OutOrStdout()

	if env.GOOS == windowsGOOS {
		return fmt.Errorf("mf upgrade does not support Windows; download the latest release from %s", releasesPageURL)
	}
	exe, err := env.Executable()
	if err != nil {
		return err
	}
	dir, err := installShDir(exe)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Detected mf %s (install.sh install) at %s\n", displayVersion(env.Version), exe)

	tag, err := latestReleaseTag(ctx, env.ReleasesAPIURL)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Latest release is %s\n", tag)
	if sameVersion(env.Version, tag) {
		fmt.Fprintf(out, "mf is up to date (%s)\n", tag)
		return nil
	}

	if !yes {
		ok, err := confirmUpgrade(cmd, env, tag, dir)
		if err != nil {
			return err
		}
		if !ok {
			fmt.Fprintln(out, "Upgrade cancelled; nothing was installed.")
			return nil
		}
	}

	script, err := httpGetLimited(ctx, env.ScriptURL, maxInstallScript)
	if err != nil {
		return fmt.Errorf("download install.sh: %w", err)
	}
	if err := runInstallScript(ctx, cmd, script, tag, dir); err != nil {
		return err
	}

	installed := filepath.Join(dir, "mf")
	if err := verifyInstalledVersion(ctx, installed, tag); err != nil {
		return err
	}
	fmt.Fprintf(out, "mf upgrade complete: %s installed to %s\n", tag, installed)
	fmt.Fprintln(out, "Run `mf plugin upgrade` to update plugins.")
	return nil
}

func isDevVersion(version string) bool { return version == devVersion }

// confirmUpgrade shows the equivalent shell command and asks the user to
// confirm. An empty answer, "y" or "yes" confirms.
func confirmUpgrade(cmd *cobra.Command, env UpgradeEnv, tag, dir string) (bool, error) {
	if env.IsTerminal == nil || !env.IsTerminal() {
		return false, errors.New("stdin is not a terminal, so mf upgrade cannot ask for confirmation; re-run with --yes")
	}
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "This runs: curl -fsSL %s | bash -s -- --version %s --dir %s\n",
		shellQuote(env.ScriptURL), shellQuote(tag), shellQuote(dir))
	fmt.Fprintf(out, "Upgrade mf %s → %s? [Y/n] ", displayVersion(env.Version), tag)
	answer, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
	if errors.Is(err, io.EOF) && answer == "" {
		// Ctrl-D, or stdin closed: no answer is not a yes.
		fmt.Fprintln(out)
		return false, nil
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return false, fmt.Errorf("read the confirmation: %w", err)
	}
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "", "y", "yes":
		return true, nil
	}
	return false, nil
}

// shellQuote renders s as one POSIX shell word, so the command confirmUpgrade
// shows passes the same arguments mf upgrade does. A word made only of
// characters the shell never treats specially is left as it is; anything
// else is single-quoted, with each single quote closed, escaped and reopened.
func shellQuote(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789@%+=:,./_-") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// installShDir returns the directory of exe when it is an install.sh
// install: mf inside ~/.local/bin, or inside $MF_INSTALL_DIR when it is set
// to an absolute path. A relative MF_INSTALL_DIR is ignored, since it would
// depend on the directory mf upgrade runs from.
func installShDir(exe string) (string, error) {
	dir := filepath.Dir(exe)
	if filepath.Base(exe) == "mf" {
		if custom := os.Getenv("MF_INSTALL_DIR"); filepath.IsAbs(custom) && samePath(dir, custom) {
			return dir, nil
		}
		if home, err := os.UserHomeDir(); err == nil && samePath(dir, filepath.Join(home, ".local", "bin")) {
			return dir, nil
		}
	}
	return "", fmt.Errorf("unsupported installation at %s; reinstall with install.sh", exe)
}

// samePath compares two directories with symlinks resolved where possible.
func samePath(a, b string) bool {
	resolve := func(p string) string {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return r
		}
		return filepath.Clean(p)
	}
	return resolve(a) == resolve(b)
}

func latestReleaseTag(ctx context.Context, apiURL string) (string, error) {
	rawURL := strings.TrimSuffix(apiURL, "/") + "/repos/" + mfRepo + "/releases/latest"
	resp, err := httpGet(ctx, rawURL)
	if err != nil {
		return "", fmt.Errorf("could not resolve the latest release: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusForbidden, http.StatusTooManyRequests:
		// Same wording and punctuation as install.sh's rate-limit message.
		return "", fmt.Errorf("GitHub's API rate limit is exhausted (HTTP %d). Wait and re-run, or install a specific version with install.sh --version vX.Y.Z.", resp.StatusCode) //nolint:revive,staticcheck // matches install.sh
	default:
		return "", fmt.Errorf("could not resolve the latest release (HTTP %d); releases: %s", resp.StatusCode, releasesPageURL)
	}
	var release struct {
		TagName string `json:"tag_name"`
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxReleaseAPISize+1))
	if err != nil {
		return "", fmt.Errorf("read the latest release: %w", err)
	}
	if len(body) > maxReleaseAPISize {
		return "", fmt.Errorf("the GitHub API response for the latest release is larger than %d bytes", maxReleaseAPISize)
	}
	if err := json.Unmarshal(body, &release); err != nil {
		return "", fmt.Errorf("read the latest release: %w", err)
	}
	if release.TagName == "" {
		return "", errors.New("the GitHub API response named no release tag")
	}
	return release.TagName, nil
}

// displayVersion renders a version in tag form ("v0.1.0"), whether or not it
// has the leading "v" that `mf --version` leaves out. A dev build has no
// release version, so it renders as "an unknown version".
func displayVersion(version string) string {
	if isDevVersion(version) {
		return "an unknown version"
	}
	return "v" + strings.TrimPrefix(version, "v")
}

// sameVersion compares versions with or without a leading "v".
func sameVersion(a, b string) bool {
	return strings.TrimPrefix(a, "v") == strings.TrimPrefix(b, "v")
}

func runInstallScript(ctx context.Context, cmd *cobra.Command, script []byte, tag, dir string) error {
	bash, err := findBash()
	if err != nil {
		return err
	}
	run := exec.CommandContext(ctx, bash, "-s", "--", "--version", tag, "--dir", dir)
	run.Stdin = bytes.NewReader(script)
	run.Stdout = cmd.OutOrStdout()
	run.Stderr = cmd.ErrOrStderr()
	if err := run.Run(); err != nil {
		return fmt.Errorf("install.sh failed: %w", err)
	}
	return nil
}

func findBash() (string, error) {
	if _, err := os.Stat(installScriptShell); err == nil {
		return installScriptShell, nil
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		return "", errors.New("mf upgrade needs bash to run install.sh, and none was found")
	}
	return bash, nil
}

// verifyInstalledVersion runs `<bin> --version` and checks it reports tag.
func verifyInstalledVersion(ctx context.Context, bin, tag string) error {
	got, err := exec.CommandContext(ctx, bin, "--version").Output()
	if err != nil {
		return fmt.Errorf("run %s --version: %w", bin, err)
	}
	// Cobra prints "mf version <version> (<commit>)".
	fields := strings.Fields(string(got))
	if len(fields) < 3 || fields[1] != "version" || !sameVersion(fields[2], tag) {
		return fmt.Errorf("%s reports %q after the upgrade; expected %s", bin, strings.TrimSpace(string(got)), tag)
	}
	return nil
}
