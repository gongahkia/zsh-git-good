package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/gongahkia/zsh-git-good/internal/config"
)

type Harness struct{ settings config.Settings }

func NewHarness(settings config.Settings) (*Harness, error) {
	switch settings.Provider {
	case "codex", "claude-code", "opencode":
		return &Harness{settings: settings}, nil
	}
	return nil, fmt.Errorf("unsupported harness")
}

func (backend *Harness) Metadata() Metadata {
	effort := "low"
	if backend.settings.Provider == "opencode" && openAIEffort(filepath.Base(backend.settings.ProviderModel), "lowest") == "" && !strings.Contains(backend.settings.ProviderModel, "claude") {
		effort = "model-default-no-advertised-control"
	}
	if backend.settings.Provider == "codex" {
		effort = openAIEffort(backend.settings.ProviderModel, backend.settings.ReasoningEffort)
		if effort == "" {
			effort = "low"
		}
	}
	return Metadata{Name: backend.settings.Provider, Model: backend.settings.ProviderModel, Runtime: "cli-" + backend.settings.Provider, Quantization: "provider_managed", PromptVersion: config.ProviderPromptVersion, Settings: map[string]string{"reasoning_effort": effort, "tools": "disabled", "session": "isolated-temporary"}}
}

func (backend *Harness) Generate(ctx context.Context, request Request) (Response, error) {
	if request.Context == "" || len(request.Context) > MaxPromptBytes {
		return Response{}, fmt.Errorf("invalid selected harness context size")
	}
	if err := authorized(request, ctx); err != nil {
		return Response{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, backend.settings.ProviderTimeout)
	defer cancel()
	root, err := os.MkdirTemp("", "zsh-git-good-harness-")
	if err != nil {
		return Response{}, fmt.Errorf("create private harness session")
	}
	defer os.RemoveAll(root)
	environment, err := backend.environment(root)
	if err != nil {
		return Response{}, err
	}
	name := backend.settings.Provider
	if name == "claude-code" {
		name = "claude"
	}
	if backend.settings.ProviderExecutable != "" {
		name = backend.settings.ProviderExecutable
	}
	executable, err := exec.LookPath(name)
	if err != nil || !filepath.IsAbs(executable) {
		return Response{}, fmt.Errorf("%s executable is unavailable; install the CLI separately or set provider.executable", backend.settings.Provider)
	}
	schema, err := json.Marshal(responseSchema())
	if err != nil {
		return Response{}, err
	}
	args, err := backend.arguments(root, string(schema))
	if err != nil {
		return Response{}, err
	}
	if err := authorized(request, ctx); err != nil {
		return Response{}, err
	}
	command := exec.CommandContext(ctx, executable, args...)
	command.Dir, command.Env = root, environment
	command.Stdin = strings.NewReader(generationInstructions + "\nSchema: " + string(schema) + "\n" + request.Context)
	output := &boundedProcessOutput{limit: 256 * 1024}
	command.Stdout, command.Stderr = output, io.Discard
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error { return syscall.Kill(-command.Process.Pid, syscall.SIGKILL) }
	command.WaitDelay = 200 * time.Millisecond
	if err := command.Start(); err != nil {
		return Response{}, fmt.Errorf("%s could not start", backend.settings.Provider)
	}
	finished := make(chan error, 1)
	go func() { finished <- command.Wait() }()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case err := <-finished:
			if err != nil {
				return Response{}, fmt.Errorf("%s failed, timed out, or exceeded output limits", backend.settings.Provider)
			}
			if err := authorized(request, ctx); err != nil {
				return Response{}, err
			}
			return backend.decode(output.Bytes())
		case <-ticker.C:
			if err := authorized(request, ctx); err != nil {
				cancel()
				<-finished
				return Response{}, err
			}
		}
	}
}

func (backend *Harness) arguments(root, schema string) ([]string, error) {
	model := backend.settings.ProviderModel
	switch backend.settings.Provider {
	case "codex":
		path := filepath.Join(root, "schema.json")
		if err := os.WriteFile(path, []byte(schema), 0o600); err != nil {
			return nil, err
		}
		return []string{"exec", "--model", model, "--ignore-user-config", "--ignore-rules", "--ephemeral", "--skip-git-repo-check", "--sandbox", "read-only", "--disable", "shell_tool", "--disable", "apps", "--disable", "plugins", "--disable", "multi_agent", "--disable", "shell_snapshot", "-c", "project_doc_max_bytes=0", "-c", `web_search="disabled"`, "-c", `model_providers.openai.request_max_retries=0`, "-c", `model_reasoning_effort="` + backend.Metadata().Settings["reasoning_effort"] + `"`, "--output-schema", path, "--color", "never", "-"}, nil
	case "claude-code":
		return []string{"--print", "--model", model, "--effort", "low", "--safe-mode", "--restricted", "--tools", "", "--disallowedTools", "*", "--disable-slash-commands", "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`, "--no-session-persistence", "--max-turns", "1", "--output-format", "json", "--json-schema", schema}, nil
	case "opencode":
		if backend.Metadata().Settings["reasoning_effort"] == "low" {
			model += "#low"
		}
		deny := []map[string]string{{"action": "*", "resource": "*", "effect": "deny"}}
		policies := []map[string]string{}
		for _, action := range []string{"tool.use", "mcp.use", "skill.use", "plugin.use", "integration.connect", "integration.use", "websearch.use"} {
			policies = append(policies, map[string]string{"action": action, "resource": "*", "effect": "deny"})
		}
		content, err := json.Marshal(map[string]any{"update": "disable", "share": "disabled", "snapshots": false, "permissions": deny, "policies": policies, "agents": map[string]any{"zsh-git-good": map[string]any{"mode": "primary", "system": generationInstructions, "steps": 1, "permissions": deny}}})
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(root, "opencode.json"), content, 0o600); err != nil {
			return nil, err
		}
		return []string{"run", "--standalone", "--model", model, "--agent", "zsh-git-good", "--archived", "--format", "json"}, nil
	}
	return nil, fmt.Errorf("unsupported harness")
}

func (backend *Harness) environment(root string) ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("find harness authentication directory")
	}
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		data = filepath.Join(home, ".local", "share")
	}
	codexHome, claudeHome := os.Getenv("CODEX_HOME"), os.Getenv("CLAUDE_CONFIG_DIR")
	if codexHome == "" {
		codexHome = filepath.Join(home, ".codex")
	}
	if claudeHome == "" {
		claudeHome = filepath.Join(home, ".claude")
	}
	authSource, authTarget := filepath.Join(codexHome, "auth.json"), filepath.Join(root, "codex", "auth.json")
	keys := []string{"PATH", "LANG", "LC_ALL", "SSL_CERT_FILE", "SSL_CERT_DIR", "SYSTEMROOT"}
	switch backend.settings.Provider {
	case "codex":
		keys = append(keys, "CODEX_API_KEY", "OPENAI_API_KEY")
	case "claude-code":
		authSource, authTarget = filepath.Join(claudeHome, ".credentials.json"), filepath.Join(root, "claude", ".credentials.json")
		keys = append(keys, "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN")
	case "opencode":
		authSource, authTarget = filepath.Join(data, "opencode", "auth.json"), filepath.Join(root, "data", "opencode", "auth.json")
		keys = append(keys, "OPENCODE_API_KEY", "OPENAI_API_KEY", "ANTHROPIC_API_KEY")
	}
	if err := copyHarnessAuth(authSource, authTarget); err != nil {
		return nil, err
	}
	environment := []string{}
	for _, key := range keys {
		if value, ok := os.LookupEnv(key); ok {
			environment = append(environment, key+"="+value)
		}
	}
	for key, directory := range map[string]string{"HOME": "home", "XDG_CONFIG_HOME": "config", "XDG_DATA_HOME": "data", "XDG_STATE_HOME": "state", "XDG_CACHE_HOME": "cache", "XDG_RUNTIME_DIR": "run", "CODEX_HOME": "codex", "CLAUDE_CONFIG_DIR": "claude", "TMPDIR": "tmp"} {
		path := filepath.Join(root, directory)
		if err := os.MkdirAll(path, 0o700); err != nil {
			return nil, fmt.Errorf("create isolated harness directory")
		}
		environment = append(environment, key+"="+path)
	}
	return append(environment, "MISE_AUTO_INSTALL=false", "MISE_NOT_FOUND_AUTO_INSTALL=false", "DISABLE_TELEMETRY=1", "DISABLE_ERROR_REPORTING=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1"), nil
}

func copyHarnessAuth(source, destination string) error {
	file, err := os.OpenFile(source, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("cannot read private harness authentication")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 || info.Size() > 1<<20 {
		return fmt.Errorf("harness authentication must be a private regular file at most 1 MiB")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(stat.Uid) != os.Getuid() {
		return fmt.Errorf("harness authentication is not owned by this user")
	}
	content, err := io.ReadAll(io.LimitReader(file, (1<<20)+1))
	if err != nil || len(content) > 1<<20 {
		return fmt.Errorf("cannot read bounded harness authentication")
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil {
		return fmt.Errorf("cannot create private authentication directory")
	}
	if err := os.WriteFile(destination, content, 0o600); err != nil {
		return fmt.Errorf("cannot copy private harness authentication")
	}
	return nil
}

func (backend *Harness) decode(output []byte) (Response, error) {
	metadata := backend.Metadata()
	if backend.settings.Provider == "codex" {
		return structuredResponse(string(output), metadata)
	}
	if backend.settings.Provider == "claude-code" {
		var value struct {
			IsError    bool            `json:"is_error"`
			Structured json.RawMessage `json:"structured_output"`
			Result     string          `json:"result"`
		}
		if json.Unmarshal(output, &value) != nil || value.IsError {
			return Response{}, fmt.Errorf("Claude Code returned an invalid result")
		}
		if len(value.Structured) > 0 {
			return structuredResponse(string(value.Structured), metadata)
		}
		return structuredResponse(value.Result, metadata)
	}
	decoder := json.NewDecoder(bytes.NewReader(output))
	text := ""
	for {
		var event struct {
			Type string `json:"type"`
			Part struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"part"`
		}
		if err := decoder.Decode(&event); err == io.EOF {
			break
		} else if err != nil {
			return Response{}, fmt.Errorf("invalid OpenCode event stream")
		}
		if event.Type == "error" || event.Type == "tool_use" || event.Part.Type == "tool" {
			return Response{}, fmt.Errorf("OpenCode failed or attempted tool use")
		}
		if event.Type == "text" {
			text += event.Part.Text
		}
	}
	return structuredResponse(text, metadata)
}

type boundedProcessOutput struct {
	bytes.Buffer
	limit int
}

func (output *boundedProcessOutput) Write(value []byte) (int, error) {
	if len(value) > output.limit-output.Len() {
		return 0, fmt.Errorf("harness output limit exceeded")
	}
	return output.Buffer.Write(value)
}
