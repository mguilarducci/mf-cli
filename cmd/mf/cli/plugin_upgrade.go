package cli

import (
	"errors"
	"fmt"
	"io"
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

// upgradeClass is what upgrade does with a plugin, decided before any
// network work.
type upgradeClass int

const (
	upgradeCandidate    upgradeClass = iota // installed from a repository: resolve its latest tag
	upgradeLocalPath                        // installed from a local path and named: an error, rebuild it instead
	upgradeNotInstalled                     // named but not a Managed plugin: an error
	upgradeOmitted                          // not upgradable in a bare run: left out silently
)

// classifyUpgrade decides what upgrade does with p. named is whether the
// user named it; a bare run passes every plugin on the Search path.
func classifyUpgrade(p registry.Plugin, named bool) upgradeClass {
	switch {
	case !named && (!p.Managed || p.Manifest == nil):
		return upgradeOmitted
	case !p.Managed:
		return upgradeNotInstalled
	case p.Manifest == nil:
		return upgradeLocalPath
	default:
		return upgradeCandidate
	}
}

// upgradeTarget is a plugin an upgrade run processes and its class.
type upgradeTarget struct {
	name   string
	plugin registry.Plugin // zero when the named plugin is not found
	class  upgradeClass
}

// upgradeTargets lists what an upgrade run processes, in order: every
// plugin on the Search path for a bare run, else each distinct name.
// Omitted plugins are left out.
func upgradeTargets(reg *registry.Registry, names []string) []upgradeTarget {
	var targets []upgradeTarget
	add := func(name string, p registry.Plugin, named bool) {
		if class := classifyUpgrade(p, named); class != upgradeOmitted {
			targets = append(targets, upgradeTarget{name: name, plugin: p, class: class})
		}
	}
	if len(names) == 0 {
		for _, p := range reg.List() {
			add(p.Name, p, false)
		}
		return targets
	}
	seen := map[string]bool{}
	for _, name := range names {
		if seen[name] {
			continue
		}
		seen[name] = true
		p, _ := reg.Resolve(name)
		add(name, p, true)
	}
	return targets
}

type upgradeOutcome int

const (
	upgraded upgradeOutcome = iota
	upToDate
	upgradeSkipped // filled by the pinned skip (#43)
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
		outcome, err := upgradeOne(cmd, out, reg, t)
		counts[outcome]++
		if err != nil {
			fmt.Fprintf(out, "%s failed: %v\n", t.name, err)
			failures = append(failures, fmt.Errorf("upgrade plugin: %q: %w", t.name, err))
		}
	}
	fmt.Fprintf(out, "Summary: %d upgraded, %d up to date, %d skipped, %d failed\n",
		counts[upgraded], counts[upToDate], counts[upgradeSkipped], counts[upgradeFailed])
	return errors.Join(failures...)
}

// upgradeOne processes one target. A failure returns upgradeFailed and its
// reason, without the plugin name.
func upgradeOne(cmd *cobra.Command, out io.Writer, reg *registry.Registry, t upgradeTarget) (upgradeOutcome, error) {
	switch t.class {
	case upgradeNotInstalled:
		return upgradeFailed, errors.New("not installed in the Plugin registry")
	case upgradeLocalPath:
		return upgradeFailed, errors.New("installed from a local path; rebuild it instead")
	case upgradeCandidate, upgradeOmitted:
	}
	return upgradePlugin(cmd, out, reg, t.name, t.plugin.Manifest)
}

func upgradePlugin(cmd *cobra.Command, out io.Writer, reg *registry.Registry, name string, m *registry.Manifest) (upgradeOutcome, error) {
	ctx, progress := cmd.Context(), cmd.ErrOrStderr()
	tags, err := latestTags(ctx, m.RepoURL, progress)
	if err != nil {
		return upgradeFailed, err
	}
	// Only tags newer than the installed one: the install fallback to older
	// tags must never reinstall the installed tag or downgrade.
	tags = slices.DeleteFunc(tags, func(tag string) bool {
		return semver.Compare(canonicalSemver(tag), canonicalSemver(m.Tag)) <= 0
	})
	if len(tags) == 0 {
		fmt.Fprintf(out, "%s %s up to date\n", name, m.Tag)
		return upToDate, nil
	}
	next, err := installFirstTag(ctx, reg, m.RepoURL, name, tags, RemoteInstallOptions{Force: true, Progress: progress})
	if err != nil {
		return upgradeFailed, err
	}
	fmt.Fprintf(out, "%s %s → %s\n", name, m.Tag, next.Tag)
	return upgraded, nil
}
