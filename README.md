# notizen

Personal notes and diary manager for the command line.

## Prerequisites

- Go 1.27+ to build from source
- git is required for `commit` and `link`
- rsync for `sync`

## Installation

### Pre-built binaries

Grab a tarball from [GitHub Releases](https://github.com/peacock0803sz/notizen/releases) (linux and darwin, amd64 and arm64), extract it, and drop the binary into your `$PATH`:

```sh
tar xzf notizen-darwin-arm64.tar.gz
mv notizen-darwin-arm64 /usr/local/bin/notizen
```

### Build from source

```sh
go install github.com/peacock0803sz/notizen/cmd/notizen@latest
```

## Quick Start

```sh
notizen diary      # create today's diary entry
notizen commit     # stage, commit, and push changes
notizen sync       # rsync source/ to a remote server
```

## Commands

### `notizen diary`

Creates today's diary entry at `<root>/source/Diaries/YYYY/MM/DD.md`, along with year and month directories and their index files.

| Flag | Description |
|------|-------------|
| `--no-mkdir` | Do not create missing directories |

### Global Flags

| Flag | Description |
|------|-------------|
| `--root` | Root directory for notizen data (default: `~/.notizen`) |

### `notizen commit`

Fetches from origin, pulls, stages everything under `source/`, commits with a timestamped message, and pushes. Does nothing when there are no changes.

### `notizen sync`

Rsyncs `source/` to a remote server.

| Flag | Description |
|------|-------------|
| `-s`, `--src` | Local source directory (default: `<root>/source`) |
| `-d`, `--dest` | Remote destination path (falls back to config) |
| `-n`, `--dry-run` | Preview without making changes |
| `--no-delete` | Keep remote files not present in source |
| `--no-recursive` | Non-recursive sync |

### `notizen link [repo-path]`

Keeps a repository's agent documents (spec-kit specs, superpowers design specs and plans) in notizen: the real directory lives in `source/Agents/<Category>/<owner>/<repo>/` and the repository gets a symlink to it, so every worktree of the repository shares the same documents and they are committed with the rest of `source/`.

It replaces the former `notizen specs` and `notizen superpowers` commands, which linked in the opposite direction (a symlink in notizen pointing at the repository) and generated index files. Symlinks they left under `source/Agents/` make `notizen link` fail for that owner name until they are removed.

| Path in the repository | Directory in notizen | Condition |
|------------------------|----------------------|-----------|
| `specs/` | `source/Agents/Specs/<owner>/<repo>/` | `.specify/` exists in the repository |
| `docs/superpowers/` | `source/Agents/Superpowers/<owner>/<repo>/` | always |

`repo-path` defaults to the current directory and may be any directory inside a git work tree; links are created in the root of that work tree. `<owner>/<repo>` comes from the `origin` remote (`https://host/owner/repo.git`, `ssh://git@host:2222/owner/repo.git`, `git@host:owner/repo.git`). An existing directory whose name differs only by case is reused.

The command is idempotent and meant for agent session-start hooks, for example `notizen link "$CLAUDE_PROJECT_DIR"`:

- Missing target directories are created; a link that already points at the target is left alone.
- A dangling symlink into `source/Agents/` (e.g. one left behind after the flat layout was migrated) is repointed.
- Real directories, files, symlinks pointing outside `source/Agents/`, and symlinks whose target still exists are never touched; the kind is skipped.
- Outside a git work tree, without a usable `origin` remote, or when `<root>/source` does not exist, it does nothing and exits 0. Unlike the other commands it never creates the root directory.

Only created and repointed links are printed. Add the linked paths to your global gitignore (`specs` and `docs/superpowers`, without a trailing slash, since a symlink is not a directory to git).

| Flag | Description |
|------|-------------|
| `-n`, `--name` | Override the auto-detected `owner/repo` |
| `-v`, `--verbose` | Also report unchanged and skipped links |

`scripts/migrate-agents-layout.sh` moves directories from the flat `source/Agents/<Category>/<repo>/` layout to `<owner>/<repo>/` and repoints existing repository symlinks. It only prints its plan unless `--apply` is given.

## Configuration

Reads `~/.config/notizen/config.toml`, or `$XDG_CONFIG_HOME/notizen/config.toml` if set.

```toml
root = "/data/my-notes"

[remote]
host = "example.com"
user = "deploy"
port = 22
key  = "/home/you/.ssh/id_ed25519"
path = "/var/www/notes"
```

The `root` key sets the notizen data directory (default: `~/.notizen`). Root directory precedence: `--root` flag > `NOTIZEN_ROOT` env var > config.toml `root` key > `~/.notizen`.

Environment variables take precedence over the config file:

| Variable | Field |
|----------|-------|
| `NOTIZEN_ROOT` | Root data directory |
| `NOTIZEN_REMOTE_HOST` | `host` |
| `NOTIZEN_REMOTE_USER` | `user` |
| `NOTIZEN_REMOTE_PORT` | `port` |
| `NOTIZEN_REMOTE_KEY` | `key` |
| `NOTIZEN_REMOTE_PATH` | `path` |

## Template Customization

Put override templates under `~/.config/notizen/templates/`. They take precedence over the built-in defaults.

Built-in templates:

- `diary/entry.md.tmpl` -- diary entry body
- `diary/index.md.tmpl` -- year and month index

## Directory Structure

The root directory defaults to `~/.notizen` but is configurable via `--root`, `NOTIZEN_ROOT`, or config.toml.

```
<root>/
  source/
    Diaries/
      YYYY/
        index.md
        MM/
          index.md
          DD.md
    Agents/
      Specs/
        <owner>/
          <repo>/     <- /path/to/repo/specs
      Superpowers/
        <owner>/
          <repo>/     <- /path/to/repo/docs/superpowers

~/.config/notizen/
  config.toml
  templates/
    diary/
```

## License

[MIT](LICENSE)
