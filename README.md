# mf-cli

## Plugins

A plugin is any executable named `mf-<name>`. Put it on `PATH`, or install it
with `mf plugin install`, and run it as `mf <name>`.

```sh
mf plugin install digisac        # github.com/mguilarducci/mf-digisac
mf plugin list                   # plugins on the Search path, with their tags
mf plugin upgrade                # move every repository plugin to its latest release
mf plugin upgrade digisac        # or only digisac
mf plugin remove digisac
```

### Upgrading plugins

`mf plugin upgrade` upgrades every Managed plugin installed from a
repository to the newest stable semver tag of the repository recorded at
install time. Name one or more plugins (`mf plugin upgrade digisac foo`) to
upgrade only those:

```console
$ mf plugin upgrade
digisac v0.1.0 → v0.2.0
foo v1.2.0 up to date
Summary: 1 upgraded, 1 up to date, 0 skipped, 0 failed
```

Plugins are upgraded in order, and a failure in one does not stop the
others. The exit code is non-zero if any plugin failed.

A plugin already on the latest tag reports `up to date` and downloads
nothing. The new release is verified against its `checksums.txt` and swapped
in atomically, so an upgrade that fails before the new package is swapped in
(a failed download or checksum check, for example) leaves the previous
version installed. There is no confirmation prompt: the repository is the
one accepted at install. A new release without checksums is refused unless
you pass `--allow-unverified` on that run; an earlier unverified install
does not carry the permission forward.

Plugins installed with `--pin` are skipped and reported as pinned at their
tag. Name a pinned plugin (`mf plugin upgrade digisac`) to see the
`mf plugin install <source> --force` command that unpins it; the source
points at the repository the plugin was installed from (`digisac` for the
default owner, `owner/name` for other GitHub repositories, the full URL
otherwise). Plugins installed from a local path are not upgraded: a bare
run skips them silently, and naming one is an error (rebuild it instead).
Progress goes to stderr and results to stdout.
