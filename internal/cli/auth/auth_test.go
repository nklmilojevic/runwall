package auth

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/nklmilojevic/runwall/internal/cli/config"
)

func TestResolvePrecedenceAndGHFallback(t *testing.T) {
	envMap := func(m map[string]string) func(string) string {
		return func(k string) string { return m[k] }
	}

	t.Run("prefers RUNWALL_TOKEN over GH_TOKEN and gh", func(t *testing.T) {
		res, err := Resolve(context.Background(), config.GitHubConfig{Host: "github.com", Auth: "auto"},
			envMap(map[string]string{"RUNWALL_TOKEN": "tok-rw", "GH_TOKEN": "tok-gh"}), nil)
		if err != nil {
			t.Fatal(err)
		}
		if res.Token != "tok-rw" || res.Source != "$RUNWALL_TOKEN" {
			t.Fatalf("got %+v", res)
		}
	})

	t.Run("uses token_command when env vars unset", func(t *testing.T) {
		var gotName string
		var gotArgs []string
		res, err := Resolve(context.Background(), config.GitHubConfig{
			Host: "github.com", Auth: "auto", TokenCommand: "echo secret",
		}, envMap(nil), func(_ context.Context, name string, args ...string) (string, error) {
			gotName, gotArgs = name, args
			return "cmd-token\n", nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if res.Token != "cmd-token" || res.Source != "github.token_command" {
			t.Fatalf("got %+v", res)
		}
		if gotName != "sh" || !slices.Equal(gotArgs, []string{"-c", "echo secret"}) {
			t.Fatalf("unexpected runner call: %s %v", gotName, gotArgs)
		}
	})

	t.Run("falls back to gh auth token", func(t *testing.T) {
		var gotName string
		var gotArgs []string
		res, err := Resolve(context.Background(), config.GitHubConfig{Host: "github.com", Auth: "auto"},
			envMap(nil), func(_ context.Context, name string, args ...string) (string, error) {
				gotName, gotArgs = name, args
				return "gho_from_cli\n", nil
			})
		if err != nil {
			t.Fatal(err)
		}
		if res.Token != "gho_from_cli" || res.Source != "gh auth token" {
			t.Fatalf("got %+v", res)
		}
		if gotName != "gh" || !slices.Equal(gotArgs, []string{"auth", "token"}) {
			t.Fatalf("unexpected gh call: %s %v", gotName, gotArgs)
		}
	})

	t.Run("passes hostname to gh for GHES and honors auth=gh over env", func(t *testing.T) {
		var gotArgs []string
		res, err := Resolve(context.Background(), config.GitHubConfig{Host: "ghe.example.com", Auth: "gh"},
			envMap(map[string]string{"GH_TOKEN": "ignored"}), func(_ context.Context, _ string, args ...string) (string, error) {
				gotArgs = args
				return "ghe_tok\n", nil
			})
		if err != nil {
			t.Fatal(err)
		}
		if res.Token != "ghe_tok" {
			t.Fatalf("got %+v", res)
		}
		if !slices.Equal(gotArgs, []string{"auth", "token", "--hostname", "ghe.example.com"}) {
			t.Fatalf("unexpected args: %v", gotArgs)
		}
	})

	t.Run("returns actionable error when gh fails", func(t *testing.T) {
		_, err := Resolve(context.Background(), config.GitHubConfig{Host: "github.com", Auth: "auto"},
			envMap(nil), func(_ context.Context, _ string, _ ...string) (string, error) {
				return "", errors.New("not logged in")
			})
		if err == nil {
			t.Fatal("expected error")
		}
	})
}
