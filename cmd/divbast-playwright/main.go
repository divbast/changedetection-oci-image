// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Command divbast-playwright writes the Containerfile's Playwright ARGs,
// which divbast/ci's divbast-pins does not know.
//
// Usage:
//
//	go run ./cmd/divbast-playwright [-check]
//
// It reads the Containerfile in the current directory, the repository's
// root: CHANGEDETECTION_COMMIT, changedetection.io's commit, and
// PLAYWRIGHT_VERSION and PLAYWRIGHT_COMMIT, the tag and commit of
// playwright-python the image builds Playwright from. It fetches
// changedetection.io's Dockerfile at that commit, playwright-python's
// setup.py at PLAYWRIGHT_COMMIT, and playwright-core's release from the
// npm registry. A file raw.githubusercontent.com fails three times with no
// answer, a 429 or a 5xx comes from GitHub's API, with GITHUB_TOKEN, which
// must then be set. Without -check, it first moves PLAYWRIGHT_VERSION and
// PLAYWRIGHT_COMMIT to the newest playwright-python tag in the
// range upstream's Dockerfile asks, when PLAYWRIGHT_VERSION is
// outside it, asking GitHub's API, with GITHUB_TOKEN when it is set. It
// then writes PLAYWRIGHT_DRIVER_VERSION, the driver_version setup.py
// bundles, and PLAYWRIGHT_CORE_SHA512, the sha512, in hex, npm gives for
// that playwright-core release.
//
// Renovate runs it in the pull requests that move changedetection.io and
// Playwright, before divbast-pins, which reads the PLAYWRIGHT_COMMIT it
// writes. With -check it writes nothing: it prints each ARG line that
// differs from what it would write, and exits 1 if any does, or if
// PLAYWRIGHT_VERSION is outside upstream's range.
//
// Exit codes:
//
//	0  the Containerfile written, or, with -check, already current
//	1  with -check, an ARG is stale; or upstream's Dockerfile, a server
//	   it reads or the Containerfile refused what the ARGs need
//	2  the command line is wrong
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/divbast/changedetection-oci-image/internal/playwright"
)

const (
	name          = "divbast-playwright"
	containerfile = "Containerfile"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	up := playwright.DefaultUpstream(os.Stderr)
	// GitHub's API is asked when upstream moved its Playwright range, where
	// a token lifts the anonymous rate limit, and for a file GitHub's raw
	// site could not serve, which needs one
	up.API.Token = os.Getenv("GITHUB_TOKEN")
	code := run(ctx, os.Args[1:], up, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// run is the command, reading upstream through up.
func run(ctx context.Context, args []string, up *playwright.Upstream, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(stderr)
	check := flags.Bool("check", false, "write nothing; print each stale ARG line, and exit 1 if there is one")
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
	old, err := os.ReadFile(containerfile)
	if err != nil {
		complain(stderr, "%v", err)
		return 1
	}
	updated, note, err := playwright.Update(ctx, up, old, !*check)
	if err != nil {
		complain(stderr, "%v", err)
		return 1
	}
	if note != "" {
		complain(stderr, "note: %s", note)
	}
	if bytes.Equal(old, updated) {
		return 0
	}
	if *check {
		if err = stale(stdout, old, updated); err != nil {
			complain(stderr, "write the stale lines: %v", err)
			return 1
		}
		complain(stderr, "the Containerfile's Playwright ARGs are stale: run go run ./cmd/%s, and commit what it writes", name)
		return 1
	}
	if err = os.WriteFile(containerfile, updated, 0o644); err != nil { //nolint:gosec // G306: the Containerfile is a tracked file, read by all
		complain(stderr, "%v", err)
		return 1
	}
	if _, err = fmt.Fprintf(stdout, "wrote %s\n", containerfile); err != nil {
		complain(stderr, "write what was written: %v", err)
		return 1
	}
	return 0
}

// stale writes each line of old that updated changes, as -old and +new:
// the tool sets ARG lines in place, so the two have the same lines.
func stale(w io.Writer, old, updated []byte) error {
	a, b := strings.Split(string(old), "\n"), strings.Split(string(updated), "\n")
	for i := range min(len(a), len(b)) {
		if a[i] != b[i] {
			if _, err := fmt.Fprintf(w, "-%s\n+%s\n", a[i], b[i]); err != nil {
				return err
			}
		}
	}
	return nil
}

// complain writes one line to stderr, after the command's name.
func complain(stderr io.Writer, format string, args ...any) {
	// A failed write to stderr leaves nowhere better to report it.
	_, _ = fmt.Fprintln(stderr, name+":", fmt.Sprintf(format, args...))
}
