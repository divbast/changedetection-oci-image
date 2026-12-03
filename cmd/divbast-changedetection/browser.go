// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/divbast/changedetection-oci-image/internal/secret"
)

const (
	// tokenVar holds the Chromium image's token, or with _FILE after it,
	// names the file that does.
	tokenVar = "CHROMIUM_TOKEN"
	// minTokenLength is the fewest characters the Chromium image takes in
	// a token.
	minTokenLength = 32
	// defaultHost and defaultPort are the Chromium image's name and port
	// in the README's compose file.
	defaultHost        = "chromium"
	defaultBrowserPort = "3000"
)

// browserURL returns the PLAYWRIGHT_DRIVER_URL the app is given, from the
// Chromium image's token, in CHROMIUM_TOKEN or the file
// CHROMIUM_TOKEN_FILE names, and CHROMIUM_HOST and CHROMIUM_PORT, which
// default to chromium and 3000:
//
//	ws://<host>:<port>/?token=<token>
//
// own is true when the user set PLAYWRIGHT_DRIVER_URL, which wins: then
// none of the others is read. With neither a token nor that, it returns
// "", for no browser. It refuses a token the Chromium image would refuse,
// by that image's own rules, a host that would not make a whole URL, and
// a port outside 1 to 65535. Its errors name the variable, and never the
// token.
func browserURL(env func(string) string) (driver string, own bool, err error) {
	if env("PLAYWRIGHT_DRIVER_URL") != "" {
		return "", true, nil
	}
	if env(tokenVar) == "" && env(tokenVar+"_FILE") == "" {
		return "", false, nil
	}
	token, err := readToken(env)
	if err != nil {
		return "", false, err
	}
	host, err := browserHost(env("CHROMIUM_HOST"))
	if err != nil {
		return "", false, err
	}
	port := env("CHROMIUM_PORT")
	if port == "" {
		port = defaultBrowserPort
	}
	if n, perr := strconv.Atoi(port); perr != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port {
		return "", false, fmt.Errorf("CHROMIUM_PORT is %q; it must be a whole number from 1 to 65535", port)
	}
	u := url.URL{Scheme: "ws", Host: net.JoinHostPort(host, port), Path: "/", RawQuery: "token=" + url.QueryEscape(token)}
	return u.String(), false, nil
}

// readToken reads the token as the Chromium image does: its settings'
// loadToken, word for word.
func readToken(env func(string) string) (string, error) {
	token, err := secret.Read(env, tokenVar)
	if err != nil {
		return "", err
	}
	variable := tokenVar
	if env(variable) == "" {
		variable += "_FILE"
	}
	if err := secret.CheckHidden(variable, token); err != nil {
		return "", err
	}
	if utf8.RuneCountInString(token) < minTokenLength {
		return "", fmt.Errorf("%s: the token must have at least %d characters", variable, minTokenLength)
	}
	return token, nil
}

// errHost is the reason a CHROMIUM_HOST is refused.
var errHost = errors.New("set it to the name or address of the Chromium container")

// browserHost is CHROMIUM_HOST, or chromium when it is empty, unbracketed:
// a name, an IPv4 address, or an IPv6 address, bracketed or not, with no
// zone. Anything else, such as a name with a port, a path, a query, a
// fragment, user information or a space, is refused, since it would not
// make the URL the app is given whole.
func browserHost(v string) (string, error) {
	if v == "" {
		return defaultHost, nil
	}
	refuse := fmt.Errorf("CHROMIUM_HOST is %q, which is not a host name or an IP address: %w", v, errHost)
	host := v
	if inner, ok := strings.CutPrefix(v, "["); ok {
		if host, ok = strings.CutSuffix(inner, "]"); !ok {
			return "", refuse
		}
	}
	if strings.ContainsAny(host, "/?#@[]%\\") || strings.ContainsFunc(host, unicode.IsSpace) || strings.ContainsFunc(host, unicode.IsControl) {
		return "", refuse
	}
	if strings.Contains(host, ":") {
		if a, err := netip.ParseAddr(host); err != nil || !a.Is6() || a.Zone() != "" {
			return "", refuse
		}
	} else if host != v {
		return "", refuse // brackets around a name or an IPv4 address
	}
	return host, nil
}
