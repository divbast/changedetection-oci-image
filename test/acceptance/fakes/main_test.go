// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"bytes"
	"crypto/x509"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
)

// request sends method target, with body of type kind, to h, and returns
// the answer.
func request(t *testing.T, h http.Handler, method, target, kind, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, target, strings.NewReader(body))
	if kind != "" {
		req.Header.Set("Content-Type", kind)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// TestSitePages: a page put writes is what the site answers, typed by its
// extension, and a later put replaces it whole; a name the site never
// had answers 404 with an "unanswered" line; and put refuses a name that
// is a path, or hidden, as its own temporary files are.
func TestSitePages(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	var logs bytes.Buffer
	site, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = site.Close() })
	h := siteHandler(site, log.New(&logs, "", 0))

	for _, version := range []string{"one", "two"} {
		if err = put(dir, "page.html", strings.NewReader("version "+version)); err != nil {
			t.Fatal(err)
		}
		rec := request(t, h, http.MethodGet, "/page.html", "", "")
		if rec.Code != http.StatusOK || rec.Body.String() != "version "+version {
			t.Errorf("GET /page.html after put %s answered %d %q", version, rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/html") {
			t.Errorf("GET /page.html is typed %q, want text/html", got)
		}
	}
	if err = put(dir, "doc.pdf", strings.NewReader("%PDF-1.4")); err != nil {
		t.Fatal(err)
	}
	if got := request(t, h, http.MethodGet, "/doc.pdf", "", "").Header().Get("Content-Type"); got != "application/pdf" {
		t.Errorf("GET /doc.pdf is typed %q, want application/pdf", got)
	}
	if rec := request(t, h, http.MethodGet, "/missing.html", "", ""); rec.Code != http.StatusNotFound {
		t.Errorf("GET /missing.html answered %d, want 404", rec.Code)
	}
	if !strings.Contains(logs.String(), `site unanswered "GET /missing.html"`) {
		t.Errorf("the fakes printed no unanswered line for /missing.html: %q", logs.String())
	}
	if !strings.Contains(logs.String(), `site "GET /page.html" 200`) {
		t.Errorf("the fakes printed no line for /page.html: %q", logs.String())
	}
	for _, name := range []string{"", "../escape.html", "sub/page.html", ".put-page.html"} {
		if err = put(dir, name, strings.NewReader("x")); err == nil {
			t.Errorf("put %q worked; want it refused", name)
		}
	}
}

// TestNotify: a JSON notification is printed on one line, whatever line
// breaks its message holds, and answered 200; a body that is not JSON is
// refused with 400 and printed as no notification.
func TestNotify(t *testing.T) {
	t.Parallel()
	site, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = site.Close() })
	var logs bytes.Buffer
	h := siteHandler(site, log.New(&logs, "", 0))

	rec := request(t, h, http.MethodPost, "/notify", "application/json", `{"title":"t","message":"a\nb","type":"info"}`)
	if rec.Code != http.StatusOK {
		t.Errorf("POST /notify answered %d, want 200", rec.Code)
	}
	if want := `notify {"message":"a\nb","title":"t","type":"info"}` + "\n"; !strings.HasPrefix(logs.String(), want) {
		t.Errorf("the fakes printed %q, want it to begin %q", logs.String(), want)
	}
	logs.Reset()
	if rec = request(t, h, http.MethodPost, "/notify", "application/json", "not json"); rec.Code != http.StatusBadRequest {
		t.Errorf("POST /notify with no JSON answered %d, want 400", rec.Code)
	}
	if strings.Contains(logs.String(), "notify {") {
		t.Errorf("the fakes printed a notification for a body that is not JSON: %q", logs.String())
	}
}

// TestVersionCheck: the version check is printed with the version and the
// watch count the app sent, quoted, and answered 200; any other request
// over HTTPS, as an example watch sends, answers 404 at once, printed
// under the name it asked for.
func TestVersionCheck(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	h := versionHandler(log.New(&logs, "", 0))

	form := url.Values{"version": {"0.70.4"}, "app_guid": {"g"}, "watch_count": {"2"}}.Encode()
	rec := request(t, h, http.MethodPost, "https://"+versionHost+"/check-ver.php", "application/x-www-form-urlencoded", form)
	if rec.Code != http.StatusOK {
		t.Errorf("POST /check-ver.php answered %d, want 200", rec.Code)
	}
	if want := `check-ver version="0.70.4" watch_count="2"`; !strings.Contains(logs.String(), want) {
		t.Errorf("the fakes printed %q, want a line %q", logs.String(), want)
	}
	if want := versionHost + ` "POST /check-ver.php" 200`; !strings.Contains(logs.String(), want) {
		t.Errorf("the fakes printed %q, want a line %q", logs.String(), want)
	}
	rec = request(t, h, http.MethodGet, "https://news.ycombinator.com/", "", "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("GET https://news.ycombinator.com/ answered %d, want 404", rec.Code)
	}
	if want := `news.ycombinator.com unanswered "GET /"`; !strings.Contains(logs.String(), want) {
		t.Errorf("the fakes printed %q, want a line %q", logs.String(), want)
	}
}

// TestCertificate: the certificate is for versionHost, and only it.
func TestCertificate(t *testing.T) {
	t.Parallel()
	cert, err := certificate()
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if err = leaf.VerifyHostname(versionHost); err != nil {
		t.Errorf("the certificate is not for %s: %v", versionHost, err)
	}
	if err = leaf.VerifyHostname("example.com"); err == nil {
		t.Error("the certificate is for example.com too")
	}
}

// TestProxy: the proxy answers a request for any address itself, with a
// page that names that address, escaped, and prints a line for it.
func TestProxy(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	h := proxyHandler(log.New(&logs, "", 0))
	rec := request(t, h, http.MethodGet, "http://site:8000/page<b>.html", "", "")
	if rec.Code != http.StatusOK {
		t.Errorf("GET through the proxy answered %d, want 200", rec.Code)
	}
	if want := "Answered by the fixture proxy for site:8000/page&lt;b&gt;.html"; !strings.Contains(rec.Body.String(), want) {
		t.Errorf("the proxy answered %q, want it to hold %q", rec.Body.String(), want)
	}
	if want := `proxy "GET site:8000/page<b>.html"`; !strings.Contains(logs.String(), want) {
		t.Errorf("the fakes printed %q, want a line %q", logs.String(), want)
	}
}

// writeProc writes a process's command line under root, as /proc has it.
func writeProc(t *testing.T, root, pid string, args ...string) {
	t.Helper()
	dir := root + "/" + pid
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"/cmdline", []byte(strings.Join(args, "\x00")+"\x00"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestLook: look finds an Xvfb, and of each browser's main process alone,
// not its helpers, whether it asks for no window.
func TestLook(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeProc(t, root, "1", "/usr/local/bin/divbast-chromium", "serve")
	writeProc(t, root, "7", "/usr/lib/chromium/chromium", "--type=renderer", "--headless")
	if s := look(root); s.xvfb || len(s.browsers) != 0 {
		t.Errorf("look saw %+v with no Xvfb and only a helper, want nothing", s)
	}
	writeProc(t, root, "8", "/usr/lib/chromium/chromium", "--headless=new", "--remote-debugging-pipe")
	if s := look(root); s.xvfb || !slices.Equal(s.browsers, []bool{true}) {
		t.Errorf("look saw %+v, want one headless browser and no Xvfb", s)
	}
	writeProc(t, root, "8", "/usr/lib/chromium/chromium", "--remote-debugging-pipe")
	writeProc(t, root, "9", "/usr/bin/Xvfb", ":99")
	if s := look(root); !s.xvfb || !slices.Equal(s.browsers, []bool{false}) {
		t.Errorf("look saw %+v, want an Xvfb and one browser with a window", s)
	}
	if err := os.WriteFile(root+"/self", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if s := look(root + "/missing"); s.xvfb || len(s.browsers) != 0 {
		t.Errorf("look in a folder that is not there saw %+v", s)
	}
}
