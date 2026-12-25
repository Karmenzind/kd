# AGENTS.md

## Working agreements

- On Windows, prefer PowerShell with `pwsh -NoProfile` for scripts and commands. On Linux and macOS, use the available native shell.
- Prefer `pnpm` if Node.js tooling is introduced. Ask before adding any new production dependency.
- Keep reusable device and OS configuration scripts in `~/Workspace/dotfiles-and-scripts`. Keep generated reports, logs, state, caches, and other runtime output outside that repository.
- The project evolves continuously. When a change materially alters repository structure, workflows, compatibility assumptions, or other durable facts, update `AGENTS.md` as part of the same work so it remains accurate; keep additions concise and avoid documenting temporary implementation details.
- The project primarily serves Chinese-speaking users, so user-facing UI text should be in Chinese. Keep it concise and use English only where useful.
- Developer-facing content may use English, including internal output, logs, daemon output, configuration language, and code comments.

## Project overview

`kd` is a small, cross-platform command-line dictionary distributed as a single binary. It looks up words and long text, uses a local SQLite cache, and delegates online queries to a localhost daemon. It also contains optional TTS, self-update, paging, logging, and shell-completion features.

- Module: `github.com/Karmenzind/kd`
- Go version: `go.mod` declares `go 1.27.0` as the minimum. CI and release workflows install the latest 1.27 patch release (`go-version: '1.27.x'` with `check-latest: true`); `scripts/Dockerfile-build` and container checks use `golang:1.27` images, and local verification should use the latest 1.27 patch too. Go 1.27.1 miscounts statements in coverage profiles, so do not compare coverage numbers taken with it. When moving to a new Go minor version, update `go.mod`, every workflow, and `scripts/Dockerfile-build` together.
- CLI entry point: `cmd/kd/kd.go`. `cmd/kd` has several source files, so build and run the package (`go run ./cmd/kd`), not the single file `cmd/kd/kd.go`.
- CLI framework: `github.com/urfave/cli/v3`; construct a fresh root `cli.Command` for tests and keep framework types inside `cmd/kd`.
- Auxiliary TTS test program: `cmd/ttstest/main.go`
- The SQLite driver is the pure-Go `modernc.org/sqlite`; builds and cross-builds must keep `CGO_ENABLED=0` and require no C compiler.

## Design philosophy

- Prefer simplicity over flexibility, readable direct code over abstraction, and long-term maintenance cost over theoretical extensibility.
- Use the standard library first. Add a dependency only for a clear technical reason that outweighs its ongoing update, security, binary-size, and compatibility costs.
- Do not turn `kd` into a general platform. Avoid frameworks, plugin systems, dependency-injection machinery, and layers that do not solve a current concrete problem.
- Add configuration, persistent state, top-level commands, and background behavior sparingly because each becomes a compatibility and maintenance obligation. Do not add another background service alongside the existing narrowly scoped daemon.
- When several implementations are reasonable, choose the one with fewer concepts, less state, and lower long-term maintenance cost. Do not add a dependency merely to save a small amount of straightforward code.
- For this interactive CLI, prioritize startup latency, response time, and memory use. Measure before optimizing; do not trade away readability for unsupported micro-optimizations.

## Repository map

- `cmd/kd`: urfave/cli v3 root command, flags, startup, configuration wiring, and result presentation.
- `config`: TOML configuration defaults, loading, validation, and sample output.
- `internal/query.go` and `internal/server.go`: CLI-side query orchestration and the thin server entry point retained for compatibility.
- `internal/query`: cache and online query handling, Youdao response parsing, and output formatting.
- `internal/complete`: query-word completion candidates (fragments and whole words) from query history and the embedded word list `words_en.txt`, which `scripts/gen-wordlist.py` generates from wordfreq (CC BY-SA 4.0; keep the attribution header, and the README credit, when regenerating).
- `internal/ui`: delayed, TTY-only query progress rendering and terminal capability fallbacks; it must not contain query business logic.
- `internal/cache`: SQLite data, not-found data, and query counters.
- `internal/daemon`: daemon lifecycle, TCP client/server communication, runtime state, process discovery, and scheduled maintenance.
- `internal/model`: shared request, response, result, and runtime data structures.
- `internal/run`: runtime metadata, cache paths, and the fixed daemon port (`19707`).
- `internal/tts` and `internal/update`: optional speech and binary-update flows.
- `pkg`: focused filesystem, HTTP, terminal, process, string, and decoration helpers.
- `e2e`: opt-in end-to-end tests that run a built kd from real shells (see Testing).
- `scripts/build.sh`: release build logic used by GitHub Actions for Linux amd64/arm64, macOS amd64/arm64, and Windows amd64.
- `docs/testing.md`: how CI is laid out, local Linux and Arch verification, and traps met while writing the tests (including Windows `.bat` fakes). Read it before changing tests or workflows.

## Development workflow

Use repository-root package paths such as `./cmd/kd` for local builds.

```shell
go test -count=1 ./...
go vet ./...
gofmt -w path/to/changed.go
```

Build with `CGO_ENABLED=0`. On Unix use `CGO_ENABLED=0 go build -o build/kd ./cmd/kd`; in PowerShell set `$env:CGO_ENABLED = "0"` before running the equivalent `go build` command.

Before handing off a Go change, run `gofmt` on changed files and at least `go test ./...`. Run `go vet ./...` for changes beyond documentation. After a substantial change is pushed, inspect the GitHub Actions CI result across Linux, macOS, and Windows; investigate failures instead of assuming local success covers platform-specific behavior. The checked-in `Makefile` and release script assume Unix tools; prefer direct Go commands during cross-platform development on Windows.

`ci.yml` runs five jobs (Ubuntu with race and coverage, the coverage badge, macOS/Windows tests, cross-build, and an Arch Linux container that also builds and namcap-checks the `kd-bin` AUR package); `docs/testing.md` describes them. Windows-only test code is exercised only by Windows CI, so check that job after changing it.

Do not run `go mod tidy` merely as generic validation because it can rewrite module metadata. When dependency metadata intentionally changes, inspect both `go.mod` and `go.sum`. `anaskhan96/soup` stays on v1.2.5: its v2 tags lack the `/v2` module path, so Go cannot use them; `golang.org/x/net/html` underneath is pinned by kd's own `go.mod`. Prefer small, actively maintained libraries with stable APIs; avoid CGO, large transitive dependency trees, heavyweight frameworks, and dependencies that introduce background services.

## Testing and runtime side effects

Package initialization computes user-level runtime paths, and CLI startup (`runCLI`) creates the directories; `internal/cache` copies the `internal/run` paths at its own init, so changing `run.*` in a test does not redirect `cache.*`. On Windows and Linux these are under `~/.cache/kdcache`; on macOS they are under `~/Library/Caches/kdcache`. Windows configuration is read from `~/kd.toml`; Linux and macOS use `~/.config/kd.toml`.

- Coverage percentage is not a requirement. Write tests at a normal pace: add regression tests for changed behavior and failure modes, using table-driven tests where they improve clarity. The README badge shows total statement coverage measured on Ubuntu CI with `-coverpkg=./...`, excluding only `cmd/ttstest`, for information; do not exclude code from it merely because it is hard to test.
- Prefer the standard `testing` package, `t.TempDir`, `t.Setenv`, `httptest`, `net.Pipe`, and listeners on `127.0.0.1:0`. Do not add a test or mock framework for behavior the standard library can express clearly.
- Tests must not depend on execution order, the user's config or cache, real network services, a running daemon, or fixed port `19707`. Use a real temporary SQLite database instead of mocking `database/sql`.
- The one exception is `e2e/`, built only with the `e2e` tag (`go test -tags e2e -count=1 ./e2e`; without `-count=1` go test may replay a cached result instead of running it). It builds kd and runs it from every available shell (bash, zsh, fish, pwsh, and cmd on Windows) against the real daemon port and network, and simulates pressing Tab with kd's completion script loaded in bash, fish and pwsh. It must keep HOME/USERPROFILE/TMP isolated in a temporary directory, run shells and cases serially, stop any daemon it finds on the port before starting (but stop instead of touching a systemd-managed one), and check structure rather than exact dictionary text. On Windows it uses Git Bash, not the WSL `bash.exe`; zsh and fish are tested only on Linux and macOS; Windows PowerShell 5.1 is not supported. Set `KD_E2E_SHELLS` to make missing shells fail instead of skipping. kd refuses to run as root on Linux and macOS unless `KD_ALLOW_ROOT=1`, so in a container either run the tests as a non-root user or set `KD_ALLOW_ROOT=1`.
- Avoid `time.Sleep` in tests. Coordinate concurrency with channels, wait groups, contexts, or listener readiness, and run focused `go test -race` checks after changing concurrent cache or protocol code when the platform supports it.
- Running the CLI for a real query may create or restart a daemon, bind localhost port `19707`, write cache/database/log/runtime files, and make network requests.
- Update, TTS, configuration-generation/editing, daemon lifecycle, and release scripts have additional external side effects. Do not use them as routine smoke tests.
- Tests may really start, stop, and replace things only when the target is created by the test itself: its own child process, files under `t.TempDir()`, or a fake editor/pager/player placed on `PATH` or in an environment variable. Tests must not touch processes, files, or services they did not create (the user's daemon, real config and cache, systemd), and must not reach real external services outside `e2e/`. On Linux, stopping or restarting the daemon first asks `systemctl --user` about the `kd-server` unit, so tests reaching those paths must put a fake `systemctl` first on `PATH`; likewise `moveFile` in `internal/update` falls back to real `sudo mv`.

## Change guidance

### Cache and persisted data

- SQLite is a local optimization layer, not the source of truth. A missing or corrupt cache, or a recoverable database failure, should degrade to online lookup instead of preventing it.
- Downloaded data ZIPs are also optional cache inputs. Download or decompression failures must leave the current database untouched and must not stop the daemon or block online queries. The extracted file replaces the database only after `cache.ValidateDB` accepts it (SQLite header, `quick_check`, an `en` table), and `applyTempDB` puts the old database back if the replacement fails. After a failed round the job waits `dataZipRetryDelay` (one minute, doubling up to six hours) instead of trying again at the next 3-second check. On Windows `applyTempDB` closes and reopens the database while handlers query it, so `internal/cache` reads `LiteDB` through `currentDB` under `liteDBMu`.
- TTS audio uses opaque hashed filenames and atomic downloads. Its opportunistic cleanup runs at most once per 24 hours when TTS is used, respects `audio_cache_max_size_mb` (default 2048 MiB), and treats zero as no persistent audio cache; cleanup failures must not block playback.
- Keep long-text JSON cache updates serialized within the process and replace the cache file atomically. Do not reintroduce asynchronous truncate-and-rewrite behavior that lets readers observe partial files.
- Keep the schema simple. Do not add tables, indexes, or persistent metadata without a measured or otherwise explicit benefit.
- Preserve existing database files and cached data where practical. Changes to the SQLite driver, schema, time representation, or serialized formats require compatibility tests using data in the previous format and an explicit migration or fallback when needed.
- Treat the config file, cache database, serialized cache records, and daemon protocol as compatibility-sensitive public state. Never silently invalidate them.

### Cross-platform behavior

- Every feature must continue to support Linux, macOS, and Windows by default. Concentrate platform-specific behavior in focused helpers or platform files rather than scattering `runtime.GOOS` branches through business logic.
- Changes involving paths, processes, terminals, character encoding, shell invocation, or executable replacement must consider and verify every affected platform.
- Keep the single-binary, `CGO_ENABLED=0` distribution model. Do not edit generated binaries (`kd.exe`, release artifacts) or vendored code during normal source changes.

### CLI, errors, and logging

- Human-readable output is part of the public interface. Do not casually change wording, layout, colors, ordering, or add emoji; keep Chinese and English output concise and stylistically consistent.
- Keep dynamic query status on stderr and stop it before any final output. It must remain disabled for non-TTY, JSON, and other machine-readable paths; keep ANSI and animation details inside `internal/ui`.
- Keep flag behavior and help text together in `cmd/kd/kd.go`. When public behavior changes, update CLI help and README usage in the same change.
- Shell completion uses urfave/cli's completion request (`cmd/kd/completion.go`). Users get the scripts from `kd --completion <shell>`; urfave/cli's hidden completion command is named `_completion` because `kd completion` must keep looking up the word. kd ships its own scripts for all four shells (`cmd/kd/completion.{bash,zsh,fish,ps1}`): they send the words before the cursor plus the word being typed, keep kd's order, and add no space after a query-word fragment (a candidate standing for several words, whose description, a few of its words, starts with `+`; fish cannot avoid the space when one is picked from its menu). Candidates come from the query history, the embedded word list and the English words of the SQLite cache that start with the typed word (`cache.Words`, a primary-key range query per Tab, never a scan of the whole table), in that order. A whole word's description is its first cached paraphrase (`cache.Definitions`); both open the cache read-only, and completion never goes online. `completion_limit` (default 12) caps the candidates per Tab; the completion path reads that one key with `config.CompletionLimit`. The scripts send the word being typed after `word=` unless it is a flag (`typedWordMark`), even when it is empty; a request whose last word is neither marked nor a flag comes from an older script (or from PowerShell 7.0–7.2, which drops empty arguments) and gets no query words, since that word is a finished one. zsh's `_kd` must return 0 when it added a candidate, or zsh runs the next completer for the same Tab. Completing a flag must never run its action. Completion requests are answered in `runCLI` before the rest of config and logging, since the shell runs kd on every Tab (about 30 ms on Windows); keep that path free of them and of any database writes. Flags, flag values (themes from `decorate.Themes`, shell names) and English query words are completed. `kd --words` prints the same words, most likely first, each followed by a tab and its cached definition when there is one, for the optional fzf key bindings in the README; kd never detects or installs fzf.
- Keep CLI-only JSON fields out of cache and daemon serialization. Long-text JSON adds `q` (query) and `mt` (translation) in `cmd/kd`; query failures exit with status 1 after runtime cleanup.
- Return errors with useful context instead of panicking. User-facing errors should be concise, understandable, and actionable; degrade gracefully when the problem is recoverable.
- Log enough context to diagnose failures without flooding routine operation. Do not log configuration secrets, tokens, user queries, or other sensitive data unless the task explicitly requires it and the exposure is documented.
- Preserve the structured `component` field so daemon/server logs use `component=server` and CLI logs use `component=client`.

### Configuration, daemon, and releases

- `parseConfig` fills fields from their `default` tags first and then decodes the file with `BurntSushi/toml`, so values written explicitly as `false` or `0` survive; keep that order. `InitConfig` recognizes syntax and type errors by the `toml` prefix of the decoder's error. `config/testdata/compat/` holds configs and the results the old configor loader produced; they must keep loading the same.
- Keep configuration changes synchronized across `Config` fields/default tags, validation, generated samples in `config/output.go`, and the README. Avoid new options when an existing behavior or command is sufficient.
- For daemon request, response, or serialization changes, review `internal/model`, `internal/daemon/client.go`, `internal/daemon/server.go`, and `internal/query.go` together. Preserve compatibility between old and new CLI/daemon versions where practical; otherwise explicitly handle stale processes, protocol versions, and cached payloads.
- Youdao lookups have two backends behind the one "youdao" path: the legacy HTML page (`internal/query/youdao.go`) and the `jsonapi_s` JSON endpoint (`internal/query/jsonapi.go`). Users never choose between them; do not add a config option or flag for it. `fetchOnlineWith` (`internal/query/online.go`) prefers the legacy page, or jsonapi_s when the query contains `'` or `&` (the legacy page escapes them twice), and retries the other backend once on an unknown error (network, non-2xx, empty or unrecognized body) within one 8-second deadline; a recognizable "not found" is not retried. A jsonapi_s response whose `input` differs from the query is an unknown error: for some common Chinese words (银行, 学校) it returns another word's full entry. Backends only request, classify (`fetchOutcome`) and fill the result; cache and not-found writes happen once in `fetchOnlineWith`. Both fill the same `model.Result`, so cached rows carry no source. Lookups run in the daemon, so after an upgrade the new behavior takes effect only once the daemon is restarted (`kd --restart`).
- `userAgents` in `pkg/http.go` supplies the User-Agent of every Youdao request (`GetRandomUA`), and stale browser versions make requests easier to flag as bots. Whenever you write code in this repository, check the `// last update` date above it; if it is more than one month old, refresh the list as part of that work. Use current, real User-Agent strings of mainstream desktop browsers (Chrome, Edge, Firefox, Safari on Windows, macOS and Linux) taken from a verifiable source rather than written from memory, and update the `// last update` date in the same change.
- Versions: `main.VERSION` (`cmd/kd/version.go`) is not written by hand. Release builds set it to the tag through `KD_VERSION` in `scripts/build.sh` (`-X main.VERSION`); other builds use the module version Go stamps from git or `go install`, else `dev`. Release tags must stay `vX.Y.Z` and artifact names must not change, because installed kd binaries of every version find updates by parsing tag names and downloading `kd_<os>_<arch>`. `update.CompareVersions` ranks a pre-release or pseudo-version below its X.Y.Z release, and `kd --update` refuses to guess for a version it cannot parse.
- On Linux the daemon can run as the systemd user service `kd-server` (`scripts/kd-server.service`). When something has to start the daemon and that service is enabled (`systemctl is-enabled --user`), kd starts it with `systemctl start`; when it is not enabled, systemctl is missing, the start fails or no daemon answers in time, kd starts its own process. That decision is made only after a ping found no daemon: a query with the daemon running must not call systemctl. A lookup that finds no daemon does not make the decision itself: on Linux it spawns `kd --daemon`, which outlives it, because a lookup answered from the cache exits sooner than a systemctl call returns and would leave the daemon unstarted (`startDaemonForQuery`). Stop and restart go through systemctl when the service is active, and `kd --update` starts the service again if it was running, also after a failed update. The unit keeps `Restart=on-failure` (`kd --server` exits 0 when another daemon holds the port, which `Restart=always` turns into a restart loop) and names `kd` without a path, which systemd resolves in `/usr/local/bin` and `/usr/bin` only, whatever the user's PATH.
- The `kd-bin` AUR package's PKGBUILD lives on the AUR, not here; it installs the release binary with LICENSE under `/usr/share/licenses/kd-bin/` and `scripts/kd-server.service`, whose sha256 sums it pins. The published 0.0.14 PKGBUILD still uses `licenses/kd/`, so `ci.yml` only warns about that until the 0.1.0 PKGBUILD is on the AUR; then remove both exceptions. `scripts/kd-server.service` changed after 0.0.14, so the next PKGBUILD must also take the new file and its sha256 sum (CI's checksum comparison warns until then).
- Releases are made by running `.github/workflows/release.yml` by hand with a version (`vX.Y.Z`); `docs/testing.md` has the steps. Pushing a tag releases nothing and must not be done: installed kd binaries take the newest tag as the newest version, so a tag without its release makes `kd --update` reinstall the old one. The workflow tests, builds and smoke-tests first, creates a draft release with the binaries and `sha256sums.txt`, and only publishing that draft creates the tag. With `publish` off it is a dry run that keeps the binaries as a workflow artifact. It uses only GitHub's own actions and the `gh` CLI; do not add third-party actions to a job that can write to the repository. `scripts/build.sh` cross-builds all artifacts from one host and is the source of truth for artifact names and linker/build tags.
- The single Ubuntu release build may cross-compile macOS artifacts only while the build remains pure Go with `CGO_ENABLED=0` and has no dependency on Apple SDKs, Objective-C, native dynamic libraries, or macOS system frameworks. Native macOS CI still provides compile-and-test coverage, but the Linux runner cannot execute the generated release artifacts.
- Restore a native macOS release job when adding CGO or platform-native code, Apple code signing or notarization, macOS-specific packaging, or when release artifacts require native smoke testing. Treat any such change as a release-process decision rather than silently extending the cross-build script.
