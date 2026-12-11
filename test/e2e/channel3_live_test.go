package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go-wordpress/internal/fetch"
)

// TestChannel3Live drives the running extractor against the real provider.
func TestChannel3Live(t *testing.T) {
	if os.Getenv("CHANNEL3_LIVE_TEST") != "1" {
		t.Skip("set CHANNEL3_LIVE_TEST=1 to run live Channel3 lookups")
	}
	key := strings.TrimSpace(os.Getenv("CHANNEL3_API_KEY"))
	if key == "" {
		t.Fatal("set CHANNEL3_API_KEY for the live test")
	}
	cases := []struct {
		name     string
		domain   string
		target   string
		realtime bool
	}{
		{
			name: "FergusonHomePROFLOWhite", domain: "fergusonhome.com",
			target: "https://www.fergusonhome.com/proflo-pf1812u/s1078963?uid=2591004", realtime: true,
		},
		{
			name: "WestElmYamazaki", domain: "westelm.com",
			target: "https://www.westelm.com/products/yamazaki-sofa-back-console-table-w-shelf-d18054/",
		},
	}
	sites := make(map[string]map[string]any, len(cases))
	for _, tc := range cases {
		b, err := os.ReadFile(filepath.Join(repoRoot, "configs", "sites", tc.domain+".json"))
		must(t, err)
		var site map[string]any
		must(t, json.Unmarshal(b, &site))
		cfg := site["fetch"].(map[string]any)
		cfg["product_engines"] = map[string]string{tc.target: "channel3"}
		cfg["channel3_realtime_fetch"] = tc.realtime
		sites[tc.domain] = site
	}
	e := Start(t, Options{
		Env: map[string]string{
			"APP_CHANNEL3_ENABLED":     "true",
			"APP_CHANNEL3_API_KEY":     key,
			"APP_MAX_REQUEST_DURATION": "30s",
		},
		ExtraSites: sites,
		Fetch: func(opts *fetch.Options) {
			opts.Resolver = fetch.SystemResolver
			opts.AllowedNets = nil
		},
	})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := e.Extract(tc.target)
			t.Logf("realtime_fetch=%t, elapsed=%s, result=%s, provider status=%d",
				tc.realtime, r.Elapsed, r.Str("status"), r.Int("evidence.channel3.http_status"))
			r.Success(t)
			if r.Str("source.engine") != "channel3" {
				t.Fatalf("unexpected engine %q", r.Str("source.engine"))
			}
			if _, ok := r.At("product").(map[string]any); !ok {
				t.Fatal("expected a product object")
			}
		})
	}
}
