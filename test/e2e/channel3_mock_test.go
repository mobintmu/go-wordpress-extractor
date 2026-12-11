package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"go-wordpress/internal/apikey"
	"go-wordpress/internal/fetch"
)

const channel3MockDomain = "channel3-shop.test"

func channel3MockSite(products map[string]string) map[string]any {
	return map[string]any{
		"schema_version": 1,
		"site_id":        "channel3-shop",
		"version":        "1",
		"domains":        []string{channel3MockDomain},
		"fetch": map[string]any{
			"engine": "http", "product_engines": products,
			"delay_ms": 0, "respect_robots_txt": false,
		},
		"pages": map[string]any{"product": map[string]any{
			"match": []string{"^/product/"},
			"root":  "main",
			"fields": map[string]any{
				"title": map[string]any{"selector": "h1"},
			},
		}},
		"validation": map[string]any{"required_fields": []string{"title"}},
	}
}

func TestChannel3Mock(t *testing.T) {
	const key = "test-channel3-provider-key"
	var lookups, merchantRequests atomic.Int64
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/v1/lookup" {
			merchantRequests.Add(1)
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<html><body><main><h1>From the merchant</h1></main></body></html>")
			return
		}
		lookups.Add(1)
		if req.Method != http.MethodPost || req.Header.Get("Content-Type") != "application/json" || req.Header.Get("X-API-Key") != key {
			t.Error("Channel3 request must send POST with JSON and the provider key")
		}
		var payload struct {
			URL      string `json:"url"`
			Realtime *bool  `json:"realtime_fetch"`
		}
		if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
			t.Errorf("decode Channel3 request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if payload.Realtime == nil || *payload.Realtime {
			t.Error("the Channel3 request did not explicitly select catalog-only lookup")
		}
		target, err := url.Parse(payload.URL)
		if err != nil || target.Host != strings.Replace(req.Host, "127.0.0.1", channel3MockDomain, 1) {
			t.Errorf("unexpected lookup URL %q", payload.URL)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch target.Path {
		case "/product/variant":
			if uid := target.Query().Get("uid"); uid != "123" && uid != "456" {
				t.Errorf("lookup omitted the variant: %s", target)
			}
			fmt.Fprint(w, `{"product":{"title":"  Ceramic Sink  ","description":"White ceramic.",
				"key_features":["  Undermount  "],
				"images":[{"url":"https://images.example.com/side.jpg"},{"url":"https://images.example.com/main.jpg","is_main_image":true}],
				"structured_attributes":{"shape":["Rectangle"],"material":["Ceramic"]},
				"offers":[{"domain":"other.test","price":{"price":1,"currency":"USD"},"availability":"OutOfStock"},
					{"domain":"www.channel3-shop.test","price":{"price":156.66,"compare_at_price":180,"currency":"USD"},"availability":"InStock"}]}}`)
		case "/product/empty":
			fmt.Fprint(w, `{"product":{}}`)
		case "/product/miss":
			http.Error(w, key, http.StatusNotFound)
		case "/product/rate":
			w.Header().Set("Retry-After", "5")
			w.WriteHeader(http.StatusTooManyRequests)
		case "/product/timeout":
			<-req.Context().Done()
		case "/product/malformed":
			fmt.Fprint(w, `{"product":`)
		case "/product/null":
			fmt.Fprint(w, `{"product":null}`)
		case "/product/oversized":
			fmt.Fprint(w, strings.Repeat(" ", (2<<20)+1))
		case "/product/redirect":
			http.Redirect(w, req, "/unexpected-fallback", http.StatusTemporaryRedirect)
		default:
			t.Errorf("unexpected lookup URL %q", payload.URL)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(provider.Close)
	merchantURL := strings.Replace(provider.URL, "127.0.0.1", channel3MockDomain, 1)
	target := func(path string) string { return merchantURL + "/product/" + path }
	products := map[string]string{
		strings.Replace(target("variant?uid=123"), channel3MockDomain, strings.ToUpper(channel3MockDomain), 1) + "#details": "channel3",
		target("variant?uid=456"): "http",
	}
	for _, path := range []string{"empty", "miss", "rate", "timeout", "malformed", "null", "oversized", "redirect"} {
		products[target(path)] = "channel3"
	}
	e := Start(t, Options{
		Env: map[string]string{
			"APP_CHANNEL3_ENABLED":         "true",
			"APP_CHANNEL3_API_KEY":         key,
			"APP_CHANNEL3_TIMEOUT":         "500ms",
			"APP_CHANNEL3_MIN_INTERVAL_MS": "0",
			"APP_PROXY_HOST":               "",
			"APP_PROXY_PORT":               "",
		},
		ExtraSites: map[string]map[string]any{channel3MockDomain: channel3MockSite(products)},
		Fetch: func(opts *fetch.Options) {
			opts.Channel3Endpoint = provider.URL + "/v1/lookup"
		},
	})

	t.Run("maps the provider's optional fields", func(t *testing.T) {
		r := e.Extract(target("variant?uid=123"))
		r.Success(t)
		wantStr(t, r, map[string]string{
			"source.engine": "channel3", "product.title": "Ceramic Sink",
			"product.url": target("variant?uid=123"), "product.description": "White ceramic.",
			"product.image_url":      "https://images.example.com/main.jpg",
			"product.price.currency": "USD", "product.price.state": "available",
			"product.specs.0.name": "material", "product.features.0": "Undermount",
			"completeness": "full",
		})
		if r.At("source.site_contacted") != false || r.Int("product.price.current") != 15666 || r.Int("product.price.regular") != 18000 {
			t.Errorf("unexpected source or price: %s", r)
		}
	})

	t.Run("routes another variant of the same product to HTTP", func(t *testing.T) {
		before := lookups.Load()
		r := e.Extract(target("variant?uid=456"))
		r.Success(t)
		wantStr(t, r, map[string]string{"source.engine": "http", "product.title": "From the merchant"})
		if lookups.Load() != before || merchantRequests.Load() != 1 {
			t.Fatal("the HTTP product must only contact the merchant")
		}
	})

	t.Run("empty product is a partial success", func(t *testing.T) {
		r := e.Extract(target("empty"))
		r.Success(t)
		wantStr(t, r, map[string]string{
			"product.url": target("empty"), "product.price.state": "unknown", "completeness": "partial",
		})
		missing, _ := r.At("unavailable_fields").([]any)
		if len(missing) != 6 || r.At("product.price.current") != nil || r.Has("product.price.currency") {
			t.Fatalf("unexpected missing fields or price: %s", r)
		}
		for _, field := range missing {
			if field.(map[string]any)["reason"] != "NOT_IN_CHANNEL3_RESPONSE" {
				t.Errorf("unexpected missing-field reason: %v", field)
			}
		}
	})

	for _, failure := range []struct {
		path, code, owner string
		retryable         bool
		status            int64
	}{
		{"miss", "CHANNEL3_NO_RESULT", "source_site", false, 404},
		{"rate", "CHANNEL3_RATE_LIMITED", "service", true, 429},
		{"timeout", "FETCH_TIMEOUT", "source_site", true, 0},
		{"malformed", "CHANNEL3_PROVIDER_ERROR", "service", true, 200},
		{"null", "CHANNEL3_PROVIDER_ERROR", "service", true, 200},
		{"oversized", "CHANNEL3_PROVIDER_ERROR", "service", true, 200},
		{"redirect", "CHANNEL3_PROVIDER_ERROR", "service", true, 307},
	} {
		t.Run(failure.path, func(t *testing.T) {
			beforeLookup, beforeMerchant := lookups.Load(), merchantRequests.Load()
			r := e.Extract(target(failure.path))
			r.Failed(t, failure.code, "fetch", failure.owner, failure.retryable)
			wantStr(t, r, map[string]string{"source.engine": "channel3"})
			statusMatches := !r.Has("evidence.channel3.http_status")
			if failure.status != 0 {
				statusMatches = r.Int("evidence.channel3.http_status") == failure.status
			}
			if r.Int("evidence.channel3.attempts") != 1 || !statusMatches {
				t.Errorf("unexpected provider evidence: %s", r)
			}
			if failure.status == 429 && r.Str("evidence.channel3.retry_after") != "5" {
				t.Errorf("missing Retry-After: %s", r)
			}
			if lookups.Load() != beforeLookup+1 || merchantRequests.Load() != beforeMerchant {
				t.Error("the failure should use one provider request without contacting the merchant")
			}
			if strings.Contains(string(r.Raw), key) || r.Has("evidence.html_sample") {
				t.Fatal("the response exposed provider content")
			}
		})
	}

	r := e.Get("/metrics?format=prometheus", map[string]string{apikey.HeaderName: e.Key})
	if !strings.Contains(string(r.Raw), `extract_channel3_lookup_duration_seconds_count{status="429",code="CHANNEL3_RATE_LIMITED"} 1`) {
		t.Error("missing the Channel3 rate-limit metric")
	}

	t.Run("request engine overrides the site and product settings", func(t *testing.T) {
		const path = "/api/v1/extract/engine"
		selected := e.Post(path, e.Key, map[string]string{
			"url": target("variant?uid=456"), "engine": "channel3", "request_id": "select-channel3",
		})
		selected.Success(t)
		wantStr(t, selected, map[string]string{
			"source.engine": "channel3", "product.title": "Ceramic Sink", "request_id": "select-channel3",
		})

		body := map[string]string{"url": target("variant?uid=123")}
		defaulted := e.Post(path, e.Key, body)
		defaulted.Success(t)
		wantStr(t, defaulted, map[string]string{"source.engine": "http", "product.title": "From the merchant"})

		body["engine"] = "http"
		original := e.Post("/api/v1/extract", e.Key, body)
		original.Success(t)
		wantStr(t, original, map[string]string{"source.engine": "channel3"})
	})
}

func TestChannel3Disabled(t *testing.T) {
	target := "https://" + channel3MockDomain + "/product/channel3"
	e := Start(t, Options{
		Env: map[string]string{"APP_CHANNEL3_ENABLED": "false"},
		ExtraSites: map[string]map[string]any{
			channel3MockDomain: channel3MockSite(map[string]string{target: "channel3"}),
		},
	})
	e.Extract(target).Failed(t, "ENGINE_UNAVAILABLE", "fetch", "service", true)
	const path = "/api/v1/extract/engine"
	body := map[string]string{"url": target, "engine": "channel3"}
	for _, key := range []string{"", e.Revoked, e.Expired} {
		e.Post(path, key, body).APIError(t, http.StatusUnauthorized, "UNAUTHORIZED")
	}
	e.Post(path, e.Key, body).Failed(t, "ENGINE_UNAVAILABLE", "fetch", "service", true)
	body["engine"] = "unsupported"
	e.Post(path, e.Key, body).APIError(t, http.StatusBadRequest, "INVALID_REQUEST")
	if e.Shop.TotalHits() != 0 {
		t.Fatal("the disabled selection should not contact the merchant")
	}
}
