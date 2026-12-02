<!-- SPDX-License-Identifier: BSD-2-Clause -->
<!-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee> -->

# changedetection-oci-image

[changedetection.io](https://github.com/dgtlmoon/changedetection.io), which
watches web pages for changes and sends notifications, in a container image
that will run at zero Linux capabilities, with no new privileges, on a
read-only root filesystem as uid 65532, with no shell. It is built on
Docker Hardened Images' Python, from upstream's release tag by commit, with
every Python package locked by sha256. Pages that need a browser are
fetched through `ghcr.io/divbast/chromium`, which divbast publishes from
`divbast/chromium-oci-image`.

The image will be `ghcr.io/divbast/changedetection`. The Containerfile
builds the app, its Python packages, OpenCV and Playwright; the image's
own PID 1 and its acceptance suite are still to come, and the publish
job rehearses, so nothing reaches ghcr.io. The organisation's settings,
rulesets and Renovate wiring live in `divbast/infra`.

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

To be written once the image is built and measured: the port, the data
directory, the size of `/tmp`, the processes, the health check and the stop
time. Until then, the tests in `test/acceptance` hold the template demo to
divbast's usual contract: no capabilities, no new privileges, a read-only
root, uid 65532, no shell and no package manager.

## Measured facts

To be written once the image is built and measured.

## Updates and publishing

- **Renovate is the update path.** It runs every morning, after every
  merge to main and whenever CI finishes on one of its branches, from
  `.github/workflows/renovate.yml`, which calls divbast/ci's
  `renovate.yml`. It merges its own pull requests once every check passes
  while the repository variable `CHANGEDETECTION_AUTOMERGE` is `enabled`;
  any other value stops merging from the next run
- **A merge never publishes.** `build.yml`'s daily run is the publishing
  slot. For now its publish job keeps `rehearse: true`, which sends
  everything to a registry inside the job; it is removed when the image is
  ready to publish. `stall.yml` checks each day that updates still flow,
  without the slot check until the first image is public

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
- **It writes** `python/requirements.lock`, `python/build.lock` (the
  venv every source build shares), a `python/build-<package>.lock` for
  each package pins.txt pins backends for the build of alone, under
  `# builds <package> alone` (jq, litellm and Playwright, each of which
  asks for a backend at a version no other build takes; that build's
  venv takes build.lock, then its own lock over it),
  `python/files.txt` (every file by sha256 and URL),
  `python/renovate-bounds.json` (a Renovate preset `renovate.json`
  extends), `ty.toml`'s `python-version`, the Containerfile's
  `PLAYWRIGHT_DRIVER_VERSION` and `PLAYWRIGHT_CORE_SHA512`, and pins.txt's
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
  `Dockerfile` at the same commit: Playwright and OpenCV. The tool fails
  when `PLAYWRIGHT_VERSION` is empty or outside the Dockerfile's range, or
  pins.txt's `opencv-python-headless` is. Playwright is built from
  playwright-python's tag, so the tool also checks the lock's pyee and
  greenlet meet what playwright-python's `pyproject.toml` requires at
  `PLAYWRIGHT_COMMIT`. Its driver is npm's `playwright-core` at the
  `driver_version` playwright-python's `setup.py` names, which is not the
  Python package's own version, checked by the sha512 the tool writes
- **Nothing resolves dependencies.** Every package is named in the locks,
  and the build's `pip check` fails on one that is not. A source build's
  own requirements are in its source release alone, so a bound on one is
  a hand-written rule in `renovate.json`, as setuptools' and Cython's are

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
  `docker build --check`, and the network, for PyPI, GitHub and npm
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
- **The acceptance suite is Go, on divbast/ci's harness.** Every
  container it starts runs under `harness.Contract`, the exact confinement
  the contract claims, so a check can never pass under looser settings
  than the image ships with
- **Go is modern and idiomatic, and linted strictly**, under ci's
  `go/golangci.yml`. Bash is for what is short and will stay so: the
  justfile's recipes. A check that runs inside a Containerfile build stage
  is the exception, since a build stage has bash and no Go: it stays bash,
  under ShellCheck `enable=all`, shfmt and `set -euo pipefail`, with a Go
  test that runs it against fixtures and sees each way it can fail fail
- A test suite that has never failed proves nothing. When adding a check, prove
  it can fail before trusting it
