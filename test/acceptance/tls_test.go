// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/divbast/ci/harness"
)

// The site the TLS test watches, served by oldTLSCode.
const (
	// oldTLSHost serves a page over TLS 1.2 on two ports, each offering
	// one cipher suite alone, with ephemeral Diffie-Hellman key exchange:
	// weakTLSPort over a 1,024-bit group, which gives 80 bits of
	// security, below OpenSSL's default level 2, which asks for 112; and
	// strongTLSPort over a 2,048-bit group, which meets it. Nothing else
	// differs between the two.
	oldTLSHost    = "old-tls"
	weakTLSPort   = 4431
	strongTLSPort = 4432
	// oldTLSReady is what oldTLSCode prints once both ports listen.
	oldTLSReady = "old-tls: serving"
)

// oldTLSCode is Python, run in the image under test, that serves
// oldTLSHost. Go's TLS has no finite-field Diffie-Hellman at all, so the
// fakes cannot serve it; the image's Python and its cryptography package
// can, with OpenSSL's security level lowered to 0 for this server alone.
// The groups are RFC 2409's second Oakley group and RFC 7919's ffdhe2048.
// The certificate is a new self-signed RSA-2048 one, which the app never
// checks. Each request it answers is a line, `old-tls:<port> "<method>
// <path>" <status>`.
const oldTLSCode = `import datetime, http.server, ssl, sys, tempfile, threading, warnings
from cryptography import x509
from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import dh, rsa
from cryptography.x509.oid import NameOID
warnings.simplefilter("ignore")
OAKLEY2 = int("FFFFFFFFFFFFFFFFC90FDAA22168C234C4C6628B80DC1CD129024E088A67CC74020BBEA63B139B22514A08798E3404DD"
              "EF9519B3CD3A431B302B0A6DF25F14374FE1356D6D51C245E485B576625E7EC6F44C42E9A637ED6B0BFF5CB6F406B7ED"
              "EE386BFB5A899FA5AE9F24117C4B1FE649286651ECE65381FFFFFFFFFFFFFFFF", 16)
FFDHE2048 = int("FFFFFFFFFFFFFFFFADF85458A2BB4A9AAFDC5620273D3CF1D8B9C583CE2D3695A9E13641146433FBCC939DCE249B3EF9"
                "7D2FE363630C75D8F681B202AEC4617AD3DF1ED5D5FD65612433F51F5F066ED0856365553DED1AF3B557135E7F57C935"
                "984F0C70E0E68B77E2A689DAF3EFE8721DF158A136ADE73530ACCA4F483A797ABC0AB182B324FB61D108A94BB2C8E3FB"
                "B96ADAB760D7F4681D4F42A3DE394DF4AE56EDE76372BB190B07A7C8EE0A6D709E02FCE1CDF7E2ECC03404CD28342F61"
                "9172FE9CE98583FF8E4F1232EEF28183C3FE3B1B4C6FAD733BB5FCBC2EC22005C58EF1837D1683B2C6F34A26C1B2EFFA"
                "886B423861285C97FFFFFFFFFFFFFFFF", 16)
work = tempfile.mkdtemp()
key = rsa.generate_private_key(public_exponent=65537, key_size=2048)
name = x509.Name([x509.NameAttribute(NameOID.COMMON_NAME, "old-tls")])
now = datetime.datetime.now(datetime.timezone.utc)
cert = (x509.CertificateBuilder().subject_name(name).issuer_name(name).public_key(key.public_key())
        .serial_number(1).not_valid_before(now - datetime.timedelta(hours=1))
        .not_valid_after(now + datetime.timedelta(days=2)).sign(key, hashes.SHA256()))
with open(work + "/cert.pem", "wb") as f:
    f.write(cert.public_bytes(serialization.Encoding.PEM))
with open(work + "/key.pem", "wb") as f:
    f.write(key.private_bytes(serialization.Encoding.PEM, serialization.PrivateFormat.PKCS8,
                              serialization.NoEncryption()))
def server(port, prime):
    params = dh.DHParameterNumbers(prime, 2).parameters()
    with open(f"{work}/dh{port}.pem", "wb") as f:
        f.write(params.parameter_bytes(serialization.Encoding.PEM, serialization.ParameterFormat.PKCS3))
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    context.minimum_version = context.maximum_version = ssl.TLSVersion.TLSv1_2
    context.set_ciphers("DHE-RSA-AES128-GCM-SHA256:@SECLEVEL=0")
    context.load_cert_chain(work + "/cert.pem", work + "/key.pem")
    context.load_dh_params(f"{work}/dh{port}.pem")
    class Page(http.server.BaseHTTPRequestHandler):
        def do_GET(self):
            body = f"<!doctype html><html><body><p>Divbast fixture over TLS on {port}</p></body></html>".encode()
            self.send_response(200)
            self.send_header("Content-Type", "text/html; charset=utf-8")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
        def log_request(self, code="-", size="-"):
            print(f'old-tls:{port} "{self.command} {self.path}" {code}', flush=True)
    srv = http.server.ThreadingHTTPServer(("", port), Page)
    srv.socket = context.wrap_socket(srv.socket, server_side=True)
    return srv
servers = [server(int(sys.argv[1]), OAKLEY2), server(int(sys.argv[2]), FFDHE2048)]
for s in servers:
    threading.Thread(target=s.serve_forever, daemon=True).start()
print("old-tls: serving", flush=True)
threading.Event().wait()
`

// startOldTLS starts oldTLSHost on network, as a container of the image
// under the contract, and returns once both its ports listen.
func startOldTLS(r *redactor, e harness.Engine, image, network string) *harness.Container {
	r.Helper()
	c, err := e.Start(r.Context(), r, &harness.RunSpec{
		Image: image, Network: network, Confine: harness.Contract(tmpfsSize),
		Entrypoint: []string{venvPython},
		Args:       []string{"-I", "-c", oldTLSCode, strconv.Itoa(weakTLSPort), strconv.Itoa(strongTLSPort)},
		Extra:      slices.Concat(engineLogs(e), []string{"--no-healthcheck", "--network-alias", oldTLSHost}),
	})
	if err != nil {
		r.Fatal(err)
	}
	if _, err = untilLogged(r.Context(), c, fakesWithin, func(l string) bool { return l == oldTLSReady }); err != nil {
		r.Fatalf("%s never printed %q within %s: %v", oldTLSHost, oldTLSReady, fakesWithin, err)
	}
	return c
}

// dhTooSmall is OpenSSL's error when a server's Diffie-Hellman group is
// below the security level, as Python's ssl module words it.
const dhTooSmall = "dh key too small"

// TestOldCiphersFail watches a site that offers only a cipher suite
// below OpenSSL's default security level: the image keeps that level,
// so the check fails, and the watch list shows why. The same site, with
// the same suite over a group that meets the level, is fetched, so the
// level alone makes the difference.
func TestOldCiphersFail(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	r := redacting(t)
	network := isolated(r, e)
	// The fakes answer the example watches' sites, which the app checks
	// at once: a lookup of a name nothing answers can hold the app's other
	// checks back for a minute and more
	startFakes(r, e, image, network)
	startOldTLS(r, e, image, network)
	a := startApp(r, e, image, started{Network: network, Env: allowFakes})

	weak := a.addWatch(fmt.Sprintf("https://%s:%d/", oldTLSHost, weakTLSPort), nil)
	strong := a.addWatch(fmt.Sprintf("https://%s:%d/", oldTLSHost, strongTLSPort), nil)
	checks := harness.NewChecks(r)

	s := a.snapshots(strong, 1)
	harness.Equal(checks, "the site over a group that meets the level is fetched", "", failure(s.LastError))
	harness.Contains(r, "its snapshot holds the page", fmt.Sprintf("over TLS on %d", strongTLSPort), a.latest(strong))

	w := a.untilWatch(weak, "ended a check that failed", func(w watch) bool { return w.CheckCount >= 1 && failure(w.LastError) != "" })
	checks.True("the check of the site below the level fails with OpenSSL's reason",
		strings.Contains(strings.ToLower(failure(w.LastError)), dhTooSmall), failure(w.LastError))
	harness.Equal(checks, "it keeps no snapshot", 0, w.HistoryN)
	harness.Contains(r, "the watch list shows the reason", dhTooSmall, strings.ToLower(a.page("/", nil)))
}
