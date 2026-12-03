// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Command fakes is every server the acceptance suite's changedetection.io
// talks to, in one process, for a network with no route out:
//
//   - the site a test watches, over plain HTTP on sitePort, which answers
//     GET /<name> with the file of that name in siteDir, as `fakes put`
//     last wrote it, so a test changes the page between two checks;
//   - an Apprise json:// receiver, POST /notify on the same port, which
//     prints each notification it gets on one line, `notify <JSON>`;
//   - changedetection.io's own version check, POST /check-ver.php over
//     HTTPS on 443, with a certificate it makes for itself at its start:
//     the app sends it with certificate checks off. It prints a line for
//     each check it gets, with the version and the number of watches the
//     app sent. Every other request over HTTPS, as the example watches a
//     new datastore starts with send to their sites, it answers 404
//     at once, so that none of them waits on a site it cannot reach;
//   - a forward HTTP proxy on proxyPort, which answers every request it
//     is sent itself, with a page that says it did and for which address,
//     and forwards nothing: a watch fetched through it shows that page.
//     It prints `proxy "<method> <host><path>"` for each.
//
// It prints readyLine once every server listens, and a line for every
// request, `<service> "<method> <path>" <status>`, the query left out and
// the request quoted as Go quotes a string, or `<service> unanswered
// "<method> <path>"` for one it has no answer to.
//
// `fakes put <name>` writes what it reads on its standard input to
// siteDir/<name>, in place of what was there, for the site to answer from
// then on: the container has no shell, and a test runs this in it.
//
// `fakes xvfb <seconds>`, run in the Chromium image's container, watches
// its processes for up to that many seconds for an Xvfb, which the image
// starts only for a browser with a window, and a browser beside it. It
// prints what it saw of the browser's command line, `xvfb seen: headless
// <true|false>`, and exits 0, or exits 1 when it saw none. It first
// writes a file, before it looks, and `fakes watching` exits 0 once that
// file is there, so a test starts the browser only once it is watched.
package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"math/big"
	"mime"
	"net"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"time"
)

// Where the fakes listen, and what they answer to.
const (
	// sitePort serves the site and takes notifications.
	sitePort = 8000
	// proxyPort is the forward proxy's.
	proxyPort = 3128
	// httpsPort serves the version check, as changedetection.io's own
	// server does.
	httpsPort = 443
	// versionHost is the name the app sends its version check to.
	versionHost = "changedetection.io"
	// siteDir holds the site's pages, on the container's one tmpfs.
	siteDir = "/tmp/site"
	// readyLine is what the fakes print once every server listens.
	readyLine = "fakes: serving"
	// bodyLimit bounds what the fakes read of a request or of standard
	// input: a page or a notification is small.
	bodyLimit = 4 << 20
)

func main() {
	log.SetFlags(0)
	var err error
	switch {
	case len(os.Args) == 1:
		err = run()
	case len(os.Args) == 3 && os.Args[1] == "put":
		err = put(siteDir, os.Args[2], io.LimitReader(os.Stdin, bodyLimit))
	case len(os.Args) == 3 && os.Args[1] == "xvfb":
		err = watchXvfb(os.Args[2])
	case len(os.Args) == 2 && os.Args[1] == "watching":
		err = watching()
	default:
		err = errors.New("usage: fakes | fakes put <name> | fakes xvfb <seconds> | fakes watching")
	}
	if err != nil {
		log.Fatal("fakes: ", err)
	}
}

// run starts every server, prints readyLine, and serves until one of them
// fails.
func run() error {
	if err := os.MkdirAll(siteDir, 0o750); err != nil {
		return err
	}
	site, err := os.OpenRoot(siteDir)
	if err != nil {
		return err
	}
	defer func() { _ = site.Close() }() // nothing is written through it
	cert, err := certificate()
	if err != nil {
		return err
	}
	l := log.Default()
	mux, version := siteHandler(site, l), versionHandler(l)

	siteLn, err := listen(sitePort)
	if err != nil {
		return err
	}
	versionLn, err := listen(httpsPort)
	if err != nil {
		return err
	}
	proxyLn, err := listen(proxyPort)
	if err != nil {
		return err
	}
	config := &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	// Every one listens now, so the ready line is true when it is printed
	log.Print(readyLine)
	errs := make(chan error, 3)
	go func() { errs <- serve(siteLn, mux) }()
	go func() { errs <- serve(tls.NewListener(versionLn, config), version) }()
	go func() { errs <- serve(proxyLn, proxyHandler(l)) }()
	return <-errs
}

// siteHandler is the site on sitePort: the pages in site, and the
// Apprise receiver, each request a line on l.
func siteHandler(site *os.Root, l *log.Logger) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /{name}", logged(l, "site", pages(site)))
	mux.Handle("POST /notify", logged(l, "notify", notify(l)))
	mux.Handle("/", logged(l, "site", http.NotFoundHandler()))
	return mux
}

// versionHandler is what answers over HTTPS on httpsPort: the version
// check, and 404 to anything else, by the name it asked for, each request
// a line on l.
func versionHandler(l *log.Logger) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("POST /check-ver.php", logged(l, versionHost, checkVersion(l)))
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		logged(l, hostOf(r), http.NotFoundHandler()).ServeHTTP(w, r)
	}))
	return mux
}

// proxyTitle is the title of the page the proxy answers with.
const proxyTitle = "Divbast fixture proxy"

// proxyHandler is the forward proxy on proxyPort: it answers every
// request itself, with a page that names the address it was asked for,
// and prints a line on l for each.
func proxyHandler(l *log.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		target := r.Host + r.URL.Path
		l.Printf("proxy %s", strconv.Quote(r.Method+" "+target))
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		// The app may hang up; the line above shows the request
		_, _ = fmt.Fprintf(w, "<!doctype html><html><head><title>%s</title></head><body><p>Answered by the fixture proxy for %s</p></body></html>\n",
			proxyTitle, html.EscapeString(target))
	})
}

// listen listens on port, on every address.
func listen(port int) (net.Listener, error) {
	return (&net.ListenConfig{}).Listen(context.Background(), "tcp", fmt.Sprintf(":%d", port))
}

// serve serves h on ln until it fails.
func serve(ln net.Listener, h http.Handler) error {
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
	return srv.Serve(ln)
}

// pages answers GET /<name> with the file of that name in site, typed by
// its extension, and 404 when there is none.
func pages(site *os.Root) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		data, err := site.ReadFile(name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		if t := mime.TypeByExtension(path.Ext(name)); t != "" {
			w.Header().Set("Content-Type", t)
		}
		// The app may hang up; the line shows the status sent. G705: the
		// page is one a test wrote, served as a site serves it, to the app
		// alone, which no browser reads it in
		_, _ = w.Write(data) //nolint:gosec // G705: as above
	})
}

// notify prints on l the notification Apprise's json:// sent, as one
// line of JSON, and answers 200, as a receiver that took it.
func notify(l *log.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var got map[string]any
		if err := json.NewDecoder(io.LimitReader(r.Body, bodyLimit)).Decode(&got); err != nil {
			http.Error(w, "not JSON", http.StatusBadRequest)
			return
		}
		line, err := json.Marshal(got)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		l.Printf("notify %s", line)
	})
}

// checkVersion prints on l the version and the number of watches the app
// sent, and answers as changedetection.io does when there is no newer
// release.
func checkVersion(l *log.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, bodyLimit)
		if err := r.ParseForm(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		l.Printf("check-ver version=%s watch_count=%s",
			strconv.Quote(r.PostForm.Get("version")), strconv.Quote(r.PostForm.Get("watch_count")))
		_, _ = w.Write([]byte("{}")) // the app may hang up; the line shows the status sent
	})
}

// put writes what in holds to dir/name, through a temporary file that
// then takes its place, so the site never answers with half a page.
func put(dir, name string, in io.Reader) error {
	if name == "" || strings.ContainsAny(name, "/\\") || strings.HasPrefix(name, ".") {
		return fmt.Errorf("put: %q is not a file name the site serves", name)
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	site, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = site.Close() }() // every write is checked
	data, err := io.ReadAll(in)
	if err != nil {
		return err
	}
	tmp := ".put-" + name
	if werr := site.WriteFile(tmp, data, 0o644); werr != nil {
		return werr
	}
	return site.Rename(tmp, name)
}

// hostOf is the name r asked for, without its port.
func hostOf(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		return r.Host
	}
	return host
}

// recorder is the status a handler wrote.
type recorder struct {
	http.ResponseWriter

	status int
}

func (r *recorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

// logged prints on l a line for each request h answers, as service, or
// an "unanswered" one for each it answers 404, the request quoted, so
// that nothing in it can break the line.
func logged(l *log.Logger, service string, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &recorder{ResponseWriter: w, status: http.StatusOK}
		h.ServeHTTP(rec, r)
		if rec.status == http.StatusNotFound {
			l.Printf("%s unanswered %s", service, strconv.Quote(r.Method+" "+r.URL.Path))
			return
		}
		l.Printf("%s %s %d", service, strconv.Quote(r.Method+" "+r.URL.Path), rec.status)
	})
}

// certificate makes a self-signed certificate for versionHost: the app
// checks none on its version check, so no one need trust it.
func certificate() (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: versionHost},
		DNSNames:     []string{versionHost},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(48 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
}
