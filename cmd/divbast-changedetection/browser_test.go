// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"bytes"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// token is a token of the 32 characters the Chromium image asks for at
// least. Every test checks no line serve writes holds it, or any part of
// it.
const token = "s3cretTOKENs3cretTOKENs3cretTOKEN"

// noBrowser is serve's line when no browser is set up.
const noBrowser = "divbast-changedetection: no browser is set up, so pages are fetched without one. " +
	"To use one, run the ghcr.io/divbast/chromium image and set CHROMIUM_TOKEN_FILE or CHROMIUM_TOKEN to its token, " +
	"and CHROMIUM_HOST to its name if that is not chromium\n"

// tokenFile writes content to a file of t's own, and returns its path.
func tokenFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestBrowserAddress: from the token, in CHROMIUM_TOKEN or the file
// CHROMIUM_TOKEN_FILE names, and CHROMIUM_HOST and CHROMIUM_PORT, which
// default to chromium and 3000, serve gives the app PLAYWRIGHT_DRIVER_URL,
// the Chromium image's address with the token in its query, and says
// nothing.
func TestBrowserAddress(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name    string
		environ []string
		want    string
	}{
		{"variable", []string{"CHROMIUM_TOKEN=" + token}, "ws://chromium:3000/?token=" + token},
		{"file", []string{"CHROMIUM_TOKEN_FILE=" + tokenFile(t, token)}, "ws://chromium:3000/?token=" + token},
		{"file-newline", []string{"CHROMIUM_TOKEN_FILE=" + tokenFile(t, token+"\n")}, "ws://chromium:3000/?token=" + token},
		{"host-and-port", []string{"CHROMIUM_TOKEN=" + token, "CHROMIUM_HOST=browser.internal", "CHROMIUM_PORT=3333"}, "ws://browser.internal:3333/?token=" + token},
		{"ipv4", []string{"CHROMIUM_TOKEN=" + token, "CHROMIUM_HOST=10.0.0.7"}, "ws://10.0.0.7:3000/?token=" + token},
		{"ipv6", []string{"CHROMIUM_TOKEN=" + token, "CHROMIUM_HOST=fd00::7"}, "ws://[fd00::7]:3000/?token=" + token},
		{"ipv6-bracketed", []string{"CHROMIUM_TOKEN=" + token, "CHROMIUM_HOST=[fd00::7]"}, "ws://[fd00::7]:3000/?token=" + token},
		{"empty-means-default", []string{"CHROMIUM_TOKEN=" + token, "CHROMIUM_HOST=", "CHROMIUM_PORT=", "PLAYWRIGHT_DRIVER_URL="}, "ws://chromium:3000/?token=" + token},
		// A token's characters that a query gives a meaning to reach the
		// Chromium image as they are
		{"token-escaped", []string{"CHROMIUM_TOKEN=" + token + "+&=#%"}, "ws://chromium:3000/?token=" + url.QueryEscape(token+"+&=#%")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var r recorder
			var stderr bytes.Buffer
			if code := serve(t.Context(), setupFor(t, tt.environ, &r), &stderr); code != 0 || r.calls != 1 || stderr.Len() != 0 {
				t.Fatalf("serve() = %d, %d starts, %q; want 0, one, nothing", code, r.calls, stderr.String())
			}
			got, ok := value(t, r.env, "PLAYWRIGHT_DRIVER_URL")
			if !ok || got != tt.want {
				t.Errorf("PLAYWRIGHT_DRIVER_URL = %q (set: %t), want %q", got, ok, tt.want)
			}
		})
	}

	// What the Chromium image reads back from the query is the token
	u, err := url.Parse("ws://chromium:3000/?token=" + url.QueryEscape(token+"+&=#%"))
	if err != nil || u.Query().Get("token") != token+"+&=#%" {
		t.Errorf("the token read back = %q, %v", u.Query().Get("token"), err)
	}
}

// TestBrowserUserURLWins: a PLAYWRIGHT_DRIVER_URL the user sets reaches
// the app as it is, and the token, host and port are not read at all,
// so that nothing wrong in them stops serve.
func TestBrowserUserURLWins(t *testing.T) {
	t.Parallel()
	const own = "ws://sockpuppetbrowser:3000/?stealth=1"
	environ := []string{
		"PLAYWRIGHT_DRIVER_URL=" + own,
		"CHROMIUM_TOKEN=short", "CHROMIUM_TOKEN_FILE=/nowhere", "CHROMIUM_HOST=a/b", "CHROMIUM_PORT=0",
	}
	var r recorder
	var stderr bytes.Buffer
	if code := serve(t.Context(), setupFor(t, environ, &r), &stderr); code != 0 || r.calls != 1 || stderr.Len() != 0 {
		t.Fatalf("serve() = %d, %d starts, %q; want 0, one, nothing", code, r.calls, stderr.String())
	}
	if got, _ := value(t, r.env, "PLAYWRIGHT_DRIVER_URL"); got != own {
		t.Errorf("PLAYWRIGHT_DRIVER_URL = %q, want the user's %q", got, own)
	}
}

// TestBrowserNone: with no token and no PLAYWRIGHT_DRIVER_URL, serve
// runs the app with no browser, and says so in one line that says how to
// add one; CHROMIUM_HOST and CHROMIUM_PORT alone are not read.
func TestBrowserNone(t *testing.T) {
	t.Parallel()
	for _, environ := range [][]string{
		nil,
		{"CHROMIUM_TOKEN=", "CHROMIUM_TOKEN_FILE=", "PLAYWRIGHT_DRIVER_URL="},
		{"CHROMIUM_HOST=a/b", "CHROMIUM_PORT=0"},
	} {
		var r recorder
		var stderr bytes.Buffer
		if code := serve(t.Context(), setupFor(t, environ, &r), &stderr); code != 0 || r.calls != 1 || stderr.String() != noBrowser {
			t.Errorf("serve(%q) = %d, %d starts, %q; want 0, one, %q", environ, code, r.calls, stderr.String(), noBrowser)
		}
		// An empty one the user set passes on as it is, which the app
		// reads as unset
		if got, _ := value(t, r.env, "PLAYWRIGHT_DRIVER_URL"); got != "" {
			t.Errorf("serve(%q) set PLAYWRIGHT_DRIVER_URL = %q, want it unset or empty", environ, got)
		}
	}
}

// TestBrowserWebDriver: with WEBDRIVER_URL set and no token, the app has
// a browser of another kind, so serve says nothing of a browser, and sets
// no PLAYWRIGHT_DRIVER_URL; with a token as well, the token wins.
func TestBrowserWebDriver(t *testing.T) {
	t.Parallel()
	var r recorder
	var stderr bytes.Buffer
	environ := []string{"WEBDRIVER_URL=http://selenium:4444/wd/hub"}
	if code := serve(t.Context(), setupFor(t, environ, &r), &stderr); code != 0 || r.calls != 1 || stderr.Len() != 0 {
		t.Errorf("serve() = %d, %d starts, %q; want 0, one, nothing", code, r.calls, stderr.String())
	}
	if got, ok := value(t, r.env, "PLAYWRIGHT_DRIVER_URL"); ok {
		t.Errorf("PLAYWRIGHT_DRIVER_URL = %q, want it unset", got)
	}
	// With a token too, the token wins, as upstream's fetchers read
	// PLAYWRIGHT_DRIVER_URL before WEBDRIVER_URL: the app gets the
	// Chromium image's address, and serve says nothing
	stderr.Reset()
	r = recorder{}
	environ = []string{"WEBDRIVER_URL=http://selenium:4444/wd/hub", "CHROMIUM_TOKEN_FILE=" + tokenFile(t, token)}
	if code := serve(t.Context(), setupFor(t, environ, &r), &stderr); code != 0 || r.calls != 1 || stderr.Len() != 0 {
		t.Errorf("serve() with a token and WEBDRIVER_URL = %d, %d starts, %q; want 0, one, nothing", code, r.calls, stderr.String())
	}
	if got, _ := value(t, r.env, "PLAYWRIGHT_DRIVER_URL"); got != "ws://chromium:3000/?token="+token {
		t.Errorf("PLAYWRIGHT_DRIVER_URL with a token and WEBDRIVER_URL = %q, want the Chromium image's address", got)
	}
	// An empty one is no browser
	stderr.Reset()
	if code := serve(t.Context(), setupFor(t, []string{"WEBDRIVER_URL="}, &r), &stderr); code != 0 || stderr.String() != noBrowser {
		t.Errorf("serve() with WEBDRIVER_URL empty = %d, %q; want 0, %q", code, stderr.String(), noBrowser)
	}
}

// TestBrowserRefused: a token, host or port that is wrong stops serve
// before the app starts, with one line that names the variable and never
// the token. The token's rules are the Chromium image's own.
func TestBrowserRefused(t *testing.T) {
	t.Parallel()
	unreadable := tokenFile(t, token)
	if err := os.Chmod(unreadable, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(unreadable, 0o600) })
	missing := filepath.Join(t.TempDir(), "missing")
	for _, tt := range []struct {
		name    string
		environ []string
		want    string
		asRoot  bool // the case holds for root too
	}{
		{
			"both",
			[]string{"CHROMIUM_TOKEN=" + token, "CHROMIUM_TOKEN_FILE=" + tokenFile(t, token)},
			"divbast-changedetection: both CHROMIUM_TOKEN and CHROMIUM_TOKEN_FILE are set: set only one of them\n", true,
		},
		{
			"short",
			[]string{"CHROMIUM_TOKEN=" + token[:31]},
			"divbast-changedetection: CHROMIUM_TOKEN: the token must have at least 32 characters\n", true,
		},
		{
			"short-file",
			[]string{"CHROMIUM_TOKEN_FILE=" + tokenFile(t, token[:31]+"\n")},
			"divbast-changedetection: CHROMIUM_TOKEN_FILE: the token must have at least 32 characters\n", true,
		},
		{
			"carriage-return",
			[]string{"CHROMIUM_TOKEN_FILE=" + tokenFile(t, token+"\r")},
			"divbast-changedetection: CHROMIUM_TOKEN_FILE: the secret holds a carriage return (\\r): only the one \\n or \\r\\n that may end the file is taken off, and no secret may hold one\n", true,
		},
		{
			"byte-order-mark",
			[]string{"CHROMIUM_TOKEN_FILE=" + tokenFile(t, "\uFEFF"+token)},
			"divbast-changedetection: CHROMIUM_TOKEN_FILE: the secret starts with a byte-order mark (U+FEFF), which some editors write at the start of a file: save the secret without it\n", true,
		},
		{
			"missing-file",
			[]string{"CHROMIUM_TOKEN_FILE=" + missing},
			"divbast-changedetection: CHROMIUM_TOKEN_FILE names a file that cannot be read: open " + missing + ": no such file or directory\n", true,
		},
		{
			"unreadable-file",
			[]string{"CHROMIUM_TOKEN_FILE=" + unreadable},
			"divbast-changedetection: CHROMIUM_TOKEN_FILE names a file that cannot be read: open " + unreadable + ": permission denied\n", false,
		},
		{
			"host-slash",
			[]string{"CHROMIUM_TOKEN=" + token, "CHROMIUM_HOST=chromium/x"},
			`divbast-changedetection: CHROMIUM_HOST is "chromium/x", which is not a host name or an IP address: set it to the name or address of the Chromium container` + "\n", true,
		},
		{
			"host-at",
			[]string{"CHROMIUM_TOKEN=" + token, "CHROMIUM_HOST=user@chromium"},
			`divbast-changedetection: CHROMIUM_HOST is "user@chromium", which is not a host name or an IP address: set it to the name or address of the Chromium container` + "\n", true,
		},
		{
			"host-query",
			[]string{"CHROMIUM_TOKEN=" + token, "CHROMIUM_HOST=chromium?x"},
			`divbast-changedetection: CHROMIUM_HOST is "chromium?x", which is not a host name or an IP address: set it to the name or address of the Chromium container` + "\n", true,
		},
		{
			"host-fragment",
			[]string{"CHROMIUM_TOKEN=" + token, "CHROMIUM_HOST=chromium#x"},
			`divbast-changedetection: CHROMIUM_HOST is "chromium#x", which is not a host name or an IP address: set it to the name or address of the Chromium container` + "\n", true,
		},
		{
			"host-space",
			[]string{"CHROMIUM_TOKEN=" + token, "CHROMIUM_HOST=chro mium"},
			`divbast-changedetection: CHROMIUM_HOST is "chro mium", which is not a host name or an IP address: set it to the name or address of the Chromium container` + "\n", true,
		},
		{
			"host-with-port",
			[]string{"CHROMIUM_TOKEN=" + token, "CHROMIUM_HOST=chromium:3000"},
			`divbast-changedetection: CHROMIUM_HOST is "chromium:3000", which is not a host name or an IP address: set it to the name or address of the Chromium container` + "\n", true,
		},
		{
			"host-zone",
			[]string{"CHROMIUM_TOKEN=" + token, "CHROMIUM_HOST=fe80::1%eth0"},
			`divbast-changedetection: CHROMIUM_HOST is "fe80::1%eth0", which is not a host name or an IP address: set it to the name or address of the Chromium container` + "\n", true,
		},
		{
			"port-zero",
			[]string{"CHROMIUM_TOKEN=" + token, "CHROMIUM_PORT=0"},
			`divbast-changedetection: CHROMIUM_PORT is "0"; it must be a whole number from 1 to 65535` + "\n", true,
		},
		{
			"port-high",
			[]string{"CHROMIUM_TOKEN=" + token, "CHROMIUM_PORT=65536"},
			`divbast-changedetection: CHROMIUM_PORT is "65536"; it must be a whole number from 1 to 65535` + "\n", true,
		},
		{
			"port-word",
			[]string{"CHROMIUM_TOKEN=" + token, "CHROMIUM_PORT=http"},
			`divbast-changedetection: CHROMIUM_PORT is "http"; it must be a whole number from 1 to 65535` + "\n", true,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if !tt.asRoot {
				skipRoot(t)
			}
			var r recorder
			var stderr bytes.Buffer
			code := serve(t.Context(), setupFor(t, tt.environ, &r), &stderr)
			if code != 1 || r.calls != 0 || !strings.HasPrefix(stderr.String(), tt.want) || strings.Count(stderr.String(), "\n") != 1 {
				t.Errorf("serve() = %d, %d starts, %q; want 1, none, one line starting %q", code, r.calls, stderr.String(), tt.want)
			}
			if strings.Contains(stderr.String(), token[:16]) || strings.Contains(stderr.String(), token[16:]) {
				t.Errorf("serve() wrote the token: %q", stderr.String())
			}
		})
	}
}
