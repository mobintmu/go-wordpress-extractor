package extract

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go-wordpress/internal/apikey"
	"go-wordpress/internal/config"
	"go-wordpress/internal/limiter"
	"go-wordpress/internal/metrics"
	"go-wordpress/internal/server/drain"
	"go-wordpress/internal/siteconfig"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// Request limits.
const (
	MaxBodyBytes     = 1 << 20
	MaxURLLength     = siteconfig.MaxURLLength
	MaxRequestIDSize = 128
)

// API error codes for non-200 responses.
const (
	CodeInvalidRequest  = "INVALID_REQUEST"
	CodeInvalidURL      = "INVALID_URL"
	CodeTooManyRequests = "TOO_MANY_REQUESTS"
	CodeShuttingDown    = "SHUTTING_DOWN"
)

// APIError is the body of 400, 401, 429, and 503 responses.
type APIError struct {
	Code    string `json:"code" binding:"required" example:"INVALID_URL"`
	Message string `json:"message" binding:"required" example:"The url must be an absolute http or https URL."`
} //@name ApiError

// Handler serves POST /api/v1/extract.
type Handler struct {
	svc     *Service
	limiter *limiter.Limiter
	metrics *metrics.Metrics
	drain   *drain.State
	cfg     *config.Config
	log     *zap.Logger
}

// NewHandler builds the handler.
func NewHandler(svc *Service, lim *limiter.Limiter, m *metrics.Metrics, d *drain.State, cfg *config.Config, log *zap.Logger) *Handler {
	m.SetActive(lim.Active)
	return &Handler{svc: svc, limiter: lim, metrics: m, drain: d, cfg: cfg, log: log}
}

func (h *Handler) reject(c *gin.Context, log *zap.Logger, status int, code, msg, reason string) {
	h.metrics.Reject(reason)
	c.AbortWithStatusJSON(status, APIError{Code: code, Message: msg})
	log.Info("extraction rejected", zap.String("outcome", "rejected"), zap.Int("http_status", status),
		zap.String("code", code), zap.String("reason", reason))
}

// Handle godoc
//
//	@Summary		Extract one product from a product page
//	@Description	Fetches one product page and returns the product (status success) or the root cause with evidence (status failed).
//	@Description	Both results return HTTP 200, so clients must read the status field. Only error.code HTTP_NOT_FOUND means the product is gone.
//	@Description	Each request responds within APP_MAX_REQUEST_DURATION (3 minutes); set the client timeout to 190 seconds.
//	@Description
//	@Description	**Try it out:** click Authorize and enter a client key (gwp_...), pick a site under Examples above the request body, then click Execute.
//	@Description	Each example's note says which engine and settings the site needs. If a call returns HTTP_NOT_FOUND, the sample product was removed; use a current product URL from the same site.
//	@Description
//	@Description	[Choose an engine and try its request example](#/Extraction/post_api_v1_extract_engine). This operation selects the engine from the site's configuration.
//	@Tags			Extraction
//	@Accept			json
//	@Produce		json
//	@Security		ApiKeyAuth
//	@Param			request	body		Request		true	"One product page URL"
//	@Success		200		{object}	Response	"Processing ran. Read the status field for the result."
//	@Failure		400		{object}	APIError	"INVALID_REQUEST: body is not valid JSON, exceeds 1 MiB, or url is missing. INVALID_URL: url is malformed or not http/https."
//	@Failure		401		{object}	APIError	"UNAUTHORIZED: the API key is missing, unknown, revoked, or expired."
//	@Failure		429		{object}	APIError	"TOO_MANY_REQUESTS: no capacity, or the site already has a running extraction."
//	@Header			429		{integer}	Retry-After	"Seconds to wait before retrying."
//	@Failure		503		{object}	APIError	"SHUTTING_DOWN: this instance is draining."
//	@Router			/api/v1/extract [post]
func (h *Handler) Handle(c *gin.Context) {
	h.handle(c, false)
}

// HandleWithEngine godoc
//
//	@Summary		Extract one product using a selected engine
//	@ID			post_api_v1_extract_engine
//	@Description	Selects one engine for this request. The default is http. Site rules and instance engine settings apply.
//	@Description	Both extraction outcomes return HTTP 200. Read status for the result. A disabled engine returns ENGINE_UNAVAILABLE when the URL is eligible for extraction.
//	@Description	Choose an engine under **Examples** to fill in a sample request. The [site-based extraction operation](#/Extraction/post_api_v1_extract) links to the product pages.
//	@Description
//	@Description	### Supported engines
//	@Description
//	@Description	| Engine | Kind | Contacts the site? | Product data | Needs a key | Typical speed | Turned on by |
//	@Description	| --- | --- | --- | --- | --- | --- | --- |
//	@Description	| `http` (default) | Page fetch + selectors | Yes | Full | No | Under 1 s | Always on |
//	@Description	| `browser` | Page fetch in Chrome + selectors | Yes | Full, including JavaScript pages | No | 3–10 s | `APP_BROWSER_ENABLED` |
//	@Description	| `ai-crawler-avalai` | Page fetch + LLM (AvalAI) | Yes, except with `ai_fetch: "web_search"` | Full, with values checked against the page. Web search results are unverified. | AvalAI key | 3–15 s, billed by tokens | `APP_AI_CRAWLER_ENABLED` + AvalAI key |
//	@Description	| `ai-crawler-gapgpt` | Page fetch + LLM (GapGPT) | Yes | Full, with values checked against the page | GapGPT key | Varies, billed by tokens | `APP_AI_CRAWLER_ENABLED` + GapGPT key. [Setup guide](https://github.com/mobintmu/go-wordpress-extractor/blob/main/md/AI_CRAWLER_GAPGPT.md) |
//	@Description	| `ai-crawler-cloudflare` | Page fetch + LLM (Cloudflare AI Gateway) | Yes | Full, with values checked against the page | Cloudflare account ID + token | 3–15 s, billed by tokens | `APP_AI_CRAWLER_ENABLED` + account ID + token |
//	@Description	| `duckduckgo` | Search results page | No | Partial (title, URL, snippet) | No | About 1 s | `APP_DUCKDUCKGO_ENABLED` |
//	@Description	| `brave` | Brave Search API | No | Partial | Brave API key | About 1 s | `APP_BRAVE_ENABLED` + key |
//	@Description	| `mojeek` | Search results page | No | Partial | No | About 1 s | `APP_MOJEEK_ENABLED` |
//	@Description	| `yahoo` | Search results page (Bing index) | No | Partial | No | About 1 s | `APP_YAHOO_ENABLED` |
//	@Description	| `yandex` | Search results page | No | Partial | No | About 1 s | `APP_YANDEX_ENABLED` |
//	@Description	| `unwrangle` | Ferguson Home product detail API | Via Unwrangle | Structured product fields | Unwrangle key | Subject to lookup timeout | `APP_UNWRANGLE_ENABLED` + key |
//	@Description	| `channel3` | Product URL lookup API | Channel3 can fetch the page in real-time mode | Optional structured product fields | Channel3 key | Subject to lookup timeout | `APP_CHANNEL3_ENABLED` + key |
//	@Description
//	@Description	The key column refers to provider credentials. Every request to this endpoint requires the extractor's `X-API-Key`.
//	@Tags			Extraction
//	@Accept			json
//	@Produce		json
//	@Security		ApiKeyAuth
//	@Param			request	body		EngineRequest	true	"Product page URL and optional engine"
//	@Success		200		{object}	Response	"Processing ran. Read the status field for the result."
//	@Failure		400		{object}	APIError	"INVALID_REQUEST: invalid body, missing url, or unknown engine. INVALID_URL: malformed or unsupported URL."
//	@Failure		401		{object}	APIError	"UNAUTHORIZED: the API key is missing, unknown, revoked, or expired."
//	@Failure		429		{object}	APIError	"TOO_MANY_REQUESTS: no capacity, or the site already has a running extraction."
//	@Header			429		{integer}	Retry-After	"Seconds to wait before retrying."
//	@Failure		503		{object}	APIError	"SHUTTING_DOWN: this instance is draining."
//	@Router			/api/v1/extract/engine [post]
func (h *Handler) HandleWithEngine(c *gin.Context) {
	h.handle(c, true)
}

func (h *Handler) handle(c *gin.Context, selectEngine bool) {
	keyID, _ := c.Get(apikey.ContextKeyID)
	log := h.log.With(zap.Any("key_id", keyID))
	if h.drain.Draining() {
		h.reject(c, log, http.StatusServiceUnavailable, CodeShuttingDown, "This instance is shutting down.", "shutting_down")
		return
	}

	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, MaxBodyBytes)
	var req EngineRequest
	var body any = &req.Request
	if selectEngine {
		body = &req
	}
	dec := json.NewDecoder(c.Request.Body)
	if err := dec.Decode(body); err != nil {
		var tooBig *http.MaxBytesError
		msg := "The request body must be a JSON object."
		if errors.As(err, &tooBig) {
			msg = fmt.Sprintf("The request body exceeds %d bytes.", MaxBodyBytes)
		}
		h.reject(c, log, http.StatusBadRequest, CodeInvalidRequest, msg, "invalid_request")
		return
	}
	if strings.TrimSpace(req.URL) == "" {
		h.reject(c, log, http.StatusBadRequest, CodeInvalidRequest, "The url field is required.", "invalid_request")
		return
	}
	if len(req.RequestID) > MaxRequestIDSize {
		h.reject(c, log, http.StatusBadRequest, CodeInvalidRequest, fmt.Sprintf("request_id must be at most %d characters.", MaxRequestIDSize), "invalid_request")
		return
	}
	target, err := ValidateURL(req.URL)
	if err != nil {
		h.reject(c, log, http.StatusBadRequest, CodeInvalidURL, err.Error(), "invalid_url")
		return
	}
	if selectEngine {
		switch req.Engine {
		case "":
			req.Engine = siteconfig.EngineHTTP
		case siteconfig.EngineHTTP, siteconfig.EngineBrowser, siteconfig.EngineChannel3, siteconfig.EngineUnwrangle:
		default:
			if !siteconfig.IsAIEngine(req.Engine) && !siteconfig.IsSearchEngine(req.Engine) {
				h.reject(c, log, http.StatusBadRequest, CodeInvalidRequest, "The engine field must name a supported extraction engine.", "invalid_request")
				return
			}
		}
	}
	if req.RequestID == "" {
		req.RequestID = newRequestID()
	}
	// Query parameters can contain credentials. Keep them on the fetch URL.
	logURL := *target
	logURL.RawQuery, logURL.ForceQuery = "", false
	log = log.With(zap.String("request_id", req.RequestID), zap.String("url", logURL.String()))
	log.Info("extraction started")

	release, ok := h.limiter.TryAcquire()
	if !ok {
		c.Header("Retry-After", "1")
		h.reject(c, log, http.StatusTooManyRequests, CodeTooManyRequests, "This instance is at capacity.", "capacity")
		return
	}
	defer release()

	ctx, cancel := context.WithTimeout(c.Request.Context(), h.cfg.MaxRequestDuration)
	defer cancel()

	resp, err := h.svc.run(ctx, req.RequestID, target, req.Engine)
	if errors.Is(err, ErrSiteBusy) {
		c.Header("Retry-After", strconv.Itoa(int(math.Ceil(h.limiter.SiteWait().Seconds()))+1))
		h.reject(c, log, http.StatusTooManyRequests, CodeTooManyRequests, "This site already has a running extraction.", "site_busy")
		return
	}

	fields := extractionResultFields(resp)
	code, priceState := "", ""
	if resp.Error != nil {
		code = resp.Error.Code
	}
	if resp.Product != nil {
		priceState = resp.Product.Price.State
	}

	if c.Request.Context().Err() != nil && h.drain.Draining() {
		// The drain limit was reached and the server cancelled this
		// request; the client is probably still waiting, so tell it.
		h.metrics.ObserveExtraction("cancelled", resp.SiteID, code, priceState, time.Duration(resp.DurationMS)*time.Millisecond)
		c.AbortWithStatusJSON(http.StatusServiceUnavailable, APIError{Code: CodeShuttingDown, Message: "This instance shut down before the extraction finished. Retry on another instance."})
		log.Warn("extraction cancelled by shutdown", append(fields,
			zap.String("outcome", "cancelled"), zap.Int("http_status", http.StatusServiceUnavailable))...)
		return
	}
	if c.Request.Context().Err() != nil {
		// The client went away; the work is discarded.
		h.metrics.ObserveExtraction("cancelled", resp.SiteID, code, priceState, time.Duration(resp.DurationMS)*time.Millisecond)
		log.Info("extraction cancelled by client", append(fields, zap.String("outcome", "cancelled"))...)
		return
	}
	h.metrics.ObserveExtraction(resp.Status, resp.SiteID, code, priceState, time.Duration(resp.DurationMS)*time.Millisecond)
	c.JSON(http.StatusOK, resp)
	log.Info("extraction finished", append(fields,
		zap.String("outcome", resp.Status), zap.Int("http_status", c.Writer.Status()))...)
}

func extractionResultFields(resp *Response) []zap.Field {
	fields := []zap.Field{
		zap.String("site_id", resp.SiteID),
		zap.String("config_version", resp.ConfigVersion),
		zap.String("config_origin", resp.ConfigOrigin),
		zap.Int64("duration_ms", resp.DurationMS),
	}
	if src := resp.Source; src != nil {
		fields = append(fields, zap.String("engine", src.Engine), zap.Bool("site_contacted", src.SiteContacted),
			zap.Bool("cached", src.Cached))
		if src.Model != "" {
			fields = append(fields, zap.String("model", src.Model), zap.String("fetched_with", src.FetchedWith))
		}
		if src.Tokens != nil {
			fields = append(fields, zap.Int64("input_tokens", src.Tokens.Input), zap.Int64("output_tokens", src.Tokens.Output))
		}
	}
	if failure := resp.Error; failure != nil {
		fields = append(fields, zap.String("code", failure.Code), zap.String("stage", string(failure.Stage)),
			zap.String("error_message", failure.Message), zap.Bool("retryable", failure.Retryable))
	}
	if evidence := resp.Evidence; evidence != nil {
		fields = append(fields, zap.Int("site_http_status", evidence.HTTPStatus))
		if ai := evidence.AI; ai != nil {
			fields = append(fields, zap.String("ai_provider", ai.Provider), zap.Int("ai_http_status", ai.HTTPStatus),
				zap.String("ai_request_id", ai.ProviderRequestID), zap.Int("ai_input_chars", ai.InputChars))
		}
	}
	if product := resp.Product; product != nil {
		fields = append(fields, zap.String("completeness", resp.Completeness), zap.String("price_state", product.Price.State),
			zap.Int64p("price_current", product.Price.Current), zap.String("price_currency", product.Price.Currency),
			zap.Int("warning_count", len(resp.Warnings)), zap.Int("unavailable_field_count", len(resp.UnavailableFields)))
	}
	return fields
}

// ValidateURL checks that raw is an absolute http(s) URL with a host.
func ValidateURL(raw string) (*url.URL, error) {
	return siteconfig.NormalizeProductURL(raw)
}

func newRequestID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "req_" + hex.EncodeToString(b)
}
