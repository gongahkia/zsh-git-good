package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/gongahkia/zsh-git-good/internal/cloud"
	"github.com/gongahkia/zsh-git-good/internal/config"
	"github.com/gongahkia/zsh-git-good/internal/control"
	"github.com/gongahkia/zsh-git-good/internal/daemon"
	"github.com/gongahkia/zsh-git-good/internal/gitstate"
	"github.com/gongahkia/zsh-git-good/internal/learning"
	"github.com/gongahkia/zsh-git-good/internal/provider"
	"github.com/gongahkia/zsh-git-good/internal/repoctx"
	"github.com/gongahkia/zsh-git-good/internal/runtime"
	"github.com/gongahkia/zsh-git-good/internal/setup"
	usageledger "github.com/gongahkia/zsh-git-good/internal/usage"
)

type providerCheck struct {
	Provider string   `json:"provider"`
	Model    string   `json:"model,omitempty"`
	Ready    bool     `json:"ready"`
	Tested   bool     `json:"tested"`
	Actions  []string `json:"actions"`
	Draft    string   `json:"draft,omitempty"`
}

func setupProviderCommand(arguments []string) error {
	flags, cwdFlag, jsonOutput := commonFlags("setup test-provider")
	generate := flags.Bool("generate", false, "run one generation with synthetic staged data")
	if err := flags.Parse(arguments); err != nil || flags.NArg() != 0 {
		return errors.New("usage: zsh-git-good setup test-provider [--generate] [--cwd directory] [--json]")
	}
	cwd, err := resolveCWD(*cwdFlag)
	if err != nil {
		return err
	}
	settings, err := config.Load()
	if err != nil {
		return err
	}
	check := checkProvider(cwd, settings, true, *generate)
	if *jsonOutput {
		if err := printJSON(check); err != nil {
			return err
		}
	} else {
		printProviderCheck(os.Stdout, check)
	}
	if !check.Ready {
		return errors.New("provider needs attention")
	}
	return nil
}

func checkProvider(cwd string, settings config.Settings, applyRepoMode, generate bool) providerCheck {
	check := providerCheck{Actions: []string{}}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	repo, _ := gitstate.RepositoryIdentity(ctx, cwd)
	cancel()
	if repo.RepoID != "" && applyRepoMode {
		path, err := control.Path()
		if err == nil {
			var controls control.State
			controls, err = control.Load(path)
			settings = settings.WithRepositoryProvider(controls.Providers[repo.RepoID])
		}
		if err != nil {
			check.Actions = append(check.Actions, "Run zsh-git-good control provider to inspect the repository override.")
		}
	}
	check.Provider, check.Model = settings.Provider, settings.ProviderModel
	keyEnv := settings.ProviderKeyEnv
	switch settings.Provider {
	case "openai", "openai-compatible", "anthropic":
		if keyEnv == "" {
			keyEnv = "OPENAI_API_KEY"
			if settings.Provider == "anthropic" {
				keyEnv = "ANTHROPIC_API_KEY"
			}
		}
		if os.Getenv(keyEnv) == "" {
			check.Actions = append(check.Actions, "Set "+keyEnv+" in your shell, then restart the zsh-git-good daemon.")
		}
	}
	if config.HarnessCommand(settings.Provider) != "" {
		executable, err := provider.HarnessExecutable(settings)
		if err != nil {
			check.Actions = append(check.Actions, err.Error())
		} else if settings.Provider == "codex" && os.Getenv("CODEX_API_KEY") == "" && os.Getenv("OPENAI_API_KEY") == "" {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			command := exec.CommandContext(ctx, executable, "login", "status")
			command.Env = append(os.Environ(), "MISE_AUTO_INSTALL=false", "MISE_NOT_FOUND_AUTO_INSTALL=false")
			err := command.Run()
			contextErr := ctx.Err()
			cancel()
			switch {
			case contextErr != nil:
				check.Actions = append(check.Actions, "Codex login status timed out. Run codex login status and retry.")
			case err != nil:
				check.Actions = append(check.Actions, "Run codex login to sign in, then retry.")
			}
		}
	}
	var grants *cloud.Store
	var grant cloud.Grant
	if provider.IsCloud(settings.Provider) {
		data, err := runtime.DataPath()
		if err == nil {
			grants, err = cloud.New(data)
		}
		if err == nil {
			grant, err = grants.GrantFor(settings.Provider, repo.RepoID)
		}
		if err != nil {
			check.Actions = append(check.Actions, "Run zsh-git-good cloud status to inspect the grant store.")
		} else if len(grant.Classes) == 0 {
			scope := ""
			if repo.RepoID != "" {
				scope = " --repo"
				if here, err := os.Getwd(); err != nil || here != cwd {
					scope += " --cwd " + setup.Quote(cwd)
				}
			}
			check.Actions = append(check.Actions, "Review context access and run zsh-git-good cloud grant "+settings.Provider+scope+" --classes staged_diff --confirm.")
		}
	}
	if len(check.Actions) != 0 {
		return check
	}
	check.Ready = true
	if !generate {
		return check
	}
	check.Tested = true
	ctx, cancel = context.WithTimeout(context.Background(), settings.ProviderTimeout+settings.OllamaColdTimeout+5*time.Second)
	defer cancel()
	draft, meta, err := syntheticDraft(ctx, cwd, repo, settings, grants, grant)
	if err != nil {
		check.Ready = false
		check.Actions = append(check.Actions, err.Error())
		return check
	}
	check.Draft, check.Provider, check.Model = draft, meta.Name, meta.Model
	return check
}

func printProviderCheck(output io.Writer, check providerCheck) {
	switch {
	case !check.Ready:
		fmt.Fprintf(output, "Provider setup needs attention for %s\n", check.Provider)
	case check.Tested:
		fmt.Fprintf(output, "Verified %s (%s) with a synthetic staged change\n  %s\n", check.Provider, check.Model, check.Draft)
	default:
		fmt.Fprintf(output, "Provider prerequisites checked for %s. Run zsh-git-good setup test-provider --generate for a test draft.\n", check.Provider)
	}
	for _, action := range check.Actions {
		fmt.Fprintln(output, " ", action)
	}
}

func (wizard wizard) verifyProvider(content []byte, path string) {
	settings, err := config.Parse(content, path)
	if err != nil {
		return // The installer already validated these bytes.
	}
	cwd, err := os.Getwd()
	if err != nil {
		cwd = "."
	}
	check := checkProvider(cwd, settings, true, false)
	if !check.Ready {
		printProviderCheck(wizard.output, check)
		return
	}
	prompt := "Generate a test draft from synthetic staged changes"
	if provider.IsCloud(check.Provider) {
		prompt += " (one remote generation test with synthetic data)"
	}
	answer, err := wizard.ask(prompt, "no", []string{"yes", "no"})
	if err == nil && answer == "yes" {
		check = checkProvider(cwd, settings, true, true)
	}
	printProviderCheck(wizard.output, check)
}

func syntheticDraft(ctx context.Context, cwd string, repo gitstate.State, settings config.Settings, grants *cloud.Store, grant cloud.Grant) (string, provider.Metadata, error) {
	root, err := os.MkdirTemp("", "zgg-provider-test-")
	if err != nil {
		return "", provider.Metadata{}, err
	}
	defer os.RemoveAll(root)
	if err := os.WriteFile(filepath.Join(root, "parser.txt"), []byte("synthetic example parser update\n"), 0o600); err != nil {
		return "", provider.Metadata{}, err
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main", root}, {"-C", root, "add", "--", "parser.txt"}} {
		command := exec.CommandContext(ctx, "git", args...)
		// A test must use the disposable repository and index, even when the
		// caller set GIT_DIR or GIT_INDEX_FILE for another worktree.
		command.Env = []string{"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TEMPLATE_DIR="}
		if err := command.Run(); err != nil {
			return "", provider.Metadata{}, fmt.Errorf("prepare the synthetic staged change: %w", err)
		}
	}
	state, err := gitstate.Snapshot(ctx, root)
	if err != nil || state.Availability != gitstate.Ready {
		return "", provider.Metadata{}, errors.New("inspect the synthetic staged change")
	}
	compiled, err := repoctx.Compile(ctx, root, state, settings.Provider)
	if err != nil {
		return "", provider.Metadata{}, err
	}
	selected, err := provider.New(settings)
	if err != nil {
		return "", provider.Metadata{}, err
	}
	request := provider.Request{CWD: root, Context: compiled.Prompt(), ContextFingerprint: compiled.ContextFingerprint, Evidence: compiled.Evidence(),
		StagedPatch: compiled.StagedPatch(), LocalPatch: compiled.LocalPatch(), IndexTree: state.IndexTree, Head: state.Head}
	if grants != nil {
		transmission, err := compiled.SelectCloud(settings.Provider, grant.Classes)
		if err != nil || transmission.TotalBytes == 0 {
			return "", provider.Metadata{}, errors.New("the grant has no context available for the test. Include staged_diff to test with synthetic changes.")
		}
		request = provider.Request{Context: transmission.Prompt(), ContextFingerprint: transmission.ContextFingerprint}
		request.Authorized = func(context.Context) bool {
			current, err := grants.GrantFor(settings.Provider, repo.RepoID)
			return err == nil && cloud.SameClasses(current.Classes, grant.Classes)
		}
		request.RetryAllowed = func(ctx context.Context) bool { return ctx.Err() == nil }
	}
	var accountingErr error
	request.ReportUsage = func(meta provider.Metadata, tokens *provider.TokenUsage) {
		data, err := runtime.DataDir()
		if err == nil {
			id, label := repo.RepoID, filepath.Base(repo.Root)
			if id == "" {
				id = fmt.Sprintf("%x", sha256.Sum256([]byte("zsh-git-good provider test")))
				label = "setup test"
			}
			err = usageledger.Record(usageledger.Path(data), id, label, meta, tokens, time.Now())
		}
		accountingErr = errors.Join(accountingErr, err)
	}
	response, err := selected.Generate(ctx, request)
	if err != nil {
		return "", provider.Metadata{}, fmt.Errorf("%s test draft failed: %w", settings.Provider, err)
	}
	if accountingErr != nil {
		return "", provider.Metadata{}, fmt.Errorf("record test usage: %w", accountingErr)
	}
	policy := settings.RepositoryDefaults()
	if settings.MatchRepositoryStyle {
		policy, _ = learning.MatchRepositoryStyle(ctx, cwd, policy)
	}
	if repo.Root != "" {
		policy, err = config.LoadRepositoryPolicyWithDefaults(repo.Root, policy)
		if err != nil {
			return "", provider.Metadata{}, err
		}
	}
	pubPolicy := policy
	pubPolicy.Body = "optional" // The onboarding preview is a subject example.
	draft, err := daemon.VerifyDraft(response, compiled, pubPolicy)
	return draft, response.Metadata, err
}
