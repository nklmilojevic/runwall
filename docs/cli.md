# runwall-cli

A keyboard-driven TUI for GitHub pull requests and live GitHub Actions workflow runs, inspired by [mrq](https://github.com/flou/mrq).

## Quick start

`runwall-cli` uses your existing GitHub CLI (`gh`) authentication automatically — no config file required to get started.

### Install

```sh
# With Nix flakes (run directly or install into your profile)
nix run github:nklmilojevic/runwall#runwall-cli
nix profile install github:nklmilojevic/runwall#runwall-cli

# Or with Go
go install github.com/nklmilojevic/runwall/cmd/runwall-cli@latest

# Or download a prebuilt binary archive from GitHub Releases, or build from checkout
just build-cli
```

In a NixOS / Home Manager / nix-darwin flake, add `github:nklmilojevic/runwall` as an input and use `inputs.runwall.packages.${system}.runwall-cli` (or `inputs.runwall.overlays.default`). The Nix package includes shell completions for bash, zsh, and fish.

### Run

```sh
# Try offline with sample PRs, runs, kritika findings, and job logs
runwall-cli --demo

# Verify auth (uses `gh auth token` automatically) and config
runwall-cli check

# Launch the TUI (or restrict to one GitHub account)
runwall-cli
runwall-cli --account your-login
```

To customize tabs, columns, themes, notifications, or key bindings:

```sh
runwall-cli init-config   # writes ~/.config/runwall/config.toml
runwall-cli check         # validates config and connectivity
```

## Authentication

With `github.auth = "auto"` (the default), `runwall-cli` resolves your GitHub token from the first source that succeeds:

1. `$RUNWALL_TOKEN`
2. `$GH_TOKEN`
3. `$GITHUB_TOKEN`
4. `github.token_command` in `config.toml` (10s timeout)
5. `github.token` in `config.toml` (warns if file permissions are wider than `0600`)
6. `gh auth token` (automatically passes `--hostname <host>` for GitHub Enterprise Server)

Set `github.auth = "gh"` to always authenticate via `gh auth token` and ignore environment variables.

## Tabs (`[[filter]]`)

Without a config file, `runwall-cli` opens four tabs:

1. **All PRs** (`scope = "writable"`, all open PRs in every non-archived repository you can push to — matching Runwall's `/pulls` page, including Renovate/Dependabot and teammate PRs)
2. **Waiting** (`scope = ["review_requested", "assigned", "!authored"]`)
3. **Authored** (`scope = "authored"`)
4. **Runs** (`kind = "runs"`, auto-discovers the current git repository, PR repositories, and your recently pushed writable repositories)

Add custom `[[filter]]` blocks to `~/.config/runwall/config.toml`. Each block becomes a tab reachable with `1`..`9`:

```toml
[[filter]]
name = "All PRs"
scope = "writable"

[[filter]]
name = "Needs Me"
scope = ["review_requested", "assigned", "!authored"]

[[filter]]
name = "Ready to Ship"
scope = "org"
path = "acme"
ready_only = true
kritika_pass = true
labels = ["!wip"]

[[filter]]
name = "Failing CI"
kind = "runs"
org = "acme"
run_status = "failure"
default_branch_only = true
```

### Restricting to specific accounts (like Runwall's `ALLOWED_ACCOUNTS`)

If your `gh` account has write access to work organizations and you only want personal (or specific org) repositories:

```sh
# One-off via CLI flag
runwall-cli --account your-login
```

Or persist it in `~/.config/runwall/config.toml`:

```toml
[github]
accounts = ["your-login"]
```

You can also scope individual tabs with `owners = ["your-login"]`.

### PR scopes (`kind = "prs"`, default)

- User-rooted (combinable in a list): `writable` (all open PRs across every non-archived repo you can push to), `review_requested`, `assigned`, `authored`, `involved`, `mentions`
- Search-rooted (single scope): `org` (requires `path = "my-org"`), `user` (requires `path = "my-login"`), `repo` (requires `path = "owner/repo"`), `search`
- Exclusions: `!authored`, `!assigned`, `!review_requested`

Narrowing keys: `state` (`open`, `merged`, `closed`, `all`), `labels` (`!label` excludes), `author`, `assignee`, `reviewer`, `has_reviewer`, `base_branch`, `milestone`, `updated_after_days`, `ready_only`, `kritika_pass`, `query`, `show_drafts`, `columns`, `sort`, `notify`, `max_results`.

### Runs tabs (`kind = "runs"`)

Filter keys: `repos`, `org`, `branch`, `event`, `run_status` (`active`, `queued`, `in_progress`, `failure`, `success`, `cancelled`, `stuck`), `workflow`, `actor`, `default_branch_only`, `include_bots`, `limit`.

## Key bindings

| Key                                           | Action                                                                                  |
| --------------------------------------------- | --------------------------------------------------------------------------------------- |
| `j` / `k`, `↑` / `↓`                          | Move down / up                                                                          |
| `Ctrl-D` / `Ctrl-U`, `Ctrl-F` / `Ctrl-B`      | Half / full page scroll                                                                 |
| `g` / `Shift-G`                               | First / last row                                                                        |
| `1`..`9`, `[` / `]`, `Tab` / `Shift-Tab`, `f` | Switch tabs                                                                             |
| `d`                                           | Details popup (PR checks & kritika findings, or Run jobs, steps & annotations)          |
| `Shift-C`                                     | PR comments & inline review threads popup                                               |
| `l`                                           | Job log viewer (jumps straight to the first error; `n`/`N` jump between errors)         |
| `Space` / `Shift-V` / `Ctrl-X`                | Select PR / select all ready PRs / clear selection                                      |
| `m` / `Shift-M`                               | Merge / enable auto-merge on selected or current PR (with confirmation & method picker) |
| `e` / `Shift-E` / `c`                         | Re-run failed jobs / re-run all jobs / cancel active run (with confirmation)            |
| `o` / `Enter`                                 | Open PR or workflow run in browser                                                      |
| `p` / `Shift-O` / `Shift-D`                   | Open checks / repository / PR files diff in browser                                     |
| `y` / `Shift-Y`                               | Copy URL / branch name                                                                  |
| `/` / `Esc`                                   | Filter rows in current tab / clear filter or close popup                                |
| `w` / `Ctrl-A`                                | Toggle wide columns / toggle drafts                                                     |
| `Shift-P` / `Shift-K`                         | Toggle ready-to-merge only / toggle Kritika 5/5 on head only                            |
| `Shift-S` / `Shift-I`                         | Choose sort column / invert sort order                                                  |
| `Ctrl-T`                                      | Switch color skin with live preview                                                     |
| `r` / `Ctrl-R` / `Shift-R`                    | Refresh current tab / refresh all tabs / reload config                                  |
| `Shift-A` / `Shift-L` / `?`                   | Activity feed / internal logs / key help & legend                                       |
| `q` / `Ctrl-C`                                | Quit                                                                                    |

## CLI reference

```sh
runwall-cli [--config PATH] [--account LOGIN] [--filter NAME] [--refresh-secs SECS] [--log PATH] [--log-level LEVEL] [--demo]
runwall-cli init-config [--force]
runwall-cli check [--offline] [--account LOGIN]
runwall-cli schema > config.schema.json
runwall-cli completion <bash|zsh|fish|powershell>
```
