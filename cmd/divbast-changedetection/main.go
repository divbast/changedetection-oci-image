// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Command divbast-changedetection is the image's PID 1, which runs
// changedetection.io on the image's Python, and its health check and
// version.
//
// Usage:
//
//	divbast-changedetection serve    run changedetection.io, and stop it when told
//	divbast-changedetection health   check changedetection.io answers, on every address
//	divbast-changedetection version  print the version
//
// serve refuses a PORT that is not a port, then EXTRA_PACKAGES, which
// upstream's image installs from PyPI
// at each start, and points to the README's plugin recipe; reads the
// Chromium image's address, as browserURL says; checks /datastore is
// there, that a volume or folder is mounted at it, as the kernel's mount
// table says, and that it can write it and everything directly in it; and
// runs changedetection.io unchanged:
//
//	/app/venv/bin/python /app/changedetection.py -d /datastore
//
// with its environment, plus LISTEN_HOST=:: when LISTEN_HOST is unset or
// empty (0.0.0.0 when the kernel has no IPv6), and PLAYWRIGHT_DRIVER_URL
// from the Chromium image's address. With no browser of either kind set
// up, it says so in one line. PORT passes on as it is: the app listens
// on 5000 when it is unset. A SIGTERM or SIGINT it gets becomes one
// SIGTERM to the app; a stop the app ends on, by the signal or with 0,
// exits 0, as does one that comes before the app starts, or after it
// ends. Otherwise serve exits with the app's code.
//
// health prints nothing when the app answers GET /login with 200 on the
// port PORT names, 5000 when it is unset, over HTTPS when SSL_CERT_FILE
// and SSL_PRIVKEY_FILE are both set, and listens on it on every
// address, and one "login: <reason>", "listen: <reason>" or
// "port: <reason>" line when it does not.
//
// Exit codes:
//
//	0    healthy, the version printed, or a stop serve was sent
//	1    a setting is refused, /datastore cannot be used, the app could
//	     not be started, or health did not hold
//	2    the command line is wrong
//	137  the app did not stop within the bound, and was killed
//	*    any other: the code the app exited with on its own
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/divbast/changedetection-oci-image/internal/probe"
	"github.com/divbast/changedetection-oci-image/internal/supervise"
)

// version is set at build time, with -ldflags "-X main.version=…": the
// changedetection.io version the image is built from.
var version = "dev"

const (
	// datastore is where changedetection.io keeps all its state.
	datastore = "/datastore"
	// ifInet6 lists the kernel's IPv6 addresses. It is there whenever the
	// kernel has IPv6, and not when it was started without.
	ifInet6 = "/proc/net/if_inet6"
	// defaultPort is the port the app listens on when PORT is unset.
	defaultPort = 5000
	// extraPackages is refused, as the README's "Plugins" section says.
	extraPackages = "EXTRA_PACKAGES"
	// within bounds health's one exchange, inside the HEALTHCHECK's timeout.
	within = 5 * time.Second
)

// python and script are changedetection.io as upstream's image runs it,
// on the venv's Python: never through a shell.
const (
	python = "/app/venv/bin/python"
	script = "/app/changedetection.py"
)

// writeCheck names the file serve creates and removes in /datastore, to
// learn whether the app can write there. CreateTemp puts a random part
// where the * is, and creates the file only if no file has that name, so
// a check file another user left behind can never make a writable
// /datastore look unwritable.
const writeCheck = ".divbast-write-check-*"

// The modes access(2) checks, as Linux and macOS number them.
const (
	mayWrite = 0o2
	mayEnter = 0o1
)

func main() {
	if len(os.Args) != 2 {
		usage()
	}
	switch os.Args[1] {
	case "serve":
		s, ctx := catchStops()
		os.Exit(s.exit(serve(ctx, setup{
			dir: datastore, mounted: mountedHere, environ: os.Environ(), inet6: ifInet6, run: s.running(supervise.Run),
		}, os.Stderr)))
	case "health":
		os.Exit(health(context.Background(), os.Getenv, "/proc", os.Stderr))
	case "version":
		fmt.Println(version)
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: divbast-changedetection serve | health | version")
	os.Exit(2)
}

// runFunc runs the app until it ends, as supervise.Run does.
type runFunc func(ctx context.Context, argv, env []string) (int, error)

// setup is what serve works with: the datastore, the mount table, the
// environment, the kernel's list of IPv6 addresses, and how to run the
// app.
type setup struct {
	dir     string
	mounted mountFunc
	environ []string
	inet6   string
	run     runFunc
}

// serve checks the settings and the datastore, and runs the app through
// s.run, unless ctx has ended first: a stop, which it returns 0 for. It
// returns the exit code, after one line to stderr when something failed.
func serve(ctx context.Context, s setup, stderr io.Writer) int {
	env := lookup(s.environ)
	if _, err := appPort(env); err != nil {
		complain(stderr, "%v", err)
		return 1
	}
	if env(extraPackages) != "" {
		complain(stderr, `%s is not supported: build an image with your plugins as the README's "Plugins" section shows`, extraPackages)
		return 1
	}
	driver, own, err := browserURL(env)
	if err != nil {
		complain(stderr, "%v", err)
		return 1
	}
	if _, serr := os.Stat(s.dir); errors.Is(serr, fs.ErrNotExist) {
		complain(stderr, "%s does not exist. changedetection.io keeps its watches and settings there, so mount a volume or a folder at %s", s.dir, s.dir)
		return 1
	}
	if unmounted(s.mounted, s.dir) {
		complain(stderr, "nothing is mounted at %s. changedetection.io keeps its watches and settings there, so mount a volume or a folder at %s", s.dir, s.dir)
		return 1
	}
	if werr := writable(s.dir); werr != nil {
		complain(stderr, "%v", werr)
		return 1
	}
	child := s.environ
	if env("LISTEN_HOST") == "" {
		host := "::"
		if !hasIPv6(s.inet6) {
			host = "0.0.0.0"
		}
		child = setEnv(child, "LISTEN_HOST", host)
	}
	if ctx.Err() != nil {
		return 0 // stopped before the app started
	}
	// A token wins over WEBDRIVER_URL, as upstream's fetchers read
	// PLAYWRIGHT_DRIVER_URL first; WEBDRIVER_URL alone is a browser of
	// another kind, which the note would wrongly say is missing
	switch {
	case own:
	case driver == "" && env("WEBDRIVER_URL") != "":
	case driver == "":
		complain(stderr, "no browser is set up, so pages are fetched without one. "+
			"To use one, run the ghcr.io/divbast/chromium image and set CHROMIUM_TOKEN_FILE or CHROMIUM_TOKEN to its token, "+
			"and CHROMIUM_HOST to its name if that is not chromium")
	default:
		child = setEnv(child, "PLAYWRIGHT_DRIVER_URL", driver)
	}
	code, err := s.run(ctx, []string{python, script, "-d", s.dir}, child)
	if err != nil {
		complain(stderr, "%v", err)
	}
	return code
}

// lookup is a variable's value in environ, the last one set, or "" when
// none is.
func lookup(environ []string) func(string) string {
	return func(name string) string {
		v := ""
		for _, kv := range environ {
			if val, ok := cutName(kv, name); ok {
				v = val
			}
		}
		return v
	}
}

// cutName returns the value kv sets name to, if it sets name.
func cutName(kv, name string) (string, bool) {
	if len(kv) <= len(name) || kv[len(name)] != '=' || kv[:len(name)] != name {
		return "", false
	}
	return kv[len(name)+1:], true
}

// setEnv returns environ with name set to value, at its end, in place of
// any value it had; environ itself is left as it is.
func setEnv(environ []string, name, value string) []string {
	out := make([]string, 0, len(environ)+1)
	for _, kv := range environ {
		if _, ok := cutName(kv, name); !ok {
			out = append(out, kv)
		}
	}
	return append(out, name+"="+value)
}

// hasIPv6 reports whether the kernel has IPv6: only a list of its IPv6
// addresses that is not there says it has none.
func hasIPv6(path string) bool {
	_, err := os.Stat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

// writable returns nil when the running user can write dir, and each file
// and folder directly in it, and enter each such folder: it creates and
// removes a file in dir, then asks access(2) of each entry, following a
// link, as the app will. A datastore carried over from upstream's image,
// where the app ran as root, holds files and folders this user cannot
// write; given to it at its top alone, the app would start, and fail on
// the first of them it writes. Otherwise it returns one error naming the
// datastore or the first such entry, as cannotWrite says.
func writable(dir string) error {
	f, err := os.CreateTemp(dir, writeCheck)
	if err != nil {
		return cannotWrite(dir, dir, reason(err))
	}
	if cerr := errors.Join(f.Close(), os.Remove(f.Name())); cerr != nil {
		return cannotWrite(dir, dir, reason(cerr))
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return cannotWrite(dir, dir, reason(err))
	}
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		fi, err := os.Stat(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue // gone since, or a link to nothing, which the app replaces
		}
		if err != nil {
			return cannotWrite(path, dir, reason(err))
		}
		mode := uint32(mayWrite)
		if fi.IsDir() {
			mode |= mayEnter
		}
		if err := syscall.Access(path, mode); err != nil {
			return cannotWrite(path, dir, err)
		}
	}
	return nil
}

// cannotWrite is the error for path, in the datastore dir or dir itself,
// which the running user cannot write, as err says. On a read-only file
// system, which a mount with ro is, and the image's own root where
// nothing is mounted, no owner can write, so it says to mount it
// writable. On a refusal of permission it says how to give the datastore
// to the user; any other reason it names alone.
func cannotWrite(path, dir string, err error) error {
	if errors.Is(err, syscall.EROFS) {
		fix := "mount a writable volume or folder there, not a read-only one"
		if path != dir {
			fix = "mount it writable, not read-only"
		}
		return fmt.Errorf("changedetection.io cannot write %s: it is on a read-only file system: %s: %w", path, fix, reason(err))
	}
	// Only a refusal is the owner's to fix: a full disk, a quota or an
	// I/O error is not, and the chown hint would send the operator the
	// wrong way
	if !errors.Is(err, syscall.EACCES) && !errors.Is(err, syscall.EPERM) {
		return fmt.Errorf("changedetection.io cannot write %s: %w", path, reason(err))
	}
	what := "it"
	if path != dir {
		what = dir
	}
	uid := os.Getuid()
	return fmt.Errorf("changedetection.io cannot write %s: give %s, and everything in it, to uid %d, "+
		"the user the image runs changedetection.io as, for example with chown -R %d:%d on the host's directory: %w",
		path, what, uid, uid, os.Getgid(), reason(err))
}

// reason is err without the operation and path a PathError adds, which
// the line names already.
func reason(err error) error {
	if pe := (*fs.PathError)(nil); errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

// health checks the app, as package probe does, on the port PORT names,
// over HTTPS when the app serves it.
func health(ctx context.Context, getenv func(string) string, proc string, stderr io.Writer) int {
	port, err := appPort(getenv)
	if err != nil {
		// A failed write to stderr leaves nowhere better to report it.
		_, _ = fmt.Fprintln(stderr, "port:", err)
		return 1
	}
	return probe.Probe(ctx, probe.Options{
		Origin: healthOrigin(getenv, port), Within: within, Port: port, Proc: proc,
	}, stderr)
}

// appPort is the port PORT names, or defaultPort when it is unset or
// empty. serve refuses any other PORT before anything else, and health
// says so.
func appPort(getenv func(string) string) (int, error) {
	v := getenv("PORT")
	if v == "" {
		return defaultPort, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > 65535 {
		return 0, fmt.Errorf("PORT is %q; it must be a whole number from 1 to 65535", v)
	}
	return n, nil
}

// healthOrigin is where health asks: the app on loopback, at port, over
// HTTPS when SSL_CERT_FILE and SSL_PRIVKEY_FILE are both set, as the app
// then serves HTTPS there, and over plain HTTP otherwise.
func healthOrigin(getenv func(string) string, port int) string {
	scheme := "http"
	if getenv("SSL_CERT_FILE") != "" && getenv("SSL_PRIVKEY_FILE") != "" {
		scheme = "https"
	}
	return scheme + "://127.0.0.1:" + strconv.Itoa(port)
}

// complain writes one line to stderr, after the command's name.
func complain(stderr io.Writer, format string, args ...any) {
	// A failed write to stderr leaves nowhere better to report it.
	_, _ = fmt.Fprintln(stderr, "divbast-changedetection:", fmt.Sprintf(format, args...))
}
