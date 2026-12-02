// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/divbast/ci/harness"
)

// proc is one process in the container, as processesCode lists it.
type proc struct {
	PID   int    `json:"pid"`
	PPID  int    `json:"ppid"`
	State string `json:"state"`
	Comm  string `json:"comm"`
}

// processesCode is Python that prints, as JSON, every process descended
// from PID 1, with its parent, state and name, read from /proc. What an
// engine runs in the container from outside, as this program itself, or
// Docker's health check, has a parent outside it, 0, and is left out.
const processesCode = `import json, os, sys
procs = {}
for d in os.listdir("/proc"):
    if not d.isdigit():
        continue
    try:
        with open(f"/proc/{d}/stat") as f:
            stat = f.read()
    except OSError:
        continue
    comm = stat[stat.index("(") + 1:stat.rindex(")")]
    state, ppid = stat[stat.rindex(")") + 2:].split()[:2]
    procs[int(d)] = {"pid": int(d), "ppid": int(ppid), "state": state, "comm": comm}
def under_pid1(p):
    while p["ppid"] != 0:
        if p["ppid"] == 1:
            return True
        parent = procs.get(p["ppid"])
        if parent is None:
            return False
        p = parent
    return False
json.dump(sorted((p for p in procs.values() if under_pid1(p)), key=lambda p: p["pid"]), sys.stdout)
`

// TestStopNoZombies has the app do the checks that run other processes:
// a PDF watch, which runs pdftohtml, and a restock watch, which parses the
// page in a Python process of its own. Then no process in the container
// is a zombie, PID 1 has one child, the app, and a stop, as a user stops
// the container, ends it with status 0: PID 1 passed the stop on, and the
// app ended within PID 1's 8 s bound, or PID 1 would have killed it and
// exited 137.
func TestStopNoZombies(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	r := redacting(t)
	network := isolated(r, e)
	f := startFakes(r, e, image, network)
	f.put(r, "doc.pdf", textPDF("Divbast fixture PDF for the stop"))
	f.put(r, "product.html", productPage("19.99", "EUR"))
	a := startApp(r, e, image, started{Network: network, Env: allowFakes})

	pdf := a.addWatch(siteURL("doc.pdf"), nil)
	product := a.addWatch(siteURL("product.html"), map[string]any{"processor": "restock_diff"})
	checks := harness.NewChecks(r)
	harness.Equal(checks, "the PDF check works", "", failure(a.snapshots(pdf, 1).LastError))
	harness.Equal(checks, "the restock check works", "", failure(a.checked(product).LastError))
	a.idle()

	out, err := inPython(r.Context(), a.C, "", processesCode)
	if err != nil {
		r.Fatal(err)
	}
	var procs []proc
	if err = json.Unmarshal([]byte(out), &procs); err != nil {
		r.Fatalf("the process list: %v: %s", err, harness.Clip(out))
	}
	var zombies, children []proc
	for _, p := range procs {
		if p.State == "Z" {
			zombies = append(zombies, p)
		}
		if p.PPID == 1 {
			children = append(children, p)
		}
	}
	harness.Equal(checks, "no process in the container is a zombie", "[]", fmt.Sprint(zombies))
	checks.True("PID 1 has one child, the app's Python", len(children) == 1 && children[0].Comm == "python", fmt.Sprint(children))

	harness.Equal(checks, "a stop ends the container with status 0", 0, stop(r, e, a.C))
}
