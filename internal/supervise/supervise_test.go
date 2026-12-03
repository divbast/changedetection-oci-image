// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package supervise

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// The tests that signal this process run one at a time: every Run in the
// process would catch the signal.

// TestStopIsZero: a stop PID 1 was sent, as SIGTERM or as SIGINT, which
// the app ends by exiting 143, or by dying of the SIGTERM, is a clean stop,
// and Run returns 0.
func TestStopIsZero(t *testing.T) { //nolint:paralleltest // signals this process, which every Run in it would catch
	for _, tt := range []struct { //nolint:paralleltest // each case signals this process, as the test does
		name string
		mode string // how the fake app ends on SIGTERM
		stop syscall.Signal
	}{
		{"SIGTERM, exit 143", "stop", syscall.SIGTERM},
		{"SIGINT, exit 143", "stop", syscall.SIGINT},
		{"SIGTERM, killed by it", "default", syscall.SIGTERM},
		{"SIGINT, killed by SIGTERM", "default", syscall.SIGINT},
	} {
		t.Run(tt.name, func(t *testing.T) {
			argv, env, dir := node(t, tt.mode)
			done := start(t, argv, env)
			waitReady(t, dir, done)
			signalPID1(t, tt.stop)
			if r := finish(t, done); r.code != 0 || r.err != nil {
				t.Errorf("Run() = %d, %v after %v, want 0, nil", r.code, r.err, tt.stop)
			}
		})
	}
}

// TestStopForwarded: whichever stop PID 1 gets, the app gets SIGTERM,
// once: the signal changedetection.io's handler stops on. It never gets
// the SIGINT itself, nor SIGKILL, which the fake could not record.
func TestStopForwarded(t *testing.T) { //nolint:paralleltest // signals this process, which every Run in it would catch
	for _, stop := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT} { //nolint:paralleltest // each case signals this process, as the test does
		t.Run(stop.String(), func(t *testing.T) {
			argv, env, dir := node(t, "stop")
			done := start(t, argv, env)
			waitReady(t, dir, done)
			signalPID1(t, stop)
			if r := finish(t, done); r.code != 0 || r.err != nil {
				t.Errorf("Run() = %d, %v after %v, want 0, nil", r.code, r.err, stop)
			}
			got, err := os.ReadFile(filepath.Join(dir, "signal")) //nolint:gosec // G304: the test's own folder
			if err != nil {
				t.Fatalf("the fake app recorded no signal: %v", err)
			}
			if want := syscall.SIGTERM.String(); string(got) != want {
				t.Errorf("the fake app got %q, want %q", got, want)
			}
		})
	}
}

// TestStopBeforeReady: a stop that comes once the app is started, but before
// it is set up, still reaches it, and ends as a stop: the app dies of the
// SIGTERM before its own handlers exist.
func TestStopBeforeReady(t *testing.T) { //nolint:paralleltest // signals this process, which every Run in it would catch
	argv, env, dir := node(t, "slow")
	done := start(t, argv, env)
	// Run listens for the stop before it starts the app, which writes started
	// first of all
	waitFile(t, filepath.Join(dir, "started"), done)
	signalPID1(t, syscall.SIGTERM)
	if r := finish(t, done); r.code != 0 || r.err != nil {
		t.Errorf("Run() = %d, %v after a SIGTERM before the app was ready, want 0, nil", r.code, r.err)
	}
	if _, err := os.Stat(filepath.Join(dir, "ready")); err == nil {
		t.Error("the fake app got ready, so the stop did not end it before then")
	}
}

// TestSecondStopIgnored: a second stop, of either kind, sends the app
// nothing more: one SIGTERM, once.
func TestSecondStopIgnored(t *testing.T) { //nolint:paralleltest // signals this process, which every Run in it would catch
	argv, env, dir := node(t, "count")
	done := start(t, argv, env)
	waitReady(t, dir, done)
	signalPID1(t, syscall.SIGTERM)
	waitFile(t, filepath.Join(dir, "first"), done)
	signalPID1(t, syscall.SIGTERM)
	signalPID1(t, syscall.SIGINT)
	if r := finish(t, done); r.code != 0 || r.err != nil {
		t.Errorf("Run() = %d, %v after three stops, want 0, nil", r.code, r.err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "signals")) //nolint:gosec // G304: the test's own folder
	if err != nil {
		t.Fatalf("the fake app recorded nothing: %v", err)
	}
	if want := syscall.SIGTERM.String(); string(got) != want {
		t.Errorf("the fake app got %q, want one %q", got, want)
	}
}

// TestOwnExitPassesCode: an app that exits on its own, with 1 on a
// start-up error or with 0, passes its code on.
func TestOwnExitPassesCode(t *testing.T) { //nolint:paralleltest // Run catches the signals the other tests send
	for _, tt := range []struct { //nolint:paralleltest // Run catches the signals the other tests send, in each case too
		mode string
		want int
	}{
		{"exit1", 1},
		{"exit0", 0},
	} {
		t.Run(tt.mode, func(t *testing.T) {
			argv, env, _ := node(t, tt.mode)
			if r := finish(t, start(t, argv, env)); r.code != tt.want || r.err != nil {
				t.Errorf("Run() = %d, %v, want %d, nil", r.code, r.err, tt.want)
			}
		})
	}
}

// TestStopBoundUnderEngineDefault: the bound leaves Run time, under the
// engines' default stop timeout of 10 s, to kill the app and say so before
// the engine's own SIGKILL.
func TestStopBoundUnderEngineDefault(t *testing.T) {
	t.Parallel()
	const engineDefault = 10 * time.Second
	if StopBound != 8*time.Second || engineDefault-StopBound < time.Second {
		t.Errorf("StopBound = %v, want 8s, at least 1s under the engines' default %v", StopBound, engineDefault)
	}
}

// TestStopBound: an app that does not end within the bound after the
// SIGTERM is killed, and Run says so, with 137.
func TestStopBound(t *testing.T) { //nolint:paralleltest // signals this process, and sets stopBound
	const bound = 300 * time.Millisecond
	stopBound = bound
	t.Cleanup(func() { stopBound = StopBound })

	argv, env, dir := node(t, "deaf")
	done := start(t, argv, env)
	pid := waitReady(t, dir, done)
	at := time.Now()
	signalPID1(t, syscall.SIGTERM)
	r := finish(t, done)
	took := time.Since(at)
	if r.code != 137 {
		t.Errorf("Run() = %d, want 137", r.code)
	}
	if want := "changedetection.io did not stop within 300ms"; r.err == nil || r.err.Error() != want {
		t.Errorf("Run()'s error = %v, want %q", r.err, want)
	}
	if took < bound {
		t.Errorf("Run() returned %v after the SIGTERM, before the bound of %v", took, bound)
	}
	// Once killed, it is collected: then no such process is left, zombie
	// included
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Errorf("the fake app %d is still there: %v", pid, err)
	}
}

// TestStopBoundKillsGroup: at the bound, SIGKILL goes to the app's whole
// process group, so a process it started that ignores SIGTERM too, as
// Playwright's driver or a worker could, goes with it.
func TestStopBoundKillsGroup(t *testing.T) { //nolint:paralleltest // signals this process, and sets stopBound
	needProc(t)
	stopBound = 300 * time.Millisecond
	t.Cleanup(func() { stopBound = StopBound })

	argv, env, dir := node(t, "deaf-parent")
	done := start(t, argv, env)
	child := waitReady(t, dir, done)
	t.Cleanup(func() { _ = syscall.Kill(child, syscall.SIGKILL) })
	signalPID1(t, syscall.SIGTERM)
	if r := finish(t, done); r.code != 137 {
		t.Errorf("Run() = %d, %v, want 137", r.code, r.err)
	}
	// The child is this process's to collect once its parent is gone
	for end := time.Now().Add(waitFor); ; time.Sleep(5 * time.Millisecond) {
		state, _, ok := procStat(t, child)
		if !ok || state == 'Z' {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("the app's child %d still runs after the bound", child)
		}
	}
}

// TestReapsOrphans: a process the app's tree leaves behind when its parent
// ends first becomes PID 1's child, and once it ends, Run collects it,
// so no zombie is left.
func TestReapsOrphans(t *testing.T) { //nolint:paralleltest // signals this process, which every Run in it would catch
	needProc(t)
	argv, env, dir := node(t, "orphan")
	done := start(t, argv, env)
	orphan := waitReady(t, dir, done)
	if _, ppid, ok := procStat(t, orphan); !ok || ppid != os.Getpid() {
		t.Fatalf("the orphan %d has parent %d (exists: %v), want this process, %d", orphan, ppid, ok, os.Getpid())
	}
	if err := syscall.Kill(orphan, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(waitFor); ; time.Sleep(5 * time.Millisecond) {
		if _, _, ok := procStat(t, orphan); !ok {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("the orphan %d ended and was never collected", orphan)
		}
	}
	if z := zombies(t); len(z) > 0 {
		t.Errorf("zombies left among this process's children: %v", z)
	}
	signalPID1(t, syscall.SIGTERM)
	if r := finish(t, done); r.code != 0 || r.err != nil {
		t.Errorf("Run() = %d, %v after SIGTERM, want 0, nil", r.code, r.err)
	}
	if z := zombies(t); len(z) > 0 {
		t.Errorf("zombies left after Run returned: %v", z)
	}
}

// TestCode: how the app's end becomes Run's code.
func TestCode(t *testing.T) {
	t.Parallel()
	exited := func(code uint32) syscall.WaitStatus { return syscall.WaitStatus(code << 8) }
	for _, tt := range []struct {
		name     string
		ws       syscall.WaitStatus
		stopping bool
		want     int
	}{
		{"stop, 143", exited(143), true, 0},
		{"stop, 130", exited(130), true, 0},
		{"stop, killed by SIGTERM", syscall.WaitStatus(syscall.SIGTERM), true, 0},
		{"stop, killed by SIGINT", syscall.WaitStatus(syscall.SIGINT), true, 0},
		{"stop, 0", exited(0), true, 0},
		{"stop, an error on the way out", exited(1), true, 1},
		{"stop, killed by SIGKILL", syscall.WaitStatus(syscall.SIGKILL), true, 137},
		{"own exit, 143", exited(143), false, 143},
		{"own exit, killed by SIGTERM", syscall.WaitStatus(syscall.SIGTERM), false, 143},
		{"own exit, 0", exited(0), false, 0},
		{"own exit, start-up error", exited(1), false, 1},
		{"killed", syscall.WaitStatus(syscall.SIGKILL), false, 137},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := code(tt.ws, tt.stopping); got != tt.want {
				t.Errorf("code(%#x, %v) = %d, want %d", uint32(tt.ws), tt.stopping, got, tt.want)
			}
		})
	}
}
