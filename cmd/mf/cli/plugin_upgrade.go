package cli

import (
	"fmt"
	"slices"

	"github.com/spf13/cobra"
	"golang.org/x/mod/semver"

	"github.com/mguilarducci/mf-cli/cmd/mf/internal/registry"
)

func newPluginUpgradeCmd(reg *registry.Registry) *cobra.Command {
	return &cobra.Command{
		Use:   "upgrade <name>",
		Short: "Upgrade a Managed plugin to its latest release",
		Long: `Upgrade a Managed plugin installed from a repository to the newest stable
semver tag of the repository recorded when it was installed.

Only Managed plugins installed with 'mf plugin install' from a repository
are upgraded. Plugins installed from a local path have nothing to upgrade
from: rebuild them instead. Plugins found only on PATH are not touched.

The new release is verified against its checksums.txt and swapped in
atomically, as install does; a failed upgrade leaves the previous version
installed. There is no confirmation prompt: the repository is the one
accepted at install.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return upgradePlugin(cmd, reg, args[0])
		},
	}
}

func upgradePlugin(cmd *cobra.Command, reg *registry.Registry, name string) error {
	p, ok := reg.Resolve(name)
	if !ok || !p.Managed {
		return fmt.Errorf("upgrade plugin: %q is not installed in the Plugin registry", name)
	}
	m := p.Manifest
	if m == nil {
		return fmt.Errorf("upgrade plugin: %q was installed from a local path; rebuild it instead", name)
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
	next, err := installFirstTag(ctx, reg, m.RepoURL, name, tags, RemoteInstallOptions{Force: true, Progress: progress})
	if err != nil {
		return fmt.Errorf("upgrade plugin: %q: %w", name, err)
	}
	fmt.Fprintf(cmd.OutOrStdout(), "%s %s → %s\n", name, m.Tag, next.Tag)
	return nil
}
