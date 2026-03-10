# MuxGO

`MuxGO` is a small Go launcher for a WSL-friendly `tmux` workspace.

It creates:

- a `work` tab with `codex` on top and a normal shell on the bottom
- a `git` tab with a read-only preview pane on the left and `lazygit` on the right

When you press `e` on a file in `lazygit`, MuxGO opens the whole repo in VS Code, focuses the selected file, and keeps the preview pane focused on the most recently opened file.

The preview pane is rendered by the Go binary itself and uses `lipgloss` styling so it stays lightweight but still looks deliberate in a terminal.

## Requirements

- `tmux`
- `git`
- `codex`
- `lazygit`
- `code` in WSL PATH

## Run

From inside a git repository:

```bash
go run ./cmd/muxgo
```

Optional flags:

```bash
go run ./cmd/muxgo --session my-workspace
go run ./cmd/muxgo --dir /path/to/repo
go run ./cmd/muxgo --no-attach
```

Print the embedded build version:

```bash
go run ./cmd/muxgo --version
```

Or install the named command once and use it directly:

```bash
go install ./cmd/muxgo
muxgo --version
muxgo
```

## Developer workflow

If you use [`task`](https://taskfile.dev/), the common loops are already wired:

```bash
task build
task test
task smoke
task install
task run -- --dir /path/to/repo
```

For a release snapshot archive:

```bash
task snapshot
```

Tagged pushes like `v0.1.0` are packaged automatically through GitHub Actions and GoReleaser so users can download archives straight from Releases.

## Notes

- Session names default to the repo name plus a short hash.
- Re-running the command attaches to the existing session instead of creating a duplicate.
- The helper binary and per-session lazygit config live under `~/.cache/muxgo/`.
- Release archives are defined in [`.goreleaser.yml`](/home/cpoulin/sidejob/MuxGO/.goreleaser.yml).
