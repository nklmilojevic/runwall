package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/spf13/cobra"

	"github.com/nklmilojevic/runwall/internal/cli/auth"
	"github.com/nklmilojevic/runwall/internal/cli/config"
	"github.com/nklmilojevic/runwall/internal/cli/ghclient"
	"github.com/nklmilojevic/runwall/internal/cli/state"
	"github.com/nklmilojevic/runwall/internal/cli/tui"
)

// version is set at build time with -ldflags "-X main.version=…".
var version = "dev"

type rootFlags struct {
	configPath  string
	filterName  string
	accounts    []string
	refreshSecs int
	logPath     string
	logLevel    string
	demo        bool
}

func main() {
	if err := newRootCmd().Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func newRootCmd() *cobra.Command {
	var flags rootFlags

	root := &cobra.Command{
		Use:           "runwall-cli",
		Short:         "Keyboard-driven TUI for GitHub pull requests and Actions runs",
		Long:          "runwall-cli is a keyboard-driven terminal interface for reviewing and merging GitHub pull requests and inspecting live GitHub Actions workflow runs and logs.",
		SilenceUsage:  true,
		SilenceErrors: true,
		Version:       version,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runTUI(cmd.Context(), flags)
		},
	}

	root.PersistentFlags().StringVar(&flags.configPath, "config", "", "config file (overrides $RUNWALL_CONFIG and ~/.config/runwall/config.toml)")
	root.PersistentFlags().StringSliceVarP(&flags.accounts, "account", "a", nil, "only show repos owned by these GitHub accounts (overrides github.accounts; comma-separated or repeatable)")
	root.Flags().StringVar(&flags.filterName, "filter", "", "open on this tab instead of the first")
	root.Flags().IntVar(&flags.refreshSecs, "refresh-secs", 0, "override refresh interval in seconds (minimum 30)")
	root.Flags().StringVar(&flags.logPath, "log", "", "write log to this file instead of the state directory")
	root.Flags().StringVar(&flags.logLevel, "log-level", "info", "log level: debug, info, warn or error")
	root.Flags().BoolVar(&flags.demo, "demo", false, "run with sample PRs, runs, and job logs (no GitHub auth required)")

	root.AddCommand(
		newInitConfigCmd(&flags),
		newCheckCmd(&flags),
		newSchemaCmd(),
		newCompletionCmd(),
	)
	return root
}

func runTUI(ctx context.Context, flags rootFlags) error {
	if flags.refreshSecs != 0 && flags.refreshSecs < config.MinRefreshSecs {
		return fmt.Errorf("--refresh-secs must be at least %d, got %d", config.MinRefreshSecs, flags.refreshSecs)
	}
	lvl, err := state.ParseLogLevel(flags.logLevel)
	if err != nil {
		return err
	}

	paths, err := config.ResolvePaths(flags.configPath, os.Getenv)
	if err != nil {
		return err
	}
	explicit := flags.configPath != "" || os.Getenv("RUNWALL_CONFIG") != ""
	cfg, err := config.Load(paths.ConfigPath, explicit)
	if err != nil {
		return err
	}
	if len(flags.accounts) > 0 {
		cfg.GitHub.Accounts = flags.accounts
	}

	if flags.filterName != "" && !hasFilter(cfg.Filters, flags.filterName) {
		return fmt.Errorf("--filter %q does not match any configured tab", flags.filterName)
	}

	logPath := flags.logPath
	if logPath == "" && !flags.demo {
		logPath = filepath.Join(paths.StateDir, "runwall-cli.log")
	}
	logBuf := state.NewLogBuffer(logPath, lvl)
	defer logBuf.Close()

	for _, w := range cfg.Warnings {
		logBuf.Warnf("%s", w)
	}

	var (
		prov   ghclient.Provider
		viewer ghclient.ViewerInfo
	)
	if flags.demo {
		dp := ghclient.NewDemoProvider(time.Now())
		dp.SetAccounts(cfg.GitHub.Accounts)
		prov = dp
		viewer, _ = prov.Viewer(ctx)
		logBuf.Infof("started in demo mode as @%s", viewer.Login)
	} else {
		tok, err := auth.Resolve(ctx, cfg.GitHub, os.Getenv, nil)
		if err != nil {
			return err
		}
		logBuf.Infof("authenticated via %s (host %s)", tok.Source, cfg.GitHub.Host)
		client, err := ghclient.New(cfg.GitHub.Host, tok.Token, time.Duration(cfg.GitHub.TimeoutSecs)*time.Second, cfg.GitHub.MaxConcurrentRequests)
		if err != nil {
			return err
		}
		client.SetAccounts(cfg.GitHub.Accounts)
		vctx, cancel := context.WithTimeout(ctx, time.Duration(cfg.GitHub.TimeoutSecs)*time.Second)
		v, verr := client.Viewer(vctx)
		cancel()
		if verr != nil {
			return fmt.Errorf("verify GitHub token (%s): %w", tok.Source, verr)
		}
		prov, viewer = client, v
		logBuf.Infof("signed in as @%s (rate %d/%d)", viewer.Login, viewer.RateLimit.Remaining, viewer.RateLimit.Limit)
	}

	var cache *state.DiskCache
	var activity *state.ActivityFeed
	if !flags.demo {
		cache = state.NewDiskCache(paths.CacheDir)
		activity = state.LoadActivityFeed(paths.StateDir)
	}

	model := tui.New(tui.Options{
		Config:        cfg,
		ConfigPath:    paths.ConfigPath,
		ExplicitCfg:   explicit,
		InitialFilter: flags.filterName,
		RefreshSecs:   flags.refreshSecs,
		Demo:          flags.demo,
		Provider:      prov,
		Viewer:        viewer,
		Cache:         cache,
		Activity:      activity,
		Log:           logBuf,
	})

	p := tea.NewProgram(model)
	_, err = p.Run()
	return err
}

func hasFilter(filters []config.FilterConfig, name string) bool {
	for _, f := range filters {
		if strings.EqualFold(f.Name, name) {
			return true
		}
	}
	return false
}

func newInitConfigCmd(flags *rootFlags) *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "init-config",
		Short: "Write a commented starter config.toml",
		RunE: func(_ *cobra.Command, _ []string) error {
			paths, err := config.ResolvePaths(flags.configPath, os.Getenv)
			if err != nil {
				return err
			}
			if !force {
				if _, err := os.Stat(paths.ConfigPath); err == nil {
					return fmt.Errorf("%s already exists (pass --force to overwrite)", paths.ConfigPath)
				}
			}
			if err := os.MkdirAll(filepath.Dir(paths.ConfigPath), 0o700); err != nil {
				return err
			}
			if err := os.WriteFile(paths.ConfigPath, []byte(config.DefaultTemplate), 0o600); err != nil {
				return err
			}
			fmt.Printf("Wrote starter config to %s\n", paths.ConfigPath)
			return nil
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "overwrite an existing config file")
	return cmd
}

func newCheckCmd(flags *rootFlags) *cobra.Command {
	var offline bool
	cmd := &cobra.Command{
		Use:   "check",
		Short: "Validate config, GitHub token (including gh CLI auth), and connectivity",
		RunE: func(cmd *cobra.Command, _ []string) error {
			paths, err := config.ResolvePaths(flags.configPath, os.Getenv)
			if err != nil {
				return err
			}
			explicit := flags.configPath != "" || os.Getenv("RUNWALL_CONFIG") != ""
			cfg, err := config.Load(paths.ConfigPath, explicit)
			if err != nil {
				return err
			}
			if len(flags.accounts) > 0 {
				cfg.GitHub.Accounts = flags.accounts
			}
			if cfg.FilePath != "" {
				fmt.Printf("Config:  OK (%s)\n", cfg.FilePath)
			} else {
				fmt.Printf("Config:  OK (built-in defaults; no file at %s)\n", paths.ConfigPath)
			}
			if len(cfg.GitHub.Accounts) > 0 {
				fmt.Printf("Accounts:%s\n", " "+strings.Join(cfg.GitHub.Accounts, ", "))
			}
			fmt.Printf("Tabs:    %d configured (", len(cfg.Filters))
			names := make([]string, len(cfg.Filters))
			for i, f := range cfg.Filters {
				names[i] = fmt.Sprintf("%s:%s", f.Name, f.Kind)
			}
			fmt.Printf("%s)\n", strings.Join(names, ", "))
			fmt.Printf("Skin:    %s\n", cfg.Skin.Name)
			for _, w := range cfg.Warnings {
				fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
			}

			if offline {
				fmt.Println("Network: skipped (--offline)")
				return nil
			}
			tok, err := auth.Resolve(cmd.Context(), cfg.GitHub, os.Getenv, nil)
			if err != nil {
				return err
			}
			fmt.Printf("Token:   OK (%s)\n", tok.Source)
			client, err := ghclient.New(cfg.GitHub.Host, tok.Token, time.Duration(cfg.GitHub.TimeoutSecs)*time.Second, cfg.GitHub.MaxConcurrentRequests)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), time.Duration(cfg.GitHub.TimeoutSecs)*time.Second)
			defer cancel()
			v, err := client.Viewer(ctx)
			if err != nil {
				return fmt.Errorf("connect to %s: %w", cfg.GitHub.Host, err)
			}
			fmt.Printf("GitHub:  OK (@%s on %s, rate limit %d/%d)\n", v.Login, cfg.GitHub.Host, v.RateLimit.Remaining, v.RateLimit.Limit)
			return nil
		},
	}
	cmd.Flags().BoolVar(&offline, "offline", false, "validate config without resolving a token or contacting GitHub")
	return cmd
}

func newSchemaCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "schema",
		Short: "Print the JSON Schema for config.toml",
		RunE: func(_ *cobra.Command, _ []string) error {
			b, err := config.JSONSchema()
			if err != nil {
				return err
			}
			_, err = os.Stdout.Write(b)
			return err
		},
	}
}

func newCompletionCmd() *cobra.Command {
	return &cobra.Command{
		Use:       "completion [bash|zsh|fish|powershell]",
		Short:     "Print shell completion script",
		Args:      cobra.ExactArgs(1),
		ValidArgs: []string{"bash", "zsh", "fish", "powershell"},
		RunE: func(cmd *cobra.Command, args []string) error {
			root := cmd.Root()
			switch args[0] {
			case "bash":
				return root.GenBashCompletionV2(os.Stdout, true)
			case "zsh":
				return root.GenZshCompletion(os.Stdout)
			case "fish":
				return root.GenFishCompletion(os.Stdout, true)
			case "powershell":
				return root.GenPowerShellCompletionWithDesc(os.Stdout)
			default:
				return errors.New("unsupported shell: use bash, zsh, fish or powershell")
			}
		},
	}
}
