// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"bytes"
	"compress/zlib"
	"encoding/json"
	"fmt"
	img "image"
	_ "image/jpeg" // the app may keep a screenshot as JPEG, under its .png name
	_ "image/png"  // or as PNG
	"io"
	"net/http"
	"regexp"
	"strconv"
	"testing"

	"github.com/divbast/ci/harness"
)

// The box on boxPage: where it is, and its size, in CSS pixels.
const (
	boxID                                = "divbast-box"
	boxLeft, boxTop, boxWidth, boxHeight = 40, 120, 300, 200
	pageHeight                           = 4000
	bottomText                           = "The bottom of the page"
)

// boxPage is a page of the fakes' site, pageHeight pixels tall, with one
// box in colour at a fixed place, and a line of text at its foot.
func boxPage(colour string) []byte {
	return fmt.Appendf(nil, `<!doctype html><html><head><title>Divbast fixture</title>
<style>html, body { margin: 0; padding: 0; background: #fff; }</style></head>
<body style="height: %dpx; position: relative">
<div id="%s" style="position: absolute; left: %dpx; top: %dpx; width: %dpx; height: %dpx; background: %s">A box</div>
<p style="position: absolute; left: 0; top: %dpx; margin: 0">%s</p>
</body></html>
`, pageHeight, boxID, boxLeft, boxTop, boxWidth, boxHeight, colour, pageHeight-40, bottomText)
}

// element is one element the visual selector's data places on the page,
// with the selector the edit page sets as the watch's filter when a user
// clicks it: an element with an id is selected by that id.
type element struct {
	XPath  string `json:"xpath"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Left   int    `json:"left"`
	Top    int    `json:"top"`
}

// TestVisualSelectorData watches boxPage with the browser, then asks the
// app for the visual selector's data, as its edit page does to let a user
// pick what to watch by clicking on the screenshot: the box is there,
// selected by its id, at its place and size.
func TestVisualSelectorData(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	r := redacting(t)
	b := startBrowsing(r, e, image, allowBoth(nil))
	b.f.put(r, "box.html", boxPage("#c00"))
	uuid := b.a.addWatch(siteURL("box.html"), inBrowser)
	w := b.a.checked(uuid)
	checks := harness.NewChecks(r)
	harness.Equal(checks, "the check works", "", failure(w.LastError))

	got := b.a.do(http.MethodGet, "/static/visual_selector_data/"+uuid, nil, nil)
	if got.Status != http.StatusOK {
		r.Fatalf("GET /static/visual_selector_data/%s answered %d: %s", uuid, got.Status, harness.Clip(string(got.Body)))
	}
	harness.Equal(checks, "it is deflated JSON, as the edit page reads it", "deflate", got.Header.Get("Content-Encoding"))
	zr, err := zlib.NewReader(bytes.NewReader(got.Body))
	if err != nil {
		r.Fatal(err)
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		r.Fatal(err)
	}
	var data struct {
		SizePos      []element `json:"size_pos"`
		BrowserWidth int       `json:"browser_width"`
	}
	if err = json.Unmarshal(raw, &data); err != nil {
		r.Fatalf("the visual selector's data is no JSON: %v: %s", err, harness.Clip(string(raw)))
	}
	checks.True("it gives the browser's width", data.BrowserWidth > 0, strconv.Itoa(data.BrowserWidth))
	want := element{XPath: "#" + boxID, Width: boxWidth, Height: boxHeight, Left: boxLeft, Top: boxTop}
	var found []element
	for _, el := range data.SizePos {
		if el.XPath == want.XPath {
			found = append(found, el)
		}
	}
	harness.Equal(checks, "it places the box once, by its id, where the page puts it", fmt.Sprint([]element{want}), fmt.Sprint(found))
}

// screenshotSize returns the width and height of the watch uuid's last
// screenshot, as the app serves it to its pages.
func screenshotSize(r *redactor, a *app, uuid string) (width, height int) {
	r.Helper()
	got := a.do(http.MethodGet, "/static/screenshot/"+uuid, nil, nil)
	if got.Status != http.StatusOK {
		r.Fatalf("GET /static/screenshot/%s answered %d: %s", uuid, got.Status, harness.Clip(string(got.Body)))
	}
	cfg, format, err := img.DecodeConfig(bytes.NewReader(got.Body))
	if err != nil {
		r.Fatalf("the screenshot is no PNG or JPEG: %v", err)
	}
	r.Logf("the screenshot is a %s, %d by %d", format, cfg.Width, cfg.Height)
	return cfg.Width, cfg.Height
}

// TestFullPageScreenshot watches boxPage with the browser: the app keeps
// a screenshot of the whole page, from its top to its foot, not of the
// window alone, and serves it.
func TestFullPageScreenshot(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	r := redacting(t)
	b := startBrowsing(r, e, image, allowBoth(nil))
	b.f.put(r, "tall.html", boxPage("#c00"))
	uuid := b.a.addWatch(siteURL("tall.html"), inBrowser)
	w := b.a.checked(uuid)
	checks := harness.NewChecks(r)
	harness.Equal(checks, "the check works", "", failure(w.LastError))
	if w.HistoryN > 0 {
		harness.Contains(r, "the snapshot reaches the page's foot", bottomText, b.a.latest(uuid))
	}
	width, height := screenshotSize(r, b.a, uuid)
	checks.True("the screenshot is wider than the box", width > boxLeft+boxWidth, strconv.Itoa(width))
	checks.True(fmt.Sprintf("the screenshot is the whole page, %d pixels tall at least", pageHeight),
		height >= pageHeight, strconv.Itoa(height))
}

// opencvResult is the line the app's OpenCV comparison prints with how
// much of the screenshot changed.
var opencvResult = regexp.MustCompile(`\[Parent\] Result received: ([0-9.]+)%`)

// TestScreenshotDiff watches boxPage with the browser and the app's
// screenshot comparison, which compares each screenshot with the last
// one with OpenCV: the box changes colour, and the app finds the change,
// keeps the new screenshot, and logs how much of it changed.
func TestScreenshotDiff(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	r := redacting(t)
	b := startBrowsing(r, e, image, allowBoth(nil))
	b.f.put(r, "visual.html", boxPage("#c00"))
	uuid := b.a.addWatch(siteURL("visual.html"), map[string]any{
		"fetch_backend": "html_webdriver",
		"processor":     "image_ssim_diff",
	})
	first := b.a.snapshots(uuid, 1)
	checks := harness.NewChecks(r)
	harness.Equal(checks, "the first check works", "", failure(first.LastError))
	harness.Equal(checks, "the watch compares screenshots", "image_ssim_diff", first.Processor)

	b.f.put(r, "visual.html", boxPage("#00c"))
	b.a.recheck(uuid)
	second := b.a.snapshots(uuid, 2)
	harness.Equal(checks, "the second check works", "", failure(second.LastError))
	line, err := untilLogged(r.Context(), b.a.C, checkWithin, opencvResult.MatchString)
	if err != nil {
		r.Fatalf("the app never logged an OpenCV comparison: %v", err)
	}
	pct, err := strconv.ParseFloat(opencvResult.FindStringSubmatch(line)[1], 64)
	if err != nil {
		r.Fatal(err)
	}
	checks.True("OpenCV finds part of the screenshot changed", pct > 0, line)
	harness.LogContains(r, b.a.C, "the app calls it a change", "Change detected using OpenCV!")
}
