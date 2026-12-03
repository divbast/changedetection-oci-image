// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"encoding/json"
	"fmt"
	"html"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/divbast/ci/harness"
)

// allowFakes lets the app watch, and notify, the fakes: changedetection.io
// refuses any address that is not public unless a user sets this, and
// every container here has one on a network of its own.
var allowFakes = map[string]string{"ALLOW_IANA_RESTRICTED_ADDRESSES": "true"}

// withEnv is allowFakes with more beside it.
func withEnv(more map[string]string) map[string]string {
	env := map[string]string{}
	maps.Copy(env, allowFakes)
	maps.Copy(env, more)
	return env
}

// htmlPage is a page of the fakes' site that says text.
func htmlPage(text string) []byte {
	return fmt.Appendf(nil, "<!doctype html><html><head><title>Divbast fixture</title></head><body><p>%s</p></body></html>\n",
		html.EscapeString(text))
}

// insertedTwo matches the new word as the notification's coloured diff
// marks an insertion.
var insertedTwo = regexp.MustCompile(`role="insertion"[^>]*>two<`)

// TestPlainWatchNotifies watches a page of the fakes' site, as a user
// does with no browser, with an Apprise json:// notification to the
// fakes' receiver: the page changes, the app sees the change on its next
// check, keeps the new text, and notifies with it.
func TestPlainWatchNotifies(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	r := redacting(t)
	network := isolated(r, e)
	f := startFakes(r, e, image, network)
	f.put(r, "page.html", htmlPage("Divbast fixture, version one"))
	a := startApp(r, e, image, started{Network: network, Env: allowFakes})

	uuid := a.addWatch(siteURL("page.html"), map[string]any{"notification_urls": []string{notifyURL}})
	first := a.snapshots(uuid, 1)
	checks := harness.NewChecks(r)
	harness.Equal(checks, "the first check works", "", failure(first.LastError))
	harness.Contains(r, "the first snapshot holds the page's text", "version one", a.latest(uuid))

	f.put(r, "page.html", htmlPage("Divbast fixture, version two"))
	a.recheck(uuid)
	a.snapshots(uuid, 2)
	harness.Contains(r, "the newest snapshot holds the new text", "version two", a.latest(uuid))
	n := f.notified(r, siteURL("page.html")+" had a change")
	harness.Contains(r, "the notification's title names the page", siteURL("page.html"), n.Title)
	checks.True("its message shows the change from one to two, marked as the diff marks it",
		insertedTwo.MatchString(n.Message) && strings.Contains(n.Message, "Divbast fixture, version"), n.Message)
}

// harCode is Python that prints, as JSON, the URL of every request the
// HAR in the watch folder sys.argv[1] records, from har-record.zip,
// which holds har-record.har; and null when there is no recording.
const harCode = `import json, os, sys, zipfile
path = os.path.join(sys.argv[1], "har-record.zip")
if not os.path.exists(path):
    json.dump(None, sys.stdout)
    sys.exit(0)
with zipfile.ZipFile(path) as z:
    har = json.loads(z.read("har-record.har"))
json.dump([e["request"]["url"] for e in har["log"]["entries"]], sys.stdout)
`

// recorded returns the URLs the HAR of the watch uuid records, and
// whether there is one.
func recorded(tb testing.TB, a *app, uuid string) (urls []string, ok bool) {
	tb.Helper()
	out, err := inPython(tb.Context(), a.C, "", harCode, datastoreDir+"/"+uuid)
	if err != nil {
		tb.Fatal(err)
	}
	var got *[]string
	if err = json.Unmarshal([]byte(out), &got); err != nil {
		tb.Fatalf("the HAR of %s: %v: %s", uuid, err, harness.Clip(out))
	}
	if got == nil {
		return nil, false
	}
	return *got, true
}

// TestHARRecord watches two pages, then starts the app again on the same
// datastore with HAR_UUID_RECORD naming one of them, as a user does to
// see why a site behaves as it does: the next check of that watch writes
// its HAR into the watch's folder, recording the page's request, and the
// other watch's check writes none.
func TestHARRecord(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	r := redacting(t)
	network := isolated(r, e)
	f := startFakes(r, e, image, network)
	f.put(r, "recorded.html", htmlPage("Divbast fixture, recorded"))
	f.put(r, "other.html", htmlPage("Divbast fixture, not recorded"))
	vol := datastoreVolume(r, e)
	first := startApp(r, e, image, started{Network: network, Env: allowFakes, Mounts: []harness.Mount{vol}})
	recordedUUID := first.addWatch(siteURL("recorded.html"), nil)
	otherUUID := first.addWatch(siteURL("other.html"), nil)
	first.snapshots(recordedUUID, 1)
	first.snapshots(otherUUID, 1)
	first.idle()
	checks := harness.NewChecks(r)
	harness.Equal(checks, "the first container stops", 0, stop(r, e, first.C))

	a := startApp(r, e, image, started{
		Network: network, Env: withEnv(map[string]string{"HAR_UUID_RECORD": recordedUUID}), Mounts: []harness.Mount{vol},
	})
	f.put(r, "recorded.html", htmlPage("Divbast fixture, recorded again"))
	f.put(r, "other.html", htmlPage("Divbast fixture, not recorded again"))
	a.recheck(recordedUUID)
	a.recheck(otherUUID)
	a.snapshots(recordedUUID, 2)
	a.snapshots(otherUUID, 2)

	urls, ok := recorded(r, a, recordedUUID)
	checks.True("the recorded watch has a HAR", ok, "")
	checks.True("its HAR records its page's request", slices.Contains(urls, siteURL("recorded.html")), fmt.Sprint(urls))
	_, ok = recorded(r, a, otherUUID)
	checks.True("the other watch has no HAR", !ok, "")
}
