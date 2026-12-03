// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// recorder is a run function that records what serve gave it, and
// returns code.
type recorder struct {
	argv, env []string
	calls     int
	code      int
}

func (r *recorder) run(_ context.Context, argv, env []string) (int, error) {
	r.calls++
	r.argv, r.env = argv, env
	return r.code, nil
}

// mounted is a mount table that has a mount at every folder.
func mounted(string) (bool, error) { return true, nil }

// skipRoot skips a test that needs a folder or file this user cannot
// write: root writes to them all.
func skipRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root writes to read-only files and folders")
	}
}

// withIPv6 and withoutIPv6 are a kernel's /proc/net/if_inet6, there or
// not: the file is there whenever the kernel has IPv6.
func withIPv6(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "if_inet6")
	if err := os.WriteFile(path, []byte("00000000000000000000000000000001 01 80 10 80       lo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func withoutIPv6(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "if_inet6")
}

// setupFor is a setup for a fresh, writable datastore, a kernel with IPv6,
// environ and r.
func setupFor(t *testing.T, environ []string, r *recorder) setup {
	t.Helper()
	return setup{dir: t.TempDir(), mounted: mounted, environ: environ, inet6: withIPv6(t), run: r.run}
}

// value is the value of the variable name in env, and whether it is set,
// once and only once.
func value(t *testing.T, env []string, name string) (string, bool) {
	t.Helper()
	var got []string
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, name+"="); ok {
			got = append(got, v)
		}
	}
	switch len(got) {
	case 0:
		return "", false
	case 1:
		return got[0], true
	}
	t.Fatalf("env sets %s %d times: %q", name, len(got), got)
	return "", false
}

// TestExtraPackagesRefused: EXTRA_PACKAGES, which upstream's image
// installs from PyPI at each start, stops serve before the app starts,
// with one line pointing to the README's recipe. Empty counts as not set,
// as upstream's entrypoint reads it.
func TestExtraPackagesRefused(t *testing.T) {
	t.Parallel()
	var r recorder
	var stderr bytes.Buffer
	code := serve(t.Context(), setupFor(t, []string{"EXTRA_PACKAGES=changedetection.io-osint-processor"}, &r), &stderr)
	const want = `divbast-changedetection: EXTRA_PACKAGES is not supported: build an image with your plugins as the README's "Plugins" section shows` + "\n"
	if code != 1 || r.calls != 0 || stderr.String() != want {
		t.Errorf("serve() = %d, %d starts, %q; want 1, none, %q", code, r.calls, stderr.String(), want)
	}
	stderr.Reset()
	if code := serve(t.Context(), setupFor(t, []string{"EXTRA_PACKAGES="}, &r), &stderr); code != 0 || r.calls != 1 {
		t.Errorf("serve() with EXTRA_PACKAGES empty = %d, %d starts, %q; want 0, one", code, r.calls, stderr.String())
	}
}

// refusal is serve's line for path, which this user is denied writing, in
// the datastore dir.
func refusal(path, dir string) string {
	what := "it"
	if path != dir {
		what = dir
	}
	return fmt.Sprintf("divbast-changedetection: changedetection.io cannot write %s: give %s, and everything in it, "+
		"to uid %d, the user the image runs changedetection.io as, for example with chown -R %d:%d on the host's directory: permission denied\n",
		path, what, os.Getuid(), os.Getuid(), os.Getgid())
}

// TestDatastoreReadOnly: a datastore the image's user cannot write stops
// serve before the app starts, with one line that says so and what to
// run; one on a read-only file system, as a read-only mount, or the
// image's own root with nothing mounted, says to mount it writable.
func TestDatastoreReadOnly(t *testing.T) {
	t.Parallel()
	skipRoot(t)
	var r recorder
	s := setupFor(t, nil, &r)
	if err := os.Chmod(s.dir, 0o500); err != nil { //nolint:gosec // G302: read-only on purpose
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(s.dir, 0o700) }) //nolint:gosec // G302: so t.TempDir can remove it
	var stderr bytes.Buffer
	if code, want := serve(t.Context(), s, &stderr), refusal(s.dir, s.dir); code != 1 || r.calls != 0 || stderr.String() != want {
		t.Errorf("serve() = %d, %d starts, %q; want 1, none, %q", code, r.calls, stderr.String(), want)
	}
	if names, _ := os.ReadDir(s.dir); len(names) != 0 {
		t.Errorf("serve left %v in the datastore", names)
	}

	erofs := &fs.PathError{Op: "open", Path: "/datastore/.divbast-write-check-1", Err: syscall.EROFS}
	const roDir = "changedetection.io cannot write /datastore: it is on a read-only file system: " +
		"mount a writable volume or folder there, not a read-only one: read-only file system"
	if got := cannotWrite("/datastore", "/datastore", erofs).Error(); got != roDir {
		t.Errorf("cannotWrite() of the datastore = %q, want %q", got, roDir)
	}
	const roFile = "changedetection.io cannot write /datastore/secret.txt: it is on a read-only file system: " +
		"mount it writable, not read-only: read-only file system"
	if got := cannotWrite("/datastore/secret.txt", "/datastore", erofs).Error(); got != roFile {
		t.Errorf("cannotWrite() of a file in it = %q, want %q", got, roFile)
	}
}

// upstreamDatastore lays dir out as upstream's image leaves /datastore:
// its settings, the older single file, its secret key, and a folder for
// each watch.
func upstreamDatastore(t *testing.T, dir string) {
	t.Helper()
	for _, d := range []string{"0b5e3e40-5e4c-4a3c-9a5e-3b1f5c2d0e11", "proxies"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{
		"changedetection.json", "url-watches.json", "secret.txt",
		"0b5e3e40-5e4c-4a3c-9a5e-3b1f5c2d0e11/watch.json",
	} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// TestDatastoreOwnedByOtherUID: a datastore carried over from upstream's
// image, where the app ran as root, and given to uid 65532 at its top
// alone, leaves files and folders in it the image's user cannot write:
// serve names the first, and gives the chown to run, before the app
// starts and writes anything.
func TestDatastoreOwnedByOtherUID(t *testing.T) {
	t.Parallel()
	skipRoot(t)
	for _, tt := range []struct {
		lock string
		mode fs.FileMode
	}{
		{"changedetection.json", 0o400},
		{"secret.txt", 0o444},
		// A watch's folder, which the app writes its history in
		{"0b5e3e40-5e4c-4a3c-9a5e-3b1f5c2d0e11", 0o500},
		// One it can write but not enter
		{"0b5e3e40-5e4c-4a3c-9a5e-3b1f5c2d0e11", 0o600},
	} {
		t.Run(fmt.Sprintf("%s-%#o", tt.lock, tt.mode), func(t *testing.T) {
			t.Parallel()
			var r recorder
			s := setupFor(t, nil, &r)
			upstreamDatastore(t, s.dir)
			path := filepath.Join(s.dir, tt.lock)
			if err := os.Chmod(path, tt.mode); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(path, 0o700) }) //nolint:gosec // G302: so t.TempDir can remove it
			var stderr bytes.Buffer
			if code, want := serve(t.Context(), s, &stderr), refusal(path, s.dir); code != 1 || r.calls != 0 || stderr.String() != want {
				t.Errorf("serve() = %d, %d starts, %q; want 1, none, %q", code, r.calls, stderr.String(), want)
			}
		})
	}

	// All of it the user's: the app starts
	var r recorder
	s := setupFor(t, nil, &r)
	upstreamDatastore(t, s.dir)
	var stderr bytes.Buffer
	if code := serve(t.Context(), s, &stderr); code != 0 || r.calls != 1 {
		t.Errorf("serve() of a datastore all the user's = %d, %d starts, %q; want 0, one", code, r.calls, stderr.String())
	}
}

// TestDatastoreThereAndMounted: with no datastore, or nothing mounted at
// it, serve says to mount a volume or a folder there, and starts nothing;
// with a mount table it cannot read, it goes on to its other checks.
func TestDatastoreThereAndMounted(t *testing.T) {
	t.Parallel()
	var r recorder
	s := setupFor(t, nil, &r)
	s.dir = filepath.Join(s.dir, "datastore")
	var stderr bytes.Buffer
	want := "divbast-changedetection: " + s.dir + " does not exist. changedetection.io keeps its watches and settings there, so mount a volume or a folder at " + s.dir + "\n"
	if code := serve(t.Context(), s, &stderr); code != 1 || r.calls != 0 || stderr.String() != want {
		t.Errorf("serve() with no datastore = %d, %d starts, %q; want 1, none, %q", code, r.calls, stderr.String(), want)
	}

	s = setupFor(t, nil, &r)
	s.mounted = func(string) (bool, error) { return false, nil }
	stderr.Reset()
	want = "divbast-changedetection: nothing is mounted at " + s.dir + ". changedetection.io keeps its watches and settings there, so mount a volume or a folder at " + s.dir + "\n"
	if code := serve(t.Context(), s, &stderr); code != 1 || r.calls != 0 || stderr.String() != want {
		t.Errorf("serve() with nothing mounted = %d, %d starts, %q; want 1, none, %q", code, r.calls, stderr.String(), want)
	}

	s.mounted = func(string) (bool, error) { return false, fs.ErrNotExist }
	stderr.Reset()
	if code := serve(t.Context(), s, &stderr); code != 0 || r.calls != 1 {
		t.Errorf("serve() with no mount table = %d, %d starts, %q; want 0, one", code, r.calls, stderr.String())
	}
}

// TestListenHostDefault: with LISTEN_HOST unset, or empty, the app
// listens on ::, every address, IPv4 too, where the kernel has IPv6, and
// on 0.0.0.0 where it has none, as the kernel's /proc/net/if_inet6 being
// there or not says.
func TestListenHostDefault(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name    string
		inet6   func(*testing.T) string
		environ []string
		want    string
	}{
		{"ipv6", withIPv6, nil, "::"},
		{"no-ipv6", withoutIPv6, nil, "0.0.0.0"},
		{"ipv6-empty", withIPv6, []string{"LISTEN_HOST="}, "::"},
		{"no-ipv6-empty", withoutIPv6, []string{"LISTEN_HOST="}, "0.0.0.0"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var r recorder
			s := setupFor(t, tt.environ, &r)
			s.inet6 = tt.inet6(t)
			var stderr bytes.Buffer
			if code := serve(t.Context(), s, &stderr); code != 0 || r.calls != 1 {
				t.Fatalf("serve() = %d, %d starts, %q; want 0, one", code, r.calls, stderr.String())
			}
			if got, ok := value(t, r.env, "LISTEN_HOST"); !ok || got != tt.want {
				t.Errorf("LISTEN_HOST = %q (set: %t), want %q", got, ok, tt.want)
			}
		})
	}
}

// TestListenHostUserWins: a LISTEN_HOST the user sets reaches the app as
// it is, on either kernel.
func TestListenHostUserWins(t *testing.T) {
	t.Parallel()
	for _, inet6 := range []func(*testing.T) string{withIPv6, withoutIPv6} {
		var r recorder
		s := setupFor(t, []string{"LISTEN_HOST=127.0.0.1"}, &r)
		s.inet6 = inet6(t)
		var stderr bytes.Buffer
		if code := serve(t.Context(), s, &stderr); code != 0 || r.calls != 1 {
			t.Fatalf("serve() = %d, %d starts, %q; want 0, one", code, r.calls, stderr.String())
		}
		if got, _ := value(t, r.env, "LISTEN_HOST"); got != "127.0.0.1" {
			t.Errorf("LISTEN_HOST = %q, want the user's 127.0.0.1", got)
		}
	}
}

// TestArgv: serve runs the app as upstream's image does, on the venv's
// Python, with the datastore, never through a shell; it passes the rest
// of its environment on as it is, PORT included, and passes on the code
// the app ends with.
func TestArgv(t *testing.T) {
	t.Parallel()
	r := recorder{code: 3}
	environ := []string{"HOME=/", "PORT=5055", "TZ=Europe/Berlin", "LOGGER_LEVEL=INFO", "LISTEN_HOST=::"}
	s := setupFor(t, environ, &r)
	var stderr bytes.Buffer
	code := serve(t.Context(), s, &stderr)
	if code != 3 {
		t.Errorf("serve() = %d, want the app's 3", code)
	}
	if want := []string{"/app/venv/bin/python", "/app/changedetection.py", "-d", s.dir}; !slices.Equal(r.argv, want) {
		t.Errorf("argv = %q, want %q", r.argv, want)
	}
	if !slices.Equal(r.env, environ) {
		t.Errorf("env = %q, want %q", r.env, environ)
	}
}

// TestHealthPort: health asks the port PORT names, 5000 when it is unset
// or empty, and says so in one line when PORT is not a port.
func TestHealthPort(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		port string
		want int
	}{{"", 5000}, {"5055", 5055}, {"65535", 65535}} {
		got, err := appPort(func(string) string { return tt.port })
		if err != nil || got != tt.want {
			t.Errorf("appPort(%q) = %d, %v; want %d", tt.port, got, err, tt.want)
		}
	}
	for _, port := range []string{"0", "65536", "-1", "5000x", " 5000"} {
		var stderr bytes.Buffer
		code := health(t.Context(), func(string) string { return port }, t.TempDir(), &stderr)
		want := fmt.Sprintf("port: PORT is %q; it must be a whole number from 1 to 65535\n", port)
		if code != 1 || stderr.String() != want {
			t.Errorf("health() with PORT=%q = %d, %q; want 1, %q", port, code, stderr.String(), want)
		}
	}
}

// TestHealthScheme: health asks over HTTPS when SSL_CERT_FILE and
// SSL_PRIVKEY_FILE are both set, as the app then serves HTTPS on its
// port, and over plain HTTP otherwise.
func TestHealthScheme(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		env  map[string]string
		port int
		want string
	}{
		{nil, 5000, "http://127.0.0.1:5000"},
		{map[string]string{"SSL_CERT_FILE": "/c.pem", "SSL_PRIVKEY_FILE": "/k.pem"}, 5000, "https://127.0.0.1:5000"},
		{map[string]string{"SSL_CERT_FILE": "/c.pem", "SSL_PRIVKEY_FILE": "/k.pem"}, 5443, "https://127.0.0.1:5443"},
		{map[string]string{"SSL_CERT_FILE": "/c.pem"}, 5000, "http://127.0.0.1:5000"},
		{map[string]string{"SSL_PRIVKEY_FILE": "/k.pem"}, 5000, "http://127.0.0.1:5000"},
		{map[string]string{"SSL_CERT_FILE": "", "SSL_PRIVKEY_FILE": "/k.pem"}, 5000, "http://127.0.0.1:5000"},
	} {
		if got := healthOrigin(func(k string) string { return tt.env[k] }, tt.port); got != tt.want {
			t.Errorf("healthOrigin(%v, %d) = %q, want %q", tt.env, tt.port, got, tt.want)
		}
	}
}

// TestPortRefused: a PORT that is not a port stops serve first of all,
// before any other check, with one line; empty means unset, which the
// app takes as 5000.
func TestPortRefused(t *testing.T) {
	t.Parallel()
	for _, port := range []string{"0", "65536", "-1", "5000x", " 5000", "http"} {
		var r recorder
		var stderr bytes.Buffer
		s := setupFor(t, []string{"PORT=" + port, "EXTRA_PACKAGES=x"}, &r)
		s.dir = filepath.Join(s.dir, "missing")
		want := fmt.Sprintf("divbast-changedetection: PORT is %q; it must be a whole number from 1 to 65535\n", port)
		if code := serve(t.Context(), s, &stderr); code != 1 || r.calls != 0 || stderr.String() != want {
			t.Errorf("serve() with PORT=%q = %d, %d starts, %q; want 1, none, %q", port, code, r.calls, stderr.String(), want)
		}
	}
	var r recorder
	var stderr bytes.Buffer
	if code := serve(t.Context(), setupFor(t, []string{"PORT="}, &r), &stderr); code != 0 || r.calls != 1 {
		t.Errorf("serve() with PORT empty = %d, %d starts, %q; want 0, one", code, r.calls, stderr.String())
	}
}

// TestDatastoreOtherErrors: the chown hint is for a refusal of permission
// alone. A full disk, a quota or an I/O error is not the owner's to fix,
// so the line names the path and the reason, and nothing more.
func TestDatastoreOtherErrors(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		path string
		err  error
		want string
	}{
		{
			"/datastore", &fs.PathError{Op: "open", Path: "/datastore/.divbast-write-check-1", Err: syscall.ENOSPC},
			"changedetection.io cannot write /datastore: no space left on device",
		},
		{"/datastore", syscall.EDQUOT, "changedetection.io cannot write /datastore: " + syscall.EDQUOT.Error()},
		{"/datastore/secret.txt", syscall.EIO, "changedetection.io cannot write /datastore/secret.txt: input/output error"},
	} {
		if got := cannotWrite(tt.path, "/datastore", tt.err).Error(); got != tt.want {
			t.Errorf("cannotWrite(%s, %v) = %q, want %q", tt.path, tt.err, got, tt.want)
		}
	}
	for _, err := range []error{syscall.EACCES, syscall.EPERM} {
		if got := cannotWrite("/datastore", "/datastore", err).Error(); !strings.Contains(got, "chown -R") {
			t.Errorf("cannotWrite(%v) = %q, want the chown hint", err, got)
		}
	}
}
