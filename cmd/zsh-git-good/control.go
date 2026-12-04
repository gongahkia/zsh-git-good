package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/gongahkia/zsh-git-good/internal/control"
	"github.com/gongahkia/zsh-git-good/internal/gitstate"
	"github.com/gongahkia/zsh-git-good/internal/ipc"
)

func clientControl(repository string) (control.Decision, error) {
	if os.Getenv("ZSH_GIT_GOOD_DISABLED") == "1" {
		return control.Decision{Status: "disabled", Scope: "session"}, nil
	}
	path, err := control.Path()
	if err != nil {
		return control.Decision{Status: "controls_invalid"}, err
	}
	return control.Check(path, repository)
}

func controlCommand(operation string, arguments []string) error {
	flags, cwdFlag, jsonOutput := commonFlags(operation)
	repository := flags.Bool("repo", false, "apply to this repository, including its linked worktrees")
	duration := time.Duration(0)
	if operation == "snooze" {
		// Accept the natural 'snooze 30m --repo' command form.
		if len(arguments) == 0 {
			return errors.New("usage: zsh-git-good snooze <duration, at most 24h> [--repo] [--cwd directory] [--json]")
		}
		var err error
		duration, err = time.ParseDuration(arguments[0])
		if err != nil || duration <= 0 || duration > 24*time.Hour {
			return errors.New("snooze duration must be positive and at most 24h")
		}
		arguments = arguments[1:]
	}
	if err := flags.Parse(arguments); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected control arguments; use --repo for repository scope")
	}
	id := ""
	if *repository {
		cwd, err := resolveCWD(*cwdFlag)
		if err != nil {
			return err
		}
		ctx, cancel := gitstate.WithTimeout()
		defer cancel()
		state, err := gitstate.RepositoryIdentity(ctx, cwd)
		if err != nil {
			return fmt.Errorf("repository identity is unavailable: %w", err)
		}
		if state.RepoID == "" {
			return fmt.Errorf("repository identity is unavailable: %s", state.Reason)
		}
		id = state.RepoID
	}
	path, err := control.Path()
	if err != nil {
		return err
	}
	var state control.State
	if operation == "status" {
		state, err = control.Load(path)
	} else {
		state, err = control.Set(path, id, operation, duration)
		if err == nil {
			// Persisted controls are independently enforced at lookup, even
			// if this best-effort notification misses an old/stopped daemon.
			notifyControlsChanged()
		}
	}
	if err != nil {
		return err
	}
	decision := state.Check(id, time.Now())
	if os.Getenv("ZSH_GIT_GOOD_DISABLED") == "1" {
		decision = control.Decision{Status: "disabled", Scope: "session"}
	}
	if *jsonOutput {
		return printJSON(map[string]any{"decision": decision, "repository_id": id, "repository_mode": state.RepositoryMode, "path": path, "global": state.Global, "repository_rule": state.Repositories[id]})
	}
	scope := "global"
	if *repository {
		scope = "repository"
	}
	fmt.Printf("%s control: %s", scope, decision.Status)
	if decision.Scope != "" {
		fmt.Printf(" (effective scope: %s)", decision.Scope)
	}
	if !decision.Until.IsZero() {
		fmt.Printf(" until %s", decision.Until.Local().Format(time.RFC3339))
	}
	fmt.Println()
	if state.RepositoryMode != "" {
		fmt.Println("Repository mode:", state.RepositoryMode)
	}
	return nil
}

func controlScope(arguments []string) error {
	if len(arguments) != 1 {
		return errors.New("usage: zsh-git-good control scope {all|ask}")
	}
	path, err := control.Path()
	if err != nil {
		return err
	}
	state, err := control.SetRepositoryMode(path, arguments[0], false)
	if err != nil {
		return err
	}
	notifyControlsChanged()
	fmt.Println("Repository mode:", state.RepositoryMode)
	return nil
}

func notifyControlsChanged() {
	_, _ = call(ipc.Request{Version: ipc.Version, Operation: "controls_changed"}, 100*time.Millisecond)
}

func controlPrompt(arguments []string, input io.Reader, output, status io.Writer) error {
	flags, cwdFlag, _ := commonFlags("control prompt")
	if err := flags.Parse(arguments); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("usage: zsh-git-good control prompt [--cwd directory]")
	}
	path, err := control.Path()
	if err != nil {
		return err
	}
	state, err := control.Load(path)
	if err != nil {
		return err
	}
	scanner := bufio.NewScanner(input)
	if state.RepositoryMode == "" {
		mode, err := promptChoice(scanner, output, "Enable zsh-git-good suggestions in (1) all Git repositories or (2) ask once per repository [1/2, default 2]: ", map[string]string{
			"1": control.AllRepositories, "all": control.AllRepositories,
			"2": control.AskRepositories, "ask": control.AskRepositories, "": control.AskRepositories,
		})
		if err != nil {
			return err
		}
		state, err = control.SetRepositoryMode(path, mode, true)
		if err != nil {
			return err
		}
		notifyControlsChanged()
	}
	if state.RepositoryMode != control.AskRepositories || state.Check("", time.Now()).Status != "enabled" {
		fmt.Fprintln(status, "ready")
		return nil
	}
	cwd, err := resolveCWD(*cwdFlag)
	if err != nil {
		return err
	}
	ctx, cancel := gitstate.WithTimeout()
	defer cancel()
	repo, err := gitstate.RepositoryIdentity(ctx, cwd)
	if err != nil {
		return err
	}
	if repo.RepoID == "" {
		fmt.Fprintln(status, "outside")
		return nil
	}
	if state.Check(repo.RepoID, time.Now()).Status == "approval_required" {
		answer, err := promptChoice(scanner, output, fmt.Sprintf("Enable zsh-git-good commit suggestions for %q? [y/N]: ", repo.Root), map[string]string{
			"y": "yes", "yes": "yes", "n": "no", "no": "no", "": "no",
		})
		if err != nil {
			return err
		}
		if _, err := control.DecideRepository(path, repo.RepoID, answer == "yes"); err != nil {
			return err
		}
	}
	fmt.Fprintln(status, "ready")
	return nil
}

func promptChoice(scanner *bufio.Scanner, output io.Writer, prompt string, choices map[string]string) (string, error) {
	for {
		fmt.Fprint(output, prompt)
		if !scanner.Scan() {
			if err := scanner.Err(); err != nil {
				return "", err
			}
			return "", errors.New("repository choice skipped")
		}
		if choice, ok := choices[strings.ToLower(strings.TrimSpace(scanner.Text()))]; ok {
			return choice, nil
		}
	}
}
