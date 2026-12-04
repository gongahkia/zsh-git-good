# Explicit cloud provider grants

Remote inference is opt-in and cannot be selected as an automatic fallback.
OpenAI, Anthropic, compatible APIs, Codex, Claude Code and OpenCode each need
explicit selection and their own user-private context grant. The default `auto`
provider considers only installed loopback Ollama models, then deterministic
fallback. An absent remote grant makes no remote request; the configured local
fallback can still prepare a candidate.

## Configuration and credentials

```toml
[provider]
name = "openai" # anthropic, openai-compatible, codex, claude-code, opencode
model = "your-provider-model"
timeout = "8s"
fallback = "deterministic" # none disables fallback
reasoning_effort = "lowest"
```

OpenAI reads `OPENAI_API_KEY` and Anthropic reads `ANTHROPIC_API_KEY` at request
time, after authorization. Compatible APIs require `provider.base_url`; all API
providers can use `provider.api_key_env` to name a different environment variable.
Configuration stores names, never credentials. Restart a running daemon after
exporting a new key so its environment receives the change.

Harnesses reuse their native CLI authentication and require an installed CLI.
They run restricted temporary sessions and receive only selected, redacted
context on stdin. CLI-owned authentication stores, refresh behavior, managed
settings, network retries and provider-side handling remain separate trust
boundaries. No OAuth token is extracted or copied by this product. See
[PROVIDERS.md](PROVIDERS.md) for configuration and CLI compatibility.

OpenAI's Responses request sets `store: false` and `stream: false`; this does
not describe every provider's data retention. Anthropic uses Messages structured
output with disabled thinking, and compatible APIs use strict-schema Chat
Completions. None of these settings establishes live model quality or account
access. Big Pickle is used through OpenCode, whose documented free-period policy
allows using submitted data to improve the model. Review its
[policy](https://opencode.ai/docs/console/models/#privacy) before granting context.

## Grant and preview

Grants are provider-specific records at
`$XDG_DATA_HOME/zsh-git-good/cloud-grants.json` (or the private data-path
override). The owner-only file records approved context classes and the hashed
repository identity for scoped grants. Repository configuration has no grammar
for these permissions.

Grant the complete desired set at once. `--confirm` and replacement semantics
mean adding a new class requires a fresh explicit consent command; one
provider's grant cannot authorize another.

```zsh
zsh-git-good cloud status --json
zsh-git-good cloud preview --provider openai --cwd . --json
zsh-git-good cloud grant openai --classes staged_diff,repository_context --confirm
zsh-git-good cloud revoke openai
```

Use `--repo` from the repository you want to authorize. A scoped grant takes
precedence over any existing global grant. A scoped revoke blocks that provider
for this repository, even when a global grant exists. Revoking without
`--repo` removes the provider's global and repository approvals.

```zsh
zsh-git-good cloud grant codex --repo --classes staged_diff --confirm
zsh-git-good cloud revoke codex --repo
```

`preview` shows source categories, byte counts, truncation, and redaction
counts, never source content. With no grant it reports that nothing would be
sent. `grant` and `revoke` notify a running daemon to remove that
provider's cloud-derived and fallback cache records; every later lookup also reloads the
private grant, so a missed notification fails closed.

| Context class | Eligible bounded compiler sources |
| --- | --- |
| `staged_diff` | staged paths and relevance-selected staged patch |
| `repository_context` | nearby declarations, root manifests, staged convention |
| `history` | recent subjects and selected-path history |
| `branch_identifiers` | symbolic branch and bounded issue identifier |
| `activity` | consented event-kind/count signals only |
| `output_excerpts` | no source currently exists; transparent output capture is unsupported |

The compiler performs staged-only selection, generated/vendor/lockfile
exclusion, per-source and aggregate byte bounds, secret-pattern redaction, and
untrusted-data framing before cloud selection. A class grants only the mapped
selected sources, not an unbounded repository read. Existing generic context
inspection remains content-free; cloud preview shows the smaller effective
selection.

## Request lifecycle and cache identity

Normal suggestions use daemon background jobs. The optional
`setup test-provider --generate` uses the effective grant to generate against
one disposable synthetic staged change. Before a direct API request,
the adapter requires a current grant and exact staged-state proof. OpenAI permits at most one retry for transport failures or 408, 409, 429, and
5xx responses, with another staged-state check. Anthropic and compatible APIs
make one bounded attempt. Harness adapters check permission/current state before
launch, every 100 ms while running, and before accepting output; the CLI owns
its internal HTTP retries. A withdrawn proof terminates its process group.
Cancellation or a superseded/revoked state stops the request/retry path. An
outage changes neither Git nor Zsh behavior: failed or denied model generation may publish an independently generated local
deterministic fallback when configured; it has no cloud provenance.

The existing staged-cache identity includes provider/model configuration and
prompt/compiler version; cloud provenance additionally hashes the provider,
selected ordered context classes, staged context identity, and redacted selected
prompt. Records retain no selected text or credential. A record can render only
while its current provider grant exactly matches that stored class set; granting
additional context, replacing a grant, or revoking it invalidates the old
record.

## Validation boundary

Mock tests cover the Responses request shape, Bearer header handling without
serializing the key, `store: false`, strict structured output, denial before
any request, missing credentials, cancellation, one-retry bound,
supersession-before-retry, selected-source redaction, per-provider private
grants, CLI preview, and immediate cached-result rejection after revocation.
They do not validate a live account, billing, provider availability, or model
quality. No live credential was used and no repository content was transmitted to an
external inference service. Harness contracts use local fake executables; live
login/refresh, provider compatibility, and account access remain unverified.
