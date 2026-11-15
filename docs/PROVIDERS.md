# Providers

## Model-first generation

The default `auto` provider discovers only the existing loopback Ollama runtime.
It selects the smallest installed model by byte size, breaking ties by name,
and skips models advertising capabilities without text completion. Discovery
has a 250 ms deadline; an unavailable or incompatible runtime uses fallback.
`provider.model` can pin an installed local model instead. Selection happens at
background generation time; it is not a quality qualification. There is no model
pull, installation, credential discovery, or automatic cloud selection.

Every selected model provider can fall back to the local staged-facts generator.
`fallback = "deterministic"` is the default; `"none"` leaves failures quiet.
Missing runtime, credentials or grants, malformed output, and conservative
withholding can produce independent local fallback. Cancellation/supersession
still discards obsolete work. Successful model output is validated, grounded,
and ranked before publication. Fallback metadata records `fallback_from`; it
has no cloud provenance and expires after at most 30 seconds so the next
observation can retry the model. A cloud grant change also removes that
provider's fallback records. Typing never generates or retries inference.

`deterministic` and `deterministic-baseline` remain selectable offline controls
for evaluation and existing configurations; normal model-first use selects
`auto` or a model provider.

| Provider | Transport and authentication | Lowest-effort behavior |
| --- | --- | --- |
| `auto`, `ollama` | Existing loopback Ollama; no key or model download | `think: false`; `gpt-oss` uses `think: "low"` |
| `openai` | Fixed Responses API; `OPENAI_API_KEY` | Model-specific `none`, `minimal`, or `low` |
| `anthropic` | Fixed Messages API; `ANTHROPIC_API_KEY` | Explicitly disabled thinking |
| `openai-compatible` | Explicit HTTPS Chat Completions base URL; named key environment variable | Model-specific `reasoning_effort` for recognized model IDs |
| `codex` | Installed Codex CLI and native saved login or `CODEX_API_KEY`/`OPENAI_API_KEY` | Model-specific CLI reasoning effort |
| `claude-code` | Installed Claude Code and native authentication | `--effort low` |
| `opencode` | Installed OpenCode 2 CLI and native authentication | Mapped model variant; no invented variant for Big Pickle |

All remote APIs and harnesses require their own explicit context grant. Existing
OpenAI consent cannot authorize Anthropic, compatible APIs, or another CLI.
Keys are read from the environment after authorization, never stored in TOML.
`provider.api_key_env` changes the variable name for API providers only.
When exporting a new key, restart an existing daemon so it inherits the new
process environment. The CLIs manage their native credential stores and refresh.

## Configuration examples

Local model selection:

```toml
[provider]
name = "auto" # or ollama with an explicit model
# model = "your-installed-model"
timeout = "8s"
fallback = "deterministic"
reasoning_effort = "lowest"
```

OpenAI or Anthropic:

```toml
[provider]
name = "openai" # or anthropic
model = "your-provider-model"
timeout = "8s"
fallback = "deterministic"
reasoning_effort = "lowest"
```

A compatible API (for example a separately selected gateway):

```toml
[provider]
name = "openai-compatible"
base_url = "https://your-provider.example/v1"
model = "your-model-id"
api_key_env = "YOUR_PROVIDER_API_KEY"
timeout = "8s"
fallback = "deterministic"
```

The endpoint must support strict JSON-schema Chat Completions responses.
HTTP is allowed only for loopback endpoints. URL userinfo, query strings and
fragments are rejected; redirects are not followed. The compatible-provider
grant covers the explicitly configured endpoint: review it again when changing
the URL. No endpoint is inferred from a model identifier.

An installed harness:

```toml
[provider]
name = "opencode" # or codex or claude-code
model = "opencode/big-pickle" # choose that CLI's model ID
# executable = "/absolute/path/to/native-cli"
timeout = "30s"
fallback = "deterministic"
reasoning_effort = "lowest"
```

Then review and grant only the intended context classes:

```zsh
zsh-git-good cloud preview --provider opencode --cwd . --json
zsh-git-good cloud grant opencode --classes staged_diff,repository_context --confirm
zsh-git-good cloud revoke opencode
```

Use `openai`, `anthropic`, `openai-compatible`, `codex`, or `claude-code`
instead for that provider's independent grant. A harness is conservatively
classified as remote even if its own selected model happens to be local.
The adapter does not use hosted Codex/Claude task dispatch APIs.

## Reasoning compatibility

`provider.reasoning_effort` defaults to `lowest`. The current mapping uses
`minimal` for GPT-5, `none` for GPT-5.1/5.2/5.4/5.5, and `low` for Codex,
o-series reasoning models, and GPT-6. Legacy unrecognized API model IDs receive
no unsupported effort field. Explicit `none`, `minimal`, or `low` can override
the OpenAI/Codex/compatible mapping when the selected model supports it;
unsupported settings fail generation and use the configured fallback. A model
name alone is not a universal capability-discovery API. Claude Code uses its
lowest CLI level, and Anthropic/Ollama use their disabled-thinking modes.

OpenCode chooses the mapped variant for recognized OpenAI/Claude model IDs.
`opencode/big-pickle` has no advertised effort selector, so it uses the model's
native behavior and reports that limitation in provider metadata. OpenCode's
current documentation requires its own client for free-tier chat models.
During Big Pickle's free period, collected data may be used to improve the
model. Review the [OpenCode model/privacy policy](https://opencode.ai/docs/console/models/)
before granting private staged content. Do not treat the free tier as a generic
third-party API endpoint.

## Harness execution and compatibility

Harness prompts use standard input, literal argument arrays and an owner-only
temporary working directory, with bounded stdout and discarded stderr. No
repository directory, hooks or user command arguments are passed as workspaces.
A deadline, superseded staged state or withdrawn grant terminates the process
group. Output still passes strict candidate parsing, grounding and policy.

Codex uses `exec`, an ephemeral session, ignored user configuration/rules,
disabled command/app/plugin features, and a read-only sandbox. Claude Code uses
print mode, safe/restricted settings, disabled tools/MCP/skills, a two-turn cap for the internal structured-output return,
low effort, and no session persistence. OpenCode 2 uses a standalone process,
an in-memory database, a temporary config with denied tools/integrations, and
no session sharing. Credentials remain in the CLI's original native store;
the adapter does not copy or parse OAuth tokens. Those stores, managed settings,
CLI telemetry/data handling and transport retries remain CLI trust boundaries.

Use current CLIs supporting the flags above; old versions may reject them and
fall back. `provider.executable` can point directly at a native binary when a
PATH launcher would install or update tools. Doctor checks executable presence
without launching it or testing a live login. CLI flags and the OpenCode 2
configuration were checked against current official documentation and installed
help, but authenticated generation has not been exercised. References:
[Codex non-interactive mode](https://learn.chatgpt.com/docs/non-interactive-mode),
[Claude Code CLI](https://code.claude.com/docs/en/cli-reference),
[OpenCode CLI](https://opencode.ai/docs/cli/),
[OpenCode permissions](https://opencode.ai/docs/permissions/).

## Validation boundary

Mock HTTP/process tests cover authorization before transfer/launch, missing
credentials, selected context, request/JSON contracts, reasoning settings,
output bounds, truncation/unsafe output, redirect rejection, cancellation,
native-auth paths, temporary cleanup and grant revocation. Daemon tests cover
model-first publication, withheld/failed-model fallback with local provenance,
and fallback invalidation on grant changes. The normal regression suite pins
its fixtures to the deterministic control so it cannot discover real models.
No live cloud request or authenticated CLI inference was used; account access,
provider/model quality, native credential refresh, managed configurations and
CLI-specific retention remain unverified.

Historical 2026-09-06 Ollama development runs rejected Qwen2.5-Coder 0.5B,
Qwen2.5-Coder 1.5B and Qwen2.5 0.5B under their frozen CPU/deadline conditions.
Those results do not qualify the new automatic selection or a different host.
See [EXECPLAN-LIVE-MODEL.md](EXECPLAN-LIVE-MODEL.md) and
[EVALUATION.md](EVALUATION.md) before making model-quality claims.

## Managed runtime status

`zsh-git-good model status` reports only the private managed-data directory and
installed versions. `model install --confirm` requires an explicit confirmation
even when an authenticated manifest becomes available. The installer design
uses HTTPS-only artifacts, pinned SHA-256 checksums, bounded resume files,
private XDG data storage, an atomic staging-to-install rename, current-version
rollback, and confirmation-gated uninstall. It never touches Ollama models.

The current project deliberately bundles no runtime/model manifest: a pinned
manifest must authenticate both a specific `llama.cpp` runtime artifact and a
model license/digest, and this project has neither a release-signing authority
nor an authenticated model-distribution authority. The `llama.cpp` codebase is
MIT-licensed, but its own release guidance describes evolving release channels
and development artifacts rather than a stable third-party distribution contract.
See [its license](https://github.com/ggml-org/llama.cpp/blob/master/LICENSE) and
[release process](https://github.com/ggml-org/llama.cpp/blob/master/docs/release.md).
Consequently `model install --confirm` reports that blocker without downloading.
Mock fixtures verify the acquisition mechanics; they are not a claim that a
production runtime/model distribution is available.

## Local generation budgets

The optional `[ollama]` section accepts `context_tokens` (1024–32768, default
4096), `output_tokens` (64–2048, default 256), `keep_alive` (0s–30m, default
5m), and `cold_timeout` (1s–2m, default 30s). `[provider] timeout` remains the
warm deadline. An expired keep-alive uses the cold deadline; caller cancellation
and evaluation deadlines still take precedence. No model is loaded at setup.

Successful provider metadata includes API load/prompt/generation durations,
token counts, and a bounded stop reason. Truncated structured output is rejected
explicitly; errors omit model text and staged content. These timings diagnose
runtime behavior; qualification still requires real hardware and human review.

The deterministic fallback provider prefers factual staged dependency
version changes, newly added declarations, and named file/status summaries.
It reads only the compiler's bounded redacted patch and path evidence; a
truncated patch contributes no semantic facts. Alternatives remain subject to
normal grounding and policy. `deterministic-baseline` selects the unchanged
metadata-template generator globally or with `evaluate --provider
 deterministic-baseline` for comparisons. Existing frozen reports retain their
original meaning and are not replaced by results for the new provider.

## Reproducible local model qualification

With an already-running local Ollama and an already-installed explicit model,
run `python3 scripts/qualify-model.py --model <tag> --output-dir <new-private-dir>`.
The runner never installs/pulls a model or uses cloud inference. It isolates
configuration, disables fallback, uses one generation at a time, and records
budgets and private reports. Development failure stops immediately; only a
passing development gate permits three held-out runs. Model digest, corpus and
prompt identity must stay fixed. `--context-tokens`, `--output-tokens`,
`--warm-timeout`, `--cold-timeout` and `--keep-alive` support measured experiments.

Automatic gates check prepared output, policy/grounding checks, errors,
timeouts and warm pipeline p95. A passing result explicitly requires human
review; it does not recommend the model or establish semantic usefulness.
Runtime failures are recorded as terminal failures, not as pending work.
Evaluation honors global Ollama settings while the per-generation evaluation
deadline still caps them.
