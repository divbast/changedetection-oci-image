// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"bytes"
	"context"
	"os"
	"syscall"
	"testing"
	"time"
)

// These tests send SIGTERM to this process, which stands for the image's
// PID 1, so none runs in parallel: each catches it with a catcher of its
// own, which it stops at its end. The other tests in the package send no
// signal, and run only after these, being parallel.

// catcher is catchStops for t, stopped once t ends.
func catcher(t *testing.T) (*stops, context.Context) {
	t.Helper()
	s, ctx := catchStops()
	t.Cleanup(s.stop)
	return s, ctx
}

// stopPID1 sends SIGTERM to this process.
func stopPID1(t *testing.T) {
	t.Helper()
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
}

// await waits for cond, or fails t.
func await(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !cond(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%s never happened", what)
		}
	}
}

// TestStopBeforeApp: a stop that comes while serve checks the datastore,
// before the app starts, is a stop the container asked for: serve starts
// nothing, says nothing, and exits 0, where the runtime's own end on
// SIGTERM would exit 2.
func TestStopBeforeApp(t *testing.T) { //nolint:paralleltest // signals this process
	s, ctx := catcher(t)
	stopPID1(t)
	await(t, "the stop", func() bool { return ctx.Err() != nil })
	var r recorder
	var stderr bytes.Buffer
	st := setupFor(t, nil, &r)
	st.run = s.running(r.run)
	code := s.exit(serve(ctx, st, &stderr))
	if code != 0 || r.calls != 0 || stderr.Len() != 0 {
		t.Errorf("serve() stopped before the app = %d, %d starts, %q; want 0, none, nothing", code, r.calls, stderr.String())
	}

	// A check that fails after the stop came still exits 0: the stop was
	// first
	stderr.Reset()
	st.environ = []string{"EXTRA_PACKAGES=x"}
	if code := s.exit(serve(ctx, st, &stderr)); code != 0 || r.calls != 0 {
		t.Errorf("exit of a refused serve after a stop = %d, %d starts; want 0, none", code, r.calls)
	}
}

// TestStopAfterApp: a stop that comes once the app has ended on its own,
// before PID 1 exits, is a stop the container asked for too: the exit is
// 0. Without one, the app's code passes on.
func TestStopAfterApp(t *testing.T) { //nolint:paralleltest // signals this process
	s, ctx := catcher(t)
	r := recorder{code: 1}
	var stderr bytes.Buffer
	st := setupFor(t, nil, &r)
	st.run = s.running(r.run)
	code := serve(ctx, st, &stderr)
	if code != 1 || r.calls != 1 || s.exit(code) != 1 {
		t.Fatalf("serve() = %d, %d starts, exit %d; want 1, one, 1", code, r.calls, s.exit(code))
	}
	stopPID1(t)
	await(t, "the stop", func() bool { return ctx.Err() != nil })
	if got := s.exit(code); got != 0 {
		t.Errorf("exit after a stop that came once the app had ended = %d, want 0", got)
	}
}

// TestStopWhileAppRuns: a stop while the app runs reaches it through the
// context, which supervise.Run stops the app on even when the signal came
// before Run itself listened for it, and leaves the code Run gives as it
// is.
func TestStopWhileAppRuns(t *testing.T) { //nolint:paralleltest // signals this process
	s, ctx := catcher(t)
	run := func(ctx context.Context, _, _ []string) (int, error) {
		stopPID1(t)
		<-ctx.Done()
		return 137, nil
	}
	var stderr bytes.Buffer
	st := setupFor(t, nil, &recorder{})
	st.run = s.running(run)
	if code := s.exit(serve(ctx, st, &stderr)); code != 137 {
		t.Errorf("exit after a stop while the app ran = %d, want Run's 137", code)
	}
}

// TestStopJustBeforeApp: a stop that comes after serve's own last look,
// as the app is about to start, reaches the app through the context, and
// the code Run gives for it stands: a 137 from the bound, or the app's
// own failure on its way out, is not turned into 0.
func TestStopJustBeforeApp(t *testing.T) { //nolint:paralleltest // signals this process
	s, ctx := catcher(t)
	stopPID1(t)
	await(t, "the stop", func() bool { return ctx.Err() != nil })
	run := s.running(func(context.Context, []string, []string) (int, error) { return 137, nil })
	code, _ := run(ctx, nil, nil)
	if got := s.exit(code); got != 137 {
		t.Errorf("exit after a stop just before the app started = %d, want Run's 137", got)
	}
}
