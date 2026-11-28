package cli

import (
	"fmt"
	"slices"

	"github.com/spf13/cobra"
	"golang.org/x/mod/semver"

	"github.com/mguilarducci/mf-cli/cmd/mf/internal/registry"
)

func newPluginUpgradeCmd(reg *registry.Registry) *cobra.Command {
	var allowUnverified bool
	cmd := &cobra.Command{
		Use:   "upgrade <name>",
		Short: "Upgrade a Managed plugin to its latest release",
		Long: `Upgrade a Managed plugin installed from a repository to the newest stable
semver tag of the repository recorded when it was installed.

Only Managed plugins installed with 'mf plugin install' from a repository
are upgraded. Plugins installed from a local path have nothing to upgrade
from: rebuild them instead. Plugins installed with --pin are skipped; run
'mf plugin install <name> --force' to unpin. Plugins found only on PATH are
not touched.

The new release is verified against its checksums.txt and swapped in
atomically, as install does; a failed upgrade leaves the previous version
installed. A new release without checksums is refused unless
--allow-unverified is passed on this run, even when the current version was
installed unverified. There is no confirmation prompt: the repository is the
one accepted at install.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return upgradePlugin(cmd, reg, args[0], allowUnverified)
		},
	}
	cmd.Flags().BoolVar(&allowUnverified, "allow-unverified", false,
		"accept a new release that publishes no checksums file (this run only)")
	return cmd
}

func upgradePlugin(cmd *cobra.Command, reg *registry.Registry, name string, allowUnverified bool) error {
	p, ok := reg.Resolve(name)
	if !ok || !p.Managed {
		return fmt.Errorf("upgrade plugin: %q is not installed in the Plugin registry", name)
	}
	m := p.Manifest
	switch classifyUpgrade(p) {
	case upgradeLocalPath:
		return fmt.Errorf("upgrade plugin: %q was installed from a local path; rebuild it instead", name)
	case upgradePinned:
		fmt.Fprintf(cmd.OutOrStdout(), "%s pinned at %s, skipped; run 'mf plugin install %s --force' to unpin\n", name, m.Tag, name)
		return nil
	case upgradeCandidate:
	}

	ctx, progress := cmd.Context(), cmd.ErrOrStderr()
	tags, err := latestTags(ctx, m.RepoURL, progress)
	if err != nil {
		return fmt.Errorf("upgrade plugin: %q: %w", name, err)
	}
	// Only tags newer than the installed one: the install fallback to older
	// tags must never reinstall the installed tag or downgrade.
	tags = slices.DeleteFunc(tags, func(tag string) bool {
		return semver.Compare(canonicalSemver(tag), canonicalSemver(m.Tag)) <= 0
	})
	if len(tags) == 0 {
		fmt.Fprintf(cmd.OutOrStdout(), "%s %s up to date\n", name, m.Tag)
		return nil
	}
	next, err := installFirstTag(ctx, reg, m.RepoURL, name, tags, RemoteInstallOptions{Force: true, AllowUnverified: allowUnverified, Progress: progress})
	if err != nil {
		return fmt.Errorf("upgrade plugin: %q: %w", name, err)
	}
	fmt.Fprintf(cmd.OutOrStdout(), "%s %s → %s\n", name, m.Tag, next.Tag)
	return nil
}

// upgradeClass is what upgrade does with a Managed plugin, decided before
// any network work.
type upgradeClass int

const (
	upgradeCandidate upgradeClass = iota // installed from a repository: resolve its latest tag
	upgradePinned                        // installed with --pin: skipped
	upgradeLocalPath                     // installed from a local path: nothing to upgrade from
)

func classifyUpgrade(p registry.Plugin) upgradeClass {
	switch {
	case p.Manifest == nil:
		return upgradeLocalPath
	case p.Manifest.Pinned:
		return upgradePinned
	default:
		return upgradeCandidate
	}
}
