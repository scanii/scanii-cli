# Changelog

## [Unreleased]

### Changed

- `sc login` shows a code to type at `www.scanii.com/device`, in a browser on any computer or phone, so it now works over SSH and in containers. Enter opens that page where there is a browser. It replaces signing in through a browser on the same computer, which stops working in earlier versions once Scanii turns the new way on.

## [1.17.1] — 2027-01-01

### Fixed

- After `sc login`, a browser that asks for the page a second time gets it. This is the likely, not proven, cause of Safari saying that it can't connect to the server after a sign-in that worked. `sc login` shows how it went as before, and ends about 3 seconds later (#150).

## [1.17.0] — 2027-01-01

### Added

- `sc login` signs in with the browser, without an API key, and `sc logout` signs out. The sign-in is kept in the password store of the computer, or in the profile file on a Linux computer without one or with `--use-file`. A sign-in can scan files and get the results of its own scans; other commands say that they need a key (#139).
- JSON output has `signed_in` next to `api_key` in `sc ping` and `sc profile list`. One of them is `null`: for a profile that is signed in, that is `api_key`, which was never `null` before (#139).
- `sc profile select` picks your default profile with the arrow keys, and `sc profile select NAME` does it in a script. Commands without `-p` then use that one, and until you pick one they use the profile named `default`, as before. If the one you picked is missing, `sc` stops instead of using another. After signing in to another profile, `sc login` shows how to scan with it and how to make it the default (#136).
- `sc profile list` marks your default profile with a `*`. In JSON, each profile has `default`, and `sc profile delete` has `default_profile` (#136).

### Changed

- Esc leaves the region question, as Ctrl+C does (#136).
- Profile files are replaced in one step, so that a run that is stopped can't leave half a file, and new installs create their folder for you only (#139).

## [1.16.1] — 2027-01-01

### Changed

- When the API answers that there are too many requests, `sc files process` and `sc files async` wait as long as it asks, send fewer files at once and send the refused file again, up to 8 times in all. They say so on stderr, and stop trying again after 5 minutes in which no file got through. The file used to fail right away. Running the same command again scans every file again, not only the ones that failed, and uses credits again (#137).

## [1.16.0] — 2026-12-30

### Added

- `sc files process` and `sc files async` accept multiple paths, deduplicate them, and include all results in JSON output (#130, #132).

### Fixed

- Malformed `null` profiles no longer panic; empty and path-containing names are rejected, and suggested commands quote names with spaces. Region selection requires moving the highlight before Enter, stopped commands report Ctrl+C/SIGTERM, and the gops debug listener is no longer opened by default (#126).

## [1.15.1] — 2026-12-23

### Fixed

- The release has its binaries, container image and Homebrew formula again. The build of 1.15.0 failed, so that release has nothing to download and `install.sh` could not install it (#128).

## [1.15.0] — 2026-12-23

### Added

- `--json`, or `-j`, on every command that has a result: one JSON object on stdout, errors included, and everything else on stderr. Scans list every file with what came of it, so that a file that wasn't scanned can't be taken for one without findings. The README documents the fields, which only change with a major version (#112).

### Changed

- The text output changed, so scripts that read the text `sc` prints have to be updated. Use `--json` in scripts instead: exit codes do not say whether a file has findings (#119).
- New output for scan results: each starts with `FINDINGS`, `NO FINDINGS` or `FAILED`. Scanning a folder lists only the files with findings or failures, then the counts. The creation date and metadata are no longer shown after `sc files process`, only by `sc files retrieve` and `sc files fetch --wait` (#119).
- `sc profile create` asks for the key, with a dot in place of each character of the secret, and for the region from a list to pick from with the arrow keys. It checks that they work before saving them, and saves nothing if they don't. It needs a terminal: anywhere else, use `--endpoint` and `--credentials`, which save without checking, as before (#119).
- `sc files process` and `sc files async` stop when the account runs out of credits, instead of uploading the rest of the folder for the API to refuse. They wait for the files on their way, then say how many were scanned and how many were not, except with `--archive-password`, where the rest is not counted (#119).
- `sc files retrieve` with an ID that has no result yet says how to wait for it (#119).
- Help is grouped by task. Errors say what to do next, start with `Error:` and no longer print the list of flags (#119).
- `sc profile list` puts the default profile first, shows regions by name and shortens long keys. `sc profile list NAME` has the endpoint and the full key (#119).
- New output for every other command. `sc server` keeps its name, and is described as an emulator (#119).
- Scanii's colors for labels and progress bars, and the terminal's own color for all other text. There is no color when the output is piped or `NO_COLOR` is set, and terminals without 24-bit color get the closest of the 256 colors (#119).
- Progress is no longer printed when the output is piped (#119).
- These commands used to exit 0 and now exit non-zero, so check any script that relies on them (#118):
  - `sc ping`, when the API doesn't answer with a 200, for example because it refuses the key.
  - A mistyped subcommand, such as `sc files proces`.
  - `sc files process`, when the API answers without a complete scan result.
  - `sc files retrieve` and `sc files fetch --wait`, when the file could not be scanned.
  - `sc auth-token delete`, when the API doesn't delete the token.
  - Every command but `sc server`, when it is stopped with SIGTERM (#120).

### Fixed

- `sc files async` no longer prints "findings: none" or counts files as analyzed before they are scanned. It says the file was submitted and how to get the result, and with a directory it lists the ID of every file (#118).
- `sc files retrieve` says that a scan is not ready instead of printing "findings: none" (#118).
- A scan that is stopped with SIGTERM, as CI does with a job that is canceled or takes too long, exits 1 as it does on Ctrl+C. It exited 0, which looked like a finished scan. So does every other command but `sc server`, which still exits 0 because that is how it ends (#120).
- A file in a folder that can't be looked at when its turn comes, for example because it was deleted during the scan, is reported as failed. Before, it was left out without a word (#112).
- `sc files process` reports a result that carries an error, or that has no checksum or no findings list, as a failure instead of printing "findings: none" (#118).
- `sc files retrieve` and `sc files fetch --wait` fail when the file could not be scanned, instead of printing "Result found" and exiting 0 (#118).
- `sc files` commands report a response without an ID as an error instead of crashing (#118).
- `--wait` stops at once when the API refuses the key, instead of asking again until it times out (#118).
- `sc files fetch` suggests a `retrieve` command that keeps the `--profile` in use (#118).
- `sc ping` prints an error and exits non-zero when the API refuses the key or answers with any other error, instead of "Ping successful" (#118).
- `sc profile create` without a name creates the `default` profile, as the README and the "no default profile configured" message say (#118).
- A mistyped subcommand prints an error with the closest command and exits non-zero, instead of printing the help page and exiting 0 (#118).
- `sc auth-token delete` prints an error and exits non-zero when the API refuses, for example because the ID is wrong. Before, it said that the token was deleted while it could still be in use (#118).
- `sc auth-token create` and `sc auth-token retrieve` report a response without a token as an error instead of crashing (#118).
- `sc files delete` with an unknown ID prints only the error. The log line above it needs `-v` (#118).
- Informational lines use the terminal's own text color instead of white, which can't be read on a light background (#118).
- A file that the API refuses before the upload ends shows the API's reason, instead of an error about a closed pipe. So does a file that could not be sent because nothing answers (#119).
- `--wait` asks for the result less often the longer it takes, up to every 2 seconds instead of 10 times a second (#119).
- `sc ping`, `sc account` and `sc files retrieve` show why the API refused a request, for example because the key is inactive (#119).

### Security

- `sc` replaces control characters in file names and API messages with `?`, also in the `-v` log, so that they can't change what a terminal shows (#119).
- `sc profile list <name>` shows the API key and no longer the secret. To read the secret back, use the profile file in `~/.config/scanii-cli/` (#117).
- `sc` uses plain HTTP only when the endpoint is exactly `localhost`, `127.0.0.1` or `[::1]`, with any port, and HTTPS for everything else. Before, any host whose name started with `localhost` was sent credentials unencrypted, and `127.0.0.1` and `[::1]` did not work without TLS (#117).
- An ID is escaped before it goes into a request, and a request that changes something is never repeated somewhere else because of a redirect. An ID such as `../../files/ID` could make `sc auth-token delete` delete a scan result and say that a token was deleted (#118).

## [1.14.0] — 2026-12-18

### Added

- `--archive-password` on `sc files process` and `sc files async`. Every ZIP found, recognized by its first bytes, is opened with the password (ZipCrypto and WinZip AES) and each entry is scanned as its own file, reported as `archive.zip!path/in/archive` with `archive` and `entry` metadata added to the one set by `--metadata`. Entries are decrypted in memory only and never written to disk. `--max-entry-size` (default 128 MiB), `--max-archive-entries` (default 10000), `--max-archive-size` (default 4 GiB of decompressed bytes) and `--archive-memory` (default 1 GiB of decrypted entries held at once) bound the work, and an entry or archive over a limit, or an archive the password does not open or that is malformed, is reported as a failure. Without the flag nothing changes. See issue #113.

## [1.13.0]

### Changed

- Built with Go 1.27. Two of its changes reach `sc`: `encoding/json` now runs on Go's json/v2 implementation (on by default from Go 1.27), which keeps v1's behavior but can change the wording of JSON error messages. On Windows and macOS, `SSL_CERT_FILE` and `SSL_CERT_DIR` are now honored when set, instead of always using the platform certificate store.
- `sc server` listens on `localhost:4000` by default instead of `0.0.0.0:4000`, so a server started for local testing is no longer reachable from the network. A `localhost` address binds both `127.0.0.1` and `::1`, so clients that resolve `localhost` to either keep connecting. Pass `--address 0.0.0.0:4000`, or set the new `SC_SERVER_ADDRESS` variable, to listen on every interface. The Docker image sets both, so `docker run -p 4000:4000 ghcr.io/scanii/scanii-cli` and `docker run ... server` behave as before.
- `sc server` auth tokens are kept apart from processing results: only an id returned by `POST /v2.2/auth/tokens` authenticates, and only until its expiration date. Tokens created by an earlier version, in a reused `--data` directory, are no longer recognized.

### Fixed

- `sc server`'s router, `github.com/go-chi/chi/v5`, is updated from 5.3.0 to 5.4.0 for CVE-2026-114437 (#104).
- `sc server` only reads, writes and deletes records inside its data directory, and answers `404` for ids it could not have issued.
- `sc server` answers `400` instead of crashing the request when `POST /v2.2/files/fetch` cannot reach the location.
- `sc server` answers `500` rather than `404` when a record exists but cannot be read or deleted.

## [1.12.0]

### Added

- `DELETE /v2.2/files/{id}` support in the mock server and client. Deletes a previously processed file result, returning `204 No Content` on success while leaving its trace available.
- `DELETE /v2.2/files/{id}/trace` support in the mock server and client, allowing processing traces to be deleted separately.
- `sc files delete <id>` — delete a previously created processing result through the CLI.
- `sc files delete-trace <id>` — delete a processing trace through the CLI.

### Fixed

- `sc files delete <id>` now fails when the id does not exist, instead of printing a successful deletion message.

## [1.10.0]

### Added

- `--perf` on every `sc files` command — `process`, `async`, `fetch`, `retrieve` and `trace`. Prints a timing breakdown of the API requests the command made — DNS, TCP connect, TLS handshake, request transfer, server processing, response transfer, total, and the run's own overhead — so that a slow network can be told apart from a slow scan. A command that makes more than one request — a directory scan, or a `--wait` poll — reports the mean, plus how many of those requests reused a pooled connection. Phases that did not happen read `n/a` rather than `0 s`, as does a phase that finished inside the clock's resolution.
- The `X-Scanii-Request-Id` of every file request is logged at debug level, whether or not the request succeeded. It is the id support needs to look a scan up on the server side; `--perf` prints it too, and a failed request already quoted it in its error.
- `client.Timings`, captured with `net/http/httptrace` on every request and carried on `client.Response`, along with `Response.RequestID()` and the `client.RequestIDHeader` constant.
- `profile.WithMaxConcurrency`, which sizes the connection pool of the client a profile builds. Commands that make a single request are unaffected and keep the transport's default.

### Fixed

- The connection pool is now sized to `--concurrency` rather than left at Go's default of two idle connections per host. A run with more requests in flight than that was closing connections as fast as it opened them and paying a TCP connect — and against a real endpoint a TLS handshake — for files that should have reused one. Over 200 files at `--concurrency 64`, connections opened dropped from 118 to 45. None of that time appears in the API's own timings, which is what made it worth finding.

### Changed

- The default `--concurrency` for `sc files process` and `sc files async` is now a flat 32, rather than `32 × NumCPU` — 320 requests in flight on a ten-core machine. Scanning is network-bound, so the figure belongs to the link and not to the machine: measured against a 60ms endpoint, wall clock stops improving past 16 on a 20Mbit/s link, and past 16 for megabyte files on a 100Mbit/s one. Only a fast link full of small files still gains beyond 32, and there 32 lands within a fifth of the best time while opening a sixth of the connections. Raise it with `--concurrency` on a link that can take it.
- The console log handler only emits ANSI styling when the destination is a terminal, so `sc -v ... > log.txt` writes plain text rather than escape codes. Its fixed-width source column is likewise printed only when source reporting is on, instead of padding to fifty blanks.
- `Client.do` returns a `*Response` and the body rather than a status, headers and body triple, so that the timings ride along with the rest of the response metadata.

## [1.7.1]

### Fixed

- Republish of the 1.7.0 release. The 1.7.0 tag pushed an empty release because `goreleaser-action@v5` with `version: latest` locks to goreleaser v1.x, which rejected the v2 config schema introduced in 1.7.0. Bumped the action to `@v6` pinned to `~> v2`. No source or behavior changes; same install paths as 1.7.0.

## [1.7.0]

### Added

- Homebrew install path. Goreleaser now publishes the formula to `scanii/homebrew-tap` on every release: `brew install scanii/tap/scanii-cli`.
- Shell installer at `install.sh`. POSIX-compatible script that detects OS/arch, fetches the matching release archive, verifies the SHA-256, and installs `sc` to `~/.local/bin` (override via `SCANII_CLI_BIN_DIR`, pin a version via `SCANII_CLI_VERSION`): `curl -fsSL https://raw.githubusercontent.com/scanii/scanii-cli/main/install.sh | sh`.

### Changed

- `.goreleaser.yaml` now pins the build matrix explicitly to `amd64`+`arm64` across all OSes, so the shell installer can rely on a stable archive-name contract. The `386` archives (linux-386, windows-386) are no longer produced — no GitHub-hosted runner uses them and they had no known consumers.

## [1.6.0]

### Added

- CORS support on the mock server, matching `api.scanii.com` in production (`Allow-Origin: *`, `Allow-Methods: GET, POST, HEAD, OPTIONS, DELETE`, `Allow-Headers: Authorization, User-Agent`, `Max-Age: 300`). OPTIONS preflight short-circuits with 200, no credentials required. Lets browser-based clients call the mock from a different origin.

## [1.5.0]

### Added

- `sc files trace <id>` command — wraps the `GET /v2.2/files/{id}/trace` endpoint and prints the events as a `timestamp / message` table.
- `Client.RetrieveTrace(ctx, id)` in `internal/client`.

## [1.4.0]

### Added

- `GET /v2.2/files/{id}/trace` mock-server endpoint.
- `location` field support for `POST /v2.2/files`.

## [1.3.1]

### Added

- `/healthcheck` route used by the Docker container health check.

### Changed

- Improved terminal output formatting and warning labels.

## [1.3.0]

### Changed

- Docker image improvements.

## [1.2.0]

### Removed

- Dependabot config.

### Changed

- Docker image namespace updated in the Goreleaser config.

## [1.1.1]

### Changed

- Expanded README with usage examples and a CI guide.

## [1.1.0]

### Added

- Callback delivery support in the local server.
- Embedded test asset fixtures.

### Fixed

- Panic when `/tmp` does not exist inside the Docker container.

## [1.0.0]

First stable release published under the `scanii/scanii-cli` repo.

### Added

- Multiple profile support — named profiles via `sc profile create [name]` and `-p, --profile` global flag.

## [0.1.x and earlier]

Pre-1.0 releases lived under `uvasoftware/scanii-cli`. See the [GitHub releases page](https://github.com/scanii/scanii-cli/releases?q=v0.) for details.
