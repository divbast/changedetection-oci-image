// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package probe is the image's health check: changedetection.io answers
// its login page, and listens on every address, so the container's port
// reaches it.
//
// The login page is rendered by the app's own views, with 200, whether or
// not a password is set, and needs no session. When the app serves HTTPS
// on its port, with a certificate of the user's own, the probe asks over
// HTTPS and checks no certificate: it asks only whether the app answers on
// loopback, where nothing else can answer for it. The probe follows no
// redirect, and reports one as the status it is: a check that followed
// it would pass on whatever answered there.
package probe

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"syscall"
	"time"
)

// loginPath is the app's login page.
const loginPath = "/login"

// readAtMost bounds how much of an answer is read, so that the
// connection closes cleanly: the login page is a few kilobytes.
const readAtMost = 1 << 20

// Options say where the app is, and how long it has to answer.
type Options struct {
	// Origin is the app's address from inside the container,
	// http://127.0.0.1:5000 by default, or https:// when it serves HTTPS.
	Origin string
	Within time.Duration
	// Port, when not 0, is the port the app must listen on on every
	// address, as the network namespace that Proc, /proc, describes.
	Port int
	Proc string
}

// Probe asks the app for GET /login, and returns 0 when it answers 200
// and, with o.Port set, listens on that port on every address, printing
// nothing. Otherwise it prints one "login: <reason>" or
// "listen: <reason>" line to stderr, which is the only record of why, and
// returns 1. A request refused because the app listens on another address
// alone, which LISTEN_HOST can make it do, is the listen line, which says
// what to change.
func Probe(ctx context.Context, o Options, stderr io.Writer) int {
	// A failed write to stderr leaves nowhere better to report it.
	if err := login(ctx, o); err != nil {
		if errors.Is(err, syscall.ECONNREFUSED) && o.Port != 0 {
			if lerr := listening(o.Proc, o.Port); errors.Is(lerr, errNotEveryAddress) {
				_, _ = fmt.Fprintln(stderr, "listen:", lerr)
				return 1
			}
		}
		_, _ = fmt.Fprintln(stderr, "login:", err)
		return 1
	}
	if o.Port == 0 {
		return 0
	}
	if err := listening(o.Proc, o.Port); err != nil {
		_, _ = fmt.Fprintln(stderr, "listen:", err)
		return 1
	}
	return 0
}

func login(ctx context.Context, o Options) error {
	u, err := url.Parse(o.Origin)
	if err != nil {
		return err
	}
	u.Path = loginPath
	ctx, cancel := context.WithTimeout(ctx, o.Within)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), http.NoBody)
	if err != nil {
		return err
	}
	resp, err := noRedirects.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }() // read-only, so nothing to lose
	if _, err := io.Copy(io.Discard, io.LimitReader(resp.Body, readAtMost)); err != nil {
		return fmt.Errorf("GET %s: reading the answer: %w", u.Path, err)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s answered %d, want 200", u.Path, resp.StatusCode)
	}
	return nil
}

// noRedirects reports a redirect as its status instead of following it,
// and over HTTPS takes whatever certificate the app has.
var noRedirects = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	Transport: &http.Transport{
		// The app's own certificate, which names no loopback address and
		// no CA here signed: the probe connects to 127.0.0.1 alone, inside
		// the container, and asks only whether the app answers there
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // G402: loopback health only, as the comment above says
	},
}
