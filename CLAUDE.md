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
| Stop | SIGTERM or SIGINT: one SIGTERM to the app; exit 0 when it ends as a stop; after **8 s** (`program.StopBound`), SIGKILL to its process group and exit 137 |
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

- **Renovate is the update path.** It is scheduled every 6 hours, and runs
  after every merge to main and whenever CI finishes on one of its branches,
  from `.github/workflows/renovate.yml`, which calls divbast/ci's
  `renovate.yml`. Each green update joins main's merge queue, which tests
  it on top of main and merges it with a squash, while the repository
  variable `CHANGEDETECTION_AUTOMERGE` is `enabled`; any other value stops
  queueing from the next run. Renovate rebases an open update only when it
  conflicts with main, and a PR that fails in the queue is marked red until
  its next commit. A scheduled Renovate run rebuilds a failed Renovate pull
  request, up to 3 times in 7 days, and then it waits for a person. A major
  of `dhi.io/node` waits for approval on the Dependency Dashboard, by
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

- **The image's Python packages are a uv project**: `pyproject.toml` and
  `uv.lock` at the root. divbast/ci's `divbast-pins`, run with
  `go run ./cmd/divbast-ci-checkout` and then
  `go -C .ci run ./cmd/divbast-pins -C ..`, writes `pyproject.toml`, has
  uv resolve it into `uv.lock`, keeping every version the `uv.lock`
  already there allows, and writes what follows from the lock. It writes
  every file or none. With `-check` it locks nothing and writes nothing:
  it diffs every file against what it would write from the `uv.lock`
  there is, then runs `uv lock --check --offline`. `just lint` runs the
  check, as `.ci/bin/divbast-pins -C . -check`, in divbast/ci's `app-lint`.
  What only this image needs, the Playwright driver's ARGs and following
  upstream's Playwright range, is `go run ./cmd/divbast-playwright`, below
- **`pyproject.toml`** is, in order: changedetection.io's
  `requirements.txt` at `${CHANGEDETECTION_COMMIT}`, normalised; then
  `python/sources.toml`'s `extra`; then what upstream's `Dockerfile`, at
  the same commit, installs beside it: `opencv-python-headless` in the
  range it asks (`python/sources.toml`'s `[[ranged]]`), and what
  playwright-python's `pyproject.toml` at `PLAYWRIGHT_COMMIT` requires
  (pyee and greenlet, its `[[tagged]]`). Playwright itself is
  built from its tag, outside the lock. `[tool.uv]` holds every resolve
  to CPython on Linux (`environments`); it sets no `exclude-newer`, so uv
  takes the newest release
- **`python/sources.toml`**, which divbast/ci's README describes key by
  key, holds:
  - `requirements`: upstream's `requirements.txt`, by https URL at
    `${CHANGEDETECTION_COMMIT}`;
  - `extra`, `leave_out` and `drop`, each entry with its reason; only
    `drop` has one: changedetection-io, which the skins require, as
    upstream's requirements.txt leaves the app out of the resolution. A
    `leave_out` upstream no longer names, a `drop` nothing requires any
    more, and a `drop` the project names itself each fail the command;
  - `build`: what the group `build` needs beyond what the builds ask
    for, each with its reason: ninja, which meson-python and
    scikit-build run as a program; pycparser, for cffi, built first;
    hatch-mypyc and mypy, for chardet's mypyc hook; vcs-versioning above
    its pre-release; and lower bounds on the backends a source release
    names with no version, since Renovate's pep621 manager skips a
    dependency with none. The command writes the rest of the group from
    the `[build-system]` requires of each source release of
    `PYTHON_FROM_SOURCE`, read from the release `uv.lock` holds, by its
    sha256, never run, and of playwright-python's `pyproject.toml`:
    markers judged for the image's Linux CPython on each architecture,
    each backend's asks met together with `build`'s in one range (lxml's
    Cython below 3.3, charset-normalizer's setuptools below 84.3), and
    asks no release meets together an error naming both. What a build
    alone pins with `==` is its own group's, not `build`'s. A backend the
    image builds from source itself (cffi) is left out, and its locked
    release must meet the asks. pip, the build venv's own, meets a bare
    ask; one with a version fails. The command locks again until the
    group stays, and `-check` reads the committed lock's source releases;
  - `alone`: jq and litellm, each of which asks for a backend at a
    version no other build takes. Each gets the group `build-<name>`:
    what its source release's `[build-system]` pins with `==`, read from
    the release `uv.lock` holds, by its sha256, from the archive, never
    run. Playwright gets `build-playwright` the same way, from
    playwright-python's `pyproject.toml` at `PLAYWRIGHT_COMMIT`, by its
    `[[tagged]]` entry. Each
    group conflicts with `build` in `[tool.uv]`, so uv resolves it apart.
    When a lock moves a package to a release that asks for other
    backends, the command locks again, until the groups stay. Its venv
    takes `build`, then its own group over it. A package in `alone` that
    the image does not build from source, or whose release pins nothing
    with `==`, fails the command;
  - `wheels`: tiktoken, the one package the image takes PyPI's compiled
    wheels of: its source release carries no Cargo.lock, nor does its
    tag. The command fails when a package of `wheels` has no manylinux
    wheel, for the image's CPython or abi3, on each architecture, that
    needs glibc 2.41 or older, or ships none compiled at all. The key
    selects ci's `PYTHON_FROM_SOURCE` model;
  - `[[ranged]]`: `opencv-python-headless`, in the one range upstream's
    Dockerfile asks;
  - `[[tagged]]`: `playwright`, from `microsoft/playwright-python`'s tag,
    `PLAYWRIGHT_VERSION` at `PLAYWRIGHT_COMMIT`, refused outside the
    range upstream's Dockerfile asks
- **Which file each package installs from:** its wheel, when every wheel
  of its release is pure, on PyPI as in `uv.lock`; otherwise its source
  release, built in the image against DHI's libraries. `uv.lock` holds
  only the wheels the image's Python can take, so the command also asks
  PyPI's JSON API of each pure release with a source release: frozenlist
  ships a pure wheel beside compiled ones for older Pythons alone, and is
  built from source, so it keeps its C code. The command writes the list
  into the Containerfile's `PYTHON_FROM_SOURCE`; the fetch stage writes
  it as `formats.txt` (`--only-binary :all:` and `--no-binary <list>`),
  which every download and build reads, and `check-imports.py` holds the
  compiled modules to it. A package with compiled wheels and no source
  release fails the command, unless `wheels` names it
- **Both architectures:** the command reads the app's set from `uv
  export`, each marker judged for x86_64 and aarch64, and refuses a lock
  that installs different packages on each, since the image takes one
  set for both
- **The fetch stage** copies uv in by digest and exports, offline, the
  app's set and each group from `uv.lock`, each requirement with every
  sha256 the lock holds. pip downloads each and checks each file: the
  groups as wheels; then the app's set, by `formats.txt`, whose source
  releases' metadata pip reads through the build venv's backends with
  the network on. The Rust crates follow, by cargo, from each source
  release's Cargo.lock. Everything after runs with no network
- **A build venv takes pip's best wheel for the toolchain's Python**,
  compiled where the backend ships one (maturin, ninja, mypy, librt):
  build tools run while the image builds and never reach it
- **pip check** runs on the app's venv in the app stage, judged by
  `python/pip_check.py`: a missing package passes only if
  `pyproject.toml`'s `override-dependencies` drops it, from
  `python/sources.toml`'s `drop`; any other answer of pip's fails.
  `python/pipcheck_test.go` runs it against a stand-in pip
- **litellm's model cost map is fetched at every build, unpinned, by
  decision**, so the copy the image serves is as new as the build: the
  fetch stage downloads `LITELLM_COST_MAP_URL`, litellm's own default
  `LITELLM_MODEL_COST_MAP_URL`, with three retries, then from GitHub's API
  with no token; the deps stage checks
  the litellm source release against `uv.lock`'s sha256s and that it still
  names that URL, puts the map in place of both copies it carries (the
  top-level JSON its native module compiles in, and the package's backup
  JSON), keeping the release's own top-level JSON as
  `/src/cost-map-release.json`, and builds the wheel from that tree.
  `check-imports.py` (`check_cost_map`) then checks, in libcheck, by
  litellm's public `litellm.model_cost` and the two JSON files alone: most
  of the fetched map's entries are served as the file has them; where the
  fetched map and the release's differ, litellm serves the fetched entry
  more often than the release's; and the fetched map holds at least
  `SHRINK` (0.5, our own figure) times the release's entries. The match is
  not exact because litellm serves the model an alias names in place of
  each entry with `alias_of`, and leaves out the key
  `fallback_generalizations`; neither is compared where the maps differ,
  since a correct image could seem to serve the release's. Never have the
  check read litellm's private modules, whose names change between
  releases. It does not see the backup JSON, which only the deps stage's
  `cp` puts in place. No lock or `-check` holds the map. The image sets
  `LITELLM_LOCAL_MODEL_COST_MAP=True`, so litellm never fetches
  it at import; since litellm's switch wins over upstream's
  `LITELLM_FETCH_PRICING_FROM_GITHUB`, a user opts back in with
  `LITELLM_LOCAL_MODEL_COST_MAP=False`, as the README says. The image
  also sets `HF_XET_LOG_DEST=/dev/null`: hf-xet otherwise tries a log
  file under the read-only `$HOME` and prints that it cannot, and
  hf-xet 1.8.0 reads the empty value its documentation gives for the
  console as unset. libcheck builds from the toolchain, not the final
  stage, so it passes both variables to `check-imports.py` itself;
  `TestImageEnv` holds the image's own ENV to the same values
- **`test/acceptance/imports`** imports, in the image, under the
  contract, with no network, every top-level module of every
  distribution in `/app/venv`, by `-I` and no `-O`, as PID 1 runs the
  app. PyYAML's `_yaml` must fail, and alone: DHI's libyaml does not
  build PyYAML's C extension, as `check-imports.py` says. Once `_yaml`
  imports, the test fails until the exception is taken out
- **Playwright's tags bound Renovate.** `python/renovate-bounds.json`, a
  preset `renovate.json` extends, holds playwright-python's tags to the
  range upstream's Dockerfile asks of `playwright`, which divbast-pins
  writes from that Dockerfile, by the `[[tagged]]` entry; Renovate reads
  main's copy, so a tag outside the range is never proposed. When a
  changedetection.io release moves its range past `PLAYWRIGHT_VERSION`,
  that release's own pull request moves Playwright: its post-upgrade run
  of `go run ./cmd/divbast-playwright` (`internal/playwright`'s
  `FollowUpstreamPlaywright`, which only the run without `-check` does),
  before divbast-pins, sets `PLAYWRIGHT_VERSION` and `PLAYWRIGHT_COMMIT`
  to the newest playwright-python tag in the new range, from GitHub's
  API (with `GITHUB_TOKEN` when set), and writes the driver and its
  sha512; divbast-pins then writes Playwright's group and requirements
  and the bounds from the new commit. With no tag in range, it fails, so
  the pull request stays red until one is.
  The driver is npm's `playwright-core` at the `driver_version`
  playwright-python's `setup.py` names, which is not the Python
  package's own version, checked by the sha512 the tool writes.
  `go run ./cmd/divbast-playwright -check` writes nothing and fails when
  the driver's ARGs are stale or `PLAYWRIGHT_VERSION` is outside the
  range; `just lint` runs it
- **Renovate** moves `uv.lock` within `pyproject.toml`'s ranges by its
  pep621 manager, `in-range-only`, and all of it by weekly lock file
  maintenance. Each such pull request, and changedetection.io's,
  Playwright's, the DHI Python's and divbast/ci's, runs
  `go run ./cmd/divbast-ci-checkout` and then
  `go -C .ci run ./cmd/divbast-pins -C ..`, with golang and uv installed,
  since a package that moves can change the licences label,
  `PYTHON_FROM_SOURCE` and a group alone, and a new divbast-pins can
  write them differently; changedetection.io's and Playwright's run
  `go run ./cmd/divbast-playwright` between the two, and divbast/ci's runs
  `go mod tidy` after the checkout and `go -C test mod tidy` last. The
  root `go.mod`'s, today a new Go minor on its `go` line, runs
  `go run ./cmd/divbast-ci-checkout`, `go mod tidy`, `go run ./cmd/modsync`
  and `go -C test mod tidy`; a major runs none of them, and a person makes
  it
- **The locked releases bound Renovate too.** Renovate's pep621 manager
  reads only `pyproject.toml`'s range, and its update of one package runs
  `uv lock --upgrade-package <name>==<version>`, which fails when a
  locked release forbids that version (inscriptis 2.7.7's `lxml<6.2.0`).
  So the command reads the Requires-Dist in the metadata it reads for
  the licences of each package of the app's set, judged as pip check judges it,
  with the extras the lock asks, and writes into
  `python/renovate-bounds.json`, for each of `pyproject.toml`'s packages
  they cap, an `allowedVersions` of their `<`, `<=`, `!=`, `==` and `~=`
  clauses. A clause Renovate might not read as PEP 440 is left
  out, since Renovate refuses the whole configuration for one. A marker
  the command cannot judge counts, since a cap too many only leaves a
  release to lock file maintenance, which moves the packages together
  and writes the bounds again. Only the app's packages are read, not the
  build groups', so a build backend that caps one of `pyproject.toml`'s
  packages is not covered: that package's pull request fails its
  artifacts, and lock file maintenance still moves the two together.
  With no `build/licences.json` there is no metadata to read, and the
  command says that it wrote no caps

## Where the shared parts live

- **divbast/ci**, checked out by `just setup` into `.ci/` at the one commit
  every workflow pins: the reusable workflows, the recipes the justfile
  imports, the Go tools in `.ci/bin/`, `divbast-pins`, the licence check
  `share/pins/check-licences.py`, the acceptance `harness` and the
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
- `just lint`: every lint gate, in both Go modules, with `modsync -check`,
  divbast/ci's `divbast-pins -check` and `divbast-playwright -check`.
  Needs Docker logged in to dhi.io, for `docker build --check`, and the
  network, for PyPI, GitHub, npm and crates.io
- `go -C .ci run ./cmd/divbast-apt-lock -C ..`: `apt.lock.json` from
  `apt.toml`, as above; `divbast-apt-lock -check` is part of `just lint`
- `go -C .ci run ./cmd/divbast-pins -C ..`, after
  `go run ./cmd/divbast-ci-checkout`, with `-check` or without:
  `pyproject.toml`, `uv.lock` and what follows from them, as above
- `go run ./cmd/divbast-playwright`, with `-check` or without: the
  Playwright driver's ARGs, as above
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
  Playwright tool, `cmd/divbast-playwright`, on the standard library and
  **one package of divbast/ci's, `supervise`**, which itself imports
  nothing else. It replaces divbast/ci with `./.ci`; the Containerfile
  copies ci's `go.mod` and `supervise/` there, and nothing else of ci, so
  any other package of ci's fails the build. `cmd/divbast-ci-checkout`
  **never imports divbast/ci**: Renovate, whose clone has no `.ci`, runs
  it to get one. `test/` is a module of its own, the acceptance suite,
  which imports ci's `harness` and `contract` through
  `replace github.com/divbast/ci => ../.ci`. All other code that imports
  divbast/ci goes under `test/`. Renovate reads the root module alone,
  and after each of its Go updates short of a major runs
  `go run ./cmd/divbast-ci-checkout`, then `go mod tidy`,
  `go run ./cmd/modsync` and `go -C test mod tidy`; a move of ci's pin
  runs the checkout and both tidies too. A person makes a major, and runs
  `go run ./cmd/modsync`. `just lint` fails when the two are out of step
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
  divbast/ci's `supervise`, each Python package's and the crates their
  dist-info SBOMs list, the npm packages Playwright's driver bundles,
  every `License:` of each added DHI package's copyright file, Node's
  LICENSE, read at one release
  and held for its major (the entry is keyed `nodejs-<major>`, so only a
  new major forces a new reading), and the poppler carrier's SBOM. The
  libcheck stage's run of divbast/ci's `check-licences.py`, with
  `build/licences_local.py` beside it, which reads the npm packages
  (`--notices`) and Node (`claims` takes `nodejs-*` from the copyright
  check), reads them from the tree and fails the build,
  printing the expression to set, unless `LICENSES` is exactly them, in
  order. `build/licences.json` holds what declares no SPDX expression,
  each read from its licence files by hand: a Python package's, held to
  the metadata it had when read; a Debian `License:` name; a copyright
  file that is not machine-readable, held to its sha256; Node's
  components. Its `other` list holds the terms of everything but the
  Python packages and their crates: the npm packages, the DHI packages,
  Node and the carrier, which the check holds to the tree
- **divbast/ci's `divbast-pins` writes the label**, in the same run as
  the locks, so in every Renovate pull request that moves a Python
  package, from the packages of `uv.lock`'s app set: from the
  table's own terms, each package's metadata (the wheel's METADATA,
  which PyPI serves beside it, a source release's PKG-INFO, Playwright's
  `pyproject.toml` license), the crates' licences
  and the `other` list, in the check's own normal form and order. The
  crates are those maturin compiles into each wheel, as the SBOM it
  writes lists them: read from the source release's
  Cargo.lock and the extension's Cargo.toml, each crate's licence from its
  Cargo.toml in the release or in its archive on crates.io, following
  Cargo's resolver (features unified across the workspace, every target,
  no dev-dependencies). So a crate's new licence, in any pull request that
  moves a Python package, goes green by itself. A crate with no licence, a
  release with no Cargo.lock, or a dependency the lock does not answer
  once fails the run, naming it. It
  takes out a python entry whose package now declares a
  License-Expression, which wins over the entry, and one for a package
  the lock no longer holds. What only a
  person can read stays a red build naming it: a package with no
  License-Expression and no entry, one whose License line or classifiers
  changed, and any new term among the npm packages, DHI packages, Node
  or the carrier, which the check prints the `other` list for. ci tests
  the check against its writer; the build runs the hook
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
  `licences_local.py` are, under ruff and ty; either way with a Go test
  that runs it, or the build that runs it, against fixtures and sees each
  way it can fail fail
- A test suite that has never failed proves nothing. When adding a check, prove
  it can fail before trusting it
