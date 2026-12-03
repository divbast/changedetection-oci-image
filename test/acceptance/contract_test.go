// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"slices"
	"testing"
	"time"

	"github.com/divbast/ci/contract"
	"github.com/divbast/ci/harness"
)

// TestContract runs divbast's confinement contract against the image, on a
// network with no route out: no capability, no new privileges, a seccomp
// filter, a read-only root and no writable mount that can execute but
// /datastore, uid 65532, PID 1 the image's command, no shell and no
// package manager, 5000 the one TCP port and no UDP, no egress, and the
// HEALTHCHECK, whose probe asks for /login. It starts on an empty
// /datastore volume, so the app's first start runs under the contract
// too.
func TestContract(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	contract.Run(t, &contract.Config{
		Image:   image,
		AppPort: appPort,
		// Health is on the app port: the sign-in page
		HealthPort: 0,
		HealthPath: healthPath,
		TmpfsSize:  tmpfsSize,
		PID1:       serverArgv,
		Exec:       []string{binary, "version"},
		HealthCmd:  healthCmd,
		Healthcheck: contract.Healthcheck{
			Test:        slices.Concat([]string{"CMD"}, healthCmd),
			Interval:    30 * time.Second,
			Timeout:     10 * time.Second,
			StartPeriod: startPeriod,
			Retries:     3,
		},
		Mounts: func(tb testing.TB) []harness.Mount {
			tb.Helper()
			return []harness.Mount{datastoreVolume(tb, e)}
		},
	})
}
