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
provider's fallback records. With fallback enabled, a loopback model that takes
more than 200 ms to respond can have a deterministic candidate published while
it runs. Grounded model output can become the next lookup result. A local
suggestion already on screen stays eligible for acceptance while its staged
fingerprint still matches. Typing reads the prepared record.

`deterministic` and `deterministic-baseline` remain selectable offline controls
for evaluation and existing configurations; normal model-first use selects
`auto` or a model provider.

### Staged validation changes

The staged-facts generator can describe a changed rejection guard in Go,
Python, JavaScript, or TypeScript. A test must call the same function with a
literal input that triggers the changed condition and assert the corresponding
rejection. Supported assertions include Go `errors.Is`, Python
`unittest.assertRaisesRegex` and `pytest.raises`, and Node `assert.throws`.
The matcher reads small complete blobs from the staged tree for files whose
changes appear in the bounded patch. This analysis stays local.

A unique source-and-test pair can lead the candidate list when the source
file is the main implementation change. The subject describes the input and
rejection without quoting error messages. Ambiguous pairs, incomplete staged
evidence, or assertions covering an already rejected input use the ordinary
staged-facts ranking. The tool treats the assertion as source evidence and
leaves test execution to the developer.

For JavaScript and ES modules, the generator also recognizes a tightened
integer array-length cap when the comparison otherwise stays the same. A
staged Node test must call the same function with an array-valued field whose
length exceeds the new cap and fits within the old one. Supported inputs include
distinct literal strings and arrays with a fixed length and indexed string
values. Direct object arguments
and tagged dispatch with a simple table of test cases are supported. Unclear
comparisons and witnesses leave the ordinary suggestions in place.

| Provider | Transport and authentication | Lowest-effort behavior |
| --- | --- | --- |
| `auto`, `ollama` | Existing loopback Ollama; no key or model download | `think: false`; `gpt-oss` uses `think: "low"` |
| `openai` | Fixed Responses API; `OPENAI_API_KEY` | Model-specific `none`, `minimal`, or `low` |
| `anthropic` | Fixed Messages API; `ANTHROPIC_API_KEY` | Explicitly disabled thinking |
| `openai-compatible` | Explicit HTTPS Chat Completions base URL; named key environment variable | Model-specific `reasoning_effort` for recognized model IDs |
| `codex` | Installed Codex CLI and native saved login or `CODEX_API_KEY`/`OPENAI_API_KEY` | Model-specific CLI reasoning effort |
| `claude-code` | Installed Claude Code and native authentication | `--effort low` |
| `opencode` | Installed OpenCode 2 CLI with environment credentials or opt-in saved login | Mapped model variant |

All remote APIs and harnesses require their own explicit context grant. Existing
OpenAI consent cannot authorize Anthropic, compatible APIs, or another CLI.
Keys are read from the environment after authorization, never stored in TOML.
`provider.api_key_env` changes the variable name for API providers only.
When exporting a new key, restart an existing daemon so it inherits the new
process environment.

## Use an installed CLI

```zsh
zsh-git-good setup runtime codex
zsh-git-good cloud preview --provider codex --cwd . --json
zsh-git-good cloud grant codex --classes staged_diff,repository_context --confirm
```

`setup runtime` saves the installed executable path. Use `--executable /absolute/path/to/cli`
to specify it yourself. Codex and Claude Code use their CLI default model
unless you pass `--model`. Use `claude-code` in place of `codex` in all three
commands to select Claude Code.

For OpenCode 2, list available model IDs with `opencode models`, then select
one with `zsh-git-good setup runtime opencode --model provider/model`. Use
`opencode` for the grant and preview commands. The default in-memory session
supports environment keys for OpenCode, OpenAI, and Anthropic. Add
`--native-auth` to the setup command to reuse accounts saved with
`opencode auth login`. OpenCode stores the resulting archived prompts and
responses in its normal SQLite database. Inspect them with
`opencode session list`. [OpenCode credential storage](https://opencode.ai/docs/cli/providers/#storage)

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
name = "codex" # or claude-code or opencode
# model = "provider/model" # select an available model ID for OpenCode
# executable = "/absolute/path/to/native-cli"
# opencode_native_auth = true # opt in to the OpenCode database and archived sessions
timeout = "30s"
fallback = "deterministic"
reasoning_effort = "lowest"
```

Then review and grant only the intended context classes:

```zsh
zsh-git-good cloud preview --provider codex --cwd . --json
zsh-git-good cloud grant codex --classes staged_diff,repository_context --confirm
zsh-git-good cloud revoke codex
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
low effort, and no session persistence. OpenCode 2 uses a standalone process
and a temporary config that limits inference to the selected provider and
denies tools and new integration connections. Its default
in-memory database can be replaced by the native database with
`provider.opencode_native_auth`. The adapter leaves OAuth handling to the CLIs.
Those stores, managed settings,
CLI telemetry/data handling and transport retries remain CLI trust boundaries.

Use current CLIs supporting the flags above; old versions may reject them and
fall back. `provider.executable` can point directly at a native binary when a
PATH launcher would install or update tools. Doctor checks executable presence
without launching it or testing a live login. CLI flags and the OpenCode 2
configuration were checked against current official documentation and installed
help. References:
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
Automated regression tests use fixtures for requests and credentials.
Provider/model quality, native credential refresh, managed configurations and
provider-side retention require separate verification.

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

Ollama requests one short subject with a commit type and a numbered staged
change. The daemon maps the number back to the corresponding evidence and
applies the ordinary shell validation, repository preferences, and grounding
checks. The prompt uses up to 920 bytes of staged evidence. It keeps complete
hunks and prioritizes an implementation change with a related test when both
fit. If a newly called declaration in the same file cannot fit in full, the
changed lines and a short excerpt from the declaration can share one row.
A verified literal default includes its before and after values. An explicit
value claim for that default on the same evidence row is withheld when those
values contradict it.
The general context inventory can include additional sources that the compact
local request leaves out.

The optional `[ollama]` section accepts `context_tokens` (1024–32768, default
4096), `output_tokens` (64–2048, default 256), `threads` (1–64, with 0 leaving
the choice to Ollama), `keep_alive` (0s–30m, default 5m), and `cold_timeout`
(1s–2m, default 30s). `[provider] timeout` remains the
warm deadline. An expired keep-alive uses the cold deadline; caller cancellation
and evaluation deadlines still take precedence. No model is loaded at setup.

Successful provider metadata includes API load/prompt/generation durations,
token counts, evidence bytes, and a bounded stop reason. Daemon `status --json`
counts timeouts, invalid responses, transport errors, and candidates withheld
by grounding separately, including local attempts that recovered through
fallback. Truncated structured output is rejected
explicitly; errors omit model text and staged content. These timings diagnose
runtime behavior; qualification still requires real hardware and human review.

The deterministic fallback provider prefers factual staged dependency
version changes, verified guards and limits, and literal behavior facts.
It can identify a single changed default in Go, Python, JavaScript or
TypeScript, or a newly handled Go error that returns nil on a specific
`errors.Is` branch. It checks both Git snapshots before preferring those
facts and keeps declaration and file summaries when evidence is ambiguous.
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
