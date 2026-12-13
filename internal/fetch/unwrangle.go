package fetch

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"go-wordpress/internal/config"
	"go-wordpress/internal/diagnose"
	"go-wordpress/internal/siteconfig"
)

const unwrangleURL = "https://data.unwrangle.com/api/getter/"
const unwrangleMaxBody = 2 << 20

// UnwrangleProduct models the Ferguson Home detail response.
type UnwrangleProduct struct {
	ID          int64  `json:"id"`
	URL         string `json:"url"`
	Name        string `json:"name"`
	Description string `json:"description"`
	UnwrangleOffer
	HasInStockVariants *bool `json:"has_in_stock_variants"`
	PriceRange         struct {
		Min      json.Number `json:"min"`
		HasRange bool        `json:"has_range"`
	} `json:"price_range"`
	Variants       []UnwrangleVariant       `json:"variants"`
	Specifications map[string]UnwrangleSpec `json:"specifications"`
	FeatureGroups  []struct {
		Name     string          `json:"name"`
		Features []UnwrangleSpec `json:"features"`
	} `json:"feature_groups"`
}

type UnwrangleOffer struct {
	Images   []string    `json:"images"`
	Price    json.Number `json:"price"`
	Currency string      `json:"currency"`
	InStock  *bool       `json:"in_stock"`
}

type UnwrangleVariant struct {
	ID int64 `json:"id"`
	UnwrangleOffer
}

type UnwrangleSpec struct {
	Name  string          `json:"name"`
	Value json.RawMessage `json:"value"`
	Units string          `json:"units"`
}

type UnwrangleFetcher struct {
	client   *http.Client
	endpoint string
	settings config.UnwrangleSettings
	observe  func(platform string, status int, code string, elapsed time.Duration)
}

func NewUnwrangleFetcher(opts Options, settings config.UnwrangleSettings, observe func(string, int, string, time.Duration)) *UnwrangleFetcher {
	if !settings.Enabled {
		return nil
	}
	client := NewEgressClient(opts)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	endpoint := unwrangleURL
	if opts.UnwrangleEndpoint != "" {
		endpoint = opts.UnwrangleEndpoint
	}
	return &UnwrangleFetcher{client: client, endpoint: endpoint, settings: settings, observe: observe}
}

func (f *UnwrangleFetcher) Name() string { return siteconfig.EngineUnwrangle }

func (f *UnwrangleFetcher) Fetch(ctx context.Context, site *siteconfig.Site, target *url.URL) (_ *Page, failure *diagnose.Failure) {
	page := &Page{RequestedURL: target.String(), Engine: f.Name()}
	platform := siteconfig.UnwranglePlatform(target.Hostname())
	if platform == "" || !site.HasDomain(target.Hostname()) {
		return page, diagnose.New(diagnose.UnwrangleUnsupportedSite, diagnose.ConfidenceHigh,
			"Unwrangle does not support this hostname for the selected site.")
	}

	timeout := f.settings.Timeout
	if siteTimeout := site.Timeout(); siteTimeout > 0 {
		timeout = min(timeout, siteTimeout)
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(callCtx, http.MethodGet, f.endpoint, nil)
	if err != nil {
		return page, diagnose.New(diagnose.UnwrangleProviderError, diagnose.ConfidenceHigh, "The Unwrangle request could not be created.")
	}
	merchant := *target
	merchant.RawQuery, merchant.ForceQuery = "", false
	merchant.Fragment, merchant.RawFragment = "", ""
	if uid := target.Query()["uid"]; len(uid) > 0 {
		merchant.RawQuery = url.Values{"uid": uid}.Encode()
	}
	req.URL.RawQuery = url.Values{"platform": {platform}, "url": {merchant.String()}}.Encode()
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Token "+f.settings.APIKey)

	start := time.Now()
	if f.observe != nil {
		defer func() {
			code := ""
			if failure != nil {
				code = failure.Code
			}
			f.observe(platform, page.Status, code, time.Since(start))
		}()
	}

	page.Attempts = 1
	res, err := f.client.Do(req)
	if err != nil {
		return page, unwrangleRequestFailure(ctx, callCtx, err)
	}
	defer res.Body.Close()
	page.Status = res.StatusCode
	if retry := validRetryAfter(res.Header.Get("Retry-After")); retry != "" {
		page.Headers = http.Header{"Retry-After": {retry}}
	}
	if callCtx.Err() != nil {
		return page, unwrangleRequestFailure(ctx, callCtx, callCtx.Err())
	}
	if res.StatusCode != http.StatusOK {
		return page, unwrangleStatus(res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, unwrangleMaxBody+1))
	if err != nil || callCtx.Err() != nil {
		return page, unwrangleRequestFailure(ctx, callCtx, err)
	}
	if len(body) > unwrangleMaxBody {
		return page, diagnose.New(diagnose.UnwrangleProviderError, diagnose.ConfidenceHigh, "The Unwrangle response exceeded 2 MiB.")
	}
	var response struct {
		Success     bool              `json:"success"`
		ResultCount *int              `json:"result_count"`
		Platform    string            `json:"platform"`
		Detail      *UnwrangleProduct `json:"detail"`
	}
	if json.Unmarshal(body, &response) != nil || !response.Success ||
		(response.Platform != "" && response.Platform != platform) {
		return page, diagnose.New(diagnose.UnwrangleProviderError, diagnose.ConfidenceHigh, "Unwrangle returned an invalid product response.")
	}
	if response.ResultCount != nil && *response.ResultCount == 0 {
		return page, diagnose.New(diagnose.UnwrangleNoResult, diagnose.ConfidenceHigh, "Unwrangle found no product for this URL.")
	}
	if product := response.Detail; product == nil || !matchesUnwrangleProduct(product, target, platform) {
		return page, diagnose.New(diagnose.UnwrangleProviderError, diagnose.ConfidenceHigh, "Unwrangle returned missing or mismatched product details.")
	}
	if callCtx.Err() != nil {
		return page, unwrangleRequestFailure(ctx, callCtx, callCtx.Err())
	}
	page.Unwrangle = response.Detail
	return page, nil
}

func matchesUnwrangleProduct(p *UnwrangleProduct, target *url.URL, platform string) bool {
	id, _ := strconv.ParseInt(strings.TrimPrefix(path.Base(target.Path), "s"), 10, 64)
	if p.ID != 0 && id != 0 && p.ID != id {
		return false
	}
	if p.URL != "" {
		u, err := url.Parse(p.URL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil ||
			siteconfig.UnwranglePlatform(u.Hostname()) != platform || path.Base(u.Path) != path.Base(target.Path) {
			return false
		}
	}
	return strings.TrimSpace(p.Name) != "" || strings.TrimSpace(p.Description) != "" ||
		len(p.Images) > 0 || p.Price != "" || p.PriceRange.HasRange ||
		p.HasInStockVariants != nil || len(p.Variants) > 0 ||
		len(p.Specifications) > 0 || len(p.FeatureGroups) > 0
}

func unwrangleStatus(status int) *diagnose.Failure {
	code := diagnose.UnwrangleProviderError
	switch status {
	case http.StatusBadRequest:
		code = diagnose.UnwrangleRequestRejected
	case http.StatusUnauthorized:
		code = diagnose.UnwrangleAuthFailed
	case http.StatusPaymentRequired:
		code = diagnose.UnwrangleQuotaExceeded
	case http.StatusForbidden:
		code = diagnose.UnwrangleAccessDenied
	case http.StatusTooManyRequests:
		code = diagnose.UnwrangleRateLimited
	}
	return diagnose.New(code, diagnose.ConfidenceHigh, "Unwrangle returned HTTP %d.", status)
}

func unwrangleRequestFailure(ctx, callCtx context.Context, err error) *diagnose.Failure {
	if ctx.Err() != nil {
		return deadline(ctx, "querying Unwrangle")
	}
	if errors.Is(callCtx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return diagnose.New(diagnose.FetchTimeout, diagnose.ConfidenceHigh, "The Unwrangle lookup timed out.")
	}
	return diagnose.New(diagnose.UnwrangleProviderError, diagnose.ConfidenceHigh, "The Unwrangle request or response transport failed.")
}
