// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"context"
	"os"
	"os/signal"
	"sync"
	"syscall"
)

// stops catches the SIGTERM and SIGINT that stop the container for the
// whole of serve, not only while supervise.Run listens for them: the
// kernel drops a signal PID 1 has no handler for, but Go's runtime, which
// installs one, ends the process on it with 2. A stop while serve checks
// the datastore, or once the app has ended, is a stop the container asked
// for, and exits 0.
type stops struct {
	c      chan os.Signal
	cancel context.CancelFunc

	mu      sync.Mutex
	phase   int  // before, running or after the app
	outside bool // a stop came before the app started, or once it had ended
}

// The phases of serve that a stop can come in.
const (
	beforeApp = iota
	appRuns
	afterApp
)

// catchStops starts catching stops. The context it returns ends at the
// first, which serve and supervise.Run each take as the stop, so one that
// comes before Run listens for it itself is not lost.
func catchStops() (*stops, context.Context) {
	ctx, cancel := context.WithCancel(context.Background())
	s := &stops{c: make(chan os.Signal, 1), cancel: cancel}
	signal.Notify(s.c, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		for range s.c {
			s.mu.Lock()
			if s.phase != appRuns {
				s.outside = true
			}
			s.mu.Unlock()
			// After the phase is read, so a run that waits for the end
			// sees the phase it ran in
			cancel()
		}
	}()
	return s, ctx
}

// running is run, with the phase of serve it runs in marked as the app's.
func (s *stops) running(run runFunc) runFunc {
	return func(ctx context.Context, argv, env []string) (int, error) {
		s.set(appRuns)
		defer s.set(afterApp)
		return run(ctx, argv, env)
	}
}

// set moves serve to phase. Once the app runs, a stop that came before
// it started, after serve's own last look, is the app's to end, through
// the context Run takes, so Run's code for it stands.
func (s *stops) set(phase int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.phase = phase
	if phase == appRuns {
		s.outside = false
	}
}

// exit is the code serve's process exits with, given the code serve
// returned: 0 once a stop came before the app started, even when a check
// then failed, or after the app ended, which Run had no part in. The code
// of a stop while the app ran is Run's.
func (s *stops) exit(code int) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.outside {
		return 0
	}
	return code
}

// stop stops catching stops, which the tests do at their end.
func (s *stops) stop() {
	signal.Stop(s.c)
	close(s.c) // no more sends, once Stop has returned
	s.cancel()
}
