// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"encoding/json"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/divbast/ci/harness"
)

// entry is one file or folder in a datastore, as listCode lists it.
type entry struct {
	Path string `json:"path"`
	UID  int    `json:"uid"`
	GID  int    `json:"gid"`
	Mode int    `json:"mode"`
	Size int64  `json:"size"`
	// MTime is the last change of what a file holds, in nanoseconds, and
	// 0 for a folder.
	MTime int64 `json:"mtime"`
}

// listCode is Python that prints, as JSON, every entry in the folder
// sys.argv[1] names, itself as ".", with its owner, mode, size and a
// file's last change, sorted by path. A folder's last change is left out:
// PID 1 learns whether it may write in one by making a file there and
// removing it.
const listCode = `import json, os, sys
top = sys.argv[1]
out = []
def add(path):
    st = os.lstat(path)
    out.append({"path": os.path.relpath(path, top), "uid": st.st_uid, "gid": st.st_gid, "mode": st.st_mode,
                "size": 0 if os.path.isdir(path) else st.st_size, "mtime": 0 if os.path.isdir(path) else st.st_mtime_ns})
add(top)
for root, dirs, files in os.walk(top):
    for name in dirs + files:
        add(os.path.join(root, name))
json.dump(sorted(out, key=lambda e: e["path"]), sys.stdout)
`

// listing reads what listCode printed.
func listing(tb testing.TB, out string) []entry {
	tb.Helper()
	var es []entry
	if err := json.Unmarshal([]byte(out), &es); err != nil {
		tb.Fatalf("the datastore's listing: %v: %s", err, harness.Clip(out))
	}
	return es
}

// TestFirstStartEmptyDatastore starts the app on a new, empty volume, as
// a new user does: it becomes healthy, says that no browser is set up,
// serves its watch list, and writes its settings into /datastore, where
// everything it made is uid 65532's.
func TestFirstStartEmptyDatastore(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	r := redacting(t)
	a := startApp(r, e, image, started{})
	checks := harness.NewChecks(r)

	out, err := inPython(r.Context(), a.C, "", listCode, datastoreDir)
	if err != nil {
		r.Fatal(err)
	}
	es := listing(r, out)
	var settings bool
	for _, en := range es {
		settings = settings || en.Path == "changedetection.json"
		checks.True(en.Path+" in /datastore is uid and gid 65532's", en.UID == 65532 && en.GID == 65532,
			"uid "+strconv.Itoa(en.UID)+", gid "+strconv.Itoa(en.GID))
	}
	checks.True("the app wrote /datastore/changedetection.json", settings, out)

	logs, err := a.C.Logs(r.Context())
	if err != nil {
		r.Fatal(err)
	}
	checks.True("the log says no browser is set up", hasLine(logs, noBrowserLine), harness.Clip(logs))

	got := a.do(http.MethodGet, "/", nil, nil)
	harness.Equal(checks, "GET / answers 200", http.StatusOK, got.Status)
}

// TestDatastoreReadOnlyMount mounts the datastore read-only: PID 1
// refuses to start the app, with its one line saying so.
func TestDatastoreReadOnlyMount(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	vol := datastoreVolume(t, e)
	vol.ReadOnly = true
	spec := appSpec(e, image, "none", nil, vol)
	refused(t, e, &spec, readOnlyLine)
}

// upstreamCode is Python that fills /datastore as changedetection.io's own
// image leaves it, which runs the app as root: the settings and a watch,
// all root's. With sys.argv[1] "entry", /datastore and the watch are uid
// 65532's, and only the settings file stays root's, as when a user gave
// the folder alone to the image's user. A root file stays in the volume,
// so the engine never gives it to the image's user on a later mount.
const upstreamCode = `import json, os, sys
top = "/datastore"
watch = os.path.join(top, "0f0e0d0c-0b0a-4908-8706-050403020100")
os.makedirs(watch, exist_ok=True)
with open(os.path.join(top, "changedetection.json"), "w") as f:
    json.dump({"settings": {"application": {}}, "build_sha": "upstream"}, f)
with open(os.path.join(watch, "watch.json"), "w") as f:
    json.dump({"url": "http://site:8000/page.html"}, f)
for path in (top, watch, os.path.join(watch, "watch.json"), os.path.join(top, "changedetection.json")):
    os.chown(path, 0, 0)
if sys.argv[1] == "entry":
    for path in (top, watch, os.path.join(watch, "watch.json")):
        os.chown(path, 65532, 65532)
`

// TestUpstreamDatastoreRefused starts the image on a datastore that
// changedetection.io's own image left, owned by root:
// PID 1 refuses to start the app with its one line naming the chown that
// fixes it, and nothing in the datastore changes. Then on one where only
// an entry in it is root's: the line names that entry.
func TestUpstreamDatastoreRefused(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	for _, tc := range []struct{ name, mode, line string }{
		{"root owns /datastore", "all", chownLine},
		{"root owns an entry in /datastore", "entry", chownEntryLine("changedetection.json")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			vol := datastoreVolume(t, e)
			mounts := []harness.Mount{vol}
			prepare(t, e, image, mounts, upstreamCode, tc.mode)
			before := listing(t, prepare(t, e, image, mounts, listCode, datastoreDir))

			spec := appSpec(e, image, "none", nil, vol)
			refused(t, e, &spec, tc.line)

			after := listing(t, prepare(t, e, image, mounts, listCode, datastoreDir))
			checks := harness.NewChecks(t)
			harness.Equal(checks, "the datastore holds as many entries as before", len(before), len(after))
			for i := range min(len(before), len(after)) {
				harness.Equal(checks, "the datastore's "+before[i].Path+" is as it was", before[i], after[i])
			}
		})
	}
}

// TestExtraPackagesRefused sets EXTRA_PACKAGES, which upstream's image
// installs with pip at each start: PID 1 refuses to start the app, with
// its one line pointing to the plugin recipe.
func TestExtraPackagesRefused(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	spec := appSpec(e, image, "none", map[string]string{"EXTRA_PACKAGES": "changedetection.io-plugin-example"},
		datastoreVolume(t, e))
	refused(t, e, &spec, extraPackagesLine)
}

// versionWindow is how long after the app is healthy its version check
// must have reached the fakes when it is on, and how long the check that
// it is off waits for one that must never come.
const versionWindow = 20 * time.Second

// containerfileArg returns what the Containerfile sets name to: the value
// of its line `ARG <name>=<value>`.
func containerfileArg(tb testing.TB, name string) string {
	tb.Helper()
	data, err := os.ReadFile("../../Containerfile")
	if err != nil {
		tb.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^ARG ` + regexp.QuoteMeta(name) + `=(\S+)`).FindSubmatch(data)
	if m == nil {
		tb.Fatalf("the Containerfile has no ARG %s= line", name)
	}
	return string(m[1])
}

// envIn returns name's value in c's environment, as the app has it.
func envIn(tb testing.TB, a *app, name string) string {
	tb.Helper()
	out, err := inPython(tb.Context(), a.C, "", `import os, sys; sys.stdout.write(os.environ.get(sys.argv[1], "<unset>"))`, name)
	if err != nil {
		tb.Fatal(err)
	}
	return out
}

// exampleFetch is the line the fakes print for the example watch upstream
// adds to every new datastore, which fetches changedetection.io's
// changelog.
const exampleFetch = versionHost + ` unanswered "GET /CHANGELOG.txt"`

// isVersionCheck is a line the fakes print for a version check sent to
// changedetection.io's own server.
func isVersionCheck(l string) bool {
	return strings.HasPrefix(l, "check-ver ") || strings.HasPrefix(l, versionHost+` "POST /check-ver.php"`)
}

// TestVersionCheckOff starts the app as the image ships it, on a network
// with no route out where the fakes answer as changedetection.io: the
// image sets DISABLE_VERSION_CHECK=true, and the app never sends its
// version check. TestVersionCheckOn proves the same fakes would see it.
// The app still fetches changedetection.io's CHANGELOG.txt, as the
// example watch upstream adds to every new datastore: that is a watch,
// which the user may delete, and no version check.
func TestVersionCheckOff(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	r := redacting(t)
	network := isolated(r, e)
	f := startFakes(r, e, image, network)
	// allowFakes lets the example watch fetch from the fakes, which the
	// check below stands on; the version check never asks it
	a := startApp(r, e, image, started{Network: network, Env: allowFakes})
	checks := harness.NewChecks(r)
	harness.Equal(checks, "the image sets DISABLE_VERSION_CHECK", "true", envIn(r, a, "DISABLE_VERSION_CHECK"))

	// The example watch's fetch shows this app reaches these fakes as
	// changedetection.io, so the silence below is no unread log
	_, err := untilLogged(r.Context(), f.C, versionWindow, func(l string) bool { return l == exampleFetch })
	checks.True("the fakes saw the example watch fetch "+exampleFetch, err == nil, errString(err))
	line, err := untilLogged(r.Context(), f.C, versionWindow, isVersionCheck)
	checks.True("the app sends no version check within "+versionWindow.String()+" of being healthy", err != nil, line)
}

// TestVersionCheckOn starts the app with DISABLE_VERSION_CHECK=false,
// which a user sets to have it back: the app sends its version check to
// changedetection.io, here the fakes, with the image's version.
func TestVersionCheckOn(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	r := redacting(t)
	network := isolated(r, e)
	f := startFakes(r, e, image, network)
	startApp(r, e, image, started{Network: network, Env: withEnv(map[string]string{"DISABLE_VERSION_CHECK": "false"})})

	want := "check-ver version=" + strconv.Quote(containerfileArg(r, "CHANGEDETECTION_VERSION"))
	line, err := untilLogged(r.Context(), f.C, versionWindow, func(l string) bool { return strings.HasPrefix(l, "check-ver ") })
	checks := harness.NewChecks(r)
	checks.True("the app sends its version check within "+versionWindow.String()+" of being healthy", err == nil, errString(err))
	checks.True("it sends the image's version", strings.HasPrefix(line, want+" "), line)
}

// TestWebDriverURLStarts sets WEBDRIVER_URL, which a user with a WebDriver
// browser of their own sets, and no browser token: the app starts and
// serves, and PID 1 does not say that no browser is set up. No WebDriver
// server runs: starting needs none.
func TestWebDriverURLStarts(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	r := redacting(t)
	a := startApp(r, e, image, started{Env: map[string]string{"WEBDRIVER_URL": "http://selenium:4444/wd/hub"}})
	checks := harness.NewChecks(r)

	got := a.do(http.MethodGet, healthPath, nil, nil)
	harness.Equal(checks, "GET "+healthPath+" answers 200", http.StatusOK, got.Status)
	logs, err := a.C.Logs(r.Context())
	if err != nil {
		r.Fatal(err)
	}
	checks.True("the log holds the app's own start", strings.Contains(logs, "Running on"), harness.Clip(logs))
	checks.True("the log does not say no browser is set up", !strings.Contains(logs, "no browser is set up"), harness.Clip(logs))
}
