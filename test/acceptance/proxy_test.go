// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"fmt"
	"testing"

	"github.com/divbast/ci/harness"
)

// proxyKey is the fakes' proxy's name in the app's proxies.json, which a
// watch names to fetch through it.
const proxyKey = "fixture"

// proxyPort is the fakes' forward proxy's, as test/acceptance/fakes
// serves it.
const proxyPort = 3128

// proxiesCode is Python that writes the app's proxies.json, which the app
// reads at every check, naming the fakes' forward proxy sys.argv[1], as a
// user lists their proxies.
const proxiesCode = `import json, sys
with open("/datastore/proxies.json", "w") as f:
    json.dump({"` + proxyKey + `": {"label": "Fixture proxy", "url": sys.argv[1]}}, f)
`

// proxied watches a page of the fakes' site with the browser through the
// fakes' proxy, as a watch's own proxy setting has it, with the fetcher
// env picks: the proxy, not the site, answers, and the app keeps the
// proxy's page.
func proxied(t *testing.T, env map[string]string) {
	t.Helper()
	e, image := underTest(t)
	r := redacting(t)
	b := startBrowsing(r, e, image, allowBoth(env))
	b.f.put(r, "proxied.html", scriptPage("not through the proxy"))
	if _, err := inPython(r.Context(), b.a.C, "", proxiesCode, fmt.Sprintf("http://%s:%d", siteHost, proxyPort)); err != nil {
		r.Fatal(err)
	}
	uuid := b.a.addWatch(siteURL("proxied.html"), map[string]any{"fetch_backend": "html_webdriver", "proxy": proxyKey})
	w := b.a.checked(uuid)
	checks := harness.NewChecks(r)
	harness.Equal(checks, "the check works", "", failure(w.LastError))
	kept(r, &w)
	harness.Contains(r, "the snapshot is the proxy's answer", fmt.Sprintf("Answered by the fixture proxy for %s:%d/proxied.html", siteHost, sitePort), b.a.latest(uuid))
	harness.LogContains(r, b.f.C, "the proxy was asked for the page", fmt.Sprintf(`proxy "GET %s:%d/proxied.html"`, siteHost, sitePort))
	harness.LogLacks(r, b.f.C, "the site was never asked for it", `site "GET /proxied.html"`)
}

// TestPerWatchProxyPlaywright fetches through a watch's own proxy with
// Playwright, which gives the browser the proxy for that fetch's browser
// context.
func TestPerWatchProxyPlaywright(t *testing.T) {
	t.Parallel()
	proxied(t, nil)
}

// TestPerWatchProxyPuppeteer fetches through a watch's own proxy with
// the puppeteer fetcher, which names the proxy in the browser's address.
func TestPerWatchProxyPuppeteer(t *testing.T) {
	t.Parallel()
	proxied(t, map[string]string{"FAST_PUPPETEER_CHROME_FETCHER": "true"})
}
