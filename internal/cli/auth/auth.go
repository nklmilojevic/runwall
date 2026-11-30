// Package auth resolves a GitHub token from environment variables, a command,
// config, or the GitHub CLI (`gh auth token`).
package auth

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/nklmilojevic/runwall/internal/cli/config"
)

const commandTimeout = 10 * time.Second

// Result describes a resolved token and where it came from.
type Result struct {
	Token  string
	Source string
}

// Runner executes an external command and returns its stdout. Overridden in tests.
type Runner func(ctx context.Context, name string, args ...string) (string, error)

// Resolve obtains a GitHub token according to cfg.GitHub.Auth:
//
//   - "gh": runs `gh auth token` directly (with --hostname when host != github.com).
//   - "auto" (default): checks $RUNWALL_TOKEN, $GH_TOKEN, $GITHUB_TOKEN,
//     github.token_command, github.token, and finally falls back to `gh auth token`.
func Resolve(ctx context.Context, cfg config.GitHubConfig, getenv func(string) string, run Runner) (Result, error) {
	if run == nil {
		run = defaultRunner
	}
	if cfg.Auth == "gh" {
		tok, err := runGHAuthToken(ctx, cfg.Host, run)
		if err != nil {
			return Result{}, err
		}
		return Result{Token: tok, Source: ghSource(cfg.Host)}, nil
	}

	for _, envName := range []string{"RUNWALL_TOKEN", "GH_TOKEN", "GITHUB_TOKEN"} {
		if tok := strings.TrimSpace(getenv(envName)); tok != "" {
			return Result{Token: tok, Source: "$" + envName}, nil
		}
	}

	if cmd := strings.TrimSpace(cfg.TokenCommand); cmd != "" {
		tok, err := runShellCommand(ctx, cmd, run)
		if err != nil {
			return Result{}, fmt.Errorf("github.token_command failed: %w", err)
		}
		if tok == "" {
			return Result{}, errors.New("github.token_command returned an empty token")
		}
		return Result{Token: tok, Source: "github.token_command"}, nil
	}

	if tok := strings.TrimSpace(cfg.Token); tok != "" {
		return Result{Token: tok, Source: "github.token"}, nil
	}

	tok, err := runGHAuthToken(ctx, cfg.Host, run)
	if err != nil {
		return Result{}, fmt.Errorf("no GitHub token found (tried $RUNWALL_TOKEN, $GH_TOKEN, $GITHUB_TOKEN, config, and %s: %w)\n\nRun `gh auth login` or export GH_TOKEN to authenticate", ghSource(cfg.Host), err)
	}
	return Result{Token: tok, Source: ghSource(cfg.Host)}, nil
}

func ghSource(host string) string {
	if host != "" && !strings.EqualFold(host, "github.com") {
		return "gh auth token --hostname " + host
	}
	return "gh auth token"
}

func runGHAuthToken(ctx context.Context, host string, run Runner) (string, error) {
	args := []string{"auth", "token"}
	if host != "" && !strings.EqualFold(host, "github.com") {
		args = append(args, "--hostname", host)
	}
	tctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	out, err := run(tctx, "gh", args...)
	if err != nil {
		return "", err
	}
	tok := strings.TrimSpace(out)
	if tok == "" {
		return "", errors.New("gh auth token returned empty output (run `gh auth login`)")
	}
	return tok, nil
}

func runShellCommand(ctx context.Context, command string, run Runner) (string, error) {
	tctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	out, err := run(tctx, "sh", "-c", command)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

func defaultRunner(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return "", fmt.Errorf("%w: %s", err, msg)
		}
		return "", err
	}
	return stdout.String(), nil
}
