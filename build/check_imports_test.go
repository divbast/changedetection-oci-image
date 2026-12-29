// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package build

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// harness loads check-imports.py with the host's python3, and stands in
// for litellm with a stub whose model_cost is one of the two maps, so
// check_cost_map runs without litellm. It prints, as JSON, what
// check_cost_map reported and what it failed with. argv: the script, the
// fetched map, the release's map, and the map litellm serves.
const harness = `
import importlib.util, json, pathlib, sys, types

script, fetched, release, served = sys.argv[1:5]
spec = importlib.util.spec_from_file_location("check_imports", script)
mod = importlib.util.module_from_spec(spec)
spec.loader.exec_module(mod)

sys.modules["litellm"] = types.SimpleNamespace(model_cost=json.loads(pathlib.Path(served).read_bytes()))

failed = []
summary = mod.check_cost_map(pathlib.Path(fetched), pathlib.Path(release), failed.append)
print(json.dumps({"summary": summary, "failed": failed}))
`

type costMapResult struct {
	Summary string   `json:"summary"`
	Failed  []string `json:"failed"`
}

// costMap runs check_cost_map on a fetched map of the given number of
// models against a release's map of released models, with litellm
// serving the one of the two files named served.
func costMap(t *testing.T, fetched, released int, served string) costMapResult {
	t.Helper()
	dir := t.TempDir()
	models := func(n int) string {
		m := map[string]map[string]int{}
		for i := range n {
			m[string(rune('a'+i))] = map[string]int{"cost": i}
		}
		out, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	write(t, filepath.Join(dir, "fetched.json"), models(fetched))
	write(t, filepath.Join(dir, "release.json"), models(released))
	cmd := exec.CommandContext(t.Context(), "python3", "-I", "-B", "-c", harness, //nolint:gosec // G204: the harness is this file's own constant
		"check-imports.py", filepath.Join(dir, "fetched.json"), filepath.Join(dir, "release.json"), filepath.Join(dir, served))
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("harness: %v\n%s", err, stderr.String())
	}
	var r costMapResult
	if err := json.Unmarshal(out, &r); err != nil {
		t.Fatalf("harness printed %q: %v", out, err)
	}
	return r
}

func TestCheckCostMapPasses(t *testing.T) {
	t.Parallel()
	if r := costMap(t, 11, 10, "fetched.json"); len(r.Failed) != 0 || !strings.Contains(r.Summary, "11 of its 11 entries") {
		t.Errorf("check_cost_map with the fetched map served = %+v; want no failure and 11 entries", r)
	}
}

// A truncated map, fewer entries than SHRINK allows against the
// release's, must fail: the guard is what keeps a broken fetch out of the
// image.
func TestCheckCostMapRefusesTruncated(t *testing.T) {
	t.Parallel()
	r := costMap(t, 2, 10, "fetched.json")
	if len(r.Failed) != 1 || !strings.Contains(r.Failed[0], "holds 2 entries, fewer than 0.5 times the 10") {
		t.Errorf("check_cost_map on a truncated map = %+v; want one failure naming 2 and 10 entries", r)
	}
}

// When the swap did not take, litellm serves the map its release carried,
// and the check must fail even where the two maps differ in one model.
func TestCheckCostMapRefusesReleaseMap(t *testing.T) {
	t.Parallel()
	r := costMap(t, 11, 10, "release.json")
	if len(r.Failed) != 1 || !strings.Contains(r.Failed[0], "serves its release's cost map") {
		t.Errorf("check_cost_map with the release's map served = %+v; want one failure saying so", r)
	}
}
