# Configuration

Global user settings live at
`$XDG_CONFIG_HOME/zsh-git-good/config.toml` (defaulting to
`~/.config/zsh-git-good/config.toml`). `ZSH_GIT_GOOD_CONFIG` is a test and
troubleshooting override. Unknown keys and malformed values fail loading;
configuration is parsed as data and never executed.

```toml
[daemon]
idle_timeout = "15m"              # positive duration
max_active_repositories = 32       # 1 through 256
max_generation_concurrency = 2     # 1 through 16

[cache]
max_records = 512                  # 1 through 4096
max_bytes = 33554432               # 65536 through 1073741824
max_age = "168h"                  # positive duration, at most 8760h

[provider]
name = "auto"                     # auto, ollama, openai, anthropic, openai-compatible, codex, claude-code, opencode
# model = "qwen2.5-coder:0.5b"    # Codex and Claude Code use their CLI default when omitted
timeout = "8s"                    # 1s through 1m
fallback = "deterministic"        # deterministic or none, for every model provider
reasoning_effort = "lowest"       # lowest, none, minimal, low; model-specific support
# base_url = "https://host.example/v1" # required only for openai-compatible
# api_key_env = "OPENAI_API_KEY"       # environment variable name, never the key
# executable = "/absolute/path/to/codex" # optional native harness executable
# opencode_native_auth = true          # use OpenCode 2's existing DB; retains archived sessions

[ollama]
context_tokens = 4096            # 1024 through 32768
output_tokens = 256              # 64 through 2048
threads = 0                      # 0 uses Ollama's default, 1 through 64 sets a CPU thread count
cold_timeout = "30s"             # 1s through 2m; caller deadlines still apply
keep_alive = "5m"                # 0s through 30m

[grounding]
ambiguity = "conservative"        # conservative, quiet, visible, or hintable

[activity]
retention = "30m"                 # 1m through 24h; does not grant collection
max_events = 256                   # 1 through 4096 per repository/worktree

[commit]
convention = "conventional"       # conventional, type-only, or plain
capitalization = "lower"          # lower or sentence
match_repository = false          # infer format and capitalization from recent subjects

[zsh]
cycle_keybinding = "auto"
cycle_keymaps = ["emacs", "viins"]
rattle = "braille"                # braille, rolling-line, dots, balloon, or none

[diagnostics]
verbose = false
```

Changing valid global provider/context-relevant settings changes the exact
candidate identity; a candidate prepared under the old settings cannot serve
the new state. `zsh-git-good doctor --json` reports runtime and dependency
diagnostics without printing staged source content. `zsh-git-good config
cycle-keybinding` prints the configured cycle binding.

Choose a commit format and capitalization during installation or with
`zsh-git-good setup --wizard`. Set both preferences to use plain sentence-case
subjects in repositories that use your global defaults.

```zsh
zsh-git-good setup customize --set commit.convention=plain --set commit.capitalization=sentence
```

Choose `match` in the first-install or customization wizard to follow recent
commit subjects on each repository's current branch. The configured style
provides defaults when there are fewer than three usable subjects. Explicit
repository message policies take precedence over inferred preferences.

## Repository provider and spending

Inside a worktree, set the provider mode for its repository. Linked worktrees
share the same choice. `inherit` uses the global provider. `local` uses Ollama
discovery or a configured Ollama model. `offline` uses the deterministic draft
generator. Remote providers still require explicit context grants.

```zsh
zsh-git-good control provider offline
zsh-git-good control provider local --cwd /path/to/another/repo
zsh-git-good control provider inherit
```

The usage report includes model attempts by month, repository, provider, and
model. Add `--repo` for the current repository, `--month all` for retained
months, or `--json` for scripting. The private ledger stores aggregate counts
and repository labels for the most recent 12 UTC months. It includes optional
test drafts and excludes cached suggestions and deterministic drafts.

```zsh
zsh-git-good usage
zsh-git-good usage --repo --json
```

Estimates use the rates you supply in USD per million tokens. Set the fresh
input and output rates and, when applicable, the cached input and cache write
rates. Current rates apply to retained token totals. Calls without token counts
or applicable rates appear as unpriced. Local Ollama has zero remote model cost.
Provider invoices, CLI subscription fees, and calls made outside this plugin
are outside the ledger.

```text
zsh-git-good usage rate <provider> <model> --input <rate> --output <rate>
                       [--cached-input <rate>] [--cache-write <rate>]
```

## Repository message policy

A repository may contain `.zsh-git-good.toml` with only the declarative
`[commit]` keys documented in [POLICY.md](POLICY.md): convention, type/scope
allowlists, path-to-scope mappings, line length, capitalization, and body
preference. It is part of the exact fingerprint and is strict—unknown or
malformed entries produce an unsupported state instead of partial application.

Repository policy cannot select a provider or endpoint, read credentials, grant
cloud classes, enable activity or output capture, weaken redaction, run a
command, or alter shell parsing. The fixed precedence is:

```text
built-in message and shell-safety floor
  -> user-global provider and privacy grants
  -> repository message convention and scopes
  -> safe invocation quoting and typed-prefix constraints
```

Cloud grants use the separate user-only commands in [CLOUD.md](CLOUD.md), and
activity uses the separate user-only commands in [ACTIVITY.md](ACTIVITY.md).
Neither is a TOML setting. The default `auto` provider discovers installed local Ollama models only.
Deterministic fallback remains available when models, credentials, or grants are
absent. A remote provider is selected explicitly and cannot be an automatic
fallback. `deterministic` and `deterministic-baseline` remain offline controls.
See [PROVIDERS.md](PROVIDERS.md) for provider examples and effort compatibility.

The administrative evaluator never changes this user configuration. Its local
model mode uses a private temporary daemon configuration with fallback disabled
so a deterministic result cannot be reported as model output. See the frozen
protocol and approval boundary in [EXECPLAN-LIVE-MODEL.md](EXECPLAN-LIVE-MODEL.md).

Cycling defaults to `auto`, which checks for a free shortcut in both `emacs` and `viins`. It tries Ctrl-X Ctrl-G first. Set
`[zsh] cycle_keymaps = ["viins"]` (or include `vicmd`) to choose keymaps;
`ZSH_GIT_GOOD_CYCLE_KEYMAPS=(viins)` before sourcing overrides the setting.
Unloading restores each original binding. Re-sourcing is idempotent.

Choose a loading rattle during installation or with `setup --wizard`.
To change it directly, run `zsh-git-good config set zsh.rattle rolling-line`
and start a new Zsh session. Use `none` for quiet loading.

Run `zsh_git_good_bindings` in your current Zsh session to see the effective
accept and cycle shortcuts. The plugin reports conflicts it finds at the first
prompt. Run the command again after changing bindings. Accept keys use Zsh
notation, so `^@` is the usual Ctrl+Space sequence.

Use `status --cwd /path/to/worktree --json` for a repository-specific quiet-state
explanation alongside global daemon counts. `--buffer 'git commit -m prefix'`
also diagnoses unsupported commands and prefixes without prepared matches.
`explain` returns an actionable diagnostic when no candidate is available.
These explicit commands never start generation; the typing strategy stays quiet.
