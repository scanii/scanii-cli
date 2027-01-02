# Scanii CLI

The Scanii CLI (`sc`) helps you build, test, and manage your [Scanii](https://www.scanii.com) integration right from the terminal.

**With the CLI, you can:**

- Interact with the Scanii API: scan files, manage auth tokens, and check account info
- Run a Scanii emulator on your computer for integration testing, no account needed
- Process single files or entire directories with concurrent workers and byte-level upload progress

## Installation

### Homebrew (macOS, Linux)

```shell
brew trust --formula scanii/tap/scanii-cli
brew install scanii/tap/scanii-cli
```

From Homebrew 6.0, formulae in third-party taps must be trusted before Homebrew
will load them, so without the first command the install fails with `Refusing to
load formula scanii/tap/scanii-cli from untrusted tap scanii/tap`. Trust is
recorded locally in `~/.homebrew/trust.json` — it is your decision to make, and
nobody can grant it on your behalf. Use `brew trust scanii/tap` instead to trust
everything in the tap rather than just this formula.

`brew trust` prompts for nothing, so it drops straight into a CI script. It has
existed since Homebrew 5.1.15; on anything older, skip it and just install.

Trust persists, so upgrades need nothing extra:

```shell
brew upgrade scanii-cli
```

### Shell installer (macOS, Linux)

```shell
curl -fsSL https://raw.githubusercontent.com/scanii/scanii-cli/main/install.sh | sh
```

The installer downloads the matching release archive from GitHub, verifies it against `checksums.txt`, and installs `sc` to `~/.local/bin` (override with `SCANII_CLI_BIN_DIR`). Pin a specific version with `SCANII_CLI_VERSION=1.6.0`.

### Docker

A container image is published to the GitHub Container Registry:

```shell
docker run ghcr.io/scanii/scanii-cli:latest
```

Previous versions are listed [here](https://github.com/scanii/scanii-cli/pkgs/container/scanii-cli).

### Binary releases

Pre-built binaries for macOS, Windows, and Linux are available on the [releases page](https://github.com/scanii/scanii-cli/releases).

On macOS, you may need to remove the quarantine attribute before running:

```shell
xattr -d com.apple.quarantine /path/to/sc
```

## Quick start

### 1. Configure a profile

Save your API key and region:

```shell
sc profile create
```

It asks for the key, with a dot in place of each character of the secret, and for the region from a list
(arrow keys to move, Enter to pick, Esc to cancel), and checks that they work before saving them:

```
sc: Let's set up your API key

Paste your key and secret, as key:secret (the secret stays hidden)
> YOUR_KEY:•••••••••••

Which region should process your files? us1, Virginia, United States

✔ Connected to us1 in 84 ms
✔ Saved as your default profile

Try it: sc files process invoice.pdf
```

The last region on the list, `local`, is this computer, for [the emulator](#the-emulator).

In a script, or anywhere else without a terminal, pass both as flags. This saves them without checking
them, which `sc ping` does:

```shell
sc profile create --endpoint api-us1.scanii.com --credentials YOUR_KEY:YOUR_SECRET
```

This creates a `default` profile stored in `~/.config/scanii-cli/`. You can create named profiles for different environments:

```shell
sc profile create staging --endpoint localhost:4000 --credentials key:secret
```

List configured profiles:

```shell
sc profile list
```

```
Profiles
    Name      Region                         API key
  ────────────────────────────────────────────────────────
  * default   us1, Virginia, United States   7c1e…d264
    proxy     scanii.example.com             sck_Exam…x9Tz
    staging   localhost:4000                 key

default is used unless you add -p NAME, as in sc -p proxy ping.
To see a full key, run sc profile list NAME.
```

The `*` marks your default profile, the one that commands use without `-p`. To pick another one, with the arrow keys:

```shell
sc profile select
```

```
Which profile should be your default?
   default  us1                 API key 7c1e…d264
   proxy    scanii.example.com  API key sck_Exam…x9Tz
 > staging  localhost:4000      API key key

Use up/down arrows to select, Enter to pick, Esc to cancel
```

```
✔ staging is now your default profile
```

From then on, every command uses `staging`, in every terminal, until you pick another one. Esc or Ctrl+C leaves everything as it was. In a script, add the name: `sc profile select staging`.

- `-p NAME` still uses another profile for one command: `sc -p default ping`.
- Until you pick one, the profile named `default` is used. `sc profile create` without a name saves that one, even when you picked another.
- Deleting the profile you picked goes back to `default`, and `sc` says so.
- If the profile you picked isn't there for another reason, such as `sc logout`, `sc` stops and says so. It never uses another profile instead, because that could send files to the wrong account.

`sc profile list NAME` shows one profile with its endpoint. It shows the API key but never the secret, which is only in the profile file.

`sc` always uses HTTPS, except when the endpoint is this computer: `localhost`, `127.0.0.1` or `[::1]`, with any port.

### Sign in without an API key

Members of a Scanii account can sign in with their browser instead of saving a key:

```shell
sc login
```

```
Your code: WDJB-MJHT
It works once, for 15 minutes. Don't share it.

Press Enter to open https://www.scanii.com/device and type it there.

✔ Signed in as Bob Smith (bob@example.com)
  Account:        Acme Inc
  Region:         us1, Virginia, United States
```

- `sc login` and `sc logout` are about your default profile. Add `-p NAME` for another one, and [`sc profile select NAME`](#1-configure-a-profile) to use it from then on. After signing in to another profile, `sc login` shows both commands.
- The browser can be on any computer or phone, so this works over SSH and in a container: open `https://www.scanii.com/device`, sign in and type the code. Only type a code that you got from your own terminal. In a script, use an API key.
- When you're signed in, you can scan files and get the results of your own scans. Other commands, such as `sc account` and `sc auth-token`, need an API key, which can be in another profile: `sc -p NAME auth-token create`.
- A sign-in ends after 30 days, or after 7 days without use. `sc logout` ends it right away, and so does the "Sign out" button in User Settings on the site.
- With several accounts, the page in the browser asks which one, or pass its ID with `--account`. `--region us1` skips the question about the region, and so does signing in to the same account as last time in a terminal: `sc` uses the same region again and says so.
- The sign-in is kept in the password store of the computer: Keychain on macOS, Credential Manager on Windows, and the Secret Service (GNOME Keyring, KWallet) on Linux. A Linux computer without one keeps it in the profile file, which only you can read, and `sc` says so. If there is a store and it is locked, `sc login` stops and says so. `--use-file` asks for the file.

### 2. Test connectivity

```shell
sc ping
```

```
sc: api-us1.scanii.com, API key mykey
✔ Connected to us1 in 84 ms
```

`sc ping` exits non-zero when the API can't be reached or doesn't accept the key:

```
Error: Scanii didn't accept this API key. Check the key and secret, then run sc profile create to save them again.
```

Use another profile than your default one with the `-p` flag:

```shell
sc -p staging ping
```

### 3. Scan a file

Synchronous scan (blocks until the result is ready):

```shell
sc files process /path/to/file.pdf
```

The answer comes first:

```
sc: api-us1.scanii.com, API key mykey

FINDINGS  sample.txt
          content.malicious.eicar-test-signature

  ID       e353d97476fe40c6abd20418efe82b96
  Type     text/plain
  Size     36 B
  SHA-1    7da9d3b0c68b1d0543acb65af4220a4745607557

1 file scanned in 1.2 s
```

The label is `FINDINGS`, `NO FINDINGS` or `FAILED`. `FAILED` means the file was not scanned, so nothing is known about it.

On a terminal, a bar shows the bytes sent so far. Once the last one is sent, a spinner takes its place until the result is in.

Delete a processed result once you no longer need it:

```shell
sc files delete RESULT_ID
```

Every request records the `X-Scanii-Request-Id` the API returned, the ID
support needs to look a specific scan up on the server side. A request that
failed quotes it in the error; otherwise `--perf` prints it, and `-v` logs it
for every request:

```
2026-08-08 08:41:43.508 DEBUG 24068 internal/commands/file/common.go:38                : processed file path=/path/to/backup.tar status=201 request_id=req_9f3a1c
```

Asynchronous scan (returns as soon as the file is submitted, before it is scanned):

```shell
sc files async /path/to/file.pdf
```

```
sc: api-us1.scanii.com, API key mykey

✔ Sent /path/to/file.pdf. The result isn't ready yet.

To get it, run:
  sc files retrieve 2f8c6bc027414d3db1c484cfc45b805e
```

With a directory, it lists the result ID of every file it sent, after the ones that failed:

```
✔ Sent 3 files. The results aren't ready yet.

  2f8c6bc027414d3db1c484cfc45b805e  uploads/invoice.pdf
  ced6a670425b401fb4505b817e7b35fe  uploads/logo.png
  ddbfea5743894a55aa95e611aa62518d  uploads/notes.txt

To get one, run:
  sc files retrieve ID
```

Retrieve the result of an async scan:

```shell
sc files retrieve RESULT_ID
```

```
sc: api-us1.scanii.com, API key mykey

FINDINGS
          content.malicious.eicar-test-signature

  ID        e353d97476fe40c6abd20418efe82b96
  Scanned   Aug 8, 2026, 9:07 AM EDT
  Type      text/plain
  Size      36 B
  SHA-1     7da9d3b0c68b1d0543acb65af4220a4745607557
  Metadata  env=production, ticket=42
```

It exits non-zero when there is no result for the ID, which is what the API answers for a scan that
hasn't finished. Add `--wait 30` to give it up to 30 seconds.

Retrieve the processing trace for a result:

```shell
sc files trace RESULT_ID
```

### 4. Scan a remote URL

Submit a URL for server-side fetch and scan:

```shell
sc files fetch https://example.com/document.pdf
```

Wait for the result instead of returning immediately:

```shell
sc files fetch --wait 30 https://example.com/document.pdf
```

### 5. Scan an entire directory

Process all files in a directory with concurrent workers:

```shell
sc files process /path/to/directory
```

Pass several paths to scan them in one run. Shell globs work when the shell expands them, and a quoted `~` or `~/...` is expanded by `sc`:

```shell
sc files process ~/downloads/*
sc files async "~/Documents"
```

The shell expands globs; `sc` does not expand `*` or environment variables such as `$HOME`.
Directory links passed directly are scanned as directories. Links to directories inside a scanned
folder are skipped to avoid loops and scanning outside the chosen folder; the summary counts them.
Repeated paths to the same file are scanned once. All input paths are checked before any file is sent.

Skip hidden files and attach metadata:

```shell
sc files process --ignore-hidden --metadata env=production,scan_type=nightly /path/to/directory
```

While it runs, a bar on the terminal shows the bytes sent, how many files are done, and how many had findings or failed:

```
Scanning  ██████████████████████████████████████  58%  7 of 12 files  1 with findings
```

At the end, only the files with findings and the ones that failed are listed, then the counts:

```
sc: api-us1.scanii.com, API key mykey

FINDINGS  uploads/quarantine/sample.txt
          content.malicious.eicar-test-signature
          ID e353d97476fe40c6abd20418efe82b96

FAILED  uploads/huge.iso
        File is too large (request ID req_9f3a1c)

12 files in 3.1 s (50.3 MB)
   1  with findings
   1  failed
  10  no findings
```

Quote the request ID when you ask support about a file. At most 25 failed files are listed, and the
count covers them all. Empty files are not sent, because the API rejects them, and are counted
separately.

`sc files process` and `sc files async` exit non-zero if any file could not be
processed, so a scan that half-failed does not pass for a clean one in CI. The
same goes for a scan that is stopped, with Ctrl+C or SIGTERM.

When the account runs out of credits, both stop instead of sending the rest of a folder. They wait for
the files on their way, say how many were scanned and how many were not, and exit non-zero:

```
Error: this account is out of credits, so sc stopped. 7 of 60 files were scanned.

   7  no findings
  53  not scanned

An account owner can change the plan in Billing on https://www.scanii.com.
```

With `--archive-password` it leaves out how many were not, because it does not open the remaining
archives to count their files.

### Encrypted ZIP archives

Malware collections ship each sample in a ZIP encrypted with a well-known password such as
`infected`, which the Scanii API cannot open. With `--archive-password`, `sc files process` and
`sc files async` open every ZIP they meet with that password and scan its entries one by one:

```shell
sc files process --archive-password infected /path/to/samples
sc files async --archive-password infected --max-entry-size 104857600 /path/to/sample.zip
```

- A file is an archive if it starts with a ZIP local header (`PK\x03\x04`), whatever its name. That
  includes `.docx`, `.xlsx` and `.jar` files, which are expanded into their parts too. Every other
  file is uploaded as before. Without the flag a ZIP is uploaded as an ordinary file.
- ZipCrypto and WinZip AES (128, 192 and 256 bit) entries are supported. An unencrypted entry in the
  archive is scanned too. Directories without data are skipped, while a link, a device or a
  "directory" entry that carries bytes is scanned like any other entry.
- Entries are decrypted in memory and uploaded from there. Nothing is written to disk, no temporary
  files and no extraction directory.
- Each entry is reported as `archive.zip!path/in/archive`, in the results, the findings and the
  failures. The API is given the entry's base name as its filename, and the entry's metadata gets two
  extra keys, `archive` (the archive's base name) and `entry` (the entry's name in the archive, cut to
  512 bytes), next to whatever `--metadata` sets. If `--metadata` sets `archive` or `entry` itself, the
  archive's values win for the entries of an archive. Control characters and bidirectional overrides in
  names are replaced with `?`.
- An archive the password does not open, or one that is corrupt or malformed, is reported as a single
  failure for the archive, and the run goes on. A wrong password on a WinZip AES archive makes `sc` stop
  reading it at the first entry. ZipCrypto has no reliable password check, so a wrong password there
  shows up as a read or checksum failure for each entry. An entry that fails to decrypt or decode is a
  failure for that entry only.

Limits, which apply only with `--archive-password` (passing one without it is an error):

| Flag | Default | What it bounds |
| --- | --- | --- |
| `--max-entry-size` | 134217728 (128 MiB) | Decrypted bytes of one entry. An entry over it is a failure and is not submitted. The limit is enforced on the bytes read, not on the sizes the archive declares. |
| `--max-archive-entries` | 10000 | Entries in one archive. An archive with more is one failure and is not expanded. |
| `--max-archive-size` | 4294967296 (4 GiB) | Decompressed bytes read from one archive, over all its entries. Past it the archive is one failure and reading stops. This is what stops an archive whose entries overlap, so that a few KiB expand into gigabytes. |
| `--archive-memory` | 1073741824 (1 GiB) | Decrypted bytes held in memory at once, across all archives and uploads in flight. |

Memory: an entry reserves its declared size, capped at `--max-entry-size`, from the `--archive-memory`
budget before it is read, and gives it back when its upload is over, so reading waits while uploads
catch up. An entry larger than the whole budget is read alone. The declared size is not trusted, so an
entry that turns out larger than declared is read first and accounted afterwards: the worst case is about
`--archive-memory` plus one more `--max-entry-size`, and a buffer can briefly be a little larger than the
bytes it holds, so plan for up to twice that. Archives are read one at a time, by a single goroutine,
while uploads run `--concurrency` at a time.

Progress counts the archives on disk: an archive's size is credited when it is opened, and the file
count grows by the entries it holds. The bytes of the entries are not part of the bar's total. Nested
archives are not expanded.

### 6. Measure where the time went

`--perf` prints a breakdown of the API requests a command made, which is how to
tell a slow network apart from a slow scan. It works on every `sc files`
command:

```shell
sc files process --perf /path/to/backup.tar
sc files retrieve --perf RESULT_ID
sc files fetch --perf --wait 30 https://example.com/document.pdf
```

```
Performance
  Request ID           req_9f3a1c
  DNS                  24 ms
  TCP connect          31 ms
  TLS handshake        58 ms
  Request transfer     3.4 s
  Server processing    612 ms
  Response transfer    1.2 ms
  Total                4.1 s
  Client overhead      104 ms
  Connection           new
```

The phases run in that order and, give or take the wait for a free connection,
add up to `Total`:

| Phase | What it covers |
|-------|----------------|
| `DNS` | Resolving the endpoint's host name |
| `TCP connect` | Opening the socket |
| `TLS handshake` | Negotiating TLS |
| `Request transfer` | Sending the request. For a scan, that is the upload |
| `Server processing` | Last request byte out to first response byte back: the API's work *plus* the round trip carrying the question and the answer |
| `Response transfer` | First response byte to the last byte of the body |
| `Total` | The whole exchange |
| `Client overhead` | The rest of the run: reading and hashing the file, building the request, printing the result |

`Server processing` is measured from this end, so it cannot separate the API's
work from the round trip it takes to ask and be answered; against a distant
endpoint it reads higher than what the server reports for the same request, by
about one round trip. It is the floor for a scan: `Client overhead` and the
three connection phases are the parts a caller can do something about.

A phase that did not happen reads `n/a`: a pooled connection resolves no name
and shakes no hands, and a plaintext endpoint never reaches the TLS phase. So
does a phase that finished inside the clock's resolution, which on Windows is a
millisecond — not a distinction that matters for the latencies this is for.

A command that makes more than one request reports the mean instead, and counts
how many of those requests rode on a connection that was already open. A
directory scan sends one request per file; `retrieve --wait` and `fetch --wait`
each poll until the result lands:

```
Performance (mean of 128 requests)
  DNS                  1 ms
  TCP connect          2 ms
  TLS handshake        12 ms
  Request transfer     184 ms
  Server processing    397 ms
  Response transfer    1.1 ms
  Total                597 ms
  Connections          96 of 128 reused
```

`Connections` is worth watching on a directory scan. The pool is sized to
`--concurrency`, so once the first wave of files has opened its connections the
rest of the run should reuse them; a low reuse count means the run is paying a
connect and a TLS handshake per file, and none of that shows up in the API's own
timings.

A scan keeps 32 requests in flight by default. That number belongs to the link
rather than to the machine: once the uplink is full, more requests in flight buy
no throughput and cost a connection — and a TLS handshake — each. If `--perf`
shows `Request transfer` is not what the run is waiting on, there is headroom to
raise `--concurrency`; if a directory scan reports few reused connections, it is
already higher than the link can use.

### 7. Manage auth tokens

Create a short-lived auth token (default timeout: 300 seconds):

```shell
sc auth-token create --timeout 600
```

Retrieve or revoke a token:

```shell
sc auth-token retrieve TOKEN_ID
sc auth-token delete TOKEN_ID
```

`sc auth-token delete` exits non-zero when the API doesn't delete the token, which may then still work
until it expires.

## The emulator

`sc server` runs a Scanii emulator on your computer. It doesn't analyze files: it returns made-up results to test your code with. It is the primary way to integration-test code that talks to the Scanii API. It implements the full v2.2 API surface including file processing, auth tokens, callbacks, and fetch-by-URL -- all without requiring real credentials or network access to Scanii servers.

### Starting the emulator

```shell
sc server
```

Output:

```
sc: Scanii emulator running at http://localhost:4000
   It doesn't analyze files. It returns made-up results to test your code with.

  API key       key
  API secret    secret

Try it
  curl -u key:secret http://localhost:4000/v2.2/ping

Sample files that return findings
  Malware       http://localhost:4000/static/samples/malware
  Nudity        http://localhost:4000/static/samples/image.jpg
  Language      http://localhost:4000/static/samples/language.txt

Press Ctrl+C to stop
```

The server listens on the loopback addresses only (`127.0.0.1` and `::1`), so it is reachable from the machine it runs on and nowhere else. To accept connections from other hosts, pass `--address 0.0.0.0:4000` or set `SC_SERVER_ADDRESS`; the Docker image already does, so a published container port keeps working.

Default credentials are `key` / `secret`. Override them with flags:

```shell
sc server --key my-key --secret my-secret --address 0.0.0.0:8080
```

### Server options

| Flag | Default | Description |
|------|---------|-------------|
| `-a, --address` | `localhost:4000` | Listen address; `$SC_SERVER_ADDRESS` replaces the default when set |
| `-k, --key` | `key` | API key |
| `-s, --secret` | `secret` | API secret |
| `-e, --engine` | built-in | Path to a custom engine rules JSON file |
| `-d, --data` | temp dir | Directory for storing processing results |
| `-w, --callback-wait` | `100ms` | Delay before firing callbacks; overrides `callback_wait` in the engine config |

### API endpoints

All endpoints are under the `/v2.2/` prefix and require HTTP Basic Auth:

| Method | Path | Description |
|--------|------|-------------|
| `GET` | `/v2.2/ping` | Health check |
| `GET` | `/v2.2/account.json` | Account info (returns mock data) |
| `POST` | `/v2.2/files` | Synchronous file scan |
| `POST` | `/v2.2/files/async` | Async file scan (returns pending ID) |
| `POST` | `/v2.2/files/fetch` | Fetch remote URL and scan |
| `GET` | `/v2.2/files/{id}` | Retrieve scan result |
| `DELETE` | `/v2.2/files/{id}` | Delete scan result |
| `GET` | `/v2.2/files/{id}/trace` | Retrieve processing trace |
| `DELETE` | `/v2.2/files/{id}/trace` | Delete processing trace |
| `POST` | `/v2.2/auth/tokens` | Create auth token |
| `GET` | `/v2.2/auth/tokens/{id}` | Retrieve auth token |
| `DELETE` | `/v2.2/auth/tokens/{id}` | Delete auth token |

Static sample files are served without authentication under `/static/`.

### curl examples

**Ping:**

```shell
curl -u key:secret http://localhost:4000/v2.2/ping
```

```json
{"key":"key","message":"pong"}
```

**Synchronous file scan:**

```shell
curl -u key:secret -F "file=@test.pdf" http://localhost:4000/v2.2/files
```

```json
{
  "id": "fd33128a8da445d3b8308fe6d1588829",
  "checksum": "da39a3ee5e6b4b0d3255bfef95601890afd80709",
  "content_length": 1024,
  "content_type": "application/pdf",
  "findings": [],
  "metadata": {},
  "creation_date": "2024-02-08T13:38:02.074502Z"
}
```

**Scan with metadata and callback:**

```shell
curl -u key:secret \
  -F "file=@test.pdf" \
  -F "metadata[env]=staging" \
  -F "metadata[ticket]=JIRA-123" \
  -F "callback=https://your-app.example.com/webhook" \
  http://localhost:4000/v2.2/files/async
```

**Fetch and scan a remote URL:**

```shell
curl -u key:secret \
  -d "location=http://localhost:4000/static/eicar.txt" \
  http://localhost:4000/v2.2/files/fetch
```

**Scan the EICAR test file (triggers a malware finding):**

```shell
curl -u key:secret \
  -F "file=@-" \
  http://localhost:4000/v2.2/files < <(curl -s http://localhost:4000/static/eicar.txt)
```

**Create and retrieve an auth token:**

```shell
# Create a token valid for 600 seconds
curl -u key:secret -d "timeout=600" http://localhost:4000/v2.2/auth/tokens

# Retrieve it
curl -u key:secret http://localhost:4000/v2.2/auth/tokens/TOKEN_ID

# Delete it
curl -u key:secret -X DELETE http://localhost:4000/v2.2/auth/tokens/TOKEN_ID
```

### How the engine works

The emulator does not perform real content analysis. Instead, it computes SHA-1 and SHA-256 hashes of uploaded content and matches them against a static rule database. The [built-in rules](internal/engine/default.json) include signatures for:

| Sample file | Finding | Trigger |
|-------------|---------|---------|
| `/static/eicar.txt` | `content.malicious.eicar-test-signature` | Standard EICAR test string |
| `/static/samples/image.jpg` | `content.image.nsfw.nudity` | Sample NSFW image |
| `/static/samples/language.txt` | `content.en.language.nsfw.0` | Sample unsafe-language text |
| `/static/samples/malware` | `content.malicious.local-test-file` | Generic malware test file |

Any file that does not match a known signature returns an empty findings list.

### Custom engine rules

For more sophisticated testing, provide your own rules file:

```shell
sc server --engine /path/to/rules.json
```

The JSON format is:

```json
{
  "callback_wait": "100ms",
  "rules": [
    {
      "format": "sha256",
      "content": "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
      "result": "your.custom.finding"
    }
  ]
}
```

`callback_wait` is optional and must be a duration string such as `"100ms"` or
`"2s"`; `--callback-wait` overrides it when passed.

Supported hash formats are `sha1` and `sha256`. Generate a hash for your test file with:

```shell
shasum -a 256 /path/to/your/test-file
```

The rules in your file replace the built-in ones rather than adding to them, so
the startup text doesn't list the sample files with `--engine`. A config that is
missing, unreadable, or not a valid rules file stops the server from starting
instead of quietly falling back to the built-in rules:

```
% sc server --engine foo
Error: opening engine config: open foo: no such file or directory
```

### Callbacks

The emulator supports callbacks. When a `callback` URL is included in an async or fetch request, the server POSTs a JSON payload to that URL containing the processing result (id, findings, checksum, content_type, content_length, creation_date, and metadata). The callback fires after a configurable delay: 100ms by default, `callback_wait` in an `--engine` config, or `--callback-wait` which overrides both. With `-v`, the startup log shows the effective value.

Callbacks are fire-and-forget: if the target URL is unreachable, the delivery fails silently and the server continues operating normally.

## Using the Docker image in CI

The Docker image is the simplest way to run the emulator as a service in CI pipelines for integration testing.

### GitHub Actions

Use the `services` block to start the emulator alongside your test job:

```yaml
jobs:
  test:
    runs-on: ubuntu-latest
    services:
      scanii:
        image: ghcr.io/scanii/scanii-cli:latest
        ports:
          - 4000:4000
        options: >-
          --health-cmd "wget -qO- http://localhost:4000/v2.2/ping || exit 1"
          --health-interval 5s
          --health-timeout 3s
          --health-retries 5
    env:
      SCANII_ENDPOINT: http://localhost:4000
      SCANII_KEY: key
      SCANII_SECRET: secret
    steps:
      - uses: actions/checkout@v4

      - name: Run integration tests
        run: make test-integration
```

If you need the emulator across a matrix of operating systems (including macOS and Windows where Docker `services` are not available), download the binary from GitHub Releases instead:

```yaml
jobs:
  test:
    runs-on: ${{ matrix.os }}
    strategy:
      matrix:
        os: [ubuntu-latest, macos-latest, windows-latest]
    steps:
      - uses: actions/checkout@v4

      - name: Download scanii-cli
        shell: bash
        run: |
          case "${{ runner.os }}" in
            Linux)   OS=linux;   ARCH=amd64; EXT=tar.gz ;;
            macOS)   OS=darwin;  ARCH=amd64; EXT=tar.gz ;;
            Windows) OS=windows; ARCH=amd64; EXT=zip    ;;
          esac
          gh release download --repo scanii/scanii-cli \
            --pattern "scanii-cli-*-${OS}-${ARCH}.${EXT}" \
            --dir /tmp
          # Extract and add to PATH
          if [ "$EXT" = "tar.gz" ]; then
            tar -xzf /tmp/scanii-cli-*.${EXT} -C /tmp
          else
            unzip /tmp/scanii-cli-*.${EXT} -d /tmp
          fi

      - name: Start the emulator
        shell: bash
        run: |
          /tmp/scanii-cli-*/sc server &
          # Wait for the server to be ready
          for i in $(seq 1 30); do
            curl -sf http://localhost:4000/v2.2/ping && break
            sleep 1
          done

      - name: Run integration tests
        run: make test-integration
```

### GitLab CI

```yaml
test:
  image: your-app-image:latest
  services:
    - name: ghcr.io/scanii/scanii-cli:latest
      alias: scanii
      command: ["server", "--address", "0.0.0.0:4000"]
  variables:
    SCANII_ENDPOINT: http://scanii:4000
    SCANII_KEY: key
    SCANII_SECRET: secret
  script:
    - make test-integration
```

### Docker Compose

For local development, add the server to your `docker-compose.yml`:

```yaml
services:
  scanii:
    image: ghcr.io/scanii/scanii-cli:latest
    command: ["server", "--address", "0.0.0.0:4000"]
    ports:
      - "4000:4000"
    healthcheck:
      test: ["CMD", "wget", "-qO-", "http://localhost:4000/v2.2/ping"]
      interval: 5s
      timeout: 3s
      retries: 5

  your-app:
    build: .
    depends_on:
      scanii:
        condition: service_healthy
    environment:
      SCANII_ENDPOINT: http://scanii:4000
      SCANII_KEY: key
      SCANII_SECRET: secret
```

### Test credentials

When using the emulator (Docker or binary), the default credentials are:

| Setting | Value |
|---------|-------|
| Endpoint | `http://localhost:4000` |
| API Key | `key` |
| API Secret | `secret` |

## JSON output

Add `--json`, or `-j`, to any command to read its result from a script:

```shell
sc files process uploads --json
```

```json
{
  "endpoint": "api-us1.scanii.com",
  "region": "us1",
  "files": [
    {
      "path": "uploads/eicar.txt",
      "result": "findings",
      "findings": ["content.malicious.eicar-test-signature"],
      "error": null,
      "id": "8bcbd200817a43398023d4236ccf3830",
      "scanned_at": "2026-12-22T16:40:02Z",
      "content_type": "text/plain",
      "size": 68,
      "sha1": "3395856ce81f2b7382dee72602f798b642f14140",
      "sha256": "275a021bbfb6489e54d471899f7db9d1663fc695ec2fe2a2c4538aabf651fd0f",
      "metadata": {}
    },
    {
      "path": "uploads/huge.iso",
      "result": "failed",
      "findings": null,
      "error": { "message": "File is too large", "status": 413, "request_id": "req_9f3a1c" },
      "id": null,
      "scanned_at": null,
      "content_type": null,
      "size": 5368709120,
      "sha1": null,
      "sha256": null,
      "metadata": {}
    }
  ],
  "summary": { "files": 2, "findings": 1, "no_findings": 0, "failed": 1, "pending": 0, "not_scanned": 0, "duration_ms": 1840 },
  "error": null
}
```

- A run prints one JSON object to stdout. Progress, warnings and logs go to stderr.
- Every field is always there. `null` means that it is not known, `[]` that there are none.
- Exit codes are the same as with text, so findings still exit 0. Look at `result`.
- Dates are RFC 3339 in UTC, to the second except in a trace. Sizes are in bytes, and names that end in `_ms` are in milliseconds.
- `region` is `null` when the endpoint isn't one of Scanii's, as with the emulator.
- The secret of an API key is never printed, and neither is the token of a sign-in.
- Fields can be added in any release. Changing or removing one takes a new major version, so ignore the fields you don't know. The text of a `message` can change.

### What came of a file

Every file is listed in `files`, sorted by `path`, and `result` is one of these:

| `result` | Meaning | `findings` |
|----------|---------|------------|
| `findings` | Scanned, and something was found | the list |
| `no_findings` | Scanned, and nothing was found | `[]` |
| `failed` | Could not be read or scanned, `error` says why | `null` |
| `pending` | Sent, but there is no result yet. Get it with `sc files retrieve ID` | `null` |
| `not_scanned` | Never scanned: the file is empty, is hidden and `--ignore-hidden` was used on it, or was left when the account ran out of credits | `null` |

Only `no_findings` means that a file was scanned and nothing was found. Files that `--ignore-hidden` leaves out of a folder are not listed.

This only succeeds when every file in a folder was scanned and has no findings:

```shell
sc files process uploads --json | jq -e '.error == null and (.files | length > 0 and all(.result == "no_findings"))'
```

- `sha1` comes from the API. `sha256` is computed by `sc`, so it is `null` for `fetch` and `retrieve`, and for files that failed or were never sent.
- `path` is the link for `fetch`, and `null` for `retrieve`. A path that isn't valid UTF-8 has `�` in place of the invalid bytes.
- With `--archive-password`, the files in an archive are listed as `archive.zip!name`, twice if it holds two with the same name. An archive that wasn't read to its end because the credits ran out is also listed itself, as `not_scanned`.
- A run over several paths uses the same JSON object, with all files in one sorted `files` list and one combined `summary`. `symlink_dirs_skipped` is included in `summary` when nonzero.
- `summary.symlink_dirs_skipped` counts directory links skipped inside a selected directory. A directory link passed as an input is scanned.

### Errors

The `error` next to `files` says what stopped a run that has something to show for it, for example the account running out of credits half way through a folder. Files can then be missing from the list if a folder couldn't be read, and `message` says so. A command that fails outright prints only the error:

```json
{
  "error": {
    "message": "there's no token with this ID. It may have expired, or been deleted already.",
    "status": 404,
    "request_id": "req_9f3a1c"
  }
}
```

`status` is the HTTP status the API answered with, and `request_id` is what to quote to support. Both are `null` when the API had no part in it.

### Each command

| Command | JSON |
|---------|------|
| `sc files process`, `async`, `fetch`, `retrieve` | As above. `fetch` and `retrieve` have one entry in `files` |
| `sc files trace` | `endpoint`, `region`, `id`, `events`: a list of `timestamp`, `message` |
| `sc files delete`, `delete-trace`, `sc auth-token delete` | `endpoint`, `region`, `id`, `deleted` |
| `sc auth-token create`, `retrieve` | `endpoint`, `region`, `id`, `created_at`, `expires_at`. The `id` is the token itself, so keep it out of logs |
| `sc login` | `name`, `endpoint`, `region`, `signed_in`, `stored_in`: `password_store` or `file`. Needs `--region` |
| `sc logout` | `name`, `signed_out`: the email address, or `null` when nobody was signed in, `ended`: `false` when Scanii couldn't be told yet |
| `sc ping` | `endpoint`, `region`, `api_key`, `signed_in`, `duration_ms` |
| `sc account` | `endpoint`, `region`, `name`, `created_at`, `credits`: `left`, `total`, `keys`: a list of `api_key`, `active`, `last_used_at`, `detects`, `users`: a list of `email`, `last_sign_in_at` |
| `sc profile list` | `profiles`: a list of `name`, `default`: whether commands use it without `-p`, `endpoint`, `region`, `api_key`, `signed_in`, `created_at` |
| `sc profile create` | `name`, `endpoint`, `region`, `api_key`, `checked`. Needs `--endpoint` and `--credentials`. `checked` is `false`: the key is saved without trying it |
| `sc profile select` | The same fields as one entry of `sc profile list`. Needs the name of the profile |
| `sc profile delete` | `name`, `deleted`, `default_profile`: the name of your default profile from now on, or `null` when `sc` can't tell |
| `sc version` | `version`, `built_at`, `go`, `os`, `arch` |

With `--perf`, the `sc files` commands add `performance`: `requests`, `reused_connections`, `request_id` when there was only one request, and the mean `dns_ms`, `connect_ms`, `tls_ms`, `request_transfer_ms`, `server_processing_ms`, `response_transfer_ms` and `total_ms`. A phase that didn't happen is `null`.

`sc server`, `sc completion` and help have no result to print, so they fail with an error when used with the flag.

A profile has either a key or a sign-in: `api_key` is `null` for one that is signed in, and `signed_in` is `null` for one with a key. `signed_in` has `email`, `name`, `account_id`, `account_name`, `expires_at` and `ended`, which is `true` once `sc` knows that the sign-in is over.

## Colors and scripts

Output is plain text without color when it is piped or when `NO_COLOR` is set. Terminals without 24-bit color get the closest of the 256 colors.

The text is meant for people and can change in any release, so don't parse it: use [`--json`](#json-output). The exit code is 0 when `sc` did what you asked, non-zero when it didn't. `sc files process` exits 0 when it scanned everything, with or without findings, so the exit code does not tell you whether a file is safe.

## Global flags

| Flag | Description |
|------|-------------|
| `-v, --verbose` | Enable debug logging |
| `-p, --profile NAME` | Use this profile instead of [your default one](#1-configure-a-profile) |
| `-j, --json` | Print the result as [JSON](#json-output), for scripts |

## All commands

| Command | Description |
|---------|-------------|
| `sc profile create [name]` | Create or update a profile, the one named `default` without a name |
| `sc profile select [name]` | Pick your default profile |
| `sc profile list [name]` | List profiles or show details of one |
| `sc profile delete <name>` | Delete a profile |
| `sc login` | Sign in with the browser, without an API key |
| `sc logout` | Sign out |
| `sc ping` | Test API connectivity |
| `sc account` | Show account information |
| `sc files process <path...>` | Synchronous file/directory scan |
| `sc files async <path...>` | Asynchronous file/directory scan |
| `sc files fetch <url>` | Fetch and scan a remote URL |
| `sc files retrieve <id>` | Retrieve a scan result |
| `sc files delete <id>` | Delete a scan result |
| `sc files delete-trace <id>` | Delete a scan result's processing trace |
| `sc files trace <id>` | Retrieve the processing trace for a scan result |
| `sc auth-token create` | Create a temporary auth token |
| `sc auth-token retrieve <id>` | Retrieve token details |
| `sc auth-token delete <id>` | Revoke a token |
| `sc server` | Run a Scanii emulator on this computer |
| `sc version` | Display version and build info |

Run `sc help` or `sc <command> --help` for detailed usage of any command.

## Known limitations

- The emulator engine does not perform real content analysis; it matches files by hash only
- Requests that fail to download a remote URL via `/files/fetch` record an error but the result is still stored

## License

See [LICENSE](LICENSE) for details.
