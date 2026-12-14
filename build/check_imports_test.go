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
// for litellm's private modules with stubs that count a cost map's models
// as litellm's loader does, so check_cost_map runs without litellm. It
// prints, as JSON, what check_cost_map reported and what it failed with.
// argv: the script, the fetched map, the release's map, and the stub to
// break ("" for none).
const harness = `
import importlib.util, json, hashlib, pathlib, sys, types

script, fetched, release, broken = sys.argv[1:5]
spec = importlib.util.spec_from_file_location("check_imports", script)
mod = importlib.util.module_from_spec(spec)
spec.loader.exec_module(mod)

class Rejected:
    def __init__(self, reason):
        self.reason = reason

class Counted:
    def __init__(self, count):
        self.model_count = count

def count(body):
    models = json.loads(body)
    return Counted(len(models)) if models else Rejected("no models")

class Loader:
    def install(self, body, _):
        return count(body)

class Native:
    NativeRejected = Rejected
    class NativeModelCostMap:
        finalize = staticmethod(count)
        bundled = staticmethod(lambda **_: Loader())

body = pathlib.Path(fetched).read_bytes()
costs = types.ModuleType("costs")
costs.get_model_cost_map_source_info = lambda: {
    "source": "local", "url": "", "is_env_forced": True,
    "source_revision": hashlib.sha1(b"blob %d\0" % len(body) + body).hexdigest(),
}
costs.git_blob_id = lambda b: hashlib.sha1(b"blob %d\0" % len(b) + b).hexdigest()
costs.GetModelCostMap = types.SimpleNamespace(read_local_model_cost_map_bytes=lambda: body)
constants = types.ModuleType("constants")
constants.MODEL_COST_MAP_MIN_MODEL_COUNT = 1
constants.MODEL_COST_MAP_MAX_SHRINK_RATIO = 0.5
if broken == "native":
    del Native.NativeModelCostMap.bundled
sys.modules["litellm"] = types.ModuleType("litellm")
sys.modules["litellm.litellm_core_utils"] = types.ModuleType("litellm_core_utils")
sys.modules["litellm.litellm_core_utils.get_model_cost_map"] = costs
sys.modules["litellm.constants"] = constants
sys.modules["litellm.rust_bridge"] = types.ModuleType("rust_bridge")
sys.modules["litellm.rust_bridge._native"] = Native

failed = []
summary = mod.check_cost_map(pathlib.Path(fetched), pathlib.Path(release), failed.append)
print(json.dumps({"summary": summary, "failed": failed}))
`

type costMapResult struct {
	Summary string   `json:"summary"`
	Failed  []string `json:"failed"`
}

// costMap runs check_cost_map on a fetched map of the given number of
// models against a release's map of released models.
func costMap(t *testing.T, fetched, released int, broken string) costMapResult {
	t.Helper()
	dir := t.TempDir()
	models := func(n int) string {
		m := map[string]int{}
		for i := range n {
			m[string(rune('a'+i))] = i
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
		"check-imports.py", filepath.Join(dir, "fetched.json"), filepath.Join(dir, "release.json"), broken)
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
	if r := costMap(t, 10, 10, ""); len(r.Failed) != 0 || !strings.Contains(r.Summary, "10 models") {
		t.Errorf("check_cost_map on an equal map = %+v; want no failure and 10 models", r)
	}
}

// A truncated map, fewer models than litellm's shrink ratio allows
// against the release's, must fail: the guard is what keeps a broken
// fetch out of the image.
func TestCheckCostMapRefusesTruncated(t *testing.T) {
	t.Parallel()
	r := costMap(t, 2, 10, "")
	if len(r.Failed) != 1 || !strings.Contains(r.Failed[0], "holds 2 models, fewer than 0.5 times the 10") {
		t.Errorf("check_cost_map on a truncated map = %+v; want one failure naming 2 and 10 models", r)
	}
}

// When litellm's internals move, the check fails with a message saying so,
// not with a traceback that stops the other checks.
func TestCheckCostMapNamesMovedInternals(t *testing.T) {
	t.Parallel()
	r := costMap(t, 10, 10, "native")
	if len(r.Failed) != 1 || !strings.Contains(r.Failed[0], "internals check_cost_map reads have moved") {
		t.Errorf("check_cost_map with litellm's loader renamed = %+v; want one failure saying its internals moved", r)
	}
}
