// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/divbast/ci/harness"
)

// testImages names, by stage, each image the suite runs beside the app's,
// pinned by tag and digest, where Renovate's dockerfile manager moves it.
const testImages = "testdata/images.Dockerfile"

// fromLine is one FROM of testImages: the image, then its stage's name.
var fromLine = regexp.MustCompile(`(?m)^FROM (\S+:\S+@sha256:[0-9a-f]{64}) AS (\S+)$`)

// testImage is the image testImages names for stage.
func testImage(tb testing.TB, stage string) string {
	tb.Helper()
	data, err := os.ReadFile(testImages)
	if err != nil {
		tb.Fatal(err)
	}
	for _, m := range fromLine.FindAllStringSubmatch(string(data), -1) {
		if m[2] == stage {
			return m[1]
		}
	}
	tb.Fatalf("%s has no FROM <name>:<tag>@sha256:<digest> AS %s", testImages, stage)
	return ""
}

// What the Chromium image's README asks of its container, and how the
// app finds it.
const (
	// browserHost is the name the app reaches the browser by, the one
	// CHROMIUM_HOST defaults to.
	browserHost = "chromium"
	// browserTmpfs is the size of /tmp the Chromium image asks for.
	browserTmpfs = "2g"
	// browserBinary is the Chromium image's command: its PID 1, its health
	// probe, and what prints its seccomp profile.
	browserBinary = "/usr/local/bin/divbast-chromium"
	// secretsDir holds the token file, as Podman and Compose mount a
	// secret, in both containers.
	secretsDir = "/run/secrets"
	// tokenFile is the browser's token, which both containers read.
	tokenFile = secretsDir + "/chromium-token"
)

// browserHealth is the Chromium image's health probe, which Podman is
// given as --health-cmd, as its README says.
var browserHealth = []string{browserBinary, "health"}

// allowLocal lets a container reach addresses that are not on the public
// internet, such as the fakes': changedetection.io refuses to watch one
// without it, and the Chromium image refuses to load one.
const allowLocal = "ALLOW_IANA_RESTRICTED_ADDRESSES"

// browserAccessCode is Python that makes the browser's token, a random 64 hex
// digits, writes it to chromium-token in the folder sys.argv[1] names,
// readable by uid 65532 alone, as the Chromium image's README has a user
// do, and prints it, so that it is never on a command line.
const browserAccessCode = `import os, secrets, sys
path = os.path.join(sys.argv[1], "chromium-token")
token = secrets.token_hex(32)
with open(path, "x") as f:
    f.write(token)
os.chown(path, 65532, 65532)
os.chmod(path, 0o400)
sys.stdout.write(token)
`

// tokenVolume is a new volume holding the browser's token, which r hides
// from then on, and the token.
func tokenVolume(r *redactor, e harness.Engine, image string) (m harness.Mount, token string) {
	r.Helper()
	name, err := e.Volume(r.Context(), r, "")
	if err != nil {
		r.Fatal(err)
	}
	m = harness.Mount{Source: name, Target: secretsDir, Volume: true}
	token = prepare(r, e, image, []harness.Mount{m}, browserAccessCode, secretsDir)
	if len(token) != 64 {
		r.Fatalf("the token made is %d characters long, want 64", len(token))
	}
	r.hide(token)
	m.ReadOnly = true
	return m, token
}

// seccompProfile writes the Chromium image's own seccomp profile, as its
// seccomp-profile subcommand prints it, to a file of tb's own, and returns
// its path, for --security-opt seccomp=.
func seccompProfile(tb testing.TB, e harness.Engine, chromium string) string {
	tb.Helper()
	res, err := e.Run(tb.Context(), tb, &harness.RunSpec{
		Image:      chromium,
		Network:    "none",
		Confine:    harness.Contract(browserTmpfs),
		Entrypoint: []string{browserBinary},
		Args:       []string{"seccomp-profile"},
	})
	if err != nil || res.Code != 0 || len(res.Stdout) == 0 {
		tb.Fatalf("%s seccomp-profile: %v, exit %d: %s", browserBinary, err, res.Code, res.Stderr)
	}
	path := filepath.Join(tb.TempDir(), "chromium-seccomp.json")
	if err = os.WriteFile(path, res.Stdout, 0o600); err != nil {
		tb.Fatal(err)
	}
	return path
}

// browserWithin bounds the browser's start, to its first passing probe.
const browserWithin = 2 * time.Minute

// startBrowser starts the Chromium image on network as its README runs
// it: under the same contract as the app, with /tmp at browserTmpfs, its
// own seccomp profile, the token file from token, and env beside it, as
// browserHost. The fakes are mounted in it, for a test to watch its
// processes. It returns once the browser's probe passes.
func startBrowser(r *redactor, e harness.Engine, network string, token harness.Mount, env map[string]string) *harness.Container {
	r.Helper()
	chromium := testImage(r, "chromium")
	all := map[string]string{"CHROMIUM_TOKEN_FILE": tokenFile}
	maps.Copy(all, env)
	c, err := e.Start(r.Context(), r, &harness.RunSpec{
		Image:     chromium,
		Network:   network,
		Confine:   harness.Contract(browserTmpfs),
		Env:       all,
		Mounts:    []harness.Mount{token},
		HealthCmd: browserHealth,
		Extra: slices.Concat(engineLogs(e), []string{
			"--security-opt", "seccomp=" + seccompProfile(r, e, chromium), "--network-alias", browserHost,
		}),
		Probe: &harness.ProbeSpec{AppPackage: fakesPackage},
	})
	if err != nil {
		r.Fatal(err)
	}
	err = harness.Poll(r.Context(), browserWithin, healthEvery, func(ctx context.Context) error {
		res, xerr := c.Exec(ctx, nil, browserHealth...)
		switch {
		case xerr != nil:
			return harness.NotYet(xerr)
		case res.Code != 0:
			return harness.NotYet(fmt.Errorf("the probe exits %d: %s", res.Code, harness.Clip(string(res.Stdout)+string(res.Stderr))))
		}
		return nil
	})
	if err != nil {
		r.Fatalf("the browser never became healthy within %s: %v", browserWithin, err)
	}
	return c
}

// browsing is a test's app, the browser it fetches pages with, and the
// fakes, on one network of their own.
type browsing struct {
	f       *fakes
	browser *harness.Container
	a       *app
	token   string
}

// browsingSpec is the environment of the app and of the browser, beside
// what each is always given: its token file. ownURL, when set, is given
// the token, and makes the PLAYWRIGHT_DRIVER_URL the app is given too, as
// a user who writes the browser's address themselves sets it. It reaches
// the engine in an env file, so that the token is on no command line.
type browsingSpec struct {
	appEnv     map[string]string
	browserEnv map[string]string
	ownURL     func(token string) string
}

// allowBoth is a browsingSpec that lets the app and the browser reach the
// fakes, with more set on the app.
func allowBoth(more map[string]string) browsingSpec {
	return browsingSpec{appEnv: withEnv(more), browserEnv: map[string]string{allowLocal: "true"}}
}

// envFile writes a file of tb's own, readable by its owner alone, that
// sets name to value, for --env-file, and returns the flags that pass it.
func envFile(tb testing.TB, name, value string) []string {
	tb.Helper()
	path := filepath.Join(tb.TempDir(), "app.env")
	if err := os.WriteFile(path, []byte(name+"="+value+"\n"), 0o600); err != nil {
		tb.Fatal(err)
	}
	return []string{"--env-file", path}
}

// startBrowsing starts the fakes, the browser and the app, as s says, on
// a new network with no route out.
func startBrowsing(r *redactor, e harness.Engine, image string, s browsingSpec) *browsing {
	r.Helper()
	network := isolated(r, e)
	f := startFakes(r, e, image, network)
	token, value := tokenVolume(r, e, image)
	browser := startBrowser(r, e, network, token, s.browserEnv)
	env := map[string]string{"CHROMIUM_TOKEN_FILE": tokenFile}
	maps.Copy(env, s.appEnv)
	var extra []string
	if s.ownURL != nil {
		extra = envFile(r, "PLAYWRIGHT_DRIVER_URL", s.ownURL(value))
	}
	a := startApp(r, e, image, started{
		Network: network, Env: env, Mounts: []harness.Mount{datastoreVolume(r, e), token}, Extra: extra,
	})
	return &browsing{f: f, browser: browser, a: a, token: value}
}

// inBrowser fetches a watch with the browser, as the app's "Chrome" fetch
// method does.
var inBrowser = map[string]any{"fetch_backend": "html_webdriver"}

// scriptPage is a page of the fakes' site whose text, "Rendered by
// script: <text>", only a browser that runs its script shows: the page
// as served holds the words apart, in the script.
func scriptPage(text string) []byte {
	return fmt.Appendf(nil, `<!doctype html><html><head><title>Divbast fixture</title></head><body>
<p id="out">Waiting for the script</p>
<script>document.getElementById("out").textContent = ["Rendered", "by", "script:", %q].join(" ");</script>
</body></html>
`, text)
}

// puppeteerLine is what the app logs when its puppeteer fetcher ends a
// fetch, and its Playwright fetcher never does.
var puppeteerLine = regexp.MustCompile(`\] Cleanup puppeteer complete`)

// rendered watches a script page through the browser, and checks the app
// keeps the text its script made, and that the fakes served the page.
func (b *browsing) rendered(r *redactor, name string) {
	r.Helper()
	b.f.put(r, name, scriptPage("one"))
	uuid := b.a.addWatch(siteURL(name), inBrowser)
	w := b.a.checked(uuid)
	checks := harness.NewChecks(r)
	harness.Equal(checks, "the check works", "", failure(w.LastError))
	kept(r, &w)
	harness.Contains(r, "the snapshot holds the text the script made", "Rendered by script: one", b.a.latest(uuid))
	harness.LogContains(r, b.f.C, "the fakes served the page", `site "GET /`+name+`" 200`)
}

// TestPlaywrightFetchJS watches a page whose text a script makes, with
// the browser, as the image's PID 1 gives the app its address from the
// token file alone: the app fetches it through Playwright, and keeps the
// text the script made.
func TestPlaywrightFetchJS(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	r := redacting(t)
	b := startBrowsing(r, e, image, allowBoth(nil))
	b.rendered(r, "script.html")
	logs, err := b.a.C.Logs(r.Context())
	if err != nil {
		r.Fatal(err)
	}
	harness.NewChecks(r).True("the fetch was Playwright's, not puppeteer's", !puppeteerLine.MatchString(logs), "")
}

// TestPuppeteerFetch is the same with FAST_PUPPETEER_CHROME_FETCHER=true,
// which has the app fetch with its own puppeteer client instead.
func TestPuppeteerFetch(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	r := redacting(t)
	b := startBrowsing(r, e, image, allowBoth(map[string]string{"FAST_PUPPETEER_CHROME_FETCHER": "true"}))
	b.rendered(r, "script.html")
	if _, err := untilLogged(r.Context(), b.a.C, checkWithin, puppeteerLine.MatchString); err != nil {
		r.Fatalf("the app never logged that its puppeteer fetcher ended a fetch: %v", err)
	}
}

// xvfbSeen is what the fakes' xvfb subcommand prints when a browser runs
// with a window.
const xvfbSeen = "xvfb seen: headless false"

// TestHeadfulFetch gives the app the browser's address itself, in
// PLAYWRIGHT_DRIVER_URL, with headful=true, as a user does for a site
// that refuses a browser with no window, beside the token file, from
// which PID 1 would make an address without headful=true: PID 1 leaves
// the user's address as it is, the browser runs with a window, on an
// Xvfb, and the fetch works.
func TestHeadfulFetch(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	r := redacting(t)
	s := allowBoth(nil)
	s.ownURL = func(token string) string { return "ws://" + browserHost + ":3000/?token=" + token + "&headful=true" }
	b := startBrowsing(r, e, image, s)
	b.f.put(r, "window.html", scriptPage("with a window"))

	type watched struct {
		out string
		err error
	}
	done := make(chan watched, 1)
	go func() {
		res, err := b.browser.Exec(r.Context(), nil, harness.AppProbePath, "xvfb", "90")
		if err == nil && res.Code != 0 {
			err = fmt.Errorf("exit status %d: %s", res.Code, harness.Clip(string(res.Stderr)))
		}
		done <- watched{strings.TrimSpace(string(res.Stdout)), err}
	}()
	err := harness.Poll(r.Context(), checkWithin, 100*time.Millisecond, func(ctx context.Context) error {
		res, xerr := b.browser.Exec(ctx, nil, harness.AppProbePath, "watching")
		if xerr == nil && res.Code != 0 {
			xerr = errors.New(strings.TrimSpace(string(res.Stderr)))
		}
		return harness.NotYet(xerr)
	})
	if err != nil {
		r.Fatalf("the watch on the browser's processes never started: %v", err)
	}
	uuid := b.a.addWatch(siteURL("window.html"), inBrowser)
	w := b.a.checked(uuid)
	seen := <-done
	checks := harness.NewChecks(r)
	harness.Equal(checks, "the check works", "", failure(w.LastError))
	kept(r, &w)
	harness.Contains(r, "the snapshot holds the text the script made", "Rendered by script: with a window", b.a.latest(uuid))
	harness.Equal(checks, "the browser ran with a window, beside an Xvfb", xvfbSeen, seen.out)
	harness.Equal(checks, "the watch on the browser's processes ended", "", errString(seen.err))
}

// refusedLocal is the browser's log line for a page on the fakes' site
// it refuses to load.
var refusedLocal = "divbast-chromium: refused a connection to " + siteHost +
	": it resolves only to addresses that are not on the public internet"

// TestLocalPageNeedsBothVariables watches a page on the test's own
// network, as a user watches one on theirs, through the browser. With
// ALLOW_IANA_RESTRICTED_ADDRESSES on the app alone, the app takes the
// watch, but the browser refuses the page, logs why, and never asks the
// fakes for it, and the check fails. With it on both, the page loads.
func TestLocalPageNeedsBothVariables(t *testing.T) {
	t.Parallel()
	t.Run("app alone", func(t *testing.T) {
		t.Parallel()
		e, image := underTest(t)
		r := redacting(t)
		b := startBrowsing(r, e, image, browsingSpec{appEnv: withEnv(nil)})
		b.f.put(r, "local.html", scriptPage("local"))
		uuid := b.a.addWatch(siteURL("local.html"), inBrowser)
		w := b.a.checked(uuid)
		checks := harness.NewChecks(r)
		checks.True("the check fails", failure(w.LastError) != "", fmt.Sprint(w.LastError))
		harness.Equal(checks, "no snapshot is kept", 0, w.HistoryN)
		harness.LogContains(r, b.browser, "the browser logs its refusal", refusedLocal)
		harness.LogLacks(r, b.f.C, "the fakes were never asked for the page", "GET /local.html")
	})
	t.Run("both", func(t *testing.T) {
		t.Parallel()
		e, image := underTest(t)
		r := redacting(t)
		b := startBrowsing(r, e, image, allowBoth(nil))
		b.rendered(r, "local.html")
		harness.LogLacks(r, b.browser, "the browser refuses nothing", "refused a connection to")
	})
}
