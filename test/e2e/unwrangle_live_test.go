package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/joho/godotenv"

	"go-wordpress/internal/fetch"
)

func TestUnwrangleLiveFergusonHome(t *testing.T) {
	if os.Getenv("UNWRANGLE_LIVE_TEST") != "1" {
		t.Skip("set UNWRANGLE_LIVE_TEST=1 to run the live Unwrangle lookup")
	}
	key := strings.TrimSpace(os.Getenv("UNWRANGLE_API_KEY"))
	if key == "" {
		key = strings.TrimSpace(os.Getenv("APP_UNWRANGLE_API_KEY"))
	}
	if key == "" {
		values, err := godotenv.Read(filepath.Join(repoRoot, ".env"))
		if err != nil && !os.IsNotExist(err) {
			t.Fatal("could not read the repository .env for the live test")
		}
		key = strings.TrimSpace(values["APP_UNWRANGLE_API_KEY"])
	}
	if key == "" {
		t.Fatal("set UNWRANGLE_API_KEY or add APP_UNWRANGLE_API_KEY to .env for the live test")
	}
	const target = "https://www.fergusonhome.com/kohler-k-2362-8/s560423?uid=165232"
	e := Start(t, Options{
		Env: map[string]string{
			"APP_UNWRANGLE_ENABLED": "true", "APP_UNWRANGLE_API_KEY": key,
			"APP_MAX_REQUEST_DURATION": "30s",
		},
		ExtraSites: map[string]map[string]any{"fergusonhome.com": unwrangleFergusonSite(t)},
		Fetch: func(opts *fetch.Options) {
			opts.Resolver = fetch.SystemResolver
			opts.AllowedNets = nil
		},
	})
	r := e.Post("/api/v1/extract/engine", e.Key, map[string]string{"engine": "unwrangle", "url": target})
	t.Logf("elapsed=%s, result=%s, provider status=%d", r.Elapsed, r.Str("status"), r.Int("evidence.unwrangle.http_status"))
	r.Success(t)
	if r.Str("source.engine") != "unwrangle" || r.At("source.site_contacted") != false ||
		r.Str("product.url") != target || !strings.Contains(strings.ToLower(r.Str("product.title")), "cimarron") {
		t.Fatalf("unexpected Ferguson Home product: %s", r)
	}
	if r.At("product.price.current") != nil && (r.Int("product.price.current") <= 0 || r.Str("product.price.currency") != "USD") {
		t.Fatal("expected a positive USD price in cents when the provider supplies one")
	}
	// The requested finish should yield at least one variant-specific value.
	if r.At("product.price.current") == nil && r.At("product.image_url") == nil && r.Str("product.price.state") == "unknown" {
		t.Fatal("the requested Ferguson Home finish yielded no variant fields")
	}
}
