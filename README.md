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

Plugins are upgraded separately, with `mf plugin upgrade`.
