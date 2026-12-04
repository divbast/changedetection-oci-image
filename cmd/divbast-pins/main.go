// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Command divbast-pins writes the image's Python locks from what the
// repository pins.
//
// Usage:
//
//	go run ./cmd/divbast-pins [-check] [-C DIR]
//
// It reads, in DIR, the repository's root by default:
//   - the Containerfile's dhi.io/python images, which must be one Python;
//   - python/requirements.in: the app's own requirements, or one -r line
//     naming its upstream's requirements.txt by an https URL at a full
//     commit, written with the Containerfile's ARGs as ${NAME}, such as
//     -r https://raw.githubusercontent.com/<owner>/<app>/${APP_COMMIT}/requirements.txt,
//     or both, the app's own beside the upstream's. A per-line
//     --only-binary in either is dropped, with a note: the lock takes the
//     source release of every package with C code;
//   - python/pins.txt, each pin under a comment saying why it is there;
//   - the Containerfile's CHANGEDETECTION_COMMIT, PLAYWRIGHT_VERSION and
//     PLAYWRIGHT_COMMIT: changedetection.io's commit, and the tag and
//     commit of playwright-python the image builds Playwright from.
//
// Every requirements file is read for each architecture the image builds
// for, and must ask the same of both. A requirement with an extra, as
// requests[socks], needs what the extra asks for in the lock, and so does
// an extra one of those asks of another package, since pip check reads no
// extra.
//
// It fetches that requirements.txt, when requirements.in names one, each
// package's release from PyPI, changedetection.io's Dockerfile and
// playwright-python's setup.py and pyproject.toml at their commits, and
// playwright-core's release from the npm registry. It checks
// PLAYWRIGHT_VERSION is set, and it and pins.txt's opencv-python-headless
// are in the ranges upstream's Dockerfile installs beside its
// requirements, and that the lock's releases meet what playwright-python's
// pyproject.toml requires, and writes:
//   - the Containerfile's PLAYWRIGHT_DRIVER_VERSION, the driver_version
//     setup.py bundles, and PLAYWRIGHT_CORE_SHA512, the sha512, in hex,
//     npm gives for that playwright-core release, which the build checks
//     the driver against;
//   - python/requirements.lock: every package the image installs, for
//     Linux and that Python, at the requirements' own pin or else
//     pins.txt's, with the sha256 of its pure wheel or, for one with C or
//     Rust code, of its source release, which the build compiles; a
//     package that ships compiled wheels beside a pure one is one with C
//     code;
//   - python/build.lock: the build backends pins.txt names for the venv
//     every source build shares, with the sha256 of each wheel a build
//     stage may install;
//   - python/build-<package>.lock: for each package pins.txt pins
//     backends for the build of alone (# builds <package> alone), as jq
//     asks for one Cython exactly, those backends, which that build's
//     venv takes over build.lock's;
//   - python/pins.txt, without -check, to follow upstream's requirements:
//     each "upstream leaves it unpinned" comment says what upstream now
//     asks for; a pin outside it moves to the newest release in it at
//     least 3 days old; a package upstream adds is pinned; the pin of one
//     upstream now pins with == goes, and of one it no longer names,
//     unless the lock still needs it; then each package the lock's
//     releases require is pinned, and each pin a requirement no longer
//     meets moves, until nothing changes, and each pin it moved or added
//     is raised to the newest release the lock then allows. A run that
//     cannot settle fails, naming the packages for a person to pin. With
//     -check, a pins.txt behind upstream's list fails;
//   - python/pins.txt's pins for Playwright's build alone, each set to
//     the version playwright-python's pyproject.toml asks for with == in
//     its [build-system] requires, which the tool also checks Playwright's
//     build venv meets;
//   - python/pins.txt's build.lock pins, each one a source release's
//     [build-system], or a build hook the Containerfile turns on, asks
//     for at another version moved to the newest
//     release at least 3 days old that meets every build that asks for it;
//   - python/files.txt: every file of the locks, once, by its sha256 and
//     URL, which the build fetches and checks before pip reads anything;
//   - python/renovate-bounds.json: a Renovate preset, which the app's
//     renovate.json extends, with a rule for each pin of pins.txt that
//     upstream or a package of either lock bounds from above, as pip check
//     reads the packages' requirements, and for each build.lock pin that
//     a source release's [build-system] or build hook bounds, so Renovate
//     proposes no version of it the build would refuse;
//   - build/licences.json, when there is one: each python entry a
//     package's own License-Expression, or its absence from the lock, no
//     longer needs taken out; and the Containerfile's LICENSES, the
//     image's licences label, from the table's own and other terms, each
//     package's metadata and the licence of each crate a package's
//     extension compiles in, read from its source release's Cargo.lock
//     and each crate's Cargo.toml on crates.io, as
//     build/check-licences.py computes it;
//   - ty.toml: its python-version, set to that Python, so ty checks the
//     app's own code against the Python the image runs, and ruff.toml's
//     target-version, so ruff reads it as that Python too.
//
// Renovate runs it in each pull request that moves one of those pins,
// changedetection.io, Playwright, or the DHI Python.
// With -check it writes nothing, prints a unified diff of each file that
// differs from what it would write, and exits 1 if any does, so CI holds
// the locks to the pins.
//
// Exit codes:
//
//	0  the files written, or, with -check, already current
//	1  a file is stale, with -check; or a pin, the requirements, upstream's
//	   Dockerfile, or a server it reads refused what the files need, or a
//	   file could not be read or written
//	2  the command line is wrong
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"slices"
	"syscall"

	"github.com/divbast/changedetection-oci-image/internal/pins"
)

const name = "divbast-pins"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	src := pins.DefaultSources()
	// Only FollowUpstreamPlaywright asks GitHub's API, and only when
	// upstream moved its Playwright range; a token, when the caller gives
	// one, lifts the anonymous rate limit
	src.API.Token = os.Getenv("GITHUB_TOKEN")
	code := run(ctx, os.Args[1:], &src, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// run is the command, reading upstream from src.
func run(ctx context.Context, args []string, src *pins.Sources, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(stderr)
	check := flags.Bool("check", false, "write nothing; print a diff of each stale file, and exit 1 if any is")
	dir := flags.String("C", ".", "the repository's root `DIR`")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() > 0 {
		complain(stderr, "unexpected argument %q", flags.Arg(0))
		flags.Usage()
		return 2
	}
	root, err := os.OpenRoot(*dir)
	if err != nil {
		complain(stderr, "%v", err)
		return 1
	}
	defer func() { _ = root.Close() }() // every write is checked where it is made
	// -check only reads: a pins.txt behind upstream's list fails, and the
	// run without it writes pins.txt to follow the list
	files, notes, err := pins.Generate(ctx, src, root, pins.Options{FollowUpstream: !*check})
	if err != nil {
		complain(stderr, "%v", err)
		return 1
	}
	for _, n := range notes {
		complain(stderr, "note: %s", n)
	}
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	stale := 0
	for _, p := range paths {
		old, err := root.ReadFile(p)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			complain(stderr, "%v", err)
			return 1
		}
		if bytes.Equal(old, files[p]) {
			continue
		}
		if *check {
			stale++
			if _, err = io.WriteString(stdout, pins.Diff(p, old, files[p])); err != nil {
				complain(stderr, "write the diff: %v", err)
				return 1
			}
			continue
		}
		if err = root.WriteFile(p, files[p], 0o644); err != nil {
			complain(stderr, "%v", err)
			return 1
		}
		if _, err = fmt.Fprintf(stdout, "wrote %s\n", p); err != nil {
			complain(stderr, "write what was written: %v", err)
			return 1
		}
	}
	if stale > 0 {
		complain(stderr, "%d file(s) do not match the pins: run go run ./cmd/%s, and commit what it writes", stale, name)
		return 1
	}
	return 0
}

// complain writes one line to stderr, after the command's name.
func complain(stderr io.Writer, format string, args ...any) {
	// A failed write to stderr leaves nowhere better to report it.
	_, _ = fmt.Fprintln(stderr, name+":", fmt.Sprintf(format, args...))
}
