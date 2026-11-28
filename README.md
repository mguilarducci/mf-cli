# mf-cli

## Plugins

A plugin is any executable named `mf-<name>`. Put it on `PATH`, or install it
with `mf plugin install`, and run it as `mf <name>`.

```sh
mf plugin install digisac        # github.com/mguilarducci/mf-digisac
mf plugin list                   # plugins on the Search path, with their tags
mf plugin upgrade digisac        # move digisac to its latest release
mf plugin remove digisac
```

### Upgrading plugins

`mf plugin upgrade <name>` upgrades a Managed plugin installed from a
repository to the newest stable semver tag of the repository recorded at
install time:

```console
$ mf plugin upgrade digisac
digisac v0.1.0 → v0.2.0
```

A plugin already on the latest tag reports `up to date` and downloads
nothing. The new release is verified against its `checksums.txt` and swapped
in atomically, so a failed upgrade leaves the previous version installed.
There is no confirmation prompt: the repository is the one accepted at
install. A new release without checksums is refused unless you pass
`--allow-unverified` on that run; an earlier unverified install does not
carry the permission forward.

Plugins installed with `--pin` are skipped and reported as pinned at their
tag; run `mf plugin install <name> --force` to unpin. Plugins installed from
a local path are not upgraded; rebuild them instead. Progress goes to stderr
and results to stdout.
