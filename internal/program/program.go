// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package program runs changedetection.io's Python, which the image runs
// unchanged, under divbast/ci's supervise, so that PID 1 turns the
// engine's stop into the SIGTERM the app stops on and exits with the code
// the app's end means.
//
// changedetection.io handles SIGTERM and SIGINT itself, once it has
// loaded its datastore; before then, Python's default action ends it. As
// PID 1 the kernel would drop a signal no handler takes, so the app runs
// as PID 1's child, and Run passes the stop on, to the app alone: it stops
// its own workers. The app starts processes of its own, Playwright's
// driver, pdftohtml and Python workers among them, all in its process
// group, which the SIGKILL at the bound reaches whole.
package program

import (
	"context"
	"syscall"
	"time"

	"github.com/divbast/ci/supervise"
)

// StopBound is how long the app has to end after the SIGTERM before Run
// kills its process group: under the engine's default stop timeout of
// 10 s, since the engine's own SIGKILL would leave Run nothing to say.
// Measured stops took 0.3 to 1.2 s. A stop during a fetch from a site
// that never answers outlasts it, since the app waits for the fetch,
// minutes at its default timeout and retries; Run then kills it, and
// returns 137, by decision.
const StopBound = 8 * time.Second

// Run runs the app, argv with env, until it ends, as supervise.Run does,
// and never starts it again. A stop it began that the app ended as a
// stop, by exiting 0, 143 or 130 or by dying of SIGTERM or SIGINT, gives
// 0. Past StopBound it kills the app's process group, and returns 137 and
// an error saying so.
func Run(ctx context.Context, argv, env []string) (exitCode int, err error) {
	return supervise.Run(ctx, &supervise.Program{
		Name:       "changedetection.io",
		Argv:       argv,
		Env:        env,
		StopSignal: syscall.SIGTERM,
		KillGroup:  true,
		StopBound:  StopBound,
		StopCodes:  []int{143, 130},
	})
}
