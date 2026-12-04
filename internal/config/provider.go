package config

import (
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
)

func ValidProvider(name string) bool {
	switch name {
	case "auto", "deterministic", "deterministic-baseline", "ollama", "openai", "anthropic", "openai-compatible", "codex", "claude-code", "opencode":
		return true
	}
	return false
}

func (settings Settings) WithRepositoryProvider(mode string) Settings {
	switch mode {
	case "offline":
		settings.Provider, settings.ProviderModel = "deterministic", ""
	case "local":
		if settings.Provider != "auto" && settings.Provider != "ollama" {
			settings.Provider, settings.ProviderModel = "auto", ""
		}
	}
	return settings
}

func validateProvider(settings Settings) error {
	if settings.ProviderExecutable != "" && (HarnessCommand(settings.Provider) == "" || !filepath.IsAbs(settings.ProviderExecutable) || strings.ContainsAny(settings.ProviderExecutable, "\x00\r\n")) {
		return fmt.Errorf("provider.executable must be an absolute harness executable path")
	}
	if settings.OpenCodeNativeAuth && settings.Provider != "opencode" {
		return fmt.Errorf("provider.opencode_native_auth requires opencode")
	}
	switch settings.ReasoningEffort {
	case "lowest", "none", "minimal", "low":
	default:
		return fmt.Errorf("provider.reasoning_effort must be lowest, none, minimal, or low")
	}
	if settings.ProviderBaseURL != "" {
		parsed, err := url.Parse(settings.ProviderBaseURL)
		if settings.Provider != "openai-compatible" || err != nil || parsed.Hostname() == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Scheme != "https" && !(parsed.Scheme == "http" && (parsed.Hostname() == "localhost" || parsed.Hostname() == "127.0.0.1" || parsed.Hostname() == "::1"))) {
			return fmt.Errorf("provider.base_url requires openai-compatible and HTTPS (HTTP is allowed only on loopback)")
		}
	} else if settings.Provider == "openai-compatible" {
		return fmt.Errorf("provider.base_url is required for openai-compatible")
	}
	if settings.ProviderKeyEnv != "" && (!regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,127}$`).MatchString(settings.ProviderKeyEnv) || (settings.Provider != "openai-compatible" && settings.Provider != "openai" && settings.Provider != "anthropic")) {
		return fmt.Errorf("provider.api_key_env must name an environment variable for an API provider")
	}
	if settings.Provider == "opencode" && settings.ProviderModel != "" && !strings.Contains(settings.ProviderModel, "/") {
		return fmt.Errorf("provider.model for opencode must be provider/model, for example opencode/big-pickle")
	}
	return nil
}

// HarnessCommand returns the native executable name for a CLI provider.
func HarnessCommand(name string) string {
	switch name {
	case "claude-code":
		return "claude"
	case "codex", "opencode":
		return name
	default:
		return ""
	}
}
