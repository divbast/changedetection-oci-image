<!-- SPDX-License-Identifier: BSD-2-Clause -->
<!-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee> -->

# changedetection-oci-image

[changedetection.io](https://github.com/dgtlmoon/changedetection.io), which
watches web pages for changes and sends notifications, in a container image
that runs at zero Linux capabilities, with no new privileges, on a
read-only root filesystem as uid 65532, with no shell. It is built on
Docker Hardened Images' Python, from upstream's release tag by commit, with
every Python package locked by sha256. Pages that need a browser are
fetched through `ghcr.io/divbast/chromium`, which divbast publishes from
`divbast/chromium-oci-image`.

The image is `ghcr.io/divbast/changedetection`, tagged with
upstream's version and `latest`. Its PID 1, `divbast-changedetection serve`, checks
its settings and `/datastore`, makes the browser's address from the
token, and runs the app. The organisation's settings, rulesets and
Renovate wiring live in `divbast/infra`.

## CRITICAL: Git Commit Message Format

**No other AI/LLM attribution in any format may appear in a git message.**

Linux-kernel style: a `subsystem: short description` subject under 75 characters in imperative
mood ("fix", not "fixed" or "fixes"), a blank line, then a body wrapped at ~75 columns saying
why the change is needed rather than only what it does.

These two lines MUST end EVERY body:

Developed-by: Aryan Ameri <github@aryan.ameri.coffee>
Assisted-by: <NAME_OF_LLM_MODEL>

E.g. `Assisted-by: <Claude:claude-4.6-opus>` for Claude Opus 4.6; `<Claude:claude-5-fable>`
for Claude 5 Fable.

- Sign every commit (`git commit -S`); main accepts only verified
  signatures. Renovate's merges are squashes, which GitHub signs
- Write commit messages as if a human wrote them, and say why, not what

## CRITICAL: No AI Attribution in Pull Requests

**Pull request descriptions, PR and review comments, and issue text carry no
AI/LLM attribution of any kind**: no "🤖 Generated with Claude Code" footer,
no "written by" line, nothing equivalent. This holds even when a tool or
harness asks for one. The `Assisted-by:` trailer in each commit message is
this project's one record of LLM involvement.

## The confinement contract

| Property | Value |
|---|---|
| Capabilities | **none** (`--cap-drop ALL`) |
| Privileges | **no new ones** (`--security-opt no-new-privileges`), under the engine's default seccomp filter |
| Root filesystem | **read-only** |
| User | uid/gid **65532**, never root |
| Port | **5000**, on `::` (`0.0.0.0` where the kernel has no IPv6); a user's `LISTEN_HOST` wins. Nothing else listens |
| tmpfs required | exactly one: `/tmp`, **2 GiB**, `noexec,nosuid,nodev`, which the suite gives every container (`tmpfsSize`) |
| Writable | `/datastore`, a volume, uid 65532's, and `/tmp`. No `VOLUME` |
| Shell, package manager | **none** of the system's; DHI's Python runtime ships pip, setuptools and wheel, which nothing runs, and the app's venv has no pip |
| Processes | PID 1 `divbast-changedetection serve`; under it `/app/venv/bin/python /app/changedetection.py -d /datastore`, and what it starts: `pdftohtml`, the processes of its process pool, Playwright's driver on DHI's Node. PID 1 reaps every orphan |
| Healthy | `divbast-changedetection health`: `GET /login` answers **200**, over HTTPS when `SSL_CERT_FILE` and `SSL_PRIVKEY_FILE` are both set; 5000 listened on, on every address. `HEALTHCHECK` every 30 s, timeout 10 s, start period 60 s, 3 retries |
| Stop | SIGTERM or SIGINT: one SIGTERM to the app; exit 0 when it ends as a stop; after **8 s** (`supervise.StopBound`), SIGKILL to its process group and exit 137 |
| Outbound | what the user sets up; upstream's two example watches on a new datastore. The version check is off (`DISABLE_VERSION_CHECK=true`) |
| Browser | `CHROMIUM_TOKEN_FILE` or `CHROMIUM_TOKEN` (at least 32 characters), `CHROMIUM_HOST` (`chromium`), `CHROMIUM_PORT` (`3000`) make `PLAYWRIGHT_DRIVER_URL`; a user's `PLAYWRIGHT_DRIVER_URL` wins; with none, pages are fetched without a browser |

- **The token is visible to the app's users, by decision.** The app
  writes the whole browser URL, token included, to its log, and shows it
  to every logged-in user in its fetcher choices; upstream is not
  patched. Upstream writes it at `INFO` on every check through the
  browser (`_log_fetcher_capabilities`), so only `WARNING` or above
  leaves those lines out, and an error from the browser connection can
  still quote it. The README says so, and to keep the browser on a
  network only the app shares, and advises `LOGGER_LEVEL=WARNING`. Never
  claim the token guards against the app's own users, or that a log
  level hides it
- **`EXTRA_PACKAGES` is refused**, in one line pointing to the README's
  plugin recipe, `test/acceptance/testdata/plugin/Containerfile`, which
  the README copies word for word and `TestPluginRecipe` builds as it is.
  A change to one changes the other
- **A stop during a check that is still fetching outlasts the bound.**
  Upstream's shutdown waits for the fetch's thread, and a fetch of a site
  that never answers takes `DEFAULT_SETTINGS_REQUESTS_TIMEOUT` (45 s) for
  each of upstream's retries: measured 5 min 42 s with the app alone. PID
  1 then kills it at 8 s and exits 137, by decision: 8 s is final, and
  the README explains the 137. What the app saved stays saved
- **Every operator line is the approved text.** PID 1's lines are
  `divbast-changedetection: <what happened>: <what to do>`, on stderr; the
  probe's are `<check>: <reason>`. `cmd/divbast-changedetection`'s tests
  hold each, and the suite matches the ones a container prints as whole
  lines
- **Nothing may add a shell or a package manager to the final image.** The
  patching of what the DHI packages bring moves to the images' rebuilds,
  which only Renovate collects

## Measured facts

Measured on arm64 (Apple Silicon, OrbStack, Docker 29.8) by a throwaway
test sampling `/tmp` with `statvfs` every 10 ms; amd64 under emulation on
the same machine.

- **Image**: arm64 1,275,160,092 bytes unpacked, about 305 MB
  compressed; amd64 about 314 MB compressed
- **`/tmp`**: nothing written by a 400-page PDF watch, Playwright
  screenshots of a 20,000-pixel page or the OpenCV comparison. A restore
  is what fills it: werkzeug keeps the upload there, then upstream
  unpacks the whole backup there (`MAX_RESTORE_UPLOAD_MB` 256,
  `MAX_RESTORE_DECOMPRESSED_MB` 1024 by default). Peaks: 253 MiB for a
  backup of 250 MB that does not compress; **1,082 MiB** for one that
  unpacks to 1,000 MB; 515 MiB for a 540 MB upload the app then refused
  as too large. 2 GiB is about twice the 1,082
- **Stop**: idle 0.87–1.13 s; after PDF and restock checks 0.32–1.23 s;
  during a fetch from a site that never answers, PID 1's SIGKILL at
  8.2 s and exit 137, where the app alone took 5 min 42 s
- **amd64**, under emulation: the same `/tmp` peaks, 0 bytes for the
  PDF and screenshot work and 1,082 MiB for the 1,000 MB restore, with
  272 MiB for the 250 MB one; idle stops 0.51–0.59 s, stops just after
  checks 0.98–0.99 s, and the same forced stop at 8.2 s, with 137

## Updates and publishing

- **Renovate is the update path.** It runs every morning, after every
  merge to main and whenever CI finishes on one of its branches, from
  `.github/workflows/renovate.yml`, which calls divbast/ci's
  `renovate.yml`. It merges its own pull requests once every check passes
  while the repository variable `CHANGEDETECTION_AUTOMERGE` is `enabled`;
  any other value stops merging from the next run. A major of
  `dhi.io/node` waits for approval on the Dependency Dashboard, by
  `renovate.json`'s own rule, as the template's Node layer's does
- **DHI's Debian packages are locked.** `apt.toml` names, as roots, what
  the `toolchain` stage installs and the `runtimelibs` stage downloads,
  and the images each runs in; `apt.lock.json` is written from it by
  divbast/ci's `divbast-apt-lock` (`go -C .ci run ./cmd/divbast-apt-lock
  -C ..`, with `DHI_USERNAME` and `DHI_TOKEN` set), each package at its
  exact build and sha256 for amd64 and arm64, every dependency included.
  The stages install or download exactly that list with ci's
  `apt-locked`, which the build gets through the `divbast-ci` build
  context. Renovate moves the roots, the images and the index date in
  `apt.toml`, as the DHI packages group of divbast/renovate-config, and
  regenerates the lock in the same pull request through
  `go run ./cmd/divbast-ci-checkout`, which is ci's copy, byte for byte,
  and `just lint` fails when it is not. `just lint` also fails, offline,
  when the lock is not `apt.toml`'s or the Containerfile names another
  image than `apt.toml` does
- **A merge never publishes.** `build.yml`'s daily run is the publishing
  slot, and a manual run of `build` publishes at once. `stall.yml`
  checks each day that updates still flow

## The Python packages

- **`go run ./cmd/divbast-pins` writes the locks**, and
  `go run ./cmd/divbast-pins -check` fails, with a diff, when any is stale.
  `just lint` runs the check. It reads:
  - `python/requirements.in`: one `-r` line naming upstream's
    `requirements.txt` at `${CHANGEDETECTION_COMMIT}`;
  - `python/pins.txt`: what upstream leaves unpinned, what a package needs
    that upstream's list leaves out, and the build backends, each under a
    comment saying which;
  - the Containerfile's DHI Python, and its `CHANGEDETECTION_COMMIT`,
    `PLAYWRIGHT_VERSION` and `PLAYWRIGHT_COMMIT`.
- **An upstream release moves pins.txt in its own pull request.** Its
  post-upgrade run (`FollowUpstreamRequirements`, which only the run
  without `-check` does) writes pins.txt to follow upstream's new
  `requirements.txt` before the locks: each `# upstream leaves it
  unpinned:` comment says upstream's new requirement; a pin outside it
  moves to the newest release in it, and one inside it stays; a package
  upstream now leaves unpinned is pinned under that comment, in name
  order; the pin of a package upstream now pins with `==`, of any kind
  but a build backend, goes; and the pin of a package upstream no longer
  names goes, unless a package of the lock still requires it, when it
  stays as one that package needs. Then it settles the lock as `pip
  check` reads it, one change at a time and reading the lock again after
  each, so a release it replaced asks nothing: upstream's ranges first,
  then each pin a requirement of a locked release no longer meets moves,
  up or down, and each requirement nothing pins is pinned under
  `# needed by`, until nothing changes; a new `# needed by` pin nothing
  requires once it settles is left out. Build backends are never
  touched. Each release it takes meets upstream and every package of the
  lock that asks for it, is final, not yanked, and uploaded at least 3
  days ago. A pin that cannot move waits while another can, since that
  move may take away what holds it. The run takes the first move it can,
  in name order, and does not search, so a release taken early can hold
  a pin another order would have freed; once the lock settles, each pin
  the run moved or added is raised to the newest release the settled
  lock allows. A run that cannot settle (no pin can move, for want of a
  release, one old enough, or a requirement upstream's own `==` pin does
  not meet, or the lock comes back to one it held before) fails, naming
  every package held and why, for a person to pin; one held only by a
  release's age goes green once Renovate runs it again. A package it
  would add that builds from source is refused, naming it, since its
  build backends are a person's to pin; and a new package whose licence
  its metadata does not give as an SPDX expression still needs its
  `build/licences.json` entry read by a person, as below. `-check` writes
  nothing: it fails on a pins.txt behind upstream's list, saying what
  changed and that the run without it writes pins.txt
- **It writes** `python/requirements.lock`, `python/build.lock` (the
  venv every source build shares), a `python/build-<package>.lock` for
  each package pins.txt pins backends for the build of alone, under
  `# builds <package> alone` (jq, litellm and Playwright, each of which
  asks for a backend at a version no other build takes; that build's
  venv takes build.lock, then its own lock over it),
  `python/files.txt` (every file by sha256 and URL),
  `python/renovate-bounds.json` (a Renovate preset `renovate.json`
  extends), `ty.toml`'s `python-version` and `ruff.toml`'s
  `target-version`, the Containerfile's `PLAYWRIGHT_DRIVER_VERSION` and
  `PLAYWRIGHT_CORE_SHA512`, and pins.txt's
  pins for each build alone, at the versions that package's own
  `pyproject.toml` pins with `==` in `[build-system]`: Playwright's from
  its tag, jq's and litellm's from the source release the lock takes,
  read from the archive, checked by its sha256, and never run. Renovate
  proposes none of those pins itself; the package's own pull request moves
  them, and the tool fails when a build venv misses what its
  `[build-system]` asks for
- **A package may be pinned once for each environment**: the runtime,
  build.lock, and each package's build alone. A build.lock pin's comment
  says `builds <packages> from source`, which Renovate's manager for those
  lines reads, and a pin for one build alone says `builds <package>
  alone`; the depType each manager gives a line keeps a rule for one
  environment's pin off another's. A build.lock comment may name only
  packages the lock builds from source, so a pin left behind by a build
  that went fails the check
- **A source release with Rust code and no Cargo.lock** fails the build.
  tiktoken's carries none, nor does its tag, so it is the one package the
  lock takes PyPI's compiled wheels of, one for each architecture, by
  name in `internal/pins`' `CompiledWheelReason`; any other package with
  no source release to build is refused, and so is any other compiled
  wheel in requirements.lock
- **A build venv takes pure wheels**, but for the build tools
  `CompiledBuildToolReason` names, which only run while the image builds
  and never reach it: maturin, ninja, librt and ast-serialize
- **Which file each package installs from:** its pure wheel when that is
  all the wheels it ships; otherwise its source release, built in the image
  against DHI's libraries. A package that ships compiled wheels beside a
  pure one, as aiohttp does, is built from source, so it keeps its C code
- **Both architectures:** every requirements file is read for x86_64 and
  aarch64, and the tool refuses one that asks for different packages on
  each, since the image takes one lock
- **Extras:** pip check reads no extra, so the tool fails a lock that
  leaves out a package an extra asks for, such as `requests[socks]`'s
  PySocks, following extras that ask for other extras
- **What upstream installs beside its `requirements.txt`**, from its
  `Dockerfile` at the same commit: Playwright and OpenCV. The tool moves
  `PLAYWRIGHT_VERSION` into the Dockerfile's range when it is empty or
  outside it, as below, and fails when pins.txt's
  `opencv-python-headless` is outside its range. Playwright is built from
  playwright-python's tag, so the tool also holds the lock's pyee and
  greenlet to what playwright-python's `pyproject.toml` requires at
  `PLAYWRIGHT_COMMIT`, moving pins.txt's pin when it must, as below. Its
  driver is npm's `playwright-core` at the `driver_version`
  playwright-python's `setup.py` names, which is not the Python package's
  own version, checked by the sha512 the tool writes
- **Playwright's tags and requirements bound Renovate too.** The image
  builds Playwright from its tag, so no lock holds its metadata:
  `renovate-bounds.json` also holds playwright-python's tags to the range
  upstream's Dockerfile asks of `playwright` (`PlaywrightTags`, as a tag
  pattern), and the lock's pyee and greenlet to what its
  `pyproject.toml` requires at `PLAYWRIGHT_COMMIT` (`PlaywrightAsker`).
  Renovate reads both from main's copy of the preset, so a tag outside
  the range is never proposed. When a changedetection.io release moves
  its range past `PLAYWRIGHT_VERSION`, that release's own pull request
  moves Playwright: its post-upgrade run (`FollowUpstreamPlaywright`)
  sets `PLAYWRIGHT_VERSION` and `PLAYWRIGHT_COMMIT` to the newest
  playwright-python tag in the new range that is at least 3 days old,
  by the tag's date, from GitHub's API (with `GITHUB_TOKEN` when set),
  and the same run writes the driver, its sha512, Playwright's build
  pins and the bounds from the new commit. With no tag in range old
  enough, it fails, naming the newest and when it was tagged, so the
  pull request stays red until one is, and goes green once Renovate
  runs it again
- **A new Playwright moves the pins it needs, in its own pull request.**
  When the tag a playwright-python pull request moves to requires a pyee
  or greenlet that pins.txt's runtime pin is not, its post-upgrade run
  (`FollowPlaywrightRequirements`) moves that pin to the newest final
  release on PyPI that meets Playwright, upstream and every other
  package of the lock that asks for it, is not yanked, and was uploaded
  at least 3 days ago, then writes the locks and the bounds again from
  it, in the same run. With none old enough, it fails, naming the newest,
  as above. main's bounds, which hold those pins to the old Playwright,
  would otherwise keep Renovate from ever proposing the move
- **Every source release's `[build-system]` bounds build.lock.** The
  tool reads the `pyproject.toml` of each source release the lock takes,
  from the archive, checked by its sha256 and never run, and
  Playwright's, from its tag, and `renovate-bounds.json` holds each
  build.lock pin to what they ask of it (`BuildAskers`), leaving out what
  a build alone pins for itself. The build hooks the Containerfile turns
  on count too (`HookRequires`): charset-normalizer's `CYTHON_SPEC`, from
  its `_build_hook/backend.py`, the string for wheels that are not abi3,
  and chardet's custom and mypyc hatch hooks' `dependencies`. A hook file
  missing, or written in a form the tool does not read, fails the run,
  naming it: the tool never reads such a hook as asking for nothing.
  When a package's pull request moves it to a release that asks for a
  backend build.lock's pin is not, its post-upgrade run
  (`FollowBuildRequirements`) moves that pin to the newest final release
  that meets every build and backend that asks for it, is not yanked, and
  was uploaded at least 3 days ago, and writes build.lock again; with none
  old enough, it fails, as above. A new hook the Containerfile turns on
  goes into `buildHooks`, or no bound reads it: the build's
  `--check-build-dependencies` alone then holds it
- **Nothing resolves dependencies.** Every package is named in the locks,
  and the build's `pip check` fails on one that is not

## Where the shared parts live

- **divbast/ci**, checked out by `just setup` into `.ci/` at the one commit
  every workflow pins: the reusable workflows, the recipes the justfile
  imports, the Go tools in `.ci/bin/`, the acceptance `harness` and the
  `contract` suite, and `go/golangci.yml`. A change to ci reaches this
  repository only through the Renovate pull request that moves every pin
  of it at once
- **divbast/renovate-config**, the presets `renovate.json` extends, beside
  this repository's own managers
- **divbast/infra**, the repository's settings, rulesets, `renovate`
  environment, `CHANGEDETECTION_AUTOMERGE`, and the DHI login

## Key commands

- `just setup`: divbast/ci into `.ci/`, then the toolchain from `mise.toml`
- `just build`: the image, `localhost/changedetection:dev`. It does not
  verify the images it builds from; `just ci-tools &&
  .ci/bin/divbast-verify-images` does, with `DHI_USERNAME` and `DHI_TOKEN`
  set
- `just acceptance`, `just test`: the suite, under `ENGINE`, through
  `divbast-testcount`
- `just lint`: every lint gate, in both Go modules, with `modsync -check`
  and `divbast-pins -check`. Needs Docker logged in to dhi.io, for
  `docker build --check`, and the network, for PyPI, GitHub, npm and
  crates.io
- `go -C .ci run ./cmd/divbast-apt-lock -C ..`: `apt.lock.json` from
  `apt.toml`, as above; `divbast-apt-lock -check` is part of `just lint`
- `go run ./cmd/divbast-pins`, `go run ./cmd/divbast-pins -check`: the
  locks and the Playwright driver's pin, as above
- `go run ./cmd/modsync`: gives the test module the root module's
  version and go.sum lines of each module both require
- `just archive`, `just scan`: the image as an OCI archive, then
  `divbast-scan` over it and the published `:latest`
- `just ci`: every gate, locally. Run this before committing

## Where the toolchain comes from

- **`mise.toml` is where tool versions are written**, and every justfile
  recipe but `setup` runs through `mise exec`. The recipes that call
  GitHub, pinact's and zizmor's, take a fine-grained token from
  `GITHUB_TOKEN` and nothing else, as divbast/ci's README says; CI passes
  its own
- **Two Go modules.** The root module is the image's own Go code and the
  pins tool, and requires nothing from divbast/ci. `test/` is a module of
  its own, the acceptance suite, which imports ci's `harness` and
  `contract` through `replace github.com/divbast/ci => ../.ci`.
  Renovate's clone has no `.ci`, so Go cannot load the test module there:
  Renovate reads the root module alone, and after each of its Go updates
  runs `go run ./cmd/modsync`, which needs neither `.ci` nor the network.
  `just lint` fails when the two are out of step
- **Go builds with the toolchain mise installs and nothing else**:
  `GOTOOLCHAIN=local`, and `GOFLAGS=-mod=readonly`

## Code quality

- All linter gates are enforced as errors — fix them, don't suppress them. Any
  suppression, anywhere, needs an explicit, comment-level justification beside
  it to be accepted
- REUSE-compliant SPDX headers on every file; this repository's licence is
  **BSD-2-Clause**. JSON and lock files carry theirs in `.license` sidecars
- **The licences label is what the image ships, checked in the build.**
  The Containerfile's `LICENSES` names every licence of what the image
  adds to DHI's Python: this repository's, changedetection.io's, Go's,
  each Python package's and the crates their dist-info SBOMs list, the
  npm packages Playwright's driver bundles, every `License:` of each
  added DHI package's copyright file, Node's LICENSE, read at one release
  and held for its major (the entry is keyed `nodejs-<major>`, so only a
  new major forces a new reading), and the poppler carrier's SBOM. The libcheck stage's
  `build/check-licences.py` reads them from the tree and fails the build,
  printing the expression to set, unless `LICENSES` is exactly them, in
  order. `build/licences.json` holds what declares no SPDX expression,
  each read from its licence files by hand: a Python package's, held to
  the metadata it had when read; a Debian `License:` name; a copyright
  file that is not machine-readable, held to its sha256; Node's
  components. Its `other` list holds the terms of everything but the
  Python packages and their crates: the npm packages, the DHI packages,
  Node and the carrier, which the check holds to the tree
- **`divbast-pins` writes the label**, in the same run as the locks, so
  in every Renovate pull request that moves a Python package
  (`Licences`): from the table's own terms, each package's metadata (the
  wheel's METADATA, which PyPI serves beside it, a source release's
  PKG-INFO, Playwright's `pyproject.toml` license), the crates' licences
  and the `other` list, in the check's own normal form and order. The
  crates are those maturin compiles into each wheel, as the SBOM it
  writes lists them (`ShippedCrates`): read from the source release's
  Cargo.lock and the extension's Cargo.toml, each crate's licence from its
  Cargo.toml in the release or in its archive on crates.io, following
  Cargo's resolver (features unified across the workspace, every target,
  no dev-dependencies). So a crate's new licence, in any pull request that
  moves a Python package, goes green by itself. A crate with no licence, a
  release with no Cargo.lock, or a dependency the lock does not answer
  once fails the run, naming it. The tool reads TOML with
  `github.com/pelletier/go-toml/v2`, which the gomod rule moves. It
  takes out a python entry whose package now declares a
  License-Expression, which wins over the entry, and one for a package
  the lock no longer holds. What only a
  person can read stays a red build naming it: a package with no
  License-Expression and no entry, one whose License line or classifiers
  changed, and any new term among the npm packages, DHI packages, Node
  or the carrier, which the check prints the `other` list for.
  `build/licences_test.go` runs the check against fixtures, with the
  host's `python3`, sees each way it can fail fail, and passes it on the
  label and table `pins.Licences` writes for them
- **The acceptance suite is Go, on divbast/ci's harness.** Every
  container it starts runs under `harness.Contract`, the exact confinement
  the contract claims, so a check can never pass under looser settings
  than the image ships with. Each test gets its own `--internal` network,
  with the fakes (`test/acceptance/fakes`, Go, built through the
  harness's probe build, from the image under test) answering as the
  watched site, the Apprise receiver, a proxy, and upstream's example and
  version-check hosts; the browser tests add `ghcr.io/divbast/chromium`
  at the digest `testdata/images.Dockerfile` pins, which Renovate moves,
  with its own seccomp profile and token. Waits end on what the API says
  of a check (`check_count`, `checking_now`), never on time, and a test
  stops the app only once it is idle (`idle()`). Requests go from inside
  the container, through the image's Python, and the redactor hides the
  API key, the feed token and the browser's token from every log
- **Go is modern and idiomatic, and linted strictly**, under ci's
  `go/golangci.yml`. Bash is for what is short and will stay so: the
  justfile's recipes. A check that runs inside a Containerfile build stage
  is the exception, since a build stage has bash and no Go: it stays bash,
  under ShellCheck `enable=all`, shfmt and `set -euo pipefail`, or Python
  run by the stage's own Python, as `check-imports.py` and
  `check-licences.py` are, under ruff and ty; either way with a Go test
  that runs it, or the build that runs it, against fixtures and sees each
  way it can fail fail
- A test suite that has never failed proves nothing. When adding a check, prove
  it can fail before trusting it
