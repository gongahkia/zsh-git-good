package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gongahkia/zsh-git-good/internal/config"
	"github.com/gongahkia/zsh-git-good/internal/learning"
	"github.com/gongahkia/zsh-git-good/internal/provider"
)

type wizard struct {
	reader   *bufio.Reader
	output   io.Writer
	terminal *wizardTerminal
}

func newWizard(input io.Reader, output io.Writer) wizard {
	result := wizard{reader: bufio.NewReaderSize(input, 64<<10), output: output}
	if os.Getenv("TERM") != "dumb" && setupHasTerminal(input, output) {
		result.terminal = &wizardTerminal{input: input.(*os.File)}
	}
	return result
}

func (wizard wizard) readLine() (string, error) {
	line, err := wizard.reader.ReadSlice('\n')
	if err == io.EOF && len(line) != 0 {
		err = nil
	}
	return strings.TrimSpace(string(line)), err
}

func (wizard wizard) ask(prompt, fallback string, choices []string) (string, error) {
	options := make([]wizardOption, 0, len(choices))
	for _, choice := range choices {
		options = append(options, wizardOption{value: choice, label: choice})
	}
	return wizard.askOptions(prompt, fallback, options)
}

func (wizard wizard) askOptions(prompt, fallback string, options []wizardOption) (string, error) {
	if value, handled, err := wizard.terminalChoice(prompt, fallback, options); handled {
		return value, err
	}
	if slices.ContainsFunc(options, func(option wizardOption) bool { return option.label != option.value }) {
		for _, option := range options {
			fmt.Fprintln(wizard.output, " ", option.label)
		}
	}
	for {
		fmt.Fprintf(wizard.output, "%s [%s]: ", prompt, fallback)
		answer, err := wizard.readLine()
		if err == io.EOF {
			return "", errors.New("wizard input ended; no changes applied")
		}
		if err != nil {
			return "", err
		}
		if answer == "" {
			answer = fallback
		}
		if len(options) == 0 {
			return answer, nil
		}
		for _, option := range options {
			if answer == option.value {
				return answer, nil
			}
		}
		choices := make([]string, 0, len(options))
		for _, option := range options {
			choices = append(choices, option.value)
		}
		fmt.Fprintln(wizard.output, "Choose:", strings.Join(choices, ", "))
	}
}

func (wizard wizard) providerPreferences(settings config.Settings, values preferenceFlags, full bool) (string, error) {
	wizard.introduce()
	provider, err := wizard.askOptions("Provider", settings.Provider, []wizardOption{
		{value: "auto", label: "auto · Detect a local Ollama model"},
		{value: "ollama", label: "ollama · Choose a local model"},
		{value: "opencode", label: "opencode · Installed CLI"},
		{value: "codex", label: "codex · Installed CLI"},
		{value: "claude-code", label: "claude-code · Installed CLI"},
		{value: "openai", label: "openai · API key"},
		{value: "anthropic", label: "anthropic · API key"},
		{value: "openai-compatible", label: "openai-compatible · Custom API endpoint"},
		{value: "deterministic", label: "deterministic · Offline drafts"},
		{value: "deterministic-baseline", label: "deterministic-baseline · Offline templates"},
	})
	if err != nil {
		return "", err
	}
	values["provider.name"] = provider
	if provider != "openai-compatible" {
		values["provider.base_url"] = ""
	}
	if provider != settings.Provider {
		values["provider.api_key_env"], values["provider.executable"] = "", ""
		values["provider.reasoning_effort"] = "lowest"
		if settings.OpenCodeNativeAuth {
			values["provider.opencode_native_auth"] = "false"
		}
	}
	if provider == "auto" && settings.Provider != "auto" && settings.Provider != "ollama" {
		values["provider.model"] = ""
	}
	if provider != "auto" && provider != "deterministic" && provider != "deterministic-baseline" {
		prompt, defaultModel := "Model identifier", settings.ProviderModel
		if provider != settings.Provider {
			defaultModel = ""
		}
		optional := provider == "codex" || provider == "claude-code"
		switch provider {
		case "ollama":
			prompt = "Installed Ollama model (for example qwen2.5-coder:0.5b)"
		case "opencode":
			prompt = "OpenCode model (provider/model)"
		case "codex", "claude-code":
			prompt = "Model identifier (blank uses the CLI default)"
		}
		for {
			model, err := wizard.ask(prompt, defaultModel, nil)
			if err != nil {
				return "", err
			}
			if model != "" || optional {
				values["provider.model"] = model
				break
			}
			fmt.Fprintln(wizard.output, "Enter a model identifier.")
		}
		timeout := settings.ProviderTimeout.String()
		if provider != settings.Provider && config.HarnessCommand(provider) != "" {
			timeout = "30s"
		}
		if full {
			timeout, err = wizard.ask("Warm generation timeout, 1s..1m", timeout, nil)
			if err != nil {
				return "", err
			}
		}
		values["provider.timeout"] = timeout
		if provider == "openai-compatible" {
			baseURL, err := wizard.ask("Compatible API base URL (HTTPS or loopback HTTP)", settings.ProviderBaseURL, nil)
			if err != nil {
				return "", err
			}
			values["provider.base_url"] = baseURL
		}
		switch provider {
		case "openai", "anthropic", "openai-compatible":
			keyEnv := "OPENAI_API_KEY"
			if provider == "anthropic" {
				keyEnv = "ANTHROPIC_API_KEY"
			}
			if provider == settings.Provider && settings.ProviderKeyEnv != "" {
				keyEnv = settings.ProviderKeyEnv
			}
			keyEnv, err := wizard.ask("Environment variable holding the API key (name only)", keyEnv, nil)
			if err != nil {
				return "", err
			}
			values["provider.api_key_env"] = keyEnv
		case "opencode":
			fallback := "no"
			if settings.OpenCodeNativeAuth {
				fallback = "yes"
			}
			native, err := wizard.ask("Reuse OpenCode's saved login (OpenCode archives prompts and responses)", fallback, []string{"yes", "no"})
			if err != nil {
				return "", err
			}
			values["provider.opencode_native_auth"] = strconv.FormatBool(native == "yes")
		}
		if provider != "ollama" {
			fmt.Fprintf(wizard.output, "After setup, you can authorize %s to receive redacted staged changes with\n  zsh-git-good cloud grant %s --classes staged_diff --confirm\n", provider, provider)
		}
	}
	return provider, nil
}

func (wizard wizard) rattlePreference(settings config.Settings, values preferenceFlags) error {
	wizard.introduce()
	choices := config.RattleOptions()
	rattle, err := wizard.ask("Loading rattle", settings.Rattle, choices)
	if err == nil {
		values["zsh.rattle"] = rattle
	}
	return err
}

func (wizard wizard) messagePreferences(settings config.Settings, values preferenceFlags) error {
	convention, explicit := values["commit.convention"]
	if !explicit {
		wizard.introduce()
		var err error
		fallback := settings.MessageConvention
		if settings.MatchRepositoryStyle {
			fallback = "match"
		}
		convention, err = wizard.askOptions("Commit message format", fallback, []wizardOption{
			{value: config.ConventionConventional, label: "conventional · fix(parser): handle empty input"},
			{value: config.ConventionTypeOnly, label: "type-only · fix: handle empty input"},
			{value: config.ConventionPlain, label: "plain · Handle empty input"},
			{value: "match", label: "match · Follow the repository's recent commits"},
		})
		if err != nil {
			return err
		}
		if convention == "match" {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			style, samples := learning.MatchRepositoryStyle(ctx, ".", settings.RepositoryDefaults())
			cancel()
			example := provider.Candidate{Type: "fix", Scope: "parser", Subject: "handle empty input"}
			if style.Capitalization == "sentence" {
				example.Subject = "Handle empty input"
			}
			if samples == 0 {
				fmt.Fprintln(wizard.output, "This repository has insufficient recent history. Your default style will be used here.")
			} else {
				fmt.Fprintf(wizard.output, "Suggested style from %d recent commits\n", samples)
			}
			fmt.Fprintln(wizard.output, " ", example.FormatSubject(style.Convention))
			choice, err := wizard.ask("Match each repository's style", "yes", []string{"yes", "no"})
			if err == nil && choice == "yes" {
				values["commit.match_repository"] = "true"
			}
			return err
		}
		if _, explicitMatch := values["commit.match_repository"]; !explicitMatch && settings.MatchRepositoryStyle {
			values["commit.match_repository"] = "false"
		}
		values["commit.convention"] = convention
	}
	if _, explicit := values["commit.capitalization"]; explicit {
		return nil
	}
	capitalization := settings.MessageCaps
	if convention == config.ConventionPlain && settings.MessageConvention != config.ConventionPlain {
		capitalization = "sentence"
	}
	choice, err := wizard.ask("Subject capitalization (lower: handle empty input, sentence: Handle empty input)", capitalization, []string{"lower", "sentence"})
	if err == nil {
		values["commit.capitalization"] = choice
	}
	return err
}

func (wizard wizard) preferences(settings config.Settings, values preferenceFlags) error {
	provider, err := wizard.providerPreferences(settings, values, true)
	if err != nil {
		return err
	}
	if err := wizard.rattlePreference(settings, values); err != nil {
		return err
	}
	if err := wizard.messagePreferences(settings, values); err != nil {
		return err
	}
	wizard.introduce()
	questions := []struct {
		prompt, key, fallback string
		choices               []string
	}{
		{"Maximum candidate count, 1..3", "suggestions.candidate_count", strconv.Itoa(settings.CandidateCount), []string{"1", "2", "3"}},
		{"Maximum complete subject line, 16..160 bytes", "commit.line_length", strconv.Itoa(settings.MessageLineLength), nil},
		{"Scopes: auto or none", "commit.scope_mode", settings.ScopeMode, []string{"auto", "none"}},
		{"Cycle key binding (auto for a free shortcut, Zsh notation, or none)", "zsh.cycle_keybinding", settings.CycleKeybinding, nil},
		{"Use local commit-style learning", "learning.enabled", strconv.FormatBool(settings.LearningEnabled), []string{"true", "false"}},
	}
	if provider == "ollama" {
		questions = append(questions,
			struct {
				prompt, key, fallback string
				choices               []string
			}{"Ollama context tokens, 1024..32768", "ollama.context_tokens", strconv.Itoa(settings.OllamaContextTokens), nil},
			struct {
				prompt, key, fallback string
				choices               []string
			}{"Ollama output tokens, 64..2048", "ollama.output_tokens", strconv.Itoa(settings.OllamaOutputTokens), nil},
			struct {
				prompt, key, fallback string
				choices               []string
			}{"Ollama cold-start timeout, 1s..2m", "ollama.cold_timeout", settings.OllamaColdTimeout.String(), nil},
			struct {
				prompt, key, fallback string
				choices               []string
			}{"Ollama keep-alive, 0s..30m", "ollama.keep_alive", settings.OllamaKeepAlive.String(), nil},
		)
	}
	for _, question := range questions {
		answer, err := wizard.ask(question.prompt, question.fallback, question.choices)
		if err != nil {
			return err
		}
		values[question.key] = answer
	}
	advanced, err := wizard.ask("Customize allowed types/scopes, path mappings, keymaps and body policy", "no", []string{"yes", "no"})
	if err != nil || advanced == "no" {
		return err
	}
	arrays := []struct {
		prompt, key string
		current     []string
	}{
		{"Allowed commit types (comma-separated; - allows supported types)", "commit.types", settings.MessageTypes},
		{"Allowed scopes (comma-separated; - uses inferred scopes)", "commit.scopes", settings.MessageScopes},
		{"Scope path mappings (comma-separated relative-prefix=scope, or -)", "commit.scope_paths", settings.MessageScopePaths},
		{"Cycle keymaps (comma-separated emacs, viins, vicmd)", "zsh.cycle_keymaps", settings.CycleKeymaps},
	}
	for _, question := range arrays {
		answer, err := wizard.ask(question.prompt, strings.Join(question.current, ","), nil)
		if err != nil {
			return err
		}
		items := []string{}
		if answer == "-" {
			answer = ""
		}
		for _, item := range strings.Split(answer, ",") {
			if strings.TrimSpace(item) != "" {
				items = append(items, strings.TrimSpace(item))
			}
		}
		encoded, _ := json.Marshal(items)
		values[question.key] = string(encoded)
	}
	body, err := wizard.ask("Commit body policy", settings.MessageBody, []string{"forbid", "optional", "required"})
	if err != nil {
		return err
	}
	values["commit.body"] = body
	return nil
}

func (wizard wizard) review(preferences, shellFile string, values preferenceFlags) error {
	fmt.Fprintln(wizard.output, "Preferences:", preferences)
	if shellFile != "" {
		fmt.Fprintln(wizard.output, "Managed shell block:", shellFile)
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		fmt.Fprintf(wizard.output, "  %s = %s\n", key, values[key])
	}
	answer, err := wizard.ask("Apply these changes with a private backup and undo", "no", []string{"yes", "no"})
	if err != nil {
		return err
	}
	if answer != "yes" {
		return errors.New("wizard cancelled; no changes applied")
	}
	return nil
}
