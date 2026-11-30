# Facts about the `claude` and `codex` CLIs that `mf ai` depends on

Research for [#72](https://github.com/mguilarducci/mf-cli/issues/72), checking the claims in the
[#69](https://github.com/mguilarducci/mf-cli/issues/69) sketch. Gathered 2026-11-29.

Versions checked:

- Claude Code `2.1.326` (local `claude --help`), docs at `code.claude.com/docs` as of today.
- Codex CLI `0.172.0` (local `codex --help`, `codex exec --help`), docs at `developers.openai.com/codex` as of
  today, source at tag [`rust-v0.172.0`](https://github.com/openai/codex/tree/rust-v0.172.0)
  (commit `3d86e43b075adeba2193ec5c22ac92f55afd82e6`).

Source links below are pinned to that tag. `CX` stands for
`https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs`.

Verdicts: **Confirmed**, **Contradicted** (the sketch is wrong), **Partly** (right with a caveat that matters),
**Unconfirmed** (no primary source found).

## Summary

| Claim in #69 | Verdict |
|---|---|
| `CLAUDE_CONFIG_DIR` gives each Claude account its own login, settings and history | Confirmed, with one gap (Console sign-ins without an API key) |
| An exported `ANTHROPIC_API_KEY` beats the OAuth login | Confirmed. `ANTHROPIC_AUTH_TOKEN`, `apiKeyHelper`, `CLAUDE_CODE_OAUTH_TOKEN` and the cloud-provider switches also beat it |
| `CLAUDE_CODE_EFFORT_LEVEL` wins over `--effort` | Confirmed |
| Claude permissions per run via `--allowedTools`, permission mode, `--add-dir` | Confirmed. Sandbox and network go through `--settings` JSON |
| `--allowedTools 'Bash(hc send:*)'` | Confirmed but legacy syntax; `Bash(hc send *)` is the current form |
| `--profile X` reads `$CODEX_HOME/X.config.toml` | Confirmed |
| Old `[profiles.X]` tables are now an error | Partly. Error only when the table's name matches the selected `--profile`; a top-level `profile = "X"` is always an error |
| `-m` and `-c model_reasoning_effort=...` | Confirmed |
| `-s workspace-write -c sandbox_workspace_write.network_access=true` | Confirmed |
| Codex command rules can be passed per run | Contradicted. No flag or `-c` key adds rules; only `--ignore-rules` exists |
| Codex: `OPENAI_API_KEY` or ChatGPT login | Contradicted. `OPENAI_API_KEY` is not a login source; `CODEX_API_KEY` is, and only for `codex exec`/`review` |
| Unset list: `ANTHROPIC_API_KEY`, `CLAUDE_CODE_OAUTH_TOKEN`, `ANTHROPIC_BASE_URL` / `OPENAI_API_KEY` | Partly. Both lists are incomplete (see the last section) |

## Claude Code

### Credential precedence

Docs, [Authentication precedence](https://code.claude.com/docs/en/authentication#authentication-precedence):
"When multiple credentials are present, Claude Code chooses one in this order":

1. Cloud provider credentials, when `CLAUDE_CODE_USE_BEDROCK`, `CLAUDE_CODE_USE_VERTEX` or `CLAUDE_CODE_USE_FOUNDRY`
   is set.
2. `ANTHROPIC_AUTH_TOKEN` (sent as `Authorization: Bearer`).
3. `ANTHROPIC_API_KEY` (sent as `X-Api-Key`). Interactive mode asks once to approve it; "In non-interactive mode
   (`-p`), the key is always used when present."
4. `apiKeyHelper` script output.
5. `CLAUDE_CODE_OAUTH_TOKEN` (from `claude setup-token`).
6. Anthropic profile and federation credentials (`ANTHROPIC_PROFILE`, `ANTHROPIC_FEDERATION_RULE_ID` +
   `ANTHROPIC_ORGANIZATION_ID`, or an active profile).
7. Subscription OAuth from `/login`, which is the login stored for the current `CLAUDE_CONFIG_DIR`.

A signed-in Claude apps gateway session sits outside the list and outranks all of it (same section).

So the gotcha in #69 holds: any of `ANTHROPIC_AUTH_TOKEN`, `ANTHROPIC_API_KEY`, `CLAUDE_CODE_OAUTH_TOKEN` or a
`CLAUDE_CODE_USE_*` switch left in the environment beats the login in `CLAUDE_CONFIG_DIR`. The
[env-vars page](https://code.claude.com/docs/en/env-vars#variables) says the same for `ANTHROPIC_API_KEY` ("used
instead of your Claude Pro, Max, Ultra, Team, or Enterprise subscription even if you are logged in") and for
`CLAUDE_CODE_OAUTH_TOKEN` ("Takes precedence over keychain-stored credentials").

`--bare` (and `CLAUDE_CODE_SIMPLE=1`) changes this: auth is "strictly ANTHROPIC_API_KEY or apiKeyHelper via
--settings (OAuth and keychain are never read)" (local `claude --help`; also
[authentication](https://code.claude.com/docs/en/authentication#generate-a-long-lived-token): "Bare mode does not read
`CLAUDE_CODE_OAUTH_TOKEN`"). `mf ai` must not add `--bare` to a run that relies on a config-dir login.

### `CLAUDE_CONFIG_DIR` per account

- [Log in with multiple accounts](https://code.claude.com/docs/en/authentication#log-in-with-multiple-accounts):
  "Each directory has its own settings, session history, and claude.ai login or API key", with the
  `alias claude-work='CLAUDE_CONFIG_DIR=~/.claude-work claude'` example. **Confirmed.**
- [Credential management](https://code.claude.com/docs/en/authentication#credential-management): with
  `CLAUDE_CONFIG_DIR` set, `.credentials.json` lives under that directory and the macOS Keychain entry is keyed to
  the directory, "so a session with a different `CLAUDE_CONFIG_DIR` reads a different entry".
- Gap: "Separate directories don't keep two Claude Console sign-ins without an API key apart, because Claude Code
  stores that kind of sign-in outside the configuration directory" (same Log in with multiple accounts section).
  Those sign-ins are Anthropic profiles in `~/.config/anthropic`
  ([profiles and federation](https://code.claude.com/docs/en/authentication#anthropic-profiles-and-federation-credentials)).
  An active `oidc_federation` profile there ranks above a claude.ai login for every config dir.
- The [WIF reference](https://platform.claude.com/docs/en/manage-claude/wif-reference#configuration-directory) says
  the SDK finds that directory through `$ANTHROPIC_CONFIG_DIR`, then `~/.config/anthropic`. **Unconfirmed** whether
  Claude Code honors `ANTHROPIC_CONFIG_DIR`; the Claude Code docs only link to that page.
- `CLAUDE_CONFIG_DIR` and `CLAUDE_CODE_OAUTH_TOKEN` are ignored in project and local settings `env` blocks, but user
  and managed settings can set them ([env-vars](https://code.claude.com/docs/en/env-vars#variables)). A user
  `settings.json` inside an account's config dir can therefore carry its own `env` credentials, and "the settings
  file value applies in most sessions" over the shell
  ([env-vars, Precedence](https://code.claude.com/docs/en/env-vars#precedence)).

### Model and effort

- Model, highest first ([Setting your model](https://code.claude.com/docs/en/model-config#setting-your-model)):
  `/model` in session, `--model`, `ANTHROPIC_MODEL`, the `model` setting, `ANTHROPIC_DEFAULT_MODEL`. The settings
  reference for `model` adds: "`--model` takes precedence over `ANTHROPIC_MODEL`"
  ([settings-reference](https://code.claude.com/docs/en/settings-reference#model)). Managed `availableModels` still
  restricts the pick.
- Effort, highest first ([Adjust effort level](https://code.claude.com/docs/en/model-config#adjust-effort-level)):
  1. `CLAUDE_CODE_EFFORT_LEVEL`
  2. A level picked in the session (`/effort`, `/model`)
  3. `--effort`
  4. Settings (`modelSettings` per model, `effortLevel`)
  5. The model's default

  The env-vars page repeats it: `CLAUDE_CODE_EFFORT_LEVEL` "Takes precedence over `--effort`, `/effort`, and the
  `modelSettings` and `effortLevel` settings", and a `maxEffortLevel` cap still applies. **Confirmed:** the env var
  wins over the flag, so `mf ai` must unset `CLAUDE_CODE_EFFORT_LEVEL` when it passes `--effort`.
- `--effort` accepts `low, medium, high, xhigh, max` (local `claude --help`) and `ultracode` since v2.1.203
  ([model-config](https://code.claude.com/docs/en/model-config#adjust-effort-level)). `CLAUDE_CODE_EFFORT_LEVEL=auto`
  or `unset` sends no effort level.

### Permissions per run

All of these are launch flags, so nothing is written to the config dir
([CLI reference](https://code.claude.com/docs/en/cli-reference#cli-flags), local `claude --help`):

- `--allowedTools` / `--allowed-tools`: "Tools that execute without prompting for permission". Example
  `"Bash(git log *)" "Bash(git diff *)" "Read"`. `--tools` restricts which built-in tools exist;
  `--disallowedTools` adds deny rules.
- `--permission-mode`: `default` (alias `manual`), `acceptEdits`, `plan`, `auto`, `dontAsk`, `bypassPermissions`.
  "Overrides `defaultMode` from settings files."
- `--add-dir`: extra working directories with read and edit access. It does not load most `.claude/` config from
  those directories.
- `--settings <file-or-json>`: per-session settings layer above project and user settings, below managed settings
  ([settings precedence](https://code.claude.com/docs/en/settings#settings-precedence)).
- Rule merging: permission rules from every settings level and from command-line arguments are combined, and a deny
  at any level wins; "a managed settings deny can't be overridden by `--allowedTools`"
  ([permissions](https://code.claude.com/docs/en/permissions#settings-precedence)). So `--allowedTools` adds to, and
  can't remove, the allow rules already in the account's `settings.json`.
- Rule syntax: `Bash(hc send:*)` still works ("The `:*` suffix is an equivalent way to write a trailing wildcard"),
  but the space form `Bash(hc send *)` is the one Claude Code writes
  ([permissions](https://code.claude.com/docs/en/permissions)).
- Sandbox and network: Claude Code has no sandbox flag. The sandbox is off by default and is turned on per run with
  `--settings`, for example `claude --settings '{"sandbox": {"enabled": true, "allowUnsandboxedCommands": false}}'`
  ([sandboxing](https://code.claude.com/docs/en/sandboxing)). Network for sandboxed commands goes through allowed
  domains, which start empty; `WebFetch(domain:...)` permission rules also feed that list
  ([permissions, WebFetch](https://code.claude.com/docs/en/permissions)).

## Codex CLI

### `--profile` and `$CODEX_HOME/<name>.config.toml`

- Local `codex --help`: `-p, --profile <CONFIG_PROFILE_V2>  Layer $CODEX_HOME/<name>.config.toml on top of the base
  user config`. Source: the file name is `{profile_name}.config.toml` resolved against `codex_home`
  ([`CX/core/src/config/mod.rs` L293, L2262-L2270](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/core/src/config/mod.rs#L2262-L2270)).
  **Confirmed.**
- [Profiles docs](https://developers.openai.com/codex/config-advanced#profiles): the profile layer sits above the
  base user config and below project and CLI config. Names can contain letters, numbers, hyphens and underscores.
- Legacy profiles (0.134.0 and later): `--profile X` fails with a hard error when `config.toml` has
  `[profiles.X]` or `profile = "X"`
  ([`CX/config/src/loader/mod.rs` L308-L329](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/config/src/loader/mod.rs#L308-L329)).
  An unrelated `[profiles.dev]` is allowed (test "profile-v2 should allow unrelated legacy profiles",
  [`CX/config/src/loader/tests.rs` L1063](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/config/src/loader/tests.rs#L1063)).
  A top-level `profile = "X"` selector is always an error
  ([`CX/core/src/config/mod.rs` L3664-L3671](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/core/src/config/mod.rs#L3664-L3671)).
  **Partly:** "now an error" is true only for the selected name.
- `CODEX_HOME` must exist and be a directory, or Codex fails at startup
  ([`CX/utils/home-dir/src/lib.rs` L5-L40](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/utils/home-dir/src/lib.rs#L5-L40)).

### Model and effort

- `-m, --model <MODEL>` on `codex` and `codex exec` (local help). **Confirmed.**
- `-c key=value` overrides any config key for one run; the value is parsed as TOML, else used as a string
  (local help; [one-off overrides](https://developers.openai.com/codex/config-advanced#one-off-overrides-from-the-cli)).
- `model_reasoning_effort`: "Reasoning effort advertised by the selected model, such as `low`, `medium`, `high`,
  `xhigh`, `max`, or `ultra`. Available levels depend on the model"
  ([config reference](https://developers.openai.com/codex/config-reference)). So
  `-c model_reasoning_effort="high"` is **confirmed**. There's no dedicated effort flag.

### Sandbox, network, approvals, extra dirs

- `-s, --sandbox read-only | workspace-write | danger-full-access` on `codex` and `codex exec` (local help).
  `codex exec` defaults to a read-only sandbox
  ([non-interactive](https://developers.openai.com/codex/noninteractive)).
- Network: off by default; `-c 'sandbox_workspace_write.network_access=true'` turns it on for `workspace-write`
  ([approvals & security, Network access](https://developers.openai.com/codex/agent-approvals-security#network-access);
  config reference `sandbox_workspace_write.network_access`). **Confirmed.** Domain rules need the experimental
  network proxy (`features.network_proxy`); without it, enabled network is direct.
- `default_permissions` (named permission profiles) can't be combined with `sandbox_mode`
  ([config reference](https://developers.openai.com/codex/config-reference);
  [`CX/core/src/config/mod.rs` L3655](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/core/src/config/mod.rs#L3655)).
- Approvals: `-a, --ask-for-approval on-request | never` exists on the interactive `codex` only; `codex exec` has no
  `-a` (local help) and forces `approval_policy = never`
  ([`CX/exec/src/lib.rs` L643-L645](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/exec/src/lib.rs#L643-L645)).
  `untrusted` is no longer supported, and `--full-auto` was removed
  ([non-interactive](https://developers.openai.com/codex/noninteractive)).
- `--add-dir <DIR>`: "Additional directories that should be writable alongside the primary workspace" (local help).
- `--search` turns on the web search tool (interactive `codex` help).

### Command rules per run

- Rules are Starlark `.rules` files in a `rules/` folder next to an active config layer. They decide which commands
  may run outside the sandbox ([rules](https://developers.openai.com/codex/rules)). The TUI writes approvals to
  `~/.codex/rules/default.rules`.
- Source: rule files come from each config layer's folder
  ([`CX/core/src/exec_policy.rs` L749-L773](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/core/src/exec_policy.rs#L749-L773)).
  The `-c` layer (`SessionFlags`) has no folder, so it can't add rules. Folders exist only for the system layer, the
  user layer (`CODEX_HOME`; the profile file lives there too) and trusted project `.codex/` folders
  ([`CX/config/src/state.rs` L226-L238](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/config/src/state.rs#L226-L238)).
  Admin `requirements.toml` rules are merged on top.
- The only per-run rules flag is `codex exec --ignore-rules` ("Do not load user or project execpolicy `.rules`
  files", local help; [`CX/exec/src/cli.rs` L71-L73](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/exec/src/cli.rs#L71-L73)).
- **Contradicted:** rules can't be passed per run. Options that don't touch `$CODEX_HOME/rules/`:
  - a temporary `CODEX_HOME` per run (it would also need that account's `auth.json` or keyring entry; see below)
  - `<repo>/.codex/rules/` in a trusted project, which applies to every run in that repo

### Credential precedence

Source, `load_auth` in
[`CX/login/src/auth/manager.rs` L1606-L1720](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/login/src/auth/manager.rs#L1606-L1720):

1. `CODEX_API_KEY` ("API key via env var takes precedence over any other auth method", L1620), only when the
   caller enables it. `codex exec` does (`enable_codex_api_key_env: true`,
   [`CX/exec/src/lib.rs` L823](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/exec/src/lib.rs#L823));
   the TUI does not ([`CX/tui/src/lib.rs` L684](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/tui/src/lib.rs#L684)).
   Docs: "You can use `CODEX_API_KEY` with `codex exec`, `codex review`, the TypeScript SDK, and
   `codex exec-server --remote`" ([non-interactive](https://developers.openai.com/codex/noninteractive#use-api-key-auth)).
2. In-memory (ephemeral) external ChatGPT tokens (L1629).
3. `CODEX_ACCESS_TOKEN` (enterprise access token or agent identity JWT, L1663).
4. The stored login in `CODEX_HOME`: `auth.json` or the OS keyring, per `cli_auth_credentials_store`
   (L1702; [auth docs](https://developers.openai.com/codex/auth)). Either a ChatGPT login or an API key saved with
   `codex login --with-api-key`.

Workload identity env vars (`OPENAI_FEDERATION_RULE_ID`, `OPENAI_IDENTITY_TOKEN_FILE`, ...) install external auth
after that load and commit it as the active auth
([`CX/login/src/auth/manager.rs` L3407-L3423, L3239-L3252](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/login/src/auth/manager.rs#L3407-L3423);
the variables are read in [`CX/login/src/auth/workload_identity.rs` L292-L297](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/login/src/auth/workload_identity.rs#L292-L297)).
From reading the code, it wins over the stored login. **Unconfirmed** by docs or a run.

`OPENAI_API_KEY` is **not** in that chain. The built-in OpenAI provider has `env_key: None` and
`requires_openai_auth: true`
([`CX/model-provider-info/src/lib.rs` L573-L611](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/model-provider-info/src/lib.rs#L573-L611)).
`OPENAI_API_KEY` is read only to:

- prefill the TUI's API-key login field ([`CX/tui/src/onboarding/auth.rs` L1015](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/tui/src/onboarding/auth.rs#L1015))
- act as a temporary fallback for realtime conversations ([`CX/core/src/realtime_conversation.rs` L2565](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/core/src/realtime_conversation.rs#L2565))

The documented way to log in with it is `printenv OPENAI_API_KEY | codex login --with-api-key`, which stores the key
in `CODEX_HOME` ([auth](https://developers.openai.com/codex/auth)). **Contradicted:** the sketch's "`OPENAI_API_KEY`,
or ChatGPT login" is wrong. The variable that overrides the account login is `CODEX_API_KEY`, and only in
`exec`/`review`.

Keyring isolation: the keyring account name is a SHA-256 of the canonical `CODEX_HOME` path
([`CX/secrets/src/lib.rs` L185-L196](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/secrets/src/lib.rs#L185-L196)),
so separate `CODEX_HOME`s keep separate keyring logins. A copied temporary `CODEX_HOME` would not see the original's
keyring entry.

## Env vars to clear before `exec`

These are the variables the primary sources show each CLI reading, which could carry another account's
credential, endpoint or settings into the run. Where a list came from a docs table or a source scan, the method is
stated. Neither list is proven complete.

### Claude Code

From the [env-vars table](https://code.claude.com/docs/en/env-vars#variables) and
[authentication](https://code.claude.com/docs/en/authentication):

- Credentials: `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, `CLAUDE_CODE_OAUTH_TOKEN`,
  `CLAUDE_CODE_OAUTH_REFRESH_TOKEN`, `CLAUDE_CODE_OAUTH_SCOPES`
- Anthropic profiles and WIF: `ANTHROPIC_PROFILE`, `ANTHROPIC_FEDERATION_RULE_ID`, `ANTHROPIC_ORGANIZATION_ID`,
  `ANTHROPIC_WORKSPACE_ID`, `ANTHROPIC_IDENTITY_TOKEN`, `ANTHROPIC_IDENTITY_TOKEN_FILE`,
  `ANTHROPIC_SERVICE_ACCOUNT_ID` ([WIF reference](https://platform.claude.com/docs/en/manage-claude/wif-reference)),
  and possibly `ANTHROPIC_CONFIG_DIR` (unconfirmed for Claude Code, see above)
- Provider switches: `CLAUDE_CODE_USE_BEDROCK`, `CLAUDE_CODE_USE_VERTEX`, `CLAUDE_CODE_USE_FOUNDRY`,
  `CLAUDE_CODE_USE_ANTHROPIC_AWS`, `CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD`
- Provider credentials: `AWS_BEARER_TOKEN_BEDROCK`, `ANTHROPIC_AWS_API_KEY`, `ANTHROPIC_AWS_WORKSPACE_ID`,
  `ANTHROPIC_FOUNDRY_API_KEY`, `ANTHROPIC_FOUNDRY_AUTH_TOKEN`, `ANTHROPIC_FOUNDRY_RESOURCE`,
  `ANTHROPIC_VERTEX_PROJECT_ID`, `ANTHROPIC_GOOGLE_CLOUD_PROJECT`, `ANTHROPIC_GOOGLE_CLOUD_WORKSPACE_ID`, and the
  standard AWS, Google and Azure credential chains when a provider switch is on
- Endpoints and headers: `ANTHROPIC_BASE_URL`, `ANTHROPIC_BEDROCK_BASE_URL`, `ANTHROPIC_BEDROCK_MANTLE_BASE_URL`,
  `ANTHROPIC_VERTEX_BASE_URL`, `ANTHROPIC_FOUNDRY_BASE_URL`, `ANTHROPIC_AWS_BASE_URL`,
  `ANTHROPIC_GOOGLE_CLOUD_BASE_URL`, `ANTHROPIC_CUSTOM_HEADERS`, `ANTHROPIC_BETAS`
- Skip-auth switches: `CLAUDE_CODE_SKIP_BEDROCK_AUTH`, `CLAUDE_CODE_SKIP_VERTEX_AUTH`,
  `CLAUDE_CODE_SKIP_FOUNDRY_AUTH`, `CLAUDE_CODE_SKIP_ANTHROPIC_AWS_AUTH`,
  `CLAUDE_CODE_SKIP_ANTHROPIC_GOOGLE_CLOUD_AUTH`
- Account and config selection: `CLAUDE_CONFIG_DIR` (set by `mf ai` itself), `CLAUDE_CODE_PROJECT_DIR_NAME`
- Settings that override the profile's choices: `ANTHROPIC_MODEL`, `ANTHROPIC_DEFAULT_MODEL`,
  `ANTHROPIC_DEFAULT_{OPUS,SONNET,HAIKU,FABLE}_MODEL`, `CLAUDE_CODE_SUBAGENT_MODEL`, `CLAUDE_CODE_EFFORT_LEVEL`,
  `CLAUDE_CODE_SUBAGENT_EFFORT`, `CLAUDE_CODE_SIMPLE`, `MAX_THINKING_TOKENS`
- Set by a parent Claude session: `CLAUDE_EFFORT`, `CLAUDE_CODE_MESSAGING_TOKEN`. A Claude session that launches
  `mf ai` would pass these down.

Settings files can't be cleared from outside: an account's user `settings.json` `env` block, `apiKeyHelper` and
managed settings still apply after the shell env is cleaned
([env-vars, Precedence](https://code.claude.com/docs/en/env-vars#precedence)).

### Codex CLI

From the source at `rust-v0.172.0` (a scan for `env::var` reads and `*_ENV_VAR` constants), plus the docs:

- Credentials: `CODEX_API_KEY`, `CODEX_ACCESS_TOKEN`, `OPENAI_API_KEY` (only the TUI prefill and realtime fallback
  read it, but clear it anyway), `CODEX_CONNECTORS_TOKEN`
  ([`CX/codex-mcp/src/mcp/mod.rs` L73](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/codex-mcp/src/mcp/mod.rs#L73)).
  [`CX/exec-server/src/client/route_aware_http_client.rs` L43-L59](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/exec-server/src/client/route_aware_http_client.rs#L43-L59)
  lists the variables Codex itself treats as secrets.
- Workload identity: `OPENAI_FEDERATION_RULE_ID`, `OPENAI_IDENTITY_TOKEN_FILE`, `OPENAI_IDENTITY_TOKEN_SOURCE`,
  `OPENAI_WORKLOAD_IDENTITY_CONTEXT`, `OPENAI_SPIFFE_AUDIENCE`, `OPENAI_SPIFFE_ID`, `SPIFFE_ENDPOINT_SOCKET`
- Request headers on the built-in OpenAI provider: `OPENAI_ORGANIZATION`, `OPENAI_PROJECT`, sent as headers when set
  ([`CX/model-provider-info/src/lib.rs` L591-L602](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/model-provider-info/src/lib.rs#L591-L602)).
  A work org ID could reach a personal account's requests this way.
- Endpoint overrides: `CODEX_APP_SERVER_CHATGPT_BASE_URL`, `CODEX_REFRESH_TOKEN_URL_OVERRIDE`,
  `CODEX_REVOKE_TOKEN_URL_OVERRIDE`, `CODEX_APP_SERVER_LOGIN_CLIENT_ID`, `CODEX_AUTHAPI_BASE_URL`,
  `CODEX_AGENT_IDENTITY_AUTHAPI_BASE_URL`, `CODEX_AGENT_IDENTITY_JWKS_BASE_URL` (debug and internal, found in
  `CX/login/src/auth/`)
- State location: `CODEX_HOME` (set by `mf ai`), `CODEX_SQLITE_HOME` (moves the state DB;
  [`CX/core/src/config/mod.rs` L295-L300](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/core/src/config/mod.rs#L295-L300))
- Provider-specific keys named by `env_key` in the account's `config.toml`, and the AWS, Azure and Google
  credentials used by Bedrock, Azure or Vertex providers
  ([config-advanced, custom providers](https://developers.openai.com/codex/config-advanced#custom-model-providers)).
  These depend on config, so `mf ai` can't know them without reading it.
- Set by a parent Codex session: `CODEX_SANDBOX`, `CODEX_SANDBOX_NETWORK_DISABLED`, `CODEX_PERMISSION_PROFILE`,
  `CODEX_THREAD_ID`, `CODEX_SESSION_ID`
  ([`CX/core/src/spawn.rs` L21](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/core/src/spawn.rs#L21),
  [`CX/core/src/exec_env.rs` L20](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/core/src/exec_env.rs#L20)).
  **Unconfirmed** whether a child `codex` changes behavior because of them, apart from `CODEX_SANDBOX=seatbelt`,
  which the default client reads ([`CX/login/src/auth/default_client.rs` L509](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/login/src/auth/default_client.rs#L509)).

## Unconfirmed

- Whether Claude Code honors `ANTHROPIC_CONFIG_DIR` for Anthropic profiles. Only the SDK reference documents it.
- The exact precedence of Codex workload identity over `CODEX_API_KEY` and the stored login. Read from code only; not
  documented.
- Whether the parent-session `CODEX_*` variables change a nested `codex` run.
- Whether either env list is complete. The Claude list comes from the docs table (the CLI is closed source); the Codex
  list comes from a grep of literal env reads and `*_ENV_VAR` constants, which misses names built at runtime.
