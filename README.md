# mf-cli

## Install

```sh
curl -fsSL https://raw.githubusercontent.com/mguilarducci/mf-cli/main/scripts/install.sh | bash
```

The script installs `mf` into `~/.local/bin`. Pass `--version vX.Y.Z` to install a specific release, or `--dir <path>` to install somewhere else.

## Upgrade

```sh
mf upgrade --yes
```

`mf upgrade` upgrades an `mf` installed by `install.sh` into `~/.local/bin`. It reads the latest release from GitHub. When that release is newer than the running `mf`, it downloads `install.sh` over HTTPS and runs it with that release's tag and the running binary's directory. It then checks that the new binary reports that release. When `mf` is already on the latest release, it prints "up to date" and downloads nothing.

An `mf` installed with `MF_INSTALL_DIR` is upgraded in place when `MF_INSTALL_DIR` is set to the same directory, as an absolute path. An `mf` anywhere else is refused as an unsupported installation; reinstall it with `install.sh`. A `dev` build in a supported location counts as an unknown version and is always offered the latest release. Windows is not supported: download the release from the [releases page](https://github.com/mguilarducci/mf-cli/releases).

Plugins are upgraded separately, with `mf plugin upgrade`.
