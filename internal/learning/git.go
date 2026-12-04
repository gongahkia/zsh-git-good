package learning

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"

	"github.com/gongahkia/zsh-git-good/internal/config"
)

const maxGitMetadata = 32 * 1024

// MatchRepositoryStyle uses a majority of at least three recent subjects.
// A tie or sparse history leaves that part of the configured style in place.
func MatchRepositoryStyle(ctx context.Context, cwd string, policy config.RepositoryPolicy) (config.RepositoryPolicy, int) {
	stats, err := Historical(ctx, cwd)
	if err != nil || stats.Samples < 3 {
		return policy, 0
	}
	if stats.Conventional*2 > stats.Samples {
		scoped := 0
		for _, count := range stats.Scopes {
			scoped += count
		}
		policy.Convention = config.ConventionTypeOnly
		if scoped*2 > stats.Conventional {
			policy.Convention = config.ConventionConventional
		}
	} else if stats.Conventional*2 < stats.Samples {
		policy.Convention = config.ConventionPlain
	}
	if stats.Lowercase*2 > stats.Samples {
		policy.Capitalization = "lower"
	} else if stats.Lowercase*2 < stats.Samples {
		policy.Capitalization = "sentence"
	}
	return policy, stats.Samples
}

// Historical reads a bounded local commit-metadata sample and immediately
// reduces it to aggregate style statistics. No subject or body is persisted.
func Historical(ctx context.Context, cwd string) (Stats, error) {
	output, err := gitOutput(ctx, cwd, maxGitMetadata, "log", "-z", "-n", "64", "--format=%s%x00%b")
	if err != nil {
		return Stats{}, err
	}
	parts := strings.Split(string(output), "\x00")
	stats := emptyStats()
	for index := 0; index+1 < len(parts); index += 2 {
		subject, body := parts[index], parts[index+1]
		if subject == "" || len(subject) > 200 || strings.ContainsAny(subject, "\r\n") {
			continue
		}
		add(&stats, Observation{Subject: subject, HasBody: strings.TrimSpace(body) != "", Origin: UserAuthored})
	}
	return stats, nil
}

// LatestCommit returns only the final local commit metadata needed to update a
// profile. Callers must reduce it immediately and must not persist the strings.
func LatestCommit(ctx context.Context, cwd string) (string, bool, error) {
	output, err := gitOutput(ctx, cwd, 4096, "log", "-1", "--format=%s%x00%b")
	if err != nil {
		return "", false, err
	}
	parts := strings.SplitN(string(output), "\x00", 2)
	if len(parts) != 2 || parts[0] == "" {
		return "", false, fmt.Errorf("latest Git commit has no subject")
	}
	return parts[0], strings.TrimSpace(parts[1]) != "", nil
}

// RemoteHash derives a comparison value for explicit clone-sharing checks. It
// strips userinfo, queries, and fragments before hashing and never stores the
// remote value itself.
func RemoteHash(ctx context.Context, cwd string) (string, error) {
	output, err := gitOutput(ctx, cwd, 4096, "remote", "get-url", "origin")
	if err != nil {
		return "", err
	}
	remote := strings.TrimSpace(string(output))
	if remote == "" {
		return "", fmt.Errorf("origin remote is unavailable")
	}
	return RemoteDigest(remote), nil
}

func gitOutput(ctx context.Context, cwd string, maximum int64, arguments ...string) ([]byte, error) {
	command := exec.CommandContext(ctx, "git", append([]string{"-C", cwd}, arguments...)...)
	stdout, err := command.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := command.Start(); err != nil {
		return nil, err
	}
	output, readErr := io.ReadAll(io.LimitReader(stdout, maximum+1))
	if len(output) > int(maximum) {
		_ = command.Process.Kill()
		_ = command.Wait()
		return nil, fmt.Errorf("git metadata exceeds %d bytes", maximum)
	}
	waitErr := command.Wait()
	if readErr != nil {
		return nil, readErr
	}
	if waitErr != nil {
		return nil, fmt.Errorf("read Git metadata: %w", waitErr)
	}
	return output, nil
}
