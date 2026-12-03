// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/divbast/ci/harness"
)

// certsDir is where the HTTPS test mounts its certificate and key.
const certsDir = "/certs"

// selfSigned returns a new self-signed certificate for the app's loopback
// addresses, and its key, both in PEM.
func selfSigned(tb testing.TB) (certPEM, keyPEM []byte) {
	tb.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		tb.Fatal(err)
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "changedetection.test"},
		DNSNames:     []string{"changedetection.test"},
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(48 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		tb.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		tb.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
}

// writeCertsCode is Python that writes sys.argv[1] to /certs/cert.pem and
// sys.argv[2] to /certs/key.pem, both uid 65532's, the key readable by it
// alone, as a user gives the image a certificate of their own.
const writeCertsCode = `import os, sys
for name, text, mode in (("cert.pem", sys.argv[1], 0o644), ("key.pem", sys.argv[2], 0o600)):
    path = os.path.join("/certs", name)
    with open(path, "w") as f:
        f.write(text)
    os.chown(path, 65532, 65532)
    os.chmod(path, mode)
`

// servedCertCode is Python that prints, in PEM, the certificate the
// server at 127.0.0.1, port sys.argv[1], offers.
const servedCertCode = `import ssl, sys
sys.stdout.write(ssl.get_server_certificate(("127.0.0.1", int(sys.argv[1]))))
`

// hungUp matches Python's words for a server that closed or reset the
// connection without an HTTP answer, as a TLS server does to a request in
// plain HTTP.
var hungUp = regexp.MustCompile(`RemoteDisconnected|ConnectionResetError|Connection reset|BadStatusLine`)

// der is the first certificate in pemText, in DER, and nil when there is
// none.
func der(pemText []byte) []byte {
	block, _ := pem.Decode(pemText)
	if block == nil {
		return nil
	}
	return block.Bytes
}

// TestHTTPSOwnCert gives the app a certificate and key of a user's own,
// through SSL_CERT_FILE and SSL_PRIVKEY_FILE: the app serves HTTPS on
// 5000 with that certificate, and no plain HTTP, and the shipped probe,
// and the engine's health check with it, pass over HTTPS.
func TestHTTPSOwnCert(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	r := redacting(t)
	certPEM, keyPEM := selfSigned(r)
	name, err := e.Volume(r.Context(), r, "")
	if err != nil {
		r.Fatal(err)
	}
	certs := harness.Mount{Source: name, Target: certsDir, Volume: true}
	prepare(r, e, image, []harness.Mount{certs}, writeCertsCode, string(certPEM), string(keyPEM))
	certs.ReadOnly = true

	a := startApp(r, e, image, started{
		Env:    map[string]string{"SSL_CERT_FILE": certsDir + "/cert.pem", "SSL_PRIVKEY_FILE": certsDir + "/key.pem"},
		Mounts: []harness.Mount{datastoreVolume(r, e), certs},
	})
	checks := harness.NewChecks(r)

	served, err := inPython(r.Context(), a.C, "", servedCertCode, strconv.Itoa(appPort))
	if err != nil {
		r.Fatal(err)
	}
	checks.True("5000 offers the user's certificate", slices.Equal(der([]byte(served)), der(certPEM)), served)
	got, err := inHTTP(r.Context(), a.C, http.MethodGet, fmt.Sprintf("https://127.0.0.1:%d%s", appPort, healthPath), nil, nil)
	checks.True("GET "+healthPath+" over HTTPS answers 200", err == nil && got.Status == http.StatusOK,
		fmt.Sprintf("%d %v", got.Status, err))
	_, err = inHTTP(r.Context(), a.C, http.MethodGet, loopbackOrigin+healthPath, nil, nil)
	checks.True("plain HTTP on 5000 gets no answer: the server hangs up on it", err != nil && hungUp.MatchString(err.Error()),
		errString(err))
	err = a.C.EngineHealthy(r.Context(), startPeriod)
	checks.True(e.Name()+" reports the container healthy", err == nil, errString(err))
}

// reachCode is Python that asks for /login on port sys.argv[1] of each
// address after it, and prints, as JSON, the status each answered, or why
// none came.
const reachCode = `import json, sys, urllib.request
out = {}
for addr in sys.argv[2:]:
    host = f"[{addr}]" if ":" in addr else addr
    try:
        out[addr] = str(urllib.request.urlopen(f"http://{host}:{sys.argv[1]}/login", timeout=10).status)
    except Exception as e:
        out[addr] = repr(e)
json.dump(out, sys.stdout)
`

// TestIPv4AndIPv6 starts the app on a network that gives it both an IPv4
// and an IPv6 address: a client in another container reaches 5000
// at each of them, since the app listens on ::, which takes both.
func TestIPv4AndIPv6(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	r := redacting(t)
	network, err := e.MakeNetwork(r.Context(), r, &harness.NetworkSpec{IPv6: true, Internal: true})
	if err != nil {
		r.Fatal(err)
	}
	a := startApp(r, e, image, started{Network: network})
	ins, err := a.C.Inspect(r.Context())
	if err != nil {
		r.Fatal(err)
	}
	v4, v6 := ins.IP, ins.IPv6
	if v4 == "" || v6 == "" {
		r.Fatalf("the app has addresses %q and %q on %s, want one of each family", v4, v6, network)
	}

	res, err := e.Run(r.Context(), r, &harness.RunSpec{
		Image: image, Network: network, Confine: harness.Contract(tmpfsSize),
		Entrypoint: []string{venvPython},
		Args:       []string{"-I", "-c", reachCode, strconv.Itoa(appPort), v4, v6},
	})
	if err != nil || res.Code != 0 {
		r.Fatalf("the client: %v, exit %d: %s", err, res.Code, res.Stderr)
	}
	var got map[string]string
	if err = json.Unmarshal(res.Stdout, &got); err != nil {
		r.Fatalf("the client printed %s", harness.Clip(string(res.Stdout)))
	}
	checks := harness.NewChecks(r)
	harness.Equal(checks, "a client reaches 5000 over IPv4, at "+v4, "200", got[v4])
	harness.Equal(checks, "a client reaches 5000 over IPv6, at "+v6, "200", got[v6])
}
