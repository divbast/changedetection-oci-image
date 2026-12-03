// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/divbast/ci/harness"
)

// What the image's contract says of every container here.
const (
	// tmpfsSize is the size of /tmp every container here runs with, the
	// contract's: about twice the most the app was measured to write
	// there, 1,082 MiB, while it restored a backup at the largest size
	// its own limits let a restore unpack.
	tmpfsSize = "2g"
	// appPort serves changedetection.io's pages, its API and /mcp/v1.
	appPort = 5000
	// datastoreDir is where the app keeps its watches and settings: a
	// volume in every test, as a user mounts one.
	datastoreDir = "/datastore"
	// startPeriod is the image's HEALTHCHECK start period: how long a
	// start may take before a failed check counts, and how long the suite
	// waits for one.
	startPeriod = 60 * time.Second
	// healthPath is the page the health probe asks for, which answers 200
	// whether or not a password is set.
	healthPath = "/login"
)

// binary is the image's command: PID 1, the health check, and the
// contract's Exec.
const binary = "/usr/local/bin/divbast-changedetection"

// serverArgv is PID 1's argv: the image's command, which stays PID 1 and
// runs changedetection.io's Python under it.
var serverArgv = []string{binary, "serve"}

// healthCmd is the shipped health probe, as the image's HEALTHCHECK runs
// it and a Podman user passes it with --health-cmd.
var healthCmd = []string{binary, "health"}

// venvPython is the image's Python, which runs the app, and which the
// suite runs its own small programs in: the image has no shell.
const venvPython = "/app/venv/bin/python"

// settingsJSON is the app's settings, which it writes at its first start,
// with the API key in them.
const settingsJSON = datastoreDir + "/changedetection.json"

// loopbackOrigin is the app from inside its own container. Every
// container here is on a network with no route out, which the engine
// publishes no port from, so every request to the app is sent from
// inside.
var loopbackOrigin = "http://127.0.0.1:" + strconv.Itoa(appPort)

// The lines PID 1 writes that a test here holds it to, as the image's
// operator text has them.
const (
	noBrowserLine = "divbast-changedetection: no browser is set up, so pages are fetched without one. " +
		"To use one, run the ghcr.io/divbast/chromium image and set CHROMIUM_TOKEN_FILE or CHROMIUM_TOKEN to its " +
		"token, and CHROMIUM_HOST to its name if that is not chromium"
	extraPackagesLine = `divbast-changedetection: EXTRA_PACKAGES is not supported: build an image with your plugins ` +
		`as the README's "Plugins" section shows`
	readOnlyLine = "divbast-changedetection: changedetection.io cannot write /datastore: it is on a read-only " +
		"file system: mount a writable volume or folder there, not a read-only one: read-only file system"
	chownLine = "divbast-changedetection: changedetection.io cannot write /datastore: give it, and everything in " +
		"it, to uid 65532, the user the image runs changedetection.io as, for example with chown -R 65532:65532 " +
		"on the host's directory: permission denied"
)

// chownEntryLine is PID 1's refusal of an entry directly in /datastore
// that the app cannot write.
func chownEntryLine(entry string) string {
	return "divbast-changedetection: changedetection.io cannot write /datastore/" + entry + ": give /datastore, " +
		"and everything in it, to uid 65532, the user the image runs changedetection.io as, for example with " +
		"chown -R 65532:65532 on the host's directory: permission denied"
}

// healthEvery is how often a wait asks again.
const healthEvery = time.Second

// asRoot runs the image's Python as root, for the setup of a volume a
// test needs owned or filled otherwise: on no network, read-only, with no
// new privileges, and the engine's default capabilities, which chown
// needs.
var asRoot = harness.Confinement{User: "0:0", ReadOnly: true, NoNewPrivileges: true}

// engineLogs keeps Podman's container logs in a file of its own, k8s-file:
// journald, Podman's default, rate-limits, and a test that reads a log
// would see lines go missing.
func engineLogs(e harness.Engine) []string {
	if e.Name() == "podman" {
		return []string{"--log-driver", "k8s-file"}
	}
	return nil
}

// datastoreVolume is a new, empty volume at /datastore, which the engine
// gives the image's owner of /datastore, uid 65532, on its first mount.
func datastoreVolume(tb testing.TB, e harness.Engine) harness.Mount {
	tb.Helper()
	name, err := e.Volume(tb.Context(), tb, "")
	if err != nil {
		tb.Fatal(err)
	}
	return harness.Mount{Source: name, Target: datastoreDir, Volume: true}
}

// isolated is a new network with no route out, removed when tb ends:
// nothing a test here does may reach, or wait on, the internet.
func isolated(tb testing.TB, e harness.Engine) string {
	tb.Helper()
	network, err := e.Network(tb.Context(), tb, "", "", true)
	if err != nil {
		tb.Fatal(err)
	}
	return network
}

// prepare runs code, a Python program, in the image as root, on no
// network, with mounts and args as its sys.argv[1:]: to own or fill a
// volume as a test needs. It fails tb unless the program exits 0, and
// returns what it printed.
func prepare(tb testing.TB, e harness.Engine, image string, mounts []harness.Mount, code string, args ...string) string {
	tb.Helper()
	res, err := e.Run(tb.Context(), tb, &harness.RunSpec{
		Image:      image,
		Network:    "none",
		Confine:    asRoot,
		Mounts:     mounts,
		Entrypoint: []string{venvPython},
		Args:       slices.Concat([]string{"-I", "-c", code}, args),
	})
	if err != nil || res.Code != 0 {
		tb.Fatalf("preparing %v: %v, exit %d: %s", mounts, err, res.Code, res.Stderr)
	}
	return string(res.Stdout)
}

// appSpec is a container of the image under the contract, as every test
// starts the app: on network, with env, mounts, the health command Podman
// needs, and Podman's log kept whole.
func appSpec(e harness.Engine, image, network string, env map[string]string, mounts ...harness.Mount) harness.RunSpec {
	return harness.RunSpec{
		Image:     image,
		Network:   network,
		Confine:   harness.Contract(tmpfsSize),
		Env:       env,
		Mounts:    mounts,
		HealthCmd: healthCmd,
		Extra:     engineLogs(e),
	}
}

// app is a changedetection.io container a test started, healthy, with
// its API key, which the test's redactor hides, and the cookies its pages
// set, as a browser keeps them.
type app struct {
	r       *redactor
	C       *harness.Container
	Network string
	key     string
	jar     *cookiejar.Jar
}

// started is how a test starts the app: on Network, a new network with
// no route out when it is empty, with Env, with Mounts, a new /datastore
// volume when it is empty, and with Extra, the engine's flags beside the
// suite's own.
type started struct {
	Network string
	Env     map[string]string
	Mounts  []harness.Mount
	Extra   []string
}

// startApp starts the app from image as s says, waits until the shipped
// probe passes, and reads the API key the app made, which r hides from
// then on.
func startApp(r *redactor, e harness.Engine, image string, s started) *app {
	r.Helper()
	if s.Network == "" {
		s.Network = isolated(r, e)
	}
	if len(s.Mounts) == 0 {
		s.Mounts = []harness.Mount{datastoreVolume(r, e)}
	}
	spec := appSpec(e, image, s.Network, s.Env, s.Mounts...)
	spec.Extra = append(spec.Extra, s.Extra...)
	c, err := e.Start(r.Context(), r, &spec)
	if err != nil {
		r.Fatal(err)
	}
	return attach(r, c, s.Network)
}

// attach waits until the app in c is healthy, and reads its API key,
// which r hides from then on.
func attach(r *redactor, c *harness.Container, network string) *app {
	r.Helper()
	if err := waitHealthy(r.Context(), c); err != nil {
		hideKey(r, c)
		r.Fatalf("changedetection.io never became healthy: %v", err)
	}
	key, err := apiKey(r.Context(), c)
	if err != nil {
		r.Fatal(err)
	}
	r.hide(key)
	hideFeedToken(r, c)
	jar, err := cookiejar.New(nil)
	if err != nil {
		r.Fatal(err)
	}
	return &app{r: r, C: c, Network: network, key: key, jar: jar}
}

// hideKey has r hide the API key in c's changedetection.json, if the app
// has written one, before a failure prints the container's log: the
// harness prints it when the test ends failed.
func hideKey(r *redactor, c *harness.Container) {
	r.Helper()
	if key, err := apiKey(r.Context(), c); err == nil {
		r.hide(key)
	}
	hideFeedToken(r, c)
}

// hideFeedToken has r hide the token of the app's RSS feeds in c's
// changedetection.json, if the app has written one: every page of the app
// links its feed with it, and a failure can print a page.
func hideFeedToken(r *redactor, c *harness.Container) {
	r.Helper()
	if token, err := inPython(r.Context(), c, "", keyCode, settingsJSON, "rss_access_token"); err == nil {
		r.hide(token)
	}
}

// inPython runs code, a Python program, in c as the container's user,
// with stdin when it is not empty and args as its sys.argv[1:], and
// returns what it printed to stdout. An exit status other than 0 is an
// error.
func inPython(ctx context.Context, c *harness.Container, stdin, code string, args ...string) (string, error) {
	var in io.Reader
	if stdin != "" {
		in = strings.NewReader(stdin)
	}
	res, err := c.Exec(ctx, in, slices.Concat([]string{venvPython, "-I", "-c", code}, args)...)
	if err != nil {
		return "", err
	}
	if res.Code != 0 {
		return string(res.Stdout), fmt.Errorf("python in %s: exit status %d: %s", c, res.Code, harness.Clip(string(res.Stderr)))
	}
	return string(res.Stdout), nil
}

// keyCode is Python that prints the secret settings.application holds
// under the name sys.argv[2], in the settings file sys.argv[1] names, and
// nothing when there is none.
const keyCode = `import json, sys
settings = json.load(open(sys.argv[1]))
sys.stdout.write(settings.get("settings", {}).get("application", {}).get(sys.argv[2]) or "")
`

// apiKey returns the API key the app made at its first start,
// settings.application.api_access_token in its changedetection.json in c.
// An empty one is an error: no redactor would hide it, and no API call
// would pass.
func apiKey(ctx context.Context, c *harness.Container) (string, error) {
	out, err := inPython(ctx, c, "", keyCode, settingsJSON, "api_access_token")
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", settingsJSON, err)
	}
	if out == "" {
		return "", fmt.Errorf("%s holds no settings.application.api_access_token", settingsJSON)
	}
	return out, nil
}

// probeHealth runs the shipped probe in c, and returns its exit status and
// what it printed.
func probeHealth(ctx context.Context, c *harness.Container) (code int, out string, err error) {
	res, err := c.Exec(ctx, nil, healthCmd...)
	if err != nil {
		return -1, "", err
	}
	return res.Code, strings.TrimSpace(string(res.Stdout) + string(res.Stderr)), nil
}

// waitHealthy runs the shipped probe in c every healthEvery until it
// passes, exit 0 printing nothing, for as long as a start may take.
func waitHealthy(ctx context.Context, c *harness.Container) error {
	return harness.Poll(ctx, startPeriod, healthEvery, func(ctx context.Context) error {
		code, out, err := probeHealth(ctx, c)
		switch {
		case err != nil:
			return harness.NotYet(err)
		case code == 0 && out == "":
			return nil
		}
		return harness.NotYet(fmt.Errorf("the probe exits %d, printing %s", code, harness.Clip(out)))
	})
}

// answer is what one request inHTTP sent got back.
type answer struct {
	Status int
	Header http.Header
	Body   []byte
}

// inHTTPCode is Python that sends one request from inside the container:
// the method, URL, headers and body, in base64, come as JSON on stdin, so
// that no secret sits in a command line. It follows no redirect, takes
// any certificate, gives up after 30 s, and prints the answer as JSON,
// its body in base64; it exits 3 when no answer came, printing why.
const inHTTPCode = `import base64, json, ssl, sys, urllib.error, urllib.request
req = json.load(sys.stdin)
class Stay(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        return None
context = ssl.create_default_context()
context.check_hostname = False
context.verify_mode = ssl.CERT_NONE
opener = urllib.request.build_opener(Stay, urllib.request.HTTPSHandler(context=context))
body = base64.b64decode(req["body"]) if req["body"] else None
request = urllib.request.Request(req["url"], data=body, method=req["method"], headers=req["headers"])
try:
    res = opener.open(request, timeout=30)
except urllib.error.HTTPError as e:
    res = e
except Exception as e:
    print(repr(e), file=sys.stderr)
    sys.exit(3)
data = res.read()
json.dump({"status": res.status, "headers": list(res.headers.items()), "body": base64.b64encode(data).decode()}, sys.stdout)
`

// inHTTP sends method to rawURL from inside c, with header and body, and
// returns the answer. An error is a request that got no answer.
func inHTTP(ctx context.Context, c *harness.Container, method, rawURL string, header http.Header, body []byte) (answer, error) {
	flat := map[string]string{}
	for k, v := range header {
		flat[k] = strings.Join(v, ", ")
	}
	req, err := json.Marshal(map[string]any{
		"method": method, "url": rawURL, "headers": flat, "body": base64.StdEncoding.EncodeToString(body),
	})
	if err != nil {
		return answer{}, err
	}
	out, err := inPython(ctx, c, string(req), inHTTPCode)
	if err != nil {
		return answer{}, fmt.Errorf("%s %s from inside %s: %w", method, rawURL, c, err)
	}
	var got struct {
		Status  int         `json:"status"`
		Headers [][2]string `json:"headers"`
		Body    string      `json:"body"`
	}
	if err = json.Unmarshal([]byte(out), &got); err != nil {
		return answer{}, fmt.Errorf("%s %s from inside %s printed %s", method, rawURL, c, harness.Clip(out))
	}
	a := answer{Status: got.Status, Header: http.Header{}}
	for _, h := range got.Headers {
		a.Header.Add(h[0], h[1])
	}
	if a.Body, err = base64.StdEncoding.DecodeString(got.Body); err != nil {
		return answer{}, fmt.Errorf("%s %s from inside %s: the body: %w", method, rawURL, c, err)
	}
	return a, nil
}

// do sends method path to the app in a, from inside its container, with
// header, body, and the cookies the app has set so far, as a browser
// does, and keeps the cookies the answer sets. It fails the test when no
// answer comes.
func (a *app) do(method, path string, header http.Header, body []byte) answer {
	a.r.Helper()
	got, err := a.send(a.r.Context(), method, path, header, body)
	if err != nil {
		a.r.Fatal(err)
	}
	return got
}

// send is do under ctx, returning an error when no answer comes.
func (a *app) send(ctx context.Context, method, path string, header http.Header, body []byte) (answer, error) {
	u, err := url.Parse(loopbackOrigin + path)
	if err != nil {
		return answer{}, err
	}
	h := header.Clone()
	if h == nil {
		h = http.Header{}
	}
	for _, c := range a.jar.Cookies(u) {
		h.Add("Cookie", c.String())
	}
	got, err := inHTTP(ctx, a.C, method, u.String(), h, body)
	if err != nil {
		return answer{}, err
	}
	var cookies []*http.Cookie
	for _, line := range got.Header.Values("Set-Cookie") {
		if c, perr := http.ParseSetCookie(line); perr == nil {
			cookies = append(cookies, c)
		}
	}
	a.jar.SetCookies(u, cookies)
	return got, nil
}

// page sends GET path to the app in a, as a browser does, and returns the
// page once it answers 200, failing the test otherwise.
func (a *app) page(path string, header http.Header) string {
	a.r.Helper()
	got := a.do(http.MethodGet, path, header, nil)
	if got.Status != http.StatusOK {
		a.r.Fatalf("GET %s answered %d, want 200: %s", path, got.Status, harness.Clip(string(got.Body)))
	}
	return string(got.Body)
}

// csrfToken matches the CSRF token Flask-WTF writes into a form.
var csrfToken = regexp.MustCompile(`name="csrf_token"[^>]*value="([^"]+)"|value="([^"]+)"[^>]*name="csrf_token"`)

// csrf returns the CSRF token in the form page path holds, which every
// form the app answers to must send back, with the session cookie.
func (a *app) csrf(path string) string {
	a.r.Helper()
	text := a.page(path, nil)
	m := csrfToken.FindStringSubmatch(text)
	if m == nil {
		a.r.Fatalf("GET %s holds no csrf_token: %s", path, harness.Clip(text))
	}
	return m[1] + m[2]
}

// api sends method path to the app's API in a, with the API key, and body
// as JSON when it is not nil, and fails the test unless the answer is
// want. v, when not nil, takes the answer's JSON.
func (a *app) api(method, path string, body any, want int, v any) answer {
	a.r.Helper()
	got, err := a.call(a.r.Context(), method, path, body, want, v)
	if err != nil {
		a.r.Fatal(err)
	}
	return got
}

// call is api under ctx, returning an error unless the answer is want.
func (a *app) call(ctx context.Context, method, path string, body any, want int, v any) (answer, error) {
	h := http.Header{"Accept": {"application/json"}, "X-Api-Key": {a.key}}
	var data []byte
	if body != nil {
		var err error
		if data, err = json.Marshal(body); err != nil {
			return answer{}, err
		}
		h.Set("Content-Type", "application/json")
	}
	got, err := a.send(ctx, method, path, h, data)
	if err != nil {
		return answer{}, err
	}
	if got.Status != want {
		return got, fmt.Errorf("%s %s answered %d, want %d: %s", method, path, got.Status, want, harness.Clip(string(got.Body)))
	}
	if v != nil {
		if err = json.Unmarshal(got.Body, v); err != nil {
			return got, fmt.Errorf("%s %s answered no JSON: %w: %s", method, path, err, harness.Clip(string(got.Body)))
		}
	}
	return got, nil
}

// watch is what the API says of one watch.
type watch struct {
	URL   string `json:"url"`
	Title string `json:"title"`
	// LastChecked is when the last check began: the app writes it before
	// it fetches, so it says nothing of whether the check has ended.
	LastChecked int64 `json:"last_checked"`
	// CheckCount is how many checks have ended: the app adds one once the
	// fetch, the processor and its results are done, whether the check
	// worked or not, so a test waits on it, never on LastChecked.
	CheckCount int `json:"check_count"`
	// LastError is false when the last check worked, and what went wrong
	// otherwise.
	LastError any    `json:"last_error"`
	HistoryN  int    `json:"history_n"`
	Processor string `json:"processor"`
}

// failure returns what went wrong in a watch's last check, from its
// last_error, and "" when it worked.
func failure(lastError any) string {
	if s, ok := lastError.(string); ok {
		return s
	}
	return ""
}

// addWatch has the app in a watch rawURL, with extra fields as the API
// takes them, and returns the watch's UUID. The app checks a new watch
// at once.
func (a *app) addWatch(rawURL string, extra map[string]any) string {
	a.r.Helper()
	body := map[string]any{"url": rawURL}
	maps.Copy(body, extra)
	var created struct {
		UUID string `json:"uuid"`
	}
	a.api(http.MethodPost, "/api/v1/watch", body, http.StatusCreated, &created)
	if created.UUID == "" {
		a.r.Fatalf("POST /api/v1/watch for %s gave no uuid", rawURL)
	}
	return created.UUID
}

// watch returns what the API says of the watch uuid.
func (a *app) watch(uuid string) watch {
	a.r.Helper()
	var w watch
	a.api(http.MethodGet, "/api/v1/watch/"+uuid, nil, http.StatusOK, &w)
	return w
}

// watchUnder is watch under ctx, returning an error when the API does not
// answer with it.
func (a *app) watchUnder(ctx context.Context, uuid string) (watch, error) {
	var w watch
	_, err := a.call(ctx, http.MethodGet, "/api/v1/watch/"+uuid, nil, http.StatusOK, &w)
	return w, err
}

// checkWithin bounds the wait for a check the app was asked for.
const checkWithin = 90 * time.Second

// untilWatch asks the API about uuid every healthEvery, until done holds
// of what it says, for up to checkWithin, and returns that. It fails the
// test if done never holds, with what the API last said.
func (a *app) untilWatch(uuid, what string, done func(watch) bool) watch {
	a.r.Helper()
	var w watch
	err := harness.Poll(a.r.Context(), checkWithin, healthEvery, func(ctx context.Context) error {
		// The last answer is kept when a call fails, as the wait's own
		// deadline can cut the last one short, so the failure says what
		// the API said last
		got, werr := a.watchUnder(ctx, uuid)
		if werr != nil {
			return werr
		}
		w = got
		if done(w) {
			return nil
		}
		return harness.NotYet(errors.New("not yet"))
	})
	if err != nil {
		a.r.Fatalf("watch %s never %s within %s: %d checks ended, the last begun at %d, error %v, %d snapshots",
			uuid, what, checkWithin, w.CheckCount, w.LastChecked, w.LastError, w.HistoryN)
	}
	return w
}

// snapshots waits until the watch uuid has n snapshots at least, and
// returns what the API then says of it.
func (a *app) snapshots(uuid string, n int) watch {
	a.r.Helper()
	return a.untilWatch(uuid, fmt.Sprintf("had %d snapshots", n), func(w watch) bool { return w.HistoryN >= n })
}

// kept fails the test unless the check w reports kept a snapshot: a check
// can end with no error and no snapshot, and every test that reads what a
// check saw must first know there is something to read.
func kept(r *redactor, w *watch) {
	r.Helper()
	if w.HistoryN < 1 {
		r.Fatalf("the check kept no snapshot: %d checks ended, error %v", w.CheckCount, w.LastError)
	}
}

// checked waits until a check of the watch uuid has ended, its results
// stored, and returns what the API then says of it.
func (a *app) checked(uuid string) watch {
	a.r.Helper()
	return a.untilWatch(uuid, "ended a check", func(w watch) bool { return w.CheckCount >= 1 })
}

// running is what the API's system information says of the app's checks
// now.
type running struct {
	// CheckingNow is each watch a worker holds, from when it takes it off
	// the queue until every step of its check, the clean-up included, is
	// done.
	CheckingNow []struct {
		URL string `json:"url"`
	} `json:"checking_now"`
	QueueSize int `json:"queue_size"`
}

// idle waits until the app in a has ended a check of every watch it has,
// the example watches a new datastore starts with among them, and no
// watch is queued or being checked, so that no fetch is in flight when a
// test stops it.
func (a *app) idle() {
	a.r.Helper()
	var why string
	err := harness.Poll(a.r.Context(), checkWithin, healthEvery, func(ctx context.Context) error {
		l, err := a.watchesUnder(ctx)
		if err != nil {
			return err
		}
		var waiting []string
		for uuid := range l {
			w, werr := a.watchUnder(ctx, uuid)
			if werr != nil {
				return werr
			}
			if w.CheckCount == 0 {
				waiting = append(waiting, w.URL)
			}
		}
		var now running
		if _, err = a.call(ctx, http.MethodGet, "/api/v1/systeminfo", nil, http.StatusOK, &now); err != nil {
			return err
		}
		for _, c := range now.CheckingNow {
			waiting = append(waiting, c.URL+" (being checked)")
		}
		if len(waiting) > 0 || now.QueueSize > 0 {
			why = fmt.Sprintf("%s waiting, %d queued", strings.Join(waiting, ", "), now.QueueSize)
			return harness.NotYet(errors.New(why))
		}
		return nil
	})
	if err != nil {
		a.r.Fatalf("the app was not idle within %s: %s", checkWithin, why)
	}
}

// recheck asks the app in a to check the watch uuid again now.
func (a *app) recheck(uuid string) {
	a.r.Helper()
	a.api(http.MethodGet, "/api/v1/watch/"+uuid+"?recheck=1", nil, http.StatusOK, nil)
}

// latest returns the text of the watch uuid's newest snapshot.
func (a *app) latest(uuid string) string {
	a.r.Helper()
	return string(a.api(http.MethodGet, "/api/v1/watch/"+uuid+"/history/latest", nil, http.StatusOK, nil).Body)
}

// untilLogged waits up to within for c's log to hold a line for which
// match holds, and returns it.
func untilLogged(ctx context.Context, c *harness.Container, within time.Duration, match func(string) bool) (string, error) {
	var found string
	err := harness.Poll(ctx, within, healthEvery, func(ctx context.Context) error {
		logs, err := c.Logs(ctx)
		if err != nil {
			return harness.NotYet(err)
		}
		i := slices.IndexFunc(lines(logs), match)
		if i < 0 {
			return harness.NotYet(errors.New("not yet in the log"))
		}
		found = lines(logs)[i]
		return nil
	})
	return found, err
}

// hasLine reports whether text holds want as a whole line.
func hasLine(text, want string) bool {
	return slices.Contains(lines(text), want)
}

// refused starts spec, which must refuse to start, and checks it exits 1
// within harness.ServeWithin with want as a whole line of its log, as an
// operator sees it.
func refused(tb testing.TB, e harness.Engine, spec *harness.RunSpec, want string) {
	tb.Helper()
	checks := harness.NewChecks(tb)
	c, err := e.Start(tb.Context(), tb, spec)
	if err != nil {
		tb.Fatal(err)
	}
	code, err := c.WaitExit(tb.Context(), harness.ServeWithin)
	if err != nil {
		tb.Fatal(err)
	}
	logs, err := c.Logs(tb.Context())
	if err != nil {
		tb.Fatal(err)
	}
	harness.Equal(checks, "the container exits", 1, code)
	checks.True("its log holds the line "+strconv.Quote(want), hasLine(logs, want), harness.Clip(logs))
}

// stopWithin bounds a stop, read on this host's clock around the stop
// command and the wait for the exit, so that one that hangs fails. It is
// generous on purpose: a stop proves itself by its exit status, since PID
// 1 kills an app that outlives its 8 s bound and exits 137, and the
// engine's own record of an exit can lag seconds behind PID 1's under the
// suite's load.
const stopWithin = 30 * time.Second

// stop stops c as a user does, with <engine> stop and a 10 s timeout, and
// returns the container's exit status.
func stop(tb testing.TB, e harness.Engine, c *harness.Container) int {
	tb.Helper()
	start := time.Now()
	out, err := exec.CommandContext(tb.Context(), e.Name(), "stop", "-t", "10", c.ID).CombinedOutput() //nolint:gosec // G204: the engine and the container are the harness's own
	if err != nil {
		tb.Fatalf("%s stop %s: %v: %s", e.Name(), c, err, out)
	}
	code, err := c.WaitExit(tb.Context(), stopWithin)
	if err != nil {
		tb.Fatal(err)
	}
	tb.Logf("%s stop %s: exited with status %d, %s after the stop began", e.Name(), c, code, time.Since(start))
	return code
}

// lines are text's lines that are not empty.
func lines(text string) []string {
	return slices.DeleteFunc(strings.Split(text, "\n"), func(s string) bool { return strings.TrimSpace(s) == "" })
}

// errString is err's message, and "" for none.
func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
