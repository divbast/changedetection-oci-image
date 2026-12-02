// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/divbast/ci/harness"
)

// productPage is a shop's page for one product at price, in currency, in
// stock, as schema.org's JSON-LD says it, which the app's restock and
// price detection reads.
func productPage(price, currency string) []byte {
	return fmt.Appendf(nil, `<!doctype html><html><head><title>Divbast fixture product</title>
<script type="application/ld+json">{"@context": "https://schema.org", "@type": "Product", "name": "Divbast fixture product",
"offers": {"@type": "Offer", "price": %q, "priceCurrency": %q, "availability": "https://schema.org/InStock"}}</script>
</head><body><h1>Divbast fixture product</h1></body></html>
`, price, currency)
}

// priceLabel matches the price the watch list shows for a restock watch.
var priceLabel = regexp.MustCompile(`class="restock-label price"[^>]*>\s*([^<]*?)\s*<`)

// TestPriceLocale watches a product page with restock and price
// detection: the watch list shows its price as each visitor's language
// writes numbers, 1,234,567.89 to a visitor in American English and
// 1.234.567,89 to one in German, as their browser asks.
func TestPriceLocale(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	r := redacting(t)
	network := isolated(r, e)
	f := startFakes(r, e, image, network)
	f.put(r, "product.html", productPage("1234567.89", "EUR"))
	a := startApp(r, e, image, started{Network: network, Env: allowFakes})

	uuid := a.addWatch(siteURL("product.html"), map[string]any{"processor": "restock_diff"})
	w := a.checked(uuid)
	checks := harness.NewChecks(r)
	harness.Equal(checks, "the check works", "", failure(w.LastError))

	for _, tc := range []struct{ language, want string }{
		{"en-US", "1,234,567.89"},
		{"de-DE", "1.234.567,89"},
	} {
		page := a.page("/", http.Header{"Accept-Language": {tc.language}})
		var shown []string
		for _, m := range priceLabel.FindAllStringSubmatch(page, -1) {
			shown = append(shown, m[1])
		}
		checks.True("the watch list shows the price as "+tc.want+" to a visitor in "+tc.language,
			len(shown) == 1 && strings.Contains(shown[0], tc.want), fmt.Sprintf("%q", shown))
	}
}
