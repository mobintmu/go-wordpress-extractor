package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"go-wordpress/internal/fetch"
)

const unwrangleDuravit = "https://www.fergusonhome.com/duravit-030549-0hole/s1666394"

func unwrangleFergusonSite(t *testing.T) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repoRoot, "configs", "sites", "fergusonhome.com.json"))
	must(t, err)
	var site map[string]any
	must(t, json.Unmarshal(raw, &site))
	return site
}

func TestUnwrangleSiteWideRouting(t *testing.T) {
	const key = "test-unwrangle-file-key"
	const target = "https://fergusonhome.com/duravit-030549-0hole/s1666394"
	var calls atomic.Int64
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Query().Get("url") != target || r.URL.Query().Get("platform") != "fergusonhome_detail" ||
			r.Header.Get("Authorization") != "Token "+key {
			t.Error("expected the Ferguson Home apex URL and the file credential")
		}
		fmt.Fprint(w, `{"success":true,"result_count":1,"detail":{"id":1666394,"name":"Duravit Starck 3 Sink"}}`)
	}))
	t.Cleanup(provider.Close)
	keyFile := filepath.Join(t.TempDir(), "unwrangle-key")
	must(t, os.WriteFile(keyFile, []byte(key+"\n"), 0o600))
	options := func(enabled string) Options {
		site := unwrangleFergusonSite(t)
		site["fetch"] = map[string]any{"engine": "unwrangle"}
		site["pages"] = map[string]any{"product": map[string]any{"match": []string{`^/[^/]+/s[0-9]+$`}}}
		return Options{
			Env: map[string]string{
				"APP_UNWRANGLE_ENABLED": enabled, "APP_UNWRANGLE_API_KEY": "", "APP_UNWRANGLE_API_KEY_FILE": keyFile,
				"APP_PROXY_HOST": "", "APP_PROXY_PORT": "",
			},
			ExtraSites: map[string]map[string]any{"fergusonhome.com": site},
			Fetch:      func(opts *fetch.Options) { opts.UnwrangleEndpoint = provider.URL + "/api/getter/" },
		}
	}
	t.Run("disabled", func(t *testing.T) {
		e := Start(t, options("false"))
		e.Extract(target).Failed(t, "ENGINE_UNAVAILABLE", "fetch", "service", true)
		if calls.Load() != 0 {
			t.Fatal("the disabled engine contacted Unwrangle")
		}
	})
	t.Run("enabled", func(t *testing.T) {
		e := Start(t, options("true"))
		r := e.Extract(target)
		r.Success(t)
		wantStr(t, r, map[string]string{
			"source.engine": "unwrangle", "product.url": target, "product.title": "Duravit Starck 3 Sink",
		})
		if calls.Load() != 1 {
			t.Fatalf("expected one upstream lookup, got %d", calls.Load())
		}
	})
}

func TestUnwrangleMockDuravit(t *testing.T) {
	const key = "test-unwrangle-key"
	var calls atomic.Int64
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		query := r.URL.Query()
		if r.Method != http.MethodGet || r.URL.Path != "/api/getter/" ||
			r.Header.Get("Authorization") != "Token "+key || query.Has("api_key") || query.Get("platform") != "fergusonhome_detail" {
			t.Error("unexpected Unwrangle request contract")
		}
		w.Header().Set("Content-Type", "application/json")
		switch query.Get("url") {
		case unwrangleDuravit + "?uid=408":
			<-r.Context().Done()
			return
		case unwrangleDuravit + "?uid=429":
			w.Header().Set("Retry-After", "5")
			http.Error(w, "provider response "+key, http.StatusTooManyRequests)
			return
		case unwrangleDuravit + "?uid=400":
			w.WriteHeader(http.StatusBadRequest)
			return
		case unwrangleDuravit + "?uid=401":
			w.WriteHeader(http.StatusUnauthorized)
			return
		case unwrangleDuravit + "?uid=402":
			w.WriteHeader(http.StatusPaymentRequired)
			return
		case unwrangleDuravit + "?uid=403":
			http.Error(w, "provider response "+key, http.StatusForbidden)
			return
		case unwrangleDuravit + "?uid=404":
			fmt.Fprint(w, `{"success":true,"result_count":0}`)
			return
		case unwrangleDuravit + "?uid=504":
			w.WriteHeader(http.StatusGatewayTimeout)
			return
		case unwrangleDuravit + "?uid=500":
			fmt.Fprint(w, `{"success":true,"detail":{"id":42,"name":"Wrong product"}}`)
			return
		case unwrangleDuravit + "?uid=501":
			fmt.Fprint(w, `{"success":true,"detail":`)
			return
		case unwrangleDuravit + "?uid=502":
			fmt.Fprint(w, strings.Repeat(" ", (2<<20)+1))
			return
		case unwrangleDuravit, unwrangleDuravit + "?uid=42", unwrangleDuravit + "?uid=99":
		default:
			t.Error("unexpected Unwrangle target URL")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, `{"success":true,"platform":"fergusonhome_detail","result_count":1,"detail":{
			"id":1666394,"name":"Duravit Starck 3 Sink","description":"<p>Undermount &amp; white.</p><script>hidden</script>",
			"price":180,"currency":"USD","price_range":{"min":156.66,"has_range":true},"has_in_stock_variants":true,
			"feature_groups":[{"name":"Dimensions","features":[{"name":"Width","value":17.5,"units":"in."}]}],
			"variants":[{"id":42,"price":179.99,"currency":"USD","in_stock":false,"images":["https://images.example.com/finish.jpg"]}]
		}}`)
	}))
	t.Cleanup(provider.Close)
	site := unwrangleFergusonSite(t)
	site["fetch"].(map[string]any)["product_engines"] = map[string]string{unwrangleDuravit: "unwrangle"}
	e := Start(t, Options{
		Env: map[string]string{
			"APP_UNWRANGLE_ENABLED": "true", "APP_UNWRANGLE_API_KEY": key,
			"APP_AI_CRAWLER_ENABLED": "false", "APP_DEFAULT_ENGINE": "none",
			"APP_UNWRANGLE_TIMEOUT": "2s", "APP_PROXY_HOST": "", "APP_PROXY_PORT": "",
		},
		ExtraSites: map[string]map[string]any{"fergusonhome.com": site},
		Fetch:      func(opts *fetch.Options) { opts.UnwrangleEndpoint = provider.URL + "/api/getter/" },
	})
	explicit := func(target string) *Result {
		return e.Post("/api/v1/extract/engine", e.Key, map[string]string{"url": target, "engine": "unwrangle"})
	}
	e.Extract(unwrangleDuravit+"?uid=42").Failed(t, "ENGINE_UNAVAILABLE", "fetch", "service", true)
	explicit("https://www.fergusonhome.com.example.org/s1666394").Failed(t, "UNWRANGLE_UNSUPPORTED_SITE", "config", "client", false)
	explicit("https://www.fergusonhome.com/sinks/c123").Failed(t, "NOT_PRODUCT_URL", "config", "client", false)
	if calls.Load() != 0 {
		t.Fatal("rejected and unselected requests reached Unwrangle")
	}
	r := e.Extract(unwrangleDuravit)
	r.Success(t)
	wantStr(t, r, map[string]string{
		"product.title": "Duravit Starck 3 Sink", "product.url": unwrangleDuravit,
		"product.description": "Undermount & white.", "product.price.currency": "USD",
		"product.price.state": "available", "source.engine": "unwrangle", "completeness": "partial",
	})
	specs, ok := r.At("product.specs").([]any)
	if calls.Load() != 1 || r.At("source.site_contacted") != false || r.Int("product.price.current") != 15666 ||
		r.At("product.image_url") != nil || !ok || len(specs) != 1 || m(specs[0])["value"] != "17.5 in." ||
		!bytes.Contains(r.Raw, []byte("NOT_IN_UNWRANGLE_RESPONSE")) {
		t.Fatalf("unexpected Duravit extraction: %s", r)
	}

	r = explicit(unwrangleDuravit + "?uid=42&tracking=private")
	r.Success(t)
	if r.Str("product.image_url") != "https://images.example.com/finish.jpg" ||
		r.Int("product.price.current") != 17999 || r.Str("product.price.state") != "out_of_stock" {
		t.Fatalf("unexpected variant extraction: %s", r)
	}

	r = explicit(unwrangleDuravit + "?uid=99")
	r.Success(t)
	if r.At("product.price.current") != nil || r.At("product.image_url") != nil || r.Str("product.price.state") != "unknown" {
		t.Fatalf("unmatched variant used listing values: %s", r)
	}

	r = explicit(unwrangleDuravit + "?uid=429&secret=private")
	r.Failed(t, "UNWRANGLE_RATE_LIMITED", "fetch", "service", true)
	if r.Int("evidence.unwrangle.http_status") != 429 || r.Str("evidence.unwrangle.retry_after") != "5" ||
		r.Int("evidence.unwrangle.attempts") != 1 || r.Str("evidence.failed_url") != unwrangleDuravit ||
		bytes.Contains(r.Raw, []byte(key)) || bytes.Contains(r.Raw, []byte("provider response")) {
		t.Fatalf("unexpected provider failure evidence: %s", r)
	}
	explicit(unwrangleDuravit+"?uid=400").Failed(t, "UNWRANGLE_REQUEST_REJECTED", "fetch", "client", false)
	explicit(unwrangleDuravit+"?uid=401").Failed(t, "UNWRANGLE_AUTH_FAILED", "fetch", "service", false)
	explicit(unwrangleDuravit+"?uid=402").Failed(t, "UNWRANGLE_QUOTA_EXCEEDED", "fetch", "service", false)
	explicit(unwrangleDuravit+"?uid=408").Failed(t, "FETCH_TIMEOUT", "fetch", "source_site", true)
	explicit(unwrangleDuravit+"?uid=403").Failed(t, "UNWRANGLE_ACCESS_DENIED", "fetch", "service", false)
	explicit(unwrangleDuravit+"?uid=404").Failed(t, "UNWRANGLE_NO_RESULT", "fetch", "source_site", false)
	for _, uid := range []string{"500", "501", "502", "504"} {
		explicit(unwrangleDuravit+"?uid="+uid).Failed(t, "UNWRANGLE_PROVIDER_ERROR", "fetch", "service", true)
	}
}
