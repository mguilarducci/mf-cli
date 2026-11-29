# mf-cli

## Install

```sh
curl -fsSL https://raw.githubusercontent.com/mguilarducci/mf-cli/main/scripts/install.sh | bash
```

The script installs `mf` into `~/.local/bin`. Pass `--version vX.Y.Z` to install a specific release, or `--dir <path>` to install somewhere else.

## Upgrade

```sh
mf upgrade
```

`mf upgrade` upgrades an `mf` installed by `install.sh` into `~/.local/bin`. It reads the latest release from GitHub. When the running `mf` is not on that release, it downloads `install.sh` over HTTPS and runs it with that release's tag and the running binary's directory. It then checks that the new binary reports that release. When `mf` is already on the latest release, it prints "up to date" and downloads nothing.

An `mf` installed with `MF_INSTALL_DIR` is upgraded in place when `MF_INSTALL_DIR` is set to the same directory, as an absolute path. An `mf` anywhere else is refused as an unsupported installation; reinstall it with `install.sh`. A `dev` build in a supported location counts as an unknown version and is always offered the latest release. Windows is not supported: download the release from the [releases page](https://github.com/mguilarducci/mf-cli/releases).

Before installing, it shows the equivalent `curl … | bash` command and asks `Upgrade mf <from> → <to>? [Y/n]`. Enter, `y` or `yes` upgrades; any other answer cancels without installing. In scripts and CI, where stdin is not a terminal, pass `--yes` (or `-y`) to skip the prompt; without it, `mf upgrade` fails and asks you to re-run with `--yes`.

Plugins are upgraded separately, with `mf plugin upgrade` (see [Upgrading plugins](#upgrading-plugins)).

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
