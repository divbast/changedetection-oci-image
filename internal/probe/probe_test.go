// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package probe

import (
	"bytes"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// answer is a server that answers GET /login with status and a page, and
// 404 to every other path and method, so a probe that asks for the wrong
// one fails.
func answer(t *testing.T, status int) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/login" || r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		if status/100 == 3 {
			w.Header().Set("Location", "/")
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte("<!DOCTYPE html><title>Change Detection</title>"))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// TestHealthLogin200: health is changedetection.io's login page
// answering 200, which the app's own views render whether or not a
// password is set. It prints nothing then.
func TestHealthLogin200(t *testing.T) {
	t.Parallel()
	var stderr bytes.Buffer
	if code := Probe(t.Context(), Options{Origin: answer(t, http.StatusOK), Within: time.Second}, &stderr); code != 0 || stderr.Len() != 0 {
		t.Errorf("Probe() = %d, %q; want 0 and nothing", code, stderr.String())
	}
}

// TestHealthLoginHTTPS: when the app serves HTTPS on its port, with its
// own certificate, which no client here can check, health asks /login
// over HTTPS, without checking the certificate, and passes on 200; its
// failures are the same login: lines.
func TestHealthLoginHTTPS(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		status   int
		wantCode int
		want     string
	}{
		{http.StatusOK, 0, ""},
		{http.StatusFound, 1, "login: GET /login answered 302, want 200\n"},
	} {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/login" || r.Method != http.MethodGet {
				http.NotFound(w, r)
				return
			}
			w.WriteHeader(tt.status)
		}))
		t.Cleanup(srv.Close)
		var stderr bytes.Buffer
		if code := Probe(t.Context(), Options{Origin: srv.URL, Within: time.Second}, &stderr); code != tt.wantCode || stderr.String() != tt.want {
			t.Errorf("Probe() over HTTPS, %d = %d, %q; want %d, %q", tt.status, code, stderr.String(), tt.wantCode, tt.want)
		}
	}
	// Plain HTTP to an HTTPS port is one login: line
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0) // the plain request's TLS error, expected here
	srv.StartTLS()
	t.Cleanup(srv.Close)
	var stderr bytes.Buffer
	plain := "http://" + srv.Listener.Addr().String()
	if code := Probe(t.Context(), Options{Origin: plain, Within: time.Second}, &stderr); code != 1 || !strings.HasPrefix(stderr.String(), "login: GET /login answered 400") {
		t.Errorf("Probe() over HTTP to an HTTPS port = %d, %q; want 1 and a login: line", code, stderr.String())
	}
}

// TestHealthLines: anything but 200 from /login, a redirect included,
// which the probe never follows, and no answer at all, are each one
// "login:" line that says what came back, within the probe's time.
func TestHealthLines(t *testing.T) {
	t.Parallel()
	const within = 300 * time.Millisecond
	// A port nothing listens on
	closed := func() string {
		l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := l.Addr().String()
		_ = l.Close()
		return "http://" + addr
	}
	// A listener that accepts and never answers
	silent := func() string {
		l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = l.Close() })
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				t.Cleanup(func() { _ = c.Close() })
			}
		}()
		return "http://" + l.Addr().String()
	}
	for _, tt := range []struct {
		name, origin string
		want         string
	}{
		{"redirect", answer(t, http.StatusFound), "login: GET /login answered 302, want 200\n"},
		{"not-found", answer(t, http.StatusNotFound), "login: GET /login answered 404, want 200\n"},
		{"error", answer(t, http.StatusInternalServerError), "login: GET /login answered 500, want 200\n"},
		{"refused", closed(), "login: "},
		{"silent", silent(), "login: "},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var stderr bytes.Buffer
			at := time.Now()
			code := Probe(t.Context(), Options{Origin: tt.origin, Within: within}, &stderr)
			took := time.Since(at)
			if code != 1 || !strings.HasPrefix(stderr.String(), tt.want) {
				t.Errorf("Probe() = %d, %q; want 1, starting %q", code, stderr.String(), tt.want)
			}
			if n := strings.Count(stderr.String(), "\n"); n != 1 {
				t.Errorf("stderr = %q, %d lines; want one", stderr.String(), n)
			}
			if took > within+time.Second {
				t.Errorf("Probe() took %v, past its budget of %v", took, within)
			}
		})
	}
}
