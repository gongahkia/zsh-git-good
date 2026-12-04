package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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

var errHarnessOutputLimit = errors.New("harness output limit exceeded")

func NewHarness(settings config.Settings) (*Harness, error) {
	if config.HarnessCommand(settings.Provider) != "" {
		return &Harness{settings: settings}, nil
	}
	return nil, fmt.Errorf("unsupported harness")
}

func HarnessExecutable(settings config.Settings) (string, error) {
	name := settings.ProviderExecutable
	if name == "" {
		name = config.HarnessCommand(settings.Provider)
	}
	executable, err := exec.LookPath(name)
	if err != nil || !filepath.IsAbs(executable) {
		return "", fmt.Errorf("%s executable is unavailable; install the CLI separately or set provider.executable", settings.Provider)
	}
	return executable, nil
}

func (backend *Harness) Metadata() Metadata {
	model := backend.settings.ProviderModel
	if model == "" {
		model = "cli-default"
	}
	effort := "low"
	if backend.settings.Provider == "opencode" {
		effort = openAIEffort(filepath.Base(backend.settings.ProviderModel), backend.settings.ReasoningEffort)
		if effort == "" && strings.Contains(backend.settings.ProviderModel, "claude") {
			effort = "low"
		}
		if effort == "" {
			effort = "model-default-no-advertised-control"
		}
	}
	if backend.settings.Provider == "codex" {
		effort = openAIEffort(backend.settings.ProviderModel, backend.settings.ReasoningEffort)
		if backend.settings.ProviderModel == "" && effort == "" {
			effort = "low"
		}
	}
	tools := "disabled"
	if backend.settings.Provider == "codex" {
		tools = "restricted-read-only"
	}
	session := "isolated-temporary"
	if backend.settings.OpenCodeNativeAuth {
		session = "native-db-archived"
	}
	return Metadata{Name: backend.settings.Provider, Model: model, Runtime: "cli-" + backend.settings.Provider, Quantization: "provider_managed", PromptVersion: config.ProviderPromptVersion, Settings: map[string]string{"reasoning_effort": effort, "tools": tools, "session": session}}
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
	executable, err := HarnessExecutable(backend.settings)
	if err != nil {
		return Response{}, err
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
	runContext, abort := context.WithCancelCause(ctx)
	defer abort(nil)
	command := exec.CommandContext(runContext, executable, args...)
	command.Dir, command.Env = root, environment
	command.Stdin = strings.NewReader(generationInstructions + "\nSchema: " + string(schema) + "\n" + request.Context)
	output := &boundedProcessOutput{limit: 256 * 1024, cancel: abort}
	command.Stdout, command.Stderr = output, io.Discard
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error { return syscall.Kill(-command.Process.Pid, syscall.SIGKILL) }
	command.WaitDelay = 200 * time.Millisecond
	if err := command.Start(); err != nil {
		return Response{}, fmt.Errorf("%s could not start", backend.settings.Provider)
	}
	if request.ReportUsage != nil {
		defer func() {
			tokens := responseTokens(output.buffer.Bytes(), backend.settings.Provider)
			if backend.settings.Provider == "codex" {
				_, tokens, _ = codexEvents(output.buffer.Bytes())
			}
			request.ReportUsage(backend.Metadata(), tokens)
		}()
	}
	finished := make(chan error, 1)
	go func() { finished <- command.Wait() }()
	grantCheck := time.NewTicker(100 * time.Millisecond)
	defer grantCheck.Stop()
	// Proving the exact staged state runs Git plumbing. The daemon also
	// cancels immediately when an observe supersedes this job.
	stateCheck := time.NewTicker(time.Second)
	defer stateCheck.Stop()
	for {
		select {
		case err := <-finished:
			if cause := context.Cause(runContext); cause != nil {
				return Response{}, cause
			}
			if err != nil {
				return Response{}, fmt.Errorf("%s exited unsuccessfully", backend.settings.Provider)
			}
			if err := authorized(request, ctx); err != nil {
				return Response{}, err
			}
			return backend.decode(output.buffer.Bytes())
		case <-grantCheck.C:
			if err := checkAuthorization(request, ctx); err != nil {
				cancel()
				<-finished
				return Response{}, err
			}
		case <-stateCheck.C:
			if err := authorized(request, ctx); err != nil {
				cancel()
				<-finished
				return Response{}, err
			}
		case <-runContext.Done():
			<-finished
			return Response{}, context.Cause(runContext)
		}
	}
}

func (backend *Harness) arguments(root, schema string) ([]string, error) {
	model := backend.settings.ProviderModel
	var modelArgs []string
	if model != "" {
		modelArgs = []string{"--model", model}
	}
	switch backend.settings.Provider {
	case "codex":
		path := filepath.Join(root, "schema.json")
		if err := os.WriteFile(path, []byte(schema), 0o600); err != nil {
			return nil, err
		}
		args := append([]string{"exec"}, modelArgs...)
		args = append(args, "--ignore-user-config", "--ignore-rules", "--ephemeral", "--skip-git-repo-check", "--sandbox", "read-only")
		for _, feature := range []string{"shell_tool", "apps", "plugins", "multi_agent", "shell_snapshot", "view_image", "js_repl", "code_mode", "browser_use", "computer_use", "image_generation", "memories", "hooks", "tool_search", "exec_permission_approvals", "unbounded_connection_retries"} {
			args = append(args, "--disable", feature)
		}
		if effort := backend.Metadata().Settings["reasoning_effort"]; effort != "" {
			args = append(args, "-c", `model_reasoning_effort="`+effort+`"`)
		}
		return append(args, "-c", "project_doc_max_bytes=0", "-c", "features.skip_host_skill_discovery=true", "-c", `approval_policy="never"`, "-c", `web_search="disabled"`, "--output-schema", path, "--json", "--color", "never", "-"), nil
	case "claude-code":
		// structured output uses an internal return tool; deny MCP without removing it.
		args := append([]string{"--print"}, modelArgs...)
		return append(args, "--effort", "low", "--safe-mode", "--restricted", "--tools", "", "--disallowedTools", "mcp__*", "--disable-slash-commands", "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`, "--no-session-persistence", "--max-turns", "2", "--output-format", "json", "--json-schema", schema), nil
	case "opencode":
		providerID, _, _ := strings.Cut(model, "/")
		if effort := backend.Metadata().Settings["reasoning_effort"]; effort != "model-default-no-advertised-control" {
			model += "#" + effort
		}
		deny := []map[string]string{{"action": "*", "resource": "*", "effect": "deny"}}
		// integration.use also governs whether OpenCode can reach the model.
		policies := []map[string]string{
			{"action": "provider.use", "resource": "*", "effect": "deny"},
			{"action": "provider.use", "resource": providerID, "effect": "allow"},
		}
		for _, action := range []string{"tool.use", "mcp.use", "skill.use", "plugin.use", "integration.connect", "websearch.use"} {
			policies = append(policies, map[string]string{"action": action, "resource": "*", "effect": "deny"})
		}
		content, err := json.Marshal(map[string]any{"update": "disable", "share": "disabled", "snapshots": false, "permissions": deny, "policies": policies, "agents": map[string]any{"zsh-git-good": map[string]any{"mode": "primary", "system": generationInstructions, "steps": 1, "permissions": deny}, "title": map[string]bool{"disabled": true}, "summary": map[string]bool{"disabled": true}, "compaction": map[string]bool{"disabled": true}}})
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
	keys := []string{"PATH", "LANG", "LC_ALL", "SSL_CERT_FILE", "SSL_CERT_DIR", "SYSTEMROOT"}
	switch backend.settings.Provider {
	case "codex":
		keys = append(keys, "CODEX_API_KEY", "OPENAI_API_KEY")
	case "claude-code":
		keys = append(keys, "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN")
	case "opencode":
		keys = append(keys, "OPENCODE_API_KEY", "OPENAI_API_KEY", "ANTHROPIC_API_KEY")
	}
	environment := []string{}
	for _, key := range keys {
		if value, ok := os.LookupEnv(key); ok {
			environment = append(environment, key+"="+value)
		}
	}
	for key, directory := range map[string]string{"HOME": "home", "XDG_CONFIG_HOME": "config", "XDG_DATA_HOME": "data", "XDG_STATE_HOME": "state", "XDG_CACHE_HOME": "cache", "XDG_RUNTIME_DIR": "run", "TMPDIR": "tmp"} {
		path := filepath.Join(root, directory)
		if key == "XDG_DATA_HOME" && backend.settings.OpenCodeNativeAuth {
			environment = append(environment, key+"="+data)
			continue
		}
		if err := os.MkdirAll(path, 0o700); err != nil {
			return nil, fmt.Errorf("create isolated harness directory")
		}
		environment = append(environment, key+"="+path)
	}
	// Let the CLI own authentication and refresh tokens in its native store.
	// Session/config isolation must not create a second, diverging OAuth store.
	switch backend.settings.Provider {
	case "codex":
		environment = append(environment, "CODEX_HOME="+codexHome)
	case "claude-code":
		environment = append(environment, "CLAUDE_CONFIG_DIR="+claudeHome)
	case "opencode":
		if backend.settings.OpenCodeNativeAuth {
			if db := os.Getenv("OPENCODE_DB"); db != "" {
				environment = append(environment, "OPENCODE_DB="+db)
			}
		} else {
			environment = append(environment, "OPENCODE_DB=:memory:")
		}
	}
	return append(environment, "MISE_AUTO_INSTALL=false", "MISE_NOT_FOUND_AUTO_INSTALL=false", "DISABLE_TELEMETRY=1", "DISABLE_ERROR_REPORTING=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1"), nil
}

func (backend *Harness) decode(output []byte) (Response, error) {
	metadata := backend.Metadata()
	if backend.settings.Provider == "codex" {
		text, _, err := codexEvents(output)
		if err != nil {
			return Response{}, err
		}
		return structuredResponse(text, metadata)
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
	buffer bytes.Buffer
	limit  int
	cancel context.CancelCauseFunc
}

func (output *boundedProcessOutput) Write(value []byte) (int, error) {
	if len(value) > output.limit-output.buffer.Len() {
		output.cancel(errHarnessOutputLimit)
		return 0, errHarnessOutputLimit
	}
	return output.buffer.Write(value)
}
