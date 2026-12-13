// Package extract runs the stateless pipeline for one product page:
// config, fetch, page_check, extract, normalize, validate.
package extract

import (
	"encoding/json"
	"time"

	"go-wordpress/internal/diagnose"
	"go-wordpress/internal/siteconfig"
)

// Result statuses.
const (
	StatusSuccess = "success"
	StatusFailed  = "failed"
)

// Price states.
const (
	PriceAvailable    = "available"
	PriceCallForPrice = "call_for_price"
	PriceOutOfStock   = "out_of_stock"
	PriceUnknown      = "unknown"
)

// Output currencies. IRT amounts are toman; USD and EUR amounts are cents.
const (
	CurrencyIRT = siteconfig.CurrencyIRT
	CurrencyUSD = siteconfig.CurrencyUSD
	CurrencyEUR = siteconfig.CurrencyEUR
)

// Warning codes.
const (
	WarnFieldMissing = "FIELD_MISSING"
	WarnPriceMissing = "PRICE_MISSING"
	// The description is a search result snippet: shortened, maybe out of date.
	WarnSearchSnippet = "SEARCH_SNIPPET"
	// The search engine shortened the title.
	WarnSearchTitleTruncated = "SEARCH_TITLE_TRUNCATED"
	// The values were extracted by the AI crawler's LLM and checked against the page.
	WarnAIExtracted = "AI_EXTRACTED"
	// The AI crawler returned a value that is not on the page; it was dropped.
	WarnAINotGrounded = "AI_NOT_GROUNDED"
	// fetch.ai_fetch web_search: the values come from the AI provider's web
	// search and were not checked against the page, which was not fetched.
	WarnAIUnverified = "AI_UNVERIFIED"
	// The data came from selectors the AI crawler learned, not reviewed by a person.
	WarnLearnedConfig = "LEARNED_CONFIG"
	// The learned selectors failed on this page; the AI crawler extracted it instead.
	WarnLearnedConfigFailed = "LEARNED_CONFIG_FAILED"
)

// Completeness values.
const (
	CompletenessFull    = "full"
	CompletenessPartial = "partial"
)

// Reasons in unavailable_fields.
const (
	// The page was fetched, but the field was not on it (http, browser).
	ReasonNotOnPage = "NOT_ON_PAGE"
	// The search engine cannot provide the field (duckduckgo, brave, mojeek, yahoo, yandex), or the AI provider's web search did not return it (ai_fetch web_search).
	ReasonNotInSearchResults     = "NOT_IN_SEARCH_RESULTS"
	ReasonNotInChannel3Response  = "NOT_IN_CHANNEL3_RESPONSE"
	ReasonNotInUnwrangleResponse = "NOT_IN_UNWRANGLE_RESPONSE"
	// The site config does not extract the field for this site.
	ReasonNotConfigured = "NOT_CONFIGURED"
	// The AI crawler returned a value that is not on the page, so it was dropped.
	ReasonAINotGrounded = "AI_NOT_GROUNDED"
)

// Names used in unavailable_fields that are not product JSON fields.
const (
	FieldPrice        = "price"
	FieldAvailability = "availability"
	FieldSpecs        = "specs"
)

// Request is the body of POST /api/v1/extract.
type Request struct {
	// One product page, on a domain with a site config.
	URL string `json:"url" binding:"required" example:"https://badomjip.com/product/almondbutter400/" format:"uri"`
	// Echoed in the response and logs. Generated if missing.
	RequestID string `json:"request_id,omitempty" example:"badomjip-1" maxLength:"128"`
} //@name ExtractRequest

// EngineRequest is the body of POST /api/v1/extract/engine.
type EngineRequest struct {
	Request
	// The engine to use for this request. Defaults to http when omitted.
	Engine string `json:"engine,omitempty" enums:"http,browser,ai-crawler-avalai,ai-crawler-gapgpt,ai-crawler-cloudflare,duckduckgo,brave,mojeek,yahoo,yandex,channel3,unwrangle" default:"http"`
} //@name ExtractEngineRequest

// Response is the single object returned for both results.
//
// status is always present. product, warnings, completeness and
// unavailable_fields are set on success; error, evidence, and partial are set
// on failed. A failed result that carries partial.product also has
// unavailable_fields. The HTTP status is 200 for both.
type Response struct {
	Status    string `json:"status" binding:"required" enums:"success,failed" example:"success"`
	RequestID string `json:"request_id" binding:"required" example:"client-generated-id-123"`
	URL       string `json:"url" binding:"required" format:"uri" example:"https://badomjip.com/product/example/"`
	// Missing when no site config matched.
	SiteID        string `json:"site_id,omitempty" example:"badomjip"`
	ConfigVersion string `json:"config_version,omitempty" example:"2026-11-08.1"`
	// Where the site config came from: config (configs/sites/), learned (selectors learned by the AI crawler) or default (the built-in AI rule for hosts without a config). Missing when no config matched.
	ConfigOrigin string    `json:"config_origin,omitempty" enums:"config,learned,default" example:"config"`
	StartedAt    time.Time `json:"started_at" example:"2026-11-08T10:00:00Z"`
	FinishedAt   time.Time `json:"finished_at" example:"2026-11-08T10:00:03Z"`
	DurationMS   int64     `json:"duration_ms" binding:"required" example:"3120"`
	// Which fetch engine produced the data. Set once a fetch was attempted.
	Source *Source `json:"source,omitempty"`
	// full when unavailable_fields is empty, partial otherwise. Set on success.
	Completeness string `json:"completeness,omitempty" enums:"full,partial" example:"partial"`
	// Set on success.
	Product *Product `json:"product,omitempty"`
	// Every product field that is not in the response, with the reason. Always an array on success; also set on failed when partial.product is.
	UnavailableFields []UnavailableField `json:"unavailable_fields,omitempty"`
	// Set on success; always an array.
	Warnings []Warning `json:"warnings,omitempty"`
	// Set on failed.
	Error *diagnose.Failure `json:"error,omitempty"`
	// Set on failed.
	Evidence *diagnose.Evidence `json:"evidence,omitempty"`
	// Set on failed.
	Partial *Partial `json:"partial,omitempty"`
} //@name ExtractResponse

// MarshalJSON always writes "warnings" and "unavailable_fields" as arrays
// on success, and omits warnings on failure. On failure unavailable_fields
// is written only when partial.product is set.
func (r Response) MarshalJSON() ([]byte, error) {
	type alias Response
	w := struct {
		alias
		Warnings          *[]Warning          `json:"warnings,omitempty"`
		UnavailableFields *[]UnavailableField `json:"unavailable_fields,omitempty"`
	}{alias: alias(r)}
	uf := r.UnavailableFields
	if uf == nil {
		uf = []UnavailableField{}
	}
	if r.Status == StatusSuccess {
		ws := r.Warnings
		if ws == nil {
			ws = []Warning{}
		}
		w.Warnings = &ws
		w.UnavailableFields = &uf
	} else if r.Partial != nil && r.Partial.Product != nil {
		w.UnavailableFields = &uf
	}
	return json.Marshal(w)
}

// Source says which fetch engine produced the data.
type Source struct {
	Engine string `json:"engine" binding:"required" enums:"http,browser,duckduckgo,brave,mojeek,yahoo,yandex,ai-crawler-avalai,ai-crawler-cloudflare,ai-crawler-gapgpt,channel3,unwrangle" example:"duckduckgo"`
	// False when the extractor does not contact the product's site directly, including structured lookup and search engines.
	SiteContacted bool `json:"site_contacted" binding:"required" example:"false"`
	// The search query whose results held the product. Search engines only.
	Query string `json:"query,omitempty" example:"site:fergusonhome.com duravit 030549 0hole"`
	// The product's 1-based position in the search results. Search engines only.
	ResultRank int `json:"result_rank,omitempty" example:"1"`
	// True when the search answer came from the instance's cache.
	Cached bool `json:"cached,omitempty" example:"false"`
	// The LLM model that read the page (for a Cloudflare dynamic route, the model that answered). AI engines only.
	Model string `json:"model,omitempty" example:"deepseek-v4.1-flash"`
	// Version of the extraction prompt. AI engines only.
	PromptVersion string `json:"prompt_version,omitempty" example:"1"`
	// How the AI engine got the page: http, browser for a page rendered in Chrome, or web_search when the site was not contacted and the provider's search model looked the product up. AI engines only.
	FetchedWith string `json:"fetched_with,omitempty" enums:"http,browser,web_search" example:"http"`
	// The web pages the search model used (fetched_with web_search only).
	Sources []string `json:"sources,omitempty" example:"https://www.fergusonhome.com/duravit-030549-0hole/s1666394"`
	// Tokens the LLM call used. AI engines only; the counts of the original call when cached.
	Tokens *Tokens `json:"tokens,omitempty"`
} //@name Source

// Tokens counts the tokens of an LLM call.
type Tokens struct {
	Input  int64 `json:"input" binding:"required" example:"8421"`
	Output int64 `json:"output" binding:"required" example:"512"`
} //@name Tokens

// UnavailableField is one product field that is not in the response.
type UnavailableField struct {
	Field   string `json:"field" binding:"required" enums:"title,image_url,description,price,availability,specs" example:"price"`
	Reason  string `json:"reason" binding:"required" enums:"NOT_ON_PAGE,NOT_IN_SEARCH_RESULTS,NOT_CONFIGURED,AI_NOT_GROUNDED,NOT_IN_CHANNEL3_RESPONSE,NOT_IN_UNWRANGLE_RESPONSE" example:"NOT_IN_SEARCH_RESULTS"`
	Message string `json:"message" binding:"required" example:"Search results do not include prices."`
} //@name UnavailableField

// Product is the extracted product.
type Product struct {
	Title string `json:"title" example:"Example product"`
	// Canonical or final merchant URL for page fetches. Structured lookup engines preserve the requested product URL.
	URL         string  `json:"url" binding:"required" format:"uri" example:"https://badomjip.com/product/example/"`
	ImageURL    *string `json:"image_url" format:"uri" extensions:"x-nullable" example:"https://badomjip.com/wp-content/uploads/example.jpg"`
	Description *string `json:"description" extensions:"x-nullable" example:"First paragraph.\nSecond paragraph."`
	Price       Price   `json:"price"`
	// Name/value pairs from the page or structured provider response.
	Specs []Spec `json:"specs,omitempty"`
	// Short feature or highlight bullet points, in page order. Set by the AI crawler, or by a site config that defines pages.product.features.
	Features []string `json:"features,omitempty" example:"Solid oak,Hand finished"`
} //@name Product

// Spec is one name/value pair from the product's specifications.
type Spec struct {
	// The heading of the group the pair is in, when the page groups them.
	Group string `json:"group,omitempty" example:"Details"`
	Name  string `json:"name" binding:"required" example:"Finish"`
	Value string `json:"value" binding:"required" example:"Honed"`
} //@name Spec

// Price holds prices as integers in the unit named by Currency.
type Price struct {
	// Price in toman (IRT), US cents (USD), or euro cents (EUR). The lowest price when the page shows a range. Null when no price is available, never 0.
	Current *int64 `json:"current" extensions:"x-nullable" example:"400000"`
	// Regular price before any sale, in the same unit as current. The lowest value when the page shows a range.
	Regular *int64 `json:"regular" extensions:"x-nullable" example:"500000"`
	// IRT means the amounts are toman; USD and EUR mean the amounts are cents.
	Currency string `json:"currency,omitempty" enums:"IRT,USD,EUR" example:"IRT"`
	// Text as it appeared on the page.
	Raw string `json:"raw" example:"500,000 تومان 400,000 تومان"`
	// out_of_stock means the product cannot be ordered.
	State string `json:"state" binding:"required" enums:"available,call_for_price,out_of_stock,unknown" example:"available"`
} //@name Price

// Warning notes a non-fatal problem in a successful result.
type Warning struct {
	Code    string `json:"code" binding:"required" example:"FIELD_MISSING"`
	Field   string `json:"field,omitempty" example:"image_url"`
	Message string `json:"message" binding:"required" example:"The image_url field was not found on this product page."`
} //@name Warning

// Partial carries what was found when extraction failed.
type Partial struct {
	Product *Product `json:"product" binding:"required" extensions:"x-nullable"`
} //@name Partial
