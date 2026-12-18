// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Command divbast-pins writes the image's Python project, pyproject.toml,
// has uv lock it into uv.lock, and writes what follows from the lock.
//
// Usage:
//
//	go run ./cmd/divbast-pins [-check] [-C DIR]
//
// It reads, in DIR, the repository's root by default:
//   - python/sources.toml: upstream's requirements files, by https URL at
//     a full commit, written with the Containerfile's ARGs as ${NAME};
//     what the image adds (extra), leaves out of upstream's (leave_out)
//     and never installs though a package requires it (drop); the build
//     backends no source release names, or bounds the image adds to those
//     they do (build); the packages whose build asks for a backend at a
//     version no other build takes (alone); and those the image takes
//     PyPI's compiled wheels of (wheels), each with its reason;
//   - the Containerfile's dhi.io/python images, which must be one Python,
//     and its CHANGEDETECTION_COMMIT, PLAYWRIGHT_VERSION and
//     PLAYWRIGHT_COMMIT: changedetection.io's commit, and the tag and
//     commit of playwright-python the image builds Playwright from.
//
// It fetches upstream's requirements files, changedetection.io's
// Dockerfile and playwright-python's setup.py and pyproject.toml at their
// commits, and playwright-core's release from the npm registry. Without
// -check, it first moves PLAYWRIGHT_VERSION and PLAYWRIGHT_COMMIT to the
// newest playwright-python tag at least 3 days old in the range upstream's
// Dockerfile asks, when PLAYWRIGHT_VERSION is outside it. It writes:
//   - pyproject.toml: upstream's requirements, less leave_out, then extra,
//     then OpenCV in the range upstream's Dockerfile installs, and what
//     playwright-python's pyproject.toml requires; the group build, one
//     requirement for each backend build names, or that the source
//     release of a package of PYTHON_FROM_SOURCE, at the version the lock
//     holds, or playwright-python's pyproject.toml asks for in its
//     [build-system] requires, under a marker the image's Linux CPython
//     meets, but what a build alone pins with ==, and pip, the build
//     venv's own: its range the one that meets every ask, and asks no
//     release meets together an error naming both; a backend the image
//     itself builds from source is left out, and the release the lock
//     holds must meet its asks; a group build-<name> for each package
//     alone, and for Playwright,
//     each with the backends its [build-system] pins with ==, read from
//     its source release at the version the lock holds, or from
//     playwright-python's at PLAYWRIGHT_COMMIT; and drop, as overrides;
//   - uv.lock, which uv resolves from it, keeping every version the
//     uv.lock already there allows, and again while a lock moves a
//     package to a release that asks for other backends, four times at
//     most. Without
//     -check, it also resolves the set without drop's overrides, and
//     fails when no package still requires a dropped one;
//   - the Containerfile's PYTHON_FROM_SOURCE: the packages of the app's
//     set the image builds from their source releases, each with a
//     compiled wheel or no wheel, but those of wheels;
//     PLAYWRIGHT_DRIVER_VERSION, the driver_version setup.py bundles, and
//     PLAYWRIGHT_CORE_SHA512, the sha512, in hex, npm gives for that
//     playwright-core release; and LICENSES, the image's licences label;
//   - build/licences.json, when there is one: each python entry a
//     package's own License-Expression, or its absence from the lock, no
//     longer needs taken out; the label is the table's own and other
//     terms, each package's metadata, from its source release when the
//     image builds it, else its wheel's, which PyPI serves beside it, and
//     the licence of each crate a package's extension compiles in, read
//     from its source release's Cargo.lock and each crate's Cargo.toml on
//     crates.io, as build/check-licences.py computes it;
//   - python/renovate-bounds.json: a Renovate preset holding
//     playwright-python's tags to the range upstream's Dockerfile asks,
//     and each of pyproject.toml's packages to what the Requires-Dist of
//     the app's locked packages asks of it, so Renovate proposes no
//     release uv cannot lock;
//   - ty.toml's python-version and ruff.toml's target-version, the
//     Containerfile's Python.
//
// Renovate runs it in each pull request that moves a Python package,
// changedetection.io, Playwright, or the DHI Python. With -check it locks
// nothing and writes nothing: it prints a unified diff of each file that
// differs from what it would write from the uv.lock there is, has uv
// check that uv.lock is what pyproject.toml resolves to, and exits 1 if
// any is stale, so CI holds the files to python/sources.toml.
//
// Exit codes:
//
//	0  the files written, or, with -check, already current
//	1  a file is stale, with -check; or the requirements, upstream's
//	   Dockerfile, uv, or a server it reads refused what the files need,
//	   or a file could not be read or written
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
	up := pins.DefaultUpstream(os.Stderr)
	// Only FollowUpstreamPlaywright asks GitHub's API, and only when
	// upstream moved its Playwright range; a token, when the caller gives
	// one, lifts the anonymous rate limit
	up.API.Token = os.Getenv("GITHUB_TOKEN")
	code := run(ctx, os.Args[1:], up, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// run is the command, reading upstream through up.
func run(ctx context.Context, args []string, up *pins.Upstream, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(stderr)
	check := flags.Bool("check", false, "write nothing; print a diff of each stale file, have uv check uv.lock, and exit 1 if any is stale")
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
	files, notes, err := generate(ctx, up, root, *check)
	if err != nil {
		complain(stderr, "%v", err)
		return 1
	}
	for _, n := range notes {
		complain(stderr, "note: %s", n)
	}
	if *check {
		return checkFiles(ctx, up, root, *dir, files, stdout, stderr)
	}
	return writeFiles(root, files, stdout, stderr)
}

// generate returns every file the command writes, by its path, and the
// notes for the person running it. In check, it locks nothing, and reads
// what follows from the uv.lock there is.
func generate(ctx context.Context, up *pins.Upstream, root *os.Root, check bool) (files map[string][]byte, notes []string, err error) {
	plan, err := pins.Prepare(ctx, up, root, !check)
	if err != nil {
		return nil, nil, err
	}
	lock, err := root.ReadFile(pins.LockPath)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if check {
			return nil, nil, fmt.Errorf("there is no %s: run go run ./cmd/%s, and commit what it writes", pins.LockPath, name)
		}
		lock = nil
	case err != nil:
		return nil, nil, err
	}
	pyproject, lock, alone, err := plan.Settle(ctx, up, pins.NewBackends(up, plan), lock, check)
	if err != nil {
		return nil, nil, err
	}
	if !check {
		if dropErr := plan.CheckDrops(ctx, up, alone, lock); dropErr != nil {
			return nil, nil, dropErr
		}
	}
	return plan.Finish(ctx, up, root, pyproject, lock, alone)
}

// writeFiles writes each of files that differs from what root holds, and
// names each it writes. uv has resolved the set by now, so every file is
// written, or the first write that fails is named.
func writeFiles(root *os.Root, files map[string][]byte, stdout, stderr io.Writer) int {
	for _, p := range sorted(files) {
		old, err := root.ReadFile(p)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			complain(stderr, "%v", err)
			return 1
		}
		if bytes.Equal(old, files[p]) {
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
	return 0
}

// checkFiles prints a diff of each of files that differs from what root
// holds, and when none does, has uv check uv.lock in dir; it returns 1 if
// anything is stale.
func checkFiles(ctx context.Context, up *pins.Upstream, root *os.Root, dir string, files map[string][]byte, stdout, stderr io.Writer) int {
	stale := 0
	for _, p := range sorted(files) {
		old, err := root.ReadFile(p)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			complain(stderr, "%v", err)
			return 1
		}
		if bytes.Equal(old, files[p]) {
			continue
		}
		stale++
		if _, err = io.WriteString(stdout, pins.Diff(p, old, files[p])); err != nil {
			complain(stderr, "write the diff: %v", err)
			return 1
		}
	}
	if stale > 0 {
		complain(stderr, "%d file(s) do not match python/sources.toml, uv.lock and the Containerfile: run go run ./cmd/%s, and commit what it writes", stale, name)
		return 1
	}
	if err := up.UV.Check(ctx, dir); err != nil {
		complain(stderr, "%s is not what %s resolves to: run go run ./cmd/%s, and commit what it writes\n%v", pins.LockPath, pins.PyprojectPath, name, err)
		return 1
	}
	return 0
}

// sorted returns the paths of files, in order.
func sorted(files map[string][]byte) []string {
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	return paths
}

// complain writes one line to stderr, after the command's name.
func complain(stderr io.Writer, format string, args ...any) {
	// A failed write to stderr leaves nowhere better to report it.
	_, _ = fmt.Fprintln(stderr, name+":", fmt.Sprintf(format, args...))
}
