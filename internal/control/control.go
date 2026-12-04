// Package control implements local suggestion controls independent of generation
// fingerprints. Each lookup rereads them, including for already-cached results.
package control

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/gongahkia/zsh-git-good/internal/edit"
	"github.com/gongahkia/zsh-git-good/internal/runtime"
)

const MaxRepositories = 128

const (
	AllRepositories = "all"
	AskRepositories = "ask"
)

type Rule struct {
	Disabled bool      `json:"disabled,omitempty"`
	Enabled  bool      `json:"enabled,omitempty"`
	Until    time.Time `json:"snoozed_until,omitempty"`
}

type State struct {
	Schema         int               `json:"schema"`
	RepositoryMode string            `json:"repository_mode,omitempty"`
	Global         Rule              `json:"global"`
	Repositories   map[string]Rule   `json:"repositories"`
	Providers      map[string]string `json:"repository_providers,omitempty"`
}

type Decision struct {
	Status string    `json:"status"`
	Scope  string    `json:"scope,omitempty"`
	Until  time.Time `json:"until,omitempty"`
}

func Path() (string, error) {
	dir, err := runtime.DataPath()
	return filepath.Join(dir, "controls.json"), err
}

func Load(path string) (State, error) {
	snapshot, err := edit.Read(path)
	if err != nil {
		return State{}, err
	}
	info, statErr := os.Lstat(path)
	if snapshot.Exists && (statErr != nil || snapshot.Mode.Perm()&0o077 != 0 || info.Mode()&os.ModeSymlink != 0) {
		return State{}, errors.New("controls must be a private regular file without a symlink")
	}
	return Decode(snapshot.Data)
}

func Decode(data []byte) (State, error) {
	state := State{Schema: 1, Repositories: map[string]Rule{}}
	if len(data) == 0 {
		return state, nil
	}
	if len(data) > 64*1024 {
		return state, errors.New("control file exceeds 64 KiB")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&state); err != nil {
		return state, fmt.Errorf("invalid controls: %w", err)
	}
	if state.Schema != 1 || len(state.Repositories) > MaxRepositories || decoder.Decode(new(any)) != io.EOF {
		return state, errors.New("unsupported or oversized control state")
	}
	if state.RepositoryMode != "" && state.RepositoryMode != AllRepositories && state.RepositoryMode != AskRepositories {
		return state, errors.New("unsupported repository mode")
	}
	if state.Repositories == nil {
		state.Repositories = map[string]Rule{}
	}
	for repository := range state.Repositories {
		if !ValidID(repository) {
			return state, errors.New("invalid repository in control state")
		}
	}
	if len(state.Providers) > MaxRepositories {
		return state, errors.New("repository provider limit reached")
	}
	for repository, mode := range state.Providers {
		if !ValidID(repository) || (mode != "local" && mode != "offline") {
			return state, errors.New("invalid repository provider selection")
		}
	}
	return state, nil
}

func SetProvider(path, repository, mode string) (State, error) {
	if !ValidID(repository) || (mode != "inherit" && mode != "local" && mode != "offline") {
		return State{}, errors.New("choose inherit, local, or offline for a valid repository")
	}
	return update(path, func(state *State) error {
		if mode == "inherit" {
			delete(state.Providers, repository)
			return nil
		}
		if state.Providers == nil {
			state.Providers = make(map[string]string)
		}
		if _, exists := state.Providers[repository]; !exists && len(state.Providers) >= MaxRepositories {
			return errors.New("repository provider limit reached")
		}
		state.Providers[repository] = mode
		return nil
	})
}

func ValidID(value string) bool {
	if len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func (state State) Check(repository string, now time.Time) Decision {
	rules := []struct {
		name string
		rule Rule
	}{{"global", state.Global}}
	if repository != "" {
		rules = append(rules, struct {
			name string
			rule Rule
		}{"repository", state.Repositories[repository]})
	}
	for _, item := range rules {
		if item.rule.Disabled {
			return Decision{Status: "disabled", Scope: item.name}
		}
		if now.Before(item.rule.Until) {
			return Decision{Status: "snoozed", Scope: item.name, Until: item.rule.Until}
		}
	}
	if repository != "" && state.RepositoryMode == AskRepositories && !state.Repositories[repository].Enabled {
		return Decision{Status: "approval_required", Scope: "repository"}
	}
	return Decision{Status: "enabled"}
}

func Check(path, repository string) (Decision, error) {
	state, err := Load(path)
	if err != nil {
		return Decision{Status: "controls_invalid"}, err
	}
	return state.Check(repository, time.Now()), nil
}

func Set(path, repository, operation string, duration time.Duration) (State, error) {
	return setRule(path, repository, operation, duration, false)
}

func SetRepositoryMode(path, mode string, firstChoice bool) (State, error) {
	if mode != AllRepositories && mode != AskRepositories {
		return State{}, errors.New("repository mode must be all or ask")
	}
	return update(path, func(state *State) error {
		if !firstChoice || state.RepositoryMode == "" {
			state.RepositoryMode = mode
		}
		return nil
	})
}

func DecideRepository(path, repository string, enabled bool) (State, error) {
	if repository == "" {
		return State{}, errors.New("missing repository identity")
	}
	operation := "disable"
	if enabled {
		operation = "enable"
	}
	return setRule(path, repository, operation, 0, true)
}

func setRule(path, repository, operation string, duration time.Duration, firstChoice bool) (State, error) {
	if repository != "" && !ValidID(repository) {
		return State{}, errors.New("invalid repository identity")
	}
	return update(path, func(state *State) error {
		now := time.Now()
		if firstChoice && state.Check(repository, now).Status != "approval_required" {
			return nil
		}
		rule := state.Global
		if repository != "" {
			rule = state.Repositories[repository]
		}
		switch operation {
		case "enable":
			rule = Rule{Enabled: repository != "" && state.RepositoryMode == AskRepositories}
		case "disable":
			rule = Rule{Disabled: true}
		case "snooze":
			if duration <= 0 || duration > 24*time.Hour {
				return errors.New("snooze duration must be positive and at most 24h")
			}
			rule.Until = now.UTC().Add(duration)
		default:
			return errors.New("unsupported control operation")
		}
		if repository == "" {
			state.Global = rule
		} else if operation == "enable" && !rule.Enabled {
			delete(state.Repositories, repository)
		} else {
			// Expired one-off snoozes should not consume repository slots.
			for id, item := range state.Repositories {
				if !item.Disabled && !item.Enabled && !now.Before(item.Until) {
					delete(state.Repositories, id)
				}
			}
			if _, exists := state.Repositories[repository]; !exists && len(state.Repositories) >= MaxRepositories {
				return errors.New("repository control limit reached")
			}
			state.Repositories[repository] = rule
		}
		return nil
	})
}

func update(path string, change func(*State) error) (State, error) {
	var result State
	err := edit.UpdatePrivate(path, func(data []byte) ([]byte, error) {
		state, err := Decode(data)
		if err != nil {
			return nil, err
		}
		if err := change(&state); err != nil {
			return nil, err
		}
		result = state
		return json.Marshal(state)
	})
	return result, err
}

// IsMissing is used by doctor to distinguish first-run defaults from corruption.
func IsMissing(path string) bool { _, err := os.Stat(path); return os.IsNotExist(err) }
