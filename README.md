<!-- SPDX-License-Identifier: BSD-2-Clause -->
<!-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee> -->

# changedetection-oci-image

[changedetection.io](https://github.com/dgtlmoon/changedetection.io)
watches web pages for changes and tells you when they change. This
repository puts it in a container image that runs with no Linux
capabilities, no new privileges, a read-only root filesystem and a
non-root user, with no shell and no system package manager.

The image is published as `ghcr.io/divbast/changedetection`. Its program, `divbast-changedetection`, checks its
settings and the data folder, then starts changedetection.io on port
5000. Pages that need a real browser, for screenshots, browser steps and
the visual selector, are loaded by a second image,
[`ghcr.io/divbast/chromium`](https://github.com/divbast/chromium-oci-image),
which divbast also publishes.

## Container Features

| Property | Value |
|---|---|
| Capabilities | none (`--cap-drop ALL`) |
| Privileges | no new ones (`--security-opt no-new-privileges`), under the engine's default seccomp filter |
| Root filesystem | read-only |
| User | uid/gid 65532 (`nonroot`) |
| Port | 5000, changedetection.io's pages, its API and its MCP server, on every address, IPv4 and IPv6 |
| Data | `/datastore`, a volume you give it, which uid 65532 must own |
| tmpfs required | `/tmp`, 2 GiB, which nothing can run from (`--tmpfs /tmp:rw,noexec,nosuid,nodev,size=2g`) |
| Processes | PID 1, `divbast-changedetection serve`, and changedetection.io under it, with the programs it starts: `pdftohtml`, its worker processes and Playwright's driver |
| Shell in image | none |
| Package manager | no system one; the Python base ships pip, which nothing here runs, and changedetection.io's own packages are in a venv with no pip |
| Outbound network | what you set up, and the two example watches every new datastore starts with; see [What the app contacts on its own](#what-the-app-contacts-on-its-own) |
| Healthy | the shipped probe, `divbast-changedetection health`: the login page answers 200, and port 5000 is listened on, on every address |
| Stopping | on SIGTERM, it passes the stop to changedetection.io, and exits 0 when it ends; after 8 seconds it stops it by force, and exits 137 |

## Running

Pull `ghcr.io/divbast/changedetection:latest`, which follows
changedetection.io's newest release, or a tag that names one release,
such as `:0.70.4`. To build it yourself: `docker login dhi.io`, since
every image the build starts from is Docker Hardened, then `just setup`,
then `just build`, which tags it `localhost/changedetection:dev`.

Every example below:

- gives the data a volume of its own, at `/datastore`;
- gives `/tmp` 2 GiB, which nothing can run from;
- runs read-only, as uid 65532, with no capabilities and no new
  privileges;
- publishes port 5000 on the host's loopback address alone. Put a
  reverse proxy in front of it, or publish it more widely, as you need.

A new named volume takes its owner from the image's `/datastore`, so the
app can write to it at once. A folder from the host must belong to
uid 65532: as root, `chown -R 65532:65532` on it. With rootless Docker
or Podman, see [Rootless engines](#rootless-engines).

### The browser

Without a browser, changedetection.io fetches pages as plain HTTP
requests, which is enough for most pages, PDFs, JSON and feeds. For a
page that needs JavaScript, for screenshots and screenshot comparison,
for browser steps (log in, click, fill a form before the check) and for
the visual selector, run the Chromium image beside it. Its README says
how to run it, and why it needs its own seccomp profile.

The two containers share one token. The browser refuses a connection
without it; this image makes the browser's address from it, so no
address with a token in it is written anywhere:

| Variable | Default | What it does |
|---|---|---|
| `CHROMIUM_TOKEN_FILE` | none | the file that holds the browser's token, the same file the browser reads |
| `CHROMIUM_TOKEN` | none | the token itself, in place of a file; set only one of the two, or the image refuses to start |
| `CHROMIUM_HOST` | `chromium` | the browser's name or address on the network the two share |
| `CHROMIUM_PORT` | `3000` | the browser's port |

The token must have at least 32 characters. The file holds the token and
nothing else; one newline at its end is allowed, and a stray carriage
return or a byte-order mark stops the start. The image then gives
changedetection.io the address
`ws://<CHROMIUM_HOST>:<CHROMIUM_PORT>/?token=<the token>`.

- If you set `PLAYWRIGHT_DRIVER_URL` yourself, the image uses yours and
  reads none of the four variables. Do this to add an option of the
  Chromium image to the address, such as `&headful=true`.
- With no token, no `PLAYWRIGHT_DRIVER_URL` and no `WEBDRIVER_URL`, pages
  are fetched without a browser, and the image says so once at start.
- `WEBDRIVER_URL`, for a WebDriver browser of your own, still works when
  no token is set. A token wins over it.

**changedetection.io shows the token.** It writes the whole browser
address, token included, to its log, and shows it to every user who is
logged in to it, in its list of ways to fetch a page. The token
therefore keeps other programs on the network away from the browser, but
not changedetection.io's own users, nor anyone who can read its log.
Put the browser on a network that only changedetection.io shares, as the
Compose example below does, and treat changedetection.io's log as
holding the token. changedetection.io logs at `DEBUG` unless you say
otherwise, and writes the address, token included, at `INFO`, once for
every check that uses the browser, so `LOGGER_LEVEL=INFO` still writes
it. `LOGGER_LEVEL=WARNING` leaves those lines out; an error that comes
from the browser connection can still quote the address.

### Docker

```bash
docker volume create changedetection-data
docker run -d --name changedetection \
  --cap-drop ALL --read-only \
  --security-opt no-new-privileges \
  --user 65532:65532 \
  --tmpfs /tmp:rw,noexec,nosuid,nodev,size=2g \
  -v changedetection-data:/datastore \
  -p 127.0.0.1:5000:5000 \
  ghcr.io/divbast/changedetection:latest
```

Then open `http://127.0.0.1:5000/`. Docker runs the image's
`HEALTHCHECK` itself. For the browser, add the Chromium container and
the token as the [Compose example](#compose-with-the-browser) does.

### Podman

```bash
podman volume create changedetection-data
podman run -d --name changedetection \
  --cap-drop ALL --read-only --read-only-tmpfs=false \
  --security-opt no-new-privileges \
  --user 65532:65532 \
  --tmpfs /tmp:rw,noexec,nosuid,nodev,size=2g \
  -v changedetection-data:/datastore \
  -p 127.0.0.1:5000:5000 \
  --health-cmd '["/usr/local/bin/divbast-changedetection","health"]' \
  ghcr.io/divbast/changedetection:latest
```

`--read-only-tmpfs=false` and `--health-cmd` are Podman's alone. Without
the first, Podman mounts writable tmpfs of its own at `/run`, `/var/tmp`
and elsewhere beside the read-only root. Without the second, Podman never
runs the image's health check: Podman reads no `HEALTHCHECK` from an
image published as an OCI index, as divbast's images are. Give it in exec
form, as above, since the image has no shell to run a command given as
one string.

As a Quadlet, in `~/.config/containers/systemd/changedetection.container`:

```ini
[Container]
Image=ghcr.io/divbast/changedetection:latest
User=65532
Group=65532
DropCapability=ALL
NoNewPrivileges=true
ReadOnly=true
ReadOnlyTmpfs=false
Tmpfs=/tmp:rw,noexec,nosuid,nodev,size=2g
Volume=changedetection-data:/datastore
PublishPort=127.0.0.1:5000:5000
HealthCmd=["/usr/local/bin/divbast-changedetection","health"]

[Install]
WantedBy=default.target
```

### Compose, with the browser

Both images, the browser's token as one secret that both read, and the
browser on a network that only changedetection.io shares. The Chromium
image needs its seccomp profile beside this file: its README says how to
print it from the image.

```yaml
services:
  changedetection:
    image: ghcr.io/divbast/changedetection:latest
    user: "65532:65532"
    read_only: true
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]
    environment:
      # The same token as the browser's, from the same secret: the image
      # makes the browser's address from it
      CHROMIUM_TOKEN_FILE: /run/secrets/chromium-token
      # Leaves out the lines that write the browser's address, token
      # included, on every check; an error from the browser can still
      # quote it
      LOGGER_LEVEL: WARNING
      # To watch a page on your own network, uncomment this here and on
      # the chromium service below: both must allow it
      # ALLOW_IANA_RESTRICTED_ADDRESSES: "true"
    secrets: [chromium-token]
    tmpfs:
      - /tmp:rw,noexec,nosuid,nodev,size=2g
    volumes:
      - changedetection-data:/datastore
    ports:
      - "127.0.0.1:5000:5000"
    networks: [default, browser]

  chromium:
    image: ghcr.io/divbast/chromium:latest
    user: "65532:65532"
    read_only: true
    cap_drop: [ALL]
    security_opt:
      - no-new-privileges:true
      - seccomp=./chromium-seccomp.json
    environment:
      CHROMIUM_TOKEN_FILE: /run/secrets/chromium-token
      # ALLOW_IANA_RESTRICTED_ADDRESSES: "true"
    secrets: [chromium-token]
    tmpfs:
      - /tmp:rw,noexec,nosuid,nodev,size=2g
    networks: [browser, internet]

networks:
  # The browser's network: changedetection.io and the browser, nothing
  # else, so no other program can reach the browser
  browser:
    internal: true
  # The way out to the internet, for the pages the browser loads
  internet: {}

secrets:
  # The token, which both services read
  chromium-token:
    file: ./secrets/chromium-token

volumes:
  changedetection-data:
```

- Make the token with, for example, `mkdir -p secrets && openssl rand -hex
  32 > secrets/chromium-token`.
- Compose mounts the secret's file as it is, at
  `/run/secrets/chromium-token`, in both containers, and does not change
  its owner or its mode, so the file on the host must be readable by
  65532, which both images run as: as root,
  `chown 65532:65532 secrets/chromium-token` and
  `chmod 0400 secrets/chromium-token`. With rootless Docker or Podman,
  see [Rootless engines](#rootless-engines) instead.
- No token is written in the Compose file. [The browser](#the-browser)
  says who can still see it.
- Port 3000 is not published: changedetection.io reaches the browser over
  the `browser` network, by the name `chromium`, which is
  `CHROMIUM_HOST`'s default.
- The `default` network is changedetection.io's way out, for the pages
  it fetches without the browser and for its notifications.

### Rootless engines

A rootless engine maps the container's users to other users on the
host, so uid 65532 in the container is not uid 65532 on the host, and a
file or folder chowned to 65532 cannot be read inside. A named volume
needs no step. For a folder or file mounted from the host, or a Compose
secret, give it to the user 65532 maps to:

- with rootless Podman, `podman unshare chown -R 65532:65532 <path>`,
  which runs `chown` inside Podman's mapping;
- with rootless Docker, the same host user: the first number for your
  user in `/etc/subuid`, plus 65531. With `admin:100000:65536` there,
  that is `sudo chown -R 165531:165531 <path>`.

Keep a token file on the host at mode `0400` either way.

### Kubernetes

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: changedetection
spec:
  replicas: 1
  strategy: {type: Recreate}
  selector:
    matchLabels: {app: changedetection}
  template:
    metadata:
      labels: {app: changedetection}
    spec:
      securityContext:
        runAsUser: 65532
        runAsGroup: 65532
        runAsNonRoot: true
        fsGroup: 65532
        seccompProfile: {type: RuntimeDefault}
      containers:
        - name: changedetection
          image: ghcr.io/divbast/changedetection:latest
          env:
            - name: CHROMIUM_TOKEN_FILE
              value: /run/secrets/chromium/chromium-token
            - name: LOGGER_LEVEL
              value: WARNING
          ports:
            - {name: http, containerPort: 5000}
          securityContext:
            readOnlyRootFilesystem: true
            allowPrivilegeEscalation: false
            capabilities: {drop: [ALL]}
          volumeMounts:
            - {name: data, mountPath: /datastore}
            - {name: tmp, mountPath: /tmp}
            - {name: token, mountPath: /run/secrets/chromium, readOnly: true}
          startupProbe:
            exec:
              command: ["/usr/local/bin/divbast-changedetection", "health"]
            periodSeconds: 2
            timeoutSeconds: 10
            failureThreshold: 30
          livenessProbe:
            exec:
              command: ["/usr/local/bin/divbast-changedetection", "health"]
            periodSeconds: 30
            timeoutSeconds: 10
            failureThreshold: 3
      volumes:
        - name: data
          persistentVolumeClaim: {claimName: changedetection-data}
        - name: tmp
          emptyDir: {medium: Memory, sizeLimit: 2Gi}
        - name: token
          secret:
            secretName: chromium-token
            defaultMode: 0440
```

- Run the Chromium image as its README's Kubernetes example does, with
  the same `chromium-token` Secret, and a Service named `chromium`.
- `fsGroup` lets group 65532 write the volume and read the token, and
  `Recreate` keeps two pods from sharing one datastore.
- An `emptyDir` cannot be mounted `noexec`, as the `--tmpfs` above is.
  With `medium: Memory`, what `/tmp` holds counts as the pod's memory.

### `/tmp`, and restoring a backup

changedetection.io keeps nothing in `/tmp` while it watches pages,
fetches PDFs or takes screenshots: in the measurements below, all of that
wrote nothing there. Restoring a backup is what fills it. The app takes
the uploaded backup file, then unpacks the whole backup into `/tmp`
before it copies the watches into `/datastore`. Its own limits keep that
in bounds: an upload of at most `MAX_RESTORE_UPLOAD_MB`, 256 MB unless
you set it, which unpacks to at most `MAX_RESTORE_DECOMPRESSED_MB`,
1,024 MB unless you set it.

A restore of a backup that unpacks to 1,000 MB, close to those limits,
took 1,082 MiB of `/tmp` at its peak, on amd64 and arm64; one of 250 MB
took 253–272 MiB. 2 GiB
is about twice the larger. If you raise either limit, raise `/tmp` with
it, to at least the unpacked size of your largest backup.

An upload larger than `MAX_RESTORE_UPLOAD_MB` is refused, but only once
the whole upload has been received, and it is held in `/tmp` until
then: a 540 MB upload took 515 MiB of `/tmp` before the refusal. An
upload larger than `/tmp` fails as the space runs out.

## Settings

The image reads these itself, before changedetection.io starts:

| Variable | Default | What it does |
|---|---|---|
| `CHROMIUM_TOKEN_FILE`, `CHROMIUM_TOKEN`, `CHROMIUM_HOST`, `CHROMIUM_PORT` | see [The browser](#the-browser) | the browser's address |
| `PORT` | `5000` | the port changedetection.io listens on, from 1 to 65535; the health check asks the same port |
| `LISTEN_HOST` | `::` | the address it listens on; `::` takes IPv4 and IPv6, and the image uses `0.0.0.0` where the kernel has no IPv6 |
| `EXTRA_PACKAGES` | none | refused: see [Plugins](#plugins) |

It sets these for changedetection.io:

| Variable | Value | Why |
|---|---|---|
| `DISABLE_VERSION_CHECK` | `true` | no check for a new release, which would tell changedetection.io's server your version and how many watches you have; set `false` to have it |
| `LC_ALL` | `en_US.UTF-8` | as upstream's image sets it; prices and numbers on the pages still follow each visitor's language |
| `TMPDIR` | `/tmp` | temporary files go to the tmpfs |
| `PYTHONDONTWRITEBYTECODE`, `PYTHONUNBUFFERED` | `1` | the root is read-only, and the code was compiled when the image was built; each log line reaches the engine at once |
| `LITELLM_LOCAL_MODEL_COST_MAP` | `True` | the LLM library uses the price list built into the image, never fetching it from GitHub; set `False` to have it fetched, as `LITELLM_FETCH_PRICING_FROM_GITHUB=true` alone no longer does here: see [What the app contacts on its own](#what-the-app-contacts-on-its-own) |
| `HF_XET_LOG_DEST` | `/dev/null` | hf-xet, a library the LLM library brings, would otherwise try to write a log file in the read-only home folder and print that it cannot each time it loads. Its own log lines, warnings included, are thrown away; when it fails, the app still gets the error. To see its log, set `HF_XET_LOG_DEST=/tmp/hf-xet/`: it writes a file for each process into that folder, in the 2 GiB `/tmp` |

Every other variable keeps upstream's meaning and default, such as
`BASE_URL`, `SALTED_PASS`, `HIDE_REFERER`, `FETCH_WORKERS`,
`SCREENSHOT_MAX_HEIGHT` and the proxy variables. Upstream lists them, with
what each does, in its
[docker-compose.yml](https://github.com/dgtlmoon/changedetection.io/blob/master/docker-compose.yml).

### HTTPS on port 5000

Set `SSL_CERT_FILE` and `SSL_PRIVKEY_FILE` to a certificate and its key,
mounted read-only and readable by 65532, and changedetection.io serves
HTTPS on 5000, and no plain HTTP. The health check then asks for the
login page over HTTPS, and accepts any certificate, since it asks
127.0.0.1, the container's own address.

## Local pages

changedetection.io refuses, by default, to watch an address that is not
on the public internet: loopback, private networks such as
`192.168.0.0/16`, link-local addresses and the other special-purpose
ranges. `ALLOW_IANA_RESTRICTED_ADDRESSES=true` lets it.

To watch a page on your own network through the browser, set it on
**both** containers: changedetection.io checks the address before it
asks the browser, and the browser checks it again, and refuses it
otherwise.

## What the app contacts on its own

- **Two example watches.** changedetection.io adds two watches to every
  new datastore, `https://news.ycombinator.com/` and
  `https://changedetection.io/CHANGELOG.txt`, and checks them at once, so
  a first start connects to both sites. Delete them from the watch list
  if you do not want them.
- **No version check.** The image turns it off, as
  [Settings](#settings) says.
- **No LLM price list fetched.** The LLM library changedetection.io uses,
  litellm, can fetch its list of model prices and limits from GitHub.
  The image sets `LITELLM_LOCAL_MODEL_COST_MAP=True`, so it uses the list
  built into it instead, which the image's build downloads from the same
  address, so the list is as new as the image. Because litellm's own
  setting wins, changedetection.io's `LITELLM_FETCH_PRICING_FROM_GITHUB=true`
  does not turn the fetch back on here; set
  `LITELLM_LOCAL_MODEL_COST_MAP=False` to have it.

Everything else it connects to is what you set up: the pages you watch,
their icons, your notification services, your proxies, an LLM service,
and the browser.

## Plugins

changedetection.io loads plugins, Python packages that add to what it
does. Upstream's image installs them at each start, from
`EXTRA_PACKAGES`. This image cannot install packages when it starts:
its root filesystem is read-only, and changedetection.io's venv has no
pip. The Python base ships pip, but nothing here runs it. The image
refuses to start when `EXTRA_PACKAGES` is set:

    divbast-changedetection: EXTRA_PACKAGES is not supported: build an image with your plugins as the README's "Plugins" section shows

Instead, build an image of your own, from this one, with the plugins in
it. Put this Containerfile in a folder with `plugins.txt` and any wheels
or source releases it names, then build it as its comment says. Its
first line belongs to it: BuildKit reads it there.

```dockerfile
# check=skip=InvalidDefaultArgInFrom
# Adds changedetection.io plugins to the image, in a new image of your own.
# Put this file in a folder with plugins.txt, which lists the packages to
# install: each pinned with ==, or a wheel or source release in this
# folder, and each with its --hash=sha256:. pip installs no package that
# plugins.txt does not list with its hash, and no file whose hash
# differs. The hashes cover the packages pip installs, and nothing a
# source release's build fetches, as the end of this comment says. Then
# build it, with PYTHON_DEV_IMAGE read from the image's label:
#
#   docker build -f Containerfile \
#     --build-arg PYTHON_DEV_IMAGE="$(docker image inspect --format \
#       '{{ index .Config.Labels "io.github.divbast.plugins.python-dev" }}' \
#       ghcr.io/divbast/changedetection:latest)" \
#     -t changedetection-with-plugins .
#
# PYTHON_DEV_IMAGE is Docker Hardened Images' Python -dev image, of the
# same release as the image's own Python: pull the image first, and log in
# to dhi.io to pull this one. pip runs there, against a copy of the
# image's own packages: a package the image already has is left as it is,
# and only what the image lacks is installed. A plugin that needs another
# version of a package the image has stops the build, because Python would
# load the image's version, not the plugin's. The plugins go to
# /opt/plugins, which the image's Python reads after its own packages.
#
# A wheel installs as it is. A source release is built here, and that
# takes more than its own hash covers: pip first fetches the release's
# build tools, such as setuptools, from PyPI, without checking any hash,
# and then runs the release's build code, during the build, with the
# network on.
ARG CHANGEDETECTION_IMAGE=ghcr.io/divbast/changedetection:latest
ARG PYTHON_DEV_IMAGE

FROM ${CHANGEDETECTION_IMAGE} AS app

FROM ${PYTHON_DEV_IMAGE} AS plugins
COPY --from=app /app/venv /app/venv
COPY . /plugins
WORKDIR /plugins
RUN ["python3", "-m", "pip", "--python", "/app/venv/bin/python", "install", "--no-cache-dir", "--require-hashes", "--prefix", "/opt/plugins", "-r", "plugins.txt"]
RUN --mount=type=bind,from=app,source=/app/venv,target=/image-venv python3 - <<'CHECK'
import glob, importlib.metadata, re, sys
def names(pattern):
    return {re.sub(r"[-_.]+", "-", d.metadata["Name"]).lower()
            for path in glob.glob(pattern) for d in importlib.metadata.distributions(path=[path])}
both = sorted(names("/image-venv/lib/python3*/site-packages") & names("/opt/plugins/lib/python3*/site-packages"))
if both:
    sys.exit("ERROR: the plugins need other versions of packages the image already has, "
             "which Python would not load: " + ", ".join(both)
             + ". Choose plugin versions that work with the image's own packages.")
CHECK

FROM ${CHANGEDETECTION_IMAGE}
COPY --from=plugins /opt/plugins/lib/python3*/site-packages/ /opt/plugins/
```

A line of `plugins.txt` looks like
`some-plugin==1.2.0 --hash=sha256:<the file's sha256>`. Build again
whenever you move to a new image, so the plugins meet its packages.

## Logs

The image's own lines start with `divbast-changedetection:`, and each
says what is wrong and what to do. It writes them when it refuses to
start, and exits 1:

- a token that is too short, both token variables set, or a token file
  it cannot read, or one with a carriage return or a byte-order mark;
- a `CHROMIUM_HOST`, `CHROMIUM_PORT` or `PORT` it cannot use;
- `EXTRA_PACKAGES` set, as [Plugins](#plugins) shows;
- no volume at `/datastore`, or one it cannot write, such as one
  changedetection.io's own image left, which root owns:

      divbast-changedetection: changedetection.io cannot write /datastore: give it, and everything in it, to uid 65532, the user the image runs changedetection.io as, for example with chown -R 65532:65532 on the host's directory: permission denied

With no browser set up, it writes one line at start and goes on:

    divbast-changedetection: no browser is set up, so pages are fetched without one. To use one, run the ghcr.io/divbast/chromium image and set CHROMIUM_TOKEN_FILE or CHROMIUM_TOKEN to its token, and CHROMIUM_HOST to its name if that is not chromium

Everything else in the log is changedetection.io's own, which
[The browser](#the-browser) says can hold the browser's token.

## Health

`divbast-changedetection health`, run inside the container, asks for
`/login` on 127.0.0.1, over HTTPS when `SSL_CERT_FILE` and
`SSL_PRIVKEY_FILE` are set, and reads the container's socket tables. The
login page answers 200 whether or not a password is set. It prints
nothing and exits 0 when the page answers 200 and port 5000 is listened
on, on every address. Otherwise it exits 1 with one line, such as:

    listen: 5000 is not listened on every address: changedetection.io listens on it only on loopback (127.0.0.1), so nothing outside the container reaches it. It must listen on every address: leave LISTEN_HOST unset, or set it to :: or 0.0.0.0, and restart the container

The image's `HEALTHCHECK` runs it every 30 seconds, with a timeout of 10
seconds, a start period of 60 seconds and 3 retries; Docker reads it.
Podman needs it as `--health-cmd`, as above, and Kubernetes as a probe.

## Stopping

On SIGTERM or SIGINT, `divbast-changedetection` passes one SIGTERM to
changedetection.io, which stops its workers and its web server, and then
exits 0. Every change changedetection.io makes is saved as it is made,
so a stop loses nothing it had finished. An idle container stopped in
under 1.3 seconds.

Most stops end like that. One case does not. When you stop the
container while changedetection.io is still fetching a page without the
browser, it waits for that fetch to finish before it stops. A site that
never answers keeps a fetch waiting 45 seconds, and changedetection.io
tries up to seven times, so that one stop could take about six minutes.
The image does not wait that long. If changedetection.io has not ended
8 seconds after the SIGTERM, the image stops it, and every process
under it, by force, and exits with code 137 instead of 0, with this
line:

    divbast-changedetection: changedetection.io did not stop within 8s

Exit code 137 here only means that the stop was forced. Nothing you
saved is lost; only the check that was waiting ends unfinished, and it
is made again at the watch's next check. Docker and Podman wait 10 seconds
before they kill a container, so their defaults leave the image time to
stop it itself.

## Differences from changedetection.io's own image

This image builds the releases upstream tags, from the same commit. It
differs from upstream's image in these ways:

- It runs as uid 65532, on a read-only root filesystem, with no
  capabilities and no new privileges. A datastore that upstream's image
  wrote is root's: give it to 65532 first, with
  `chown -R 65532:65532` on the host's folder, or the image refuses to
  start, saying so.
- It listens on `::`, which takes IPv4 and IPv6, where upstream's image
  listens on `0.0.0.0`. `LISTEN_HOST` still sets it.
- The version check is off, unless you set `DISABLE_VERSION_CHECK=false`.
- Plugins come by building an image of your own, as
  [Plugins](#plugins) shows. `EXTRA_PACKAGES` stops the start.
- It keeps OpenSSL's default security level. Upstream's image lowers it
  to level 1, so it can still talk to sites that offer only old ciphers;
  this image cannot watch those sites, and the watch shows the error.
- PyYAML runs on its own Python parser. Its faster C parser does not
  build against Docker Hardened Images' libyaml.
- OpenCV, which compares screenshots, is built from its source with the
  modules changedetection.io uses, `core`, `imgproc` and `imgcodecs`;
  `flann` and `geometry`, which OpenCV 5 builds those on; and
  `features`, without which the Python binding's typing stubs do not
  build. All are built against Docker
  Hardened Images' JPEG, PNG and zlib libraries, with no video support
  and no copies of other libraries.
- The browser is a separate image, with a token; see
  [The browser](#the-browser).
- It is built for amd64 and arm64.
- It runs Docker Hardened Images' Python, the release the Containerfile
  names (3.15), where upstream's image runs the older one its
  Dockerfile's `PYTHON_VERSION` names. A plugin's compiled wheel must be
  built for the image's Python; the plugin recipe builds it there.

## Base

The image is Docker Hardened Images' Python runtime on Debian 13, which
has no shell and no system package manager, as uid 65532. That image
ships pip, setuptools and wheel beside Python, and this one keeps them:
nothing here runs them, and changedetection.io's own packages are in a
venv of their own, with no pip in it. Every Python package is built
from its source release inside the build, with no network, against
Docker Hardened Images' libraries, except where a package ships
only pure Python, and tiktoken, whose source release carries no list of
the Rust code it builds with, and which comes as PyPI's compiled wheels
instead. Every package is locked by sha256 in `uv.lock`, and each file
is checked against it when it is downloaded. One file is not locked, on
purpose: litellm's list of model prices and limits, which the build
downloads from litellm's own address each time it runs and builds into
litellm, in place of the copy its release carries, so the image's list is
as new as the image. The build fails unless litellm loads it, and when it
holds fewer than half the models of the list litellm's release carries.
Playwright is built from its release tag, and runs its driver on Docker
Hardened Images' Node. `pdftohtml`, which reads PDF watches, comes from
divbast's own build of poppler. Every image the build uses is pinned by
tag and digest, and CI checks its signature before it builds.

The build checks what it made before the image takes it: every program
and library finds every library it needs, every package built from
source loads its compiled code, OpenCV holds the modules it should, and
every package's requirements are met. It also checks the image's
licences label, `org.opencontainers.image.licenses`, against the licence
of everything the image adds to its base, and fails if one is missing.
Each package's own licence files are in the image: the Python packages'
beside them, the other packages' in `/usr/share/doc`, and poppler's in
`/usr/local/share/doc/poppler`.

## Measured facts

Measured on arm64 (Apple Silicon, OrbStack), under Docker 29.8, by a
throwaway test with `/tmp` sampled every 10 ms; amd64 under emulation on
the same machine.

- **Image**: arm64, 1,275,160,092 bytes unpacked (1.28 GB), about
  305 MB compressed; amd64, about 314 MB compressed
- **`/tmp` peak**: 0 bytes while the app checked a 400-page PDF, took
  full-page screenshots of a 20,000-pixel page through the browser and
  compared two of them; 253 MiB restoring a backup of 250 MB that does
  not compress; 1,082 MiB restoring one that unpacks to 1,000 MB, at
  upstream's default limits
- **Stop**: SIGTERM to exit, idle, 0.87–1.13 s; just after a PDF and a
  restock check, 0.32–1.23 s. With a check still fetching a site that
  never answers, the image stopped it by force at 8.2 s, with 137; run
  without the image's PID 1, changedetection.io took 5 minutes 42 seconds
  to stop
- **amd64**, under emulation: the same `/tmp` peaks, 0 bytes for the
  PDF and screenshot work and 1,082 MiB for the 1,000 MB restore, with
  272 MiB for the 250 MB one; idle stops 0.51–0.59 s, stops just after
  checks 0.98–0.99 s, and the same forced stop at 8.2 s, with 137

## Tests

The acceptance suite runs the image under Docker and rootless Podman,
with no capabilities, no new privileges, a read-only root, uid 65532 and
`/tmp` at 2 GiB. Each test has a network of its own, with no route out,
and a small test program on it that answers as the watched website, as a
notification service, as a proxy, and as the sites changedetection.io
contacts on its own. The browser tests add the Chromium image, by
digest, run as its README says.

- The image and the data folder:
  - `TestContract`: divbast's shared checks of the confinement: no
    capability, no new privileges, a read-only root, uid 65532, the image's
    program as PID 1, no shell, no system package manager, 5000 the only
    port, no traffic out, and the health check
  - `TestImports`: every top-level module of every package in the app's
    venv imports, as the app runs, with no network; PyYAML's `_yaml`
    alone fails, as DHI's libyaml does not build it
  - `TestImageEnv`: the image sets `LITELLM_LOCAL_MODEL_COST_MAP=True`
    and `HF_XET_LOG_DEST=/dev/null`
  - `TestFirstStartEmptyDatastore`: on a new volume, the app starts,
    becomes healthy, says no browser is set up, and everything it writes
    is 65532's
  - `TestDatastoreReadOnlyMount`, `TestUpstreamDatastoreRefused`: a
    read-only datastore, or one root owns, as upstream's image leaves it,
    stops the start with its one line, and nothing in it changes
  - `TestExtraPackagesRefused`: `EXTRA_PACKAGES` stops the start
  - `TestVersionCheckOff`, `TestVersionCheckOn`: no version check is sent,
    unless `DISABLE_VERSION_CHECK=false`
  - `TestWebDriverURLStarts`: with `WEBDRIVER_URL` set, the app starts
  - `TestHTTPSOwnCert`: with `SSL_CERT_FILE` and `SSL_PRIVKEY_FILE`, the
    app serves HTTPS with that certificate, and the health check passes
  - `TestIPv4AndIPv6`: 5000 answers on the container's IPv4 and IPv6
    addresses
  - `TestStopNoZombies`: after checks that start other programs, no
    process is left as a zombie, and a stop exits 0
- What the app does:
  - `TestPlainWatchNotifies`: a changed page is seen, and a notification
    sent with the change
  - `TestPDFWatch`: a PDF's text is read, and a change in it seen
  - `TestPriceLocale`: a product's price shows as `1,234,567.89` in
    American English and `1.234.567,89` in German
  - `TestOldCiphersFail`: a site with only ciphers below OpenSSL's default
    level fails, with the reason shown, and the same site with a stronger
    key works
  - `TestAPIKey`, `TestMCPAuthenticated`: the API takes its key and
    refuses a wrong one; the MCP server takes its token
  - `TestBackupRestore`, `TestXLSXImport`: a backup restores into a new
    datastore; an `.xlsx` export imports
  - `TestHARRecord`: `HAR_UUID_RECORD` records a check's HAR file
- With the browser:
  - `TestPlaywrightFetchJS`, `TestPuppeteerFetch`: a page whose text a
    script writes is fetched through each of changedetection.io's two
    browser clients
  - `TestHeadfulFetch`: with `headful=true` in your own
    `PLAYWRIGHT_DRIVER_URL`, the browser runs with a window
  - `TestLocalPageNeedsBothVariables`: a page on the local network needs
    `ALLOW_IANA_RESTRICTED_ADDRESSES=true` on both containers
  - `TestBrowserSteps`: steps type into a form and click before the
    check
  - `TestVisualSelectorData`, `TestFullPageScreenshot`,
    `TestScreenshotDiff`: the visual selector's data, a screenshot of the
    whole page, and a change seen by comparing screenshots
  - `TestPerWatchProxyPlaywright`, `TestPerWatchProxyPuppeteer`: a
    watch's own proxy carries its page, through each client
- `TestPluginRecipe`: the recipe in [Plugins](#plugins), as it is, builds
  an image whose plugin runs; it refuses a package without its hash, one
  whose hash differs, and a plugin that needs another version of a
  package the image has

The build-stage checks have Go tests of their own, in `build/`, which run
each against made-up files and see each way it can fail fail.

## The pipeline

Three workflows, each a short caller of divbast/ci's reusable workflow of
the same purpose, at one pinned release of it:

- `build.yml` calls `app-check.yml` on every pull request, merge queue
  run, daily slot and button run: lint, the image built for amd64
  and arm64 once every image it builds from is verified, the acceptance
  suite against each under Docker and rootless Podman, and the scan. Its
  `required` job is the one check `main`'s ruleset requires. From the
  daily slot, at 23:07 UTC, and the button, on `main`, it then calls
  `app-publish.yml`, which publishes `ghcr.io/divbast/changedetection`
  when `main` moved since the published image.
- `renovate.yml` runs Renovate, scheduled every 6 hours from 00:25 UTC.
- `stall.yml`, daily at 00:31 UTC, fails, and GitHub emails you, when:
  - a Renovate pull request has been open more than 14 days, red for more
    than 24 hours since it opened, or pending for more than 24 hours since
    its last push;
  - Renovate has had no successful run in 48 hours;
  - 2 or more daily slots did not publish `main` as
    `ghcr.io/divbast/changedetection:latest`, or that image is private;
  - a dependency Renovate failed to look up has stayed on its Dependency
    Dashboard for 24 hours, or an update has waited there more than 7
    days, under Pending Status Checks or Awaiting Schedule;
  - a job both failed and passed on one commit.

### Dependency updates

Renovate opens a pull request for each pin that moves:

- a changedetection.io release, which moves its version and commit
  together, and in the same pull request writes `pyproject.toml` from its
  new requirements and has uv resolve `uv.lock` from it, keeping every
  version the new requirements allow. uv takes the newest release
  that fits. A new package with C code to build still waits for
  someone to name its compiled modules in the build's check, and one
  whose licence its metadata does not state as an SPDX expression for
  someone to read it;
- a Playwright release in the range changedetection.io asks for, which
  moves its driver, by version and sha512, with it;
- each Python package in `uv.lock`, by its own pull request, within the
  ranges `pyproject.toml` gives, and all of them once a week, by lock file
  maintenance;
- Docker Hardened Images' Python, both of its images in one pull
  request, and its Node, Go and package versions;
- the poppler build, the Chromium image the tests use, and divbast/ci,
  which divbast publishes. divbast/ci's pull request
  writes the Python project again with ci's new `divbast-pins`;
- the tools in `mise.toml`.

Each green update joins the merge queue of `main`, which tests it on top of
`main` and merges it with a squash, while the repository variable
`CHANGEDETECTION_AUTOMERGE` is `enabled`; any other value stops queueing
from the next run. Renovate rebases an open update only when it conflicts
with `main`, and a pull request that fails in the queue is marked red until
its next commit. A scheduled Renovate run rebuilds a failed Renovate pull
request, up to 3 times in 7 days, and then it waits for a person. To stop
the queueing:

    gh variable set CHANGEDETECTION_AUTOMERGE --body disabled

Three kinds wait for someone to approve them on the Dependency Dashboard
first: a new major of divbast/ci, a raise of `go.mod`'s `go` line, other
than one a new divbast/ci brings with it, and a new major of Docker
Hardened Images' Node, on which Playwright's driver runs. A new Node minor
or patch, or a new build of the same Node, merges like any other update.

### Renovate times

Each divbast repository schedules Renovate every 6 hours at a minute of its
own, so that GitHub's late batches do not start them together; the table
gives one of those times for each, in UTC. divbast/ci and
divbast/renovate-config come first, so that their releases land before the
others run. A new repository takes a time that is not in the table, after
the last one and before its own daily slot.

| Repository | Time (UTC) | Repository | Time (UTC) |
|---|---|---|---|
| ci | 16:05 | renovate-config | 16:12 |
| .github | 16:19 | infra | 16:26 |
| frankenphp | 16:33 | baikal | 16:40 |
| librespeed | 16:47 | oci-image-template | 16:54 |
| writefreely | 17:01 | sonarr | 17:08 |
| radarr | 17:15 | lidarr | 17:22 |
| prowlarr | 17:29 | sabnzbd | 17:36 |
| calibre | 17:43 | pisati | 17:50 |
| bazarr | 17:57 | native-tools | 18:04 |
| seerr | 18:11 | chromium | 18:18 |
| changedetection | 18:25 | | |

## Development

- `just setup` fetches divbast/ci into `.ci/` at the commit the workflows
  pin, then installs the pinned toolchain from `mise.toml`.
- `just build` builds the image, `localhost/changedetection:dev`, without
  verifying the images it builds from; `just ci-tools &&
  .ci/bin/divbast-verify-images` does, with `DHI_USERNAME` and `DHI_TOKEN`
  set.
- `just test` builds, then runs the acceptance suite against the image,
  under `ENGINE`, docker unless it says podman. The browser tests need
  the Chromium image `test/acceptance/testdata/images.Dockerfile` names,
  and the plugin test Docker Hardened Images' Python `-dev` image, so log
  in to dhi.io first.
- `just lint` runs every lint gate, and needs a running Docker daemon
  logged in to dhi.io, for `docker build --check`, and the network, for
  the Python project's check, which reads PyPI, GitHub, npm and
  crates.io.
- `go run ./cmd/divbast-ci-checkout`, then
  `go -C .ci run ./cmd/divbast-pins -C ..`, runs divbast/ci's
  `divbast-pins`, which writes `pyproject.toml` from
  `python/sources.toml`, has uv lock it into `uv.lock`, and writes what
  follows from the lock; with `-check` it writes nothing, and fails when
  any of them is out of date.
- `go run ./cmd/divbast-playwright` writes the Playwright driver's
  version and sha512 into the Containerfile, and moves Playwright into
  the range upstream's Dockerfile asks; with `-check` it writes nothing,
  and fails when they are out of date.
- `just scan` reads the published image with
  [skopeo](https://github.com/containers/skopeo), which must be on `PATH`;
  so must it for `just ci`.
- `just ci` runs every gate, the scan included. Run it before committing.

The recipes that call GitHub, pinact's and zizmor's, read a fine-grained
personal access token from `GITHUB_TOKEN`: divbast/ci's README says which,
and how to pass it.

## AI/LLM Disclosure

This project was developed with significant LLM involvement. Each git commit contains an `Assisted-by:` tag detailing the particular model/tool used.

## Licence

Copyright 2026 Aryan Ameri.

[BSD-2-Clause](LICENSES/BSD-2-Clause.txt)

This project is [REUSE](https://reuse.software/) compliant.
