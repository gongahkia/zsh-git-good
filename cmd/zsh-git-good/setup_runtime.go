package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"

	"github.com/gongahkia/zsh-git-good/internal/config"
	"github.com/gongahkia/zsh-git-good/internal/edit"
	"github.com/gongahkia/zsh-git-good/internal/provider"
)

func setupRuntime(arguments []string, output io.Writer) error {
	if len(arguments) == 0 || config.HarnessCommand(arguments[0]) == "" {
		return errors.New("choose a runtime with setup runtime codex, claude-code, or opencode")
	}
	name := arguments[0]
	snapshot, err := edit.Read(config.Path())
	if err != nil {
		return err
	}
	settings, err := config.Parse(snapshot.Data, snapshot.Path)
	if err != nil {
		return fmt.Errorf("preferences need repair; run config repair: %w", err)
	}
	switched := settings.Provider != name
	if switched {
		settings = config.Default()
		settings.Provider = name
	}
	flags := flag.NewFlagSet("setup runtime", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&settings.ProviderModel, "model", settings.ProviderModel, "CLI model ID (required for OpenCode)")
	flags.StringVar(&settings.ProviderExecutable, "executable", settings.ProviderExecutable, "absolute executable path")
	flags.BoolVar(&settings.OpenCodeNativeAuth, "native-auth", settings.OpenCodeNativeAuth, "use OpenCode's native database, which retains archived prompts and responses")
	jsonOutput := flags.Bool("json", false, "emit JSON")
	if err := flags.Parse(arguments[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected arguments; see setup --help")
	}
	executable, err := provider.HarnessExecutable(settings)
	if err != nil {
		return err
	}
	values := map[string]string{
		"provider.name":                 name,
		"provider.model":                settings.ProviderModel,
		"provider.executable":           executable,
		"provider.reasoning_effort":     settings.ReasoningEffort,
		"provider.opencode_native_auth": strconv.FormatBool(settings.OpenCodeNativeAuth),
		"provider.api_key_env":          "",
		"provider.base_url":             "",
	}
	if switched {
		values["provider.timeout"] = "30s"
	}
	content, err := config.EditMany(snapshot.Data, snapshot.Path, values, false)
	if err != nil {
		return err
	}
	preview := "zsh-git-good cloud preview --provider " + name + " --cwd . --json"
	report := map[string]any{"preferences": snapshot.Path, "provider": name, "executable": executable, "cloud_preview": preview, "opencode_native_auth": settings.OpenCodeNativeAuth}
	if err := savePreferences(output, *jsonOutput, "setup runtime", edit.Change{Before: snapshot, Data: content}, report); err != nil {
		return err
	}
	if !*jsonOutput {
		fmt.Fprintf(output, "Selected %s at %s. A provider-specific context grant is required for generation. Review the context with\n  %s\n", name, executable, preview)
		if settings.OpenCodeNativeAuth {
			fmt.Fprintln(output, "OpenCode will retain archived prompts and responses in its native database.")
		}
	}
	return nil
}
