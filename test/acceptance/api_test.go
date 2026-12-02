// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/divbast/ci/harness"
)

// secret returns a new random secret, which r hides from then on.
func secret(r *redactor) string {
	r.Helper()
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		r.Fatal(err)
	}
	s := hex.EncodeToString(b)
	r.hide(s)
	return s
}

// form posts values to path in a as a browser posts a form, with the CSRF
// token of the form page csrfFrom, and returns the answer.
func (a *app) form(path, csrfFrom string, values url.Values) answer {
	a.r.Helper()
	if values == nil {
		values = url.Values{}
	}
	values.Set("csrf_token", a.csrf(csrfFrom))
	return a.do(http.MethodPost, path, http.Header{"Content-Type": {"application/x-www-form-urlencoded"}},
		[]byte(values.Encode()))
}

// hexKey is an API key as the app makes one: 16 random bytes in hex.
var hexKey = regexp.MustCompile(`^[0-9a-f]{32}$`)

// TestAPIKey asks the app's API for its system information: with no key,
// and with a wrong one, it refuses with 403, and with the key the app
// made at its first start it answers, with the image's version.
func TestAPIKey(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	r := redacting(t)
	a := startApp(r, e, image, started{})
	checks := harness.NewChecks(r)
	checks.True("the app made a key of 32 hex digits", hexKey.MatchString(a.key), "")

	const path = "/api/v1/systeminfo"
	got := a.do(http.MethodGet, path, http.Header{"Accept": {"application/json"}}, nil)
	harness.Equal(checks, "GET "+path+" with no key answers 403", http.StatusForbidden, got.Status)
	got = a.do(http.MethodGet, path, http.Header{"Accept": {"application/json"}, "X-Api-Key": {secret(r)}}, nil)
	harness.Equal(checks, "GET "+path+" with a wrong key answers 403", http.StatusForbidden, got.Status)

	var info struct {
		Version string `json:"version"`
	}
	a.api(http.MethodGet, path, nil, http.StatusOK, &info)
	harness.Equal(checks, "with the key, it answers with the image's version",
		containerfileArg(r, "CHANGEDETECTION_VERSION"), info.Version)
}

// rpc is one JSON-RPC answer from /mcp/v1.
type rpc struct {
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// mcp sends one JSON-RPC request, method with params, to the app's
// /mcp/v1 in a, with token as a bearer token when it is not empty, and
// returns the status and, for a 200, the answer.
func (a *app) mcp(token, method string, params any) (int, rpc) {
	a.r.Helper()
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if err != nil {
		a.r.Fatal(err)
	}
	h := http.Header{"Content-Type": {"application/json"}, "Accept": {"application/json, text/event-stream"}}
	if token != "" {
		h.Set("Authorization", "Bearer "+token)
	}
	got := a.do(http.MethodPost, "/mcp/v1", h, body)
	var ans rpc
	if got.Status == http.StatusOK {
		if err = json.Unmarshal(got.Body, &ans); err != nil {
			a.r.Fatalf("POST /mcp/v1 %s answered no JSON-RPC: %v: %s", method, err, harness.Clip(string(got.Body)))
		}
	}
	return got.Status, ans
}

// initialize is MCP's handshake, as an assistant opens it.
var initialize = map[string]any{
	"protocolVersion": "2025-03-26",
	"capabilities":    map[string]any{},
	"clientInfo":      map[string]any{"name": "divbast-acceptance", "version": "1"},
}

// TestMCPAuthenticated switches the app's MCP server on and makes it an
// access token, through its settings pages, as a user does: an MCP
// request with no token, or a wrong one, is refused with 401, and one
// with the token is answered, its handshake and its list of tools. Before
// the switch, /mcp/v1 answers 404.
func TestMCPAuthenticated(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	r := redacting(t)
	a := startApp(r, e, image, started{})
	checks := harness.NewChecks(r)

	status, _ := a.mcp("", "initialize", initialize)
	harness.Equal(checks, "before the switch, /mcp/v1 answers 404", http.StatusNotFound, status)

	const settings = "/settings/ai/mcp"
	got := a.form(settings, settings, url.Values{"enabled": {"y"}})
	harness.Equal(checks, "the switch is saved, and the page sends the browser back", http.StatusFound, got.Status)

	tokenForm := url.Values{
		"name": {"divbast acceptance"}, "perm_monitors": {"read"}, "perm_tags": {"read"},
		"perm_notifications": {"none"}, "perm_browser": {"none"}, "perm_system": {"read"},
	}
	got = a.do(http.MethodPost, settings+"/tokens", http.Header{
		"Content-Type": {"application/x-www-form-urlencoded"}, "X-CSRFToken": {a.csrf(settings)},
	}, []byte(tokenForm.Encode()))
	var made struct {
		Token string `json:"token"`
	}
	if got.Status != http.StatusOK || json.Unmarshal(got.Body, &made) != nil || made.Token == "" {
		r.Fatalf("POST %s/tokens answered %d with no token", settings, got.Status)
	}
	r.hide(made.Token)

	status, _ = a.mcp("", "initialize", initialize)
	harness.Equal(checks, "with no token, /mcp/v1 answers 401", http.StatusUnauthorized, status)
	status, _ = a.mcp("cdio_mcp_"+secret(r), "initialize", initialize)
	harness.Equal(checks, "with a wrong token, /mcp/v1 answers 401", http.StatusUnauthorized, status)

	status, ans := a.mcp(made.Token, "initialize", initialize)
	harness.Equal(checks, "with the token, the handshake answers 200", http.StatusOK, status)
	var hello struct {
		ProtocolVersion string `json:"protocolVersion"`
		ServerInfo      struct {
			Name string `json:"name"`
		} `json:"serverInfo"`
	}
	checks.True("the handshake names the protocol and the server",
		ans.Error == nil && json.Unmarshal(ans.Result, &hello) == nil && hello.ProtocolVersion != "" && hello.ServerInfo.Name != "",
		string(ans.Result))

	status, ans = a.mcp(made.Token, "tools/list", map[string]any{})
	harness.Equal(checks, "with the token, tools/list answers 200", http.StatusOK, status)
	var tools struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	var names []string
	if ans.Error == nil && json.Unmarshal(ans.Result, &tools) == nil {
		for _, tool := range tools.Tools {
			names = append(names, tool.Name)
		}
	}
	checks.True("it lists the tools that read watches", slices.ContainsFunc(names, func(n string) bool {
		return strings.Contains(n, "watch")
	}), strings.Join(names, ", "))
}
