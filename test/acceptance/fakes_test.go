// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/divbast/ci/harness"
)

// fakesPackage is the fakes' main package, which the harness builds,
// static, for the image's architecture, and mounts beside its probe, so
// that a container of the image under test runs it: CI's test jobs pull
// nothing they are not given. The path is from the test module's root.
const fakesPackage = "./acceptance/fakes"

// fakesReady is what the fakes print once every server listens.
const fakesReady = "fakes: serving"

// The names the fakes answer to on a test's network, and their ports, as
// test/acceptance/fakes serves them.
const (
	// siteHost serves the pages a test watches, and takes Apprise's
	// json:// notifications.
	siteHost = "site"
	sitePort = 8000
	// versionHost is changedetection.io's own server, which the app sends
	// its version check to, over HTTPS on 443.
	versionHost = "changedetection.io"
)

// exampleHosts are the sites of the example watches the app adds to a new
// datastore, which it checks at once: the fakes answer for them, at once,
// so that no check waits on a name it cannot look up, and a stop finds
// the app idle.
var exampleHosts = []string{versionHost, "news.ycombinator.com"}

// siteURL is the page name on the fakes' site, as the app reaches it.
func siteURL(name string) string {
	return fmt.Sprintf("http://%s:%d/%s", siteHost, sitePort, name)
}

// notifyURL is the fakes' Apprise receiver, as an Apprise json:// URL.
var notifyURL = fmt.Sprintf("json://%s:%d/notify", siteHost, sitePort)

// fakes are the fakes running on a test's network.
type fakes struct {
	C       *harness.Container
	Network string
}

// fakesWithin bounds the fakes' start, to their ready line.
const fakesWithin = 30 * time.Second

// startFakes starts the fakes on network, as the image's own container
// under the contract, as siteHost and each of exampleHosts, and returns them once
// they print fakesReady. They bind 443, which a container with no
// capability may only once the engine lets an unprivileged process bind
// any port.
func startFakes(r *redactor, e harness.Engine, image, network string) *fakes {
	r.Helper()
	extra := slices.Concat(engineLogs(e), []string{
		"--no-healthcheck", "--sysctl", "net.ipv4.ip_unprivileged_port_start=0", "--network-alias", siteHost,
	})
	for _, h := range exampleHosts {
		extra = append(extra, "--network-alias", h)
	}
	c, err := e.Start(r.Context(), r, &harness.RunSpec{
		Image: image, Network: network, Confine: harness.Contract(tmpfsSize),
		Entrypoint: []string{harness.AppProbePath},
		Probe:      &harness.ProbeSpec{AppPackage: fakesPackage},
		Extra:      extra,
	})
	if err != nil {
		r.Fatal(err)
	}
	if _, err = untilLogged(r.Context(), c, fakesWithin, func(l string) bool { return l == fakesReady }); err != nil {
		r.Fatalf("the fakes never printed %q within %s: %v", fakesReady, fakesWithin, err)
	}
	return &fakes{C: c, Network: network}
}

// put has the fakes' site answer GET /<name> with data from now on.
func (f *fakes) put(r *redactor, name string, data []byte) {
	r.Helper()
	res, err := f.C.Exec(r.Context(), bytes.NewReader(data), harness.AppProbePath, "put", name)
	if err != nil {
		r.Fatal(err)
	}
	if res.Code != 0 {
		r.Fatalf("fakes put %s: exit status %d: %s", name, res.Code, res.Stderr)
	}
}

// notification is what Apprise's json:// sends.
type notification struct {
	Title   string `json:"title"`
	Message string `json:"message"`
	Type    string `json:"type"`
}

// notified waits for the fakes to print a notification whose message
// holds needle, and returns it.
func (f *fakes) notified(r *redactor, needle string) notification {
	r.Helper()
	var n notification
	_, err := untilLogged(r.Context(), f.C, checkWithin, func(l string) bool {
		rest, ok := strings.CutPrefix(l, "notify ")
		if !ok || json.Unmarshal([]byte(rest), &n) != nil {
			return false
		}
		return strings.Contains(n.Message, needle)
	})
	if err != nil {
		logs, _ := f.C.Logs(r.Context()) // only for the failure's detail
		r.Fatalf("the fakes got no notification holding %q within %s: %v: %s", needle, checkWithin, err, harness.Clip(logs))
	}
	return n
}
