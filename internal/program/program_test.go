// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package program

import (
	"testing"
	"time"
)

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
