# simple-msd

Download a file from one or more HTTP(S) mirrors. Requires Go 1.22 or later.

```sh
go build .
./simple-msd --help
./simple-msd --url https://mirror.example.org/image.iso \
  --url https://downloads.example.org/image.iso
```

Repeat `--url` (`-u`) for mirrors serving the **same file**. Sources must answer
`HEAD` with a `Content-Length`; mirrors whose sizes differ from the first
usable source are skipped. If no mirror advertises byte ranges, simple-msd
downloads the file in a single request.

| Option | Behavior |
| --- | --- |
| `--split N`, `-s N` | Use up to `N` concurrent chunks (default: 5). |
| `--min-split-size BYTES`, `-k BYTES` | Only split when each chunk can be at least this large (default: 20 MiB). For 10 MiB, use `10485760`. |
| `--single-bar`, `-b` | Show one total progress bar instead of one per chunk. |

Progress and status appear on stderr. When stderr is redirected or `TERM=dumb`,
only plain status lines are printed. Press Ctrl+C to cancel a download.

The file is saved in the current directory. An existing file with the same name
is replaced only after the new download succeeds. Interrupted or failed
downloads do not leave a partial destination file.

## Development

Run `go test ./...`. The `core` package probes sources and transfers chunks
without writing terminal output. The CLI handles flags, progress, and messages.

## Releases

Push a version tag such as `v1.0.0` to run the release workflow. It runs the
test suite, builds Linux (amd64, arm64), macOS (amd64, arm64), and Windows
(amd64) archives, and publishes them with a `SHA256SUMS` file on the matching
GitHub release.
