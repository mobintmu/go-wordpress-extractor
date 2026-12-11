package fetch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"go-wordpress/internal/config"
	"go-wordpress/internal/diagnose"
	"go-wordpress/internal/siteconfig"
)

const (
	channel3LookupURL = "https://api.trychannel3.com/v1/lookup"
	channel3MaxBody   = 2 << 20
)

// Channel3Product models the lookup fields the extractor can represent.
type Channel3Product struct {
	Title                string              `json:"title"`
	Description          string              `json:"description"`
	Features             []string            `json:"key_features"`
	StructuredAttributes map[string][]string `json:"structured_attributes"`
	Images               []struct {
		URL  string `json:"url"`
		Main bool   `json:"is_main_image"`
	} `json:"images"`
	Offers []struct {
		Domain       string `json:"domain"`
		Availability string `json:"availability"`
		Price        struct {
			Current  json.Number `json:"price"`
			Regular  json.Number `json:"compare_at_price"`
			Currency string      `json:"currency"`
		} `json:"price"`
	} `json:"offers"`
}

// Channel3Fetcher resolves a merchant URL with one request to Channel3.
type Channel3Fetcher struct {
	client   *http.Client
	endpoint string
	settings config.Channel3Settings
	observe  func(status int, code string, elapsed time.Duration)

	mu        sync.Mutex
	nextStart time.Time
}

// NewChannel3Fetcher builds the opt-in Channel3 engine.
func NewChannel3Fetcher(opts Options, settings config.Channel3Settings, observe func(int, string, time.Duration)) *Channel3Fetcher {
	if !settings.Enabled {
		return nil
	}
	client := NewEgressClient(opts)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	endpoint := channel3LookupURL
	if opts.Channel3Endpoint != "" {
		endpoint = opts.Channel3Endpoint
	}
	return &Channel3Fetcher{client: client, endpoint: endpoint, settings: settings, observe: observe}
}

func (f *Channel3Fetcher) Name() string { return siteconfig.EngineChannel3 }

func (f *Channel3Fetcher) Fetch(ctx context.Context, site *siteconfig.Site, target *url.URL) (_ *Page, failure *diagnose.Failure) {
	page := &Page{RequestedURL: target.String(), Engine: f.Name()}
	if err := f.wait(ctx); err != nil {
		return page, deadline(ctx, "waiting for Channel3")
	}

	timeout := f.settings.Timeout
	if siteTimeout := site.Timeout(); siteTimeout > 0 {
		timeout = min(timeout, siteTimeout)
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	payload, err := json.Marshal(struct {
		URL           string `json:"url"`
		RealtimeFetch bool   `json:"realtime_fetch"`
	}{URL: target.String(), RealtimeFetch: site.Fetch.Channel3RealtimeFetch})
	if err != nil {
		return page, channel3Error(diagnose.Channel3ProviderError, "The Channel3 request could not be encoded.")
	}
	req, err := http.NewRequestWithContext(callCtx, http.MethodPost, f.endpoint, bytes.NewReader(payload))
	if err != nil {
		return page, channel3Error(diagnose.Channel3ProviderError, "The Channel3 request could not be created.")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-API-Key", f.settings.APIKey)

	start := time.Now()
	if f.observe != nil {
		defer func() {
			code := ""
			if failure != nil {
				code = failure.Code
			}
			f.observe(page.Status, code, time.Since(start))
		}()
	}
	page.Attempts = 1
	res, err := f.client.Do(req)
	if err != nil {
		return page, channel3RequestError(ctx, callCtx, err)
	}
	defer res.Body.Close()
	page.Status = res.StatusCode
	if retry := validRetryAfter(res.Header.Get("Retry-After")); retry != "" {
		page.Headers = http.Header{"Retry-After": {retry}}
	}
	if ctx.Err() != nil {
		return page, deadline(ctx, "querying Channel3")
	}
	if res.StatusCode != http.StatusOK {
		return page, channel3Status(res.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(res.Body, channel3MaxBody+1))
	if err != nil {
		return page, channel3RequestError(ctx, callCtx, err)
	}
	if len(body) > channel3MaxBody {
		return page, channel3Error(diagnose.Channel3ProviderError, "The Channel3 response exceeded 2 MiB.")
	}
	var response struct {
		Product *Channel3Product `json:"product"`
	}
	if err := json.Unmarshal(body, &response); err != nil || response.Product == nil {
		return page, channel3Error(diagnose.Channel3ProviderError, "Channel3 returned an invalid product response.")
	}
	if ctx.Err() != nil {
		return page, deadline(ctx, "reading the Channel3 response")
	}
	page.Channel3 = response.Product
	return page, nil
}

func (f *Channel3Fetcher) wait(ctx context.Context) error {
	for ctx.Err() == nil {
		f.mu.Lock()
		now := time.Now()
		delay := f.nextStart.Sub(now)
		if delay <= 0 {
			f.nextStart = now.Add(f.settings.MinInterval)
			f.mu.Unlock()
			return ctx.Err()
		}
		f.mu.Unlock()
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return ctx.Err()
}

func channel3Status(status int) *diagnose.Failure {
	code := diagnose.Channel3ProviderError
	switch status {
	case http.StatusUnauthorized:
		code = diagnose.Channel3AuthFailed
	case http.StatusPaymentRequired:
		code = diagnose.Channel3QuotaExceeded
	case http.StatusNotFound:
		code = diagnose.Channel3NoResult
	case http.StatusUnprocessableEntity:
		code = diagnose.Channel3URLRejected
	case http.StatusTooManyRequests:
		code = diagnose.Channel3RateLimited
	case http.StatusGatewayTimeout:
		code = diagnose.FetchTimeout
	}
	return diagnose.New(code, diagnose.ConfidenceHigh, "Channel3 returned HTTP %d.", status)
}

func channel3RequestError(ctx, callCtx context.Context, err error) *diagnose.Failure {
	if ctx.Err() != nil {
		return deadline(ctx, "querying Channel3")
	}
	if errors.Is(callCtx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return channel3Error(diagnose.FetchTimeout, "The Channel3 lookup timed out.")
	}
	return channel3Error(diagnose.Channel3ProviderError, "The Channel3 request or response transport failed.")
}

func channel3Error(code, message string) *diagnose.Failure {
	return diagnose.New(code, diagnose.ConfidenceHigh, "%s", message)
}

func validRetryAfter(raw string) string {
	value := strings.TrimSpace(raw)
	if _, err := strconv.ParseUint(value, 10, 64); err == nil {
		return value
	}
	if _, err := http.ParseTime(value); err == nil {
		return value
	}
	return ""
}
