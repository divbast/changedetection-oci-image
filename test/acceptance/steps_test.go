// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"testing"

	"github.com/divbast/ci/harness"
)

// formPage is a page of the fakes' site with a form: a field and a
// button, which, once clicked, writes what the field holds into the page.
// Until then the page says nothing of it.
var formPage = []byte(`<!doctype html><html><head><title>Divbast fixture</title></head><body>
<input id="name" type="text">
<button id="go" type="button" onclick="document.getElementById('out').textContent = 'Steps ran for ' + document.getElementById('name').value">Go</button>
<p id="out">No steps yet</p>
</body></html>
`)

// TestBrowserSteps watches the form page with browser steps, as a user
// sets them up to sign in or search before the page is read: open the
// page, type into the field, click the button, then wait for what the
// click writes. The snapshot holds what the steps made the page say.
func TestBrowserSteps(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	r := redacting(t)
	b := startBrowsing(r, e, image, allowBoth(nil))
	b.f.put(r, "form.html", formPage)
	uuid := b.a.addWatch(siteURL("form.html"), map[string]any{
		"fetch_backend": "html_webdriver",
		"browser_steps": []map[string]string{
			{"operation": "Goto site", "selector": "", "optional_value": ""},
			{"operation": "Enter text in field", "selector": "#name", "optional_value": "divbast-steps"},
			{"operation": "Click element", "selector": "#go", "optional_value": ""},
			{"operation": "Wait for text", "selector": "", "optional_value": "Steps ran for"},
		},
	})
	w := b.a.checked(uuid)
	checks := harness.NewChecks(r)
	harness.Equal(checks, "the check works", "", failure(w.LastError))
	if w.HistoryN > 0 {
		text := b.a.latest(uuid)
		harness.Contains(r, "the snapshot holds what the steps made the page say", "Steps ran for divbast-steps", text)
		harness.Lacks(r, "the snapshot is of the page after the steps", "No steps yet", text)
	}
}
