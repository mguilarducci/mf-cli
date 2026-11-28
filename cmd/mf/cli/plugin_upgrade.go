package cli

import (
	"errors"
	"fmt"
	"slices"

	"github.com/spf13/cobra"
	"golang.org/x/mod/semver"

	"github.com/mguilarducci/mf-cli/cmd/mf/internal/registry"
)

func newPluginUpgradeCmd(reg *registry.Registry) *cobra.Command {
	return &cobra.Command{
		Use:   "upgrade [name...]",
		Short: "Upgrade Managed plugins to their latest release",
		Long: `Upgrade Managed plugins installed from a repository to the newest stable
semver tag of the repository recorded when they were installed.

With no names, every Managed plugin installed from a repository is upgraded.
With names, only those are. Plugins are upgraded in order; a failure in one
does not stop the others. A summary is printed at the end, and the exit code
is non-zero if any plugin failed.

Only Managed plugins installed with 'mf plugin install' from a repository
are upgraded. Plugins installed from a local path have nothing to upgrade
from: a bare run skips them silently, and naming one is an error (rebuild it
instead). Plugins found only on PATH are not touched.

The new release is verified against its checksums.txt and swapped in
atomically, as install does; a failed upgrade leaves the previous version
installed. There is no confirmation prompt: the repository is the one
accepted at install.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return upgradePlugins(cmd, reg, args)
		},
	}
}

// upgradeTarget is a plugin an upgrade run processes: its manifest, or the
// reason it cannot be upgraded.
type upgradeTarget struct {
	name     string
	manifest *registry.Manifest
	err      error
}

// upgradeTargets lists what an upgrade run processes, in order, before any
// network work. A bare run takes every Managed plugin installed from a
// repository; named plugins that are missing or installed from a local path
// carry an error instead.
func upgradeTargets(reg *registry.Registry, names []string) []upgradeTarget {
	var targets []upgradeTarget
	if len(names) == 0 {
		for _, p := range reg.List() {
			if p.Managed && p.Manifest != nil {
				targets = append(targets, upgradeTarget{name: p.Name, manifest: p.Manifest})
			}
		}
		return targets
	}
	for _, name := range names {
		t := upgradeTarget{name: name}
		p, ok := reg.Resolve(name)
		switch {
		case !ok || !p.Managed:
			t.err = fmt.Errorf("upgrade plugin: %q is not installed in the Plugin registry", name)
		case p.Manifest == nil:
			t.err = fmt.Errorf("upgrade plugin: %q was installed from a local path; rebuild it instead", name)
		default:
			t.manifest = p.Manifest
		}
		targets = append(targets, t)
	}
	return targets
}

type upgradeOutcome int

const (
	upgraded upgradeOutcome = iota
	upToDate
	upgradeSkipped
	upgradeFailed
)

func upgradePlugins(cmd *cobra.Command, reg *registry.Registry, names []string) error {
	targets := upgradeTargets(reg, names)
	out := cmd.OutOrStdout()
	if len(targets) == 0 {
		fmt.Fprintln(out, "Nothing to upgrade: no Managed plugins installed from a repository.")
		return nil
	}

	var counts [upgradeFailed + 1]int
	var failures []error
	for _, t := range targets {
		err := t.err
		outcome := upgradeFailed
		if err == nil {
			outcome, err = upgradePlugin(cmd, reg, t.name, t.manifest)
		}
		counts[outcome]++
		if err != nil {
			failures = append(failures, err)
		}
	}
	fmt.Fprintf(out, "Summary: %d upgraded, %d up to date, %d skipped, %d failed\n",
		counts[upgraded], counts[upToDate], counts[upgradeSkipped], counts[upgradeFailed])
	return errors.Join(failures...)
}

func upgradePlugin(cmd *cobra.Command, reg *registry.Registry, name string, m *registry.Manifest) (upgradeOutcome, error) {
	ctx, progress := cmd.Context(), cmd.ErrOrStderr()
	tags, err := latestTags(ctx, m.RepoURL, progress)
	if err != nil {
		return upgradeFailed, fmt.Errorf("upgrade plugin: %q: %w", name, err)
	}
	// Only tags newer than the installed one: the install fallback to older
	// tags must never reinstall the installed tag or downgrade.
	tags = slices.DeleteFunc(tags, func(tag string) bool {
		return semver.Compare(canonicalSemver(tag), canonicalSemver(m.Tag)) <= 0
	})
	if len(tags) == 0 {
		fmt.Fprintf(cmd.OutOrStdout(), "%s %s up to date\n", name, m.Tag)
		return upToDate, nil
	}
	next, err := installFirstTag(ctx, reg, m.RepoURL, name, tags, RemoteInstallOptions{Force: true, Progress: progress})
	if err != nil {
		return upgradeFailed, fmt.Errorf("upgrade plugin: %q: %w", name, err)
	}
	fmt.Fprintf(cmd.OutOrStdout(), "%s %s → %s\n", name, m.Tag, next.Tag)
	return upgraded, nil
}
