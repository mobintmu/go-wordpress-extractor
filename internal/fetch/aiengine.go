package fetch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"strings"
	"unicode/utf8"

	"go-wordpress/internal/aicrawler"
	"go-wordpress/internal/diagnose"
	"go-wordpress/internal/siteconfig"

	"github.com/PuerkitoBio/goquery"
	"go.uber.org/zap"
)

// The AI engines' names.
const (
	EngineAICrawler    = siteconfig.EngineAICrawler
	EngineAICloudflare = siteconfig.EngineAICloudflare
)

// AIPage is what the AI crawler produced for a page: the model's answer and
// the cleaned page it must be checked against.
type AIPage struct {
	Product       *aicrawler.Product
	Clean         *aicrawler.Page
	Model         string
	PromptVersion string
	// FetchedWith is how the page was got: "http" or "browser" (the HTML
	// was fetched), or "web_search" (the site was not contacted; the
	// provider's search model looked the product up).
	FetchedWith string
	// Sources are the web pages the search model used (web_search only).
	Sources []string
	Cached  bool
	// Evidence describes the LLM call, for failures and logs.
	Evidence diagnose.AIEvidence
}

// AIEngine is an AI strategy: "ai-crawler-avalai" or
// "ai-crawler-cloudflare", whichever provider its client calls. It fetches
// the page with the http engine (or the browser engine), cleans it and asks
// an LLM for the product. The page body stays in the Page, so it serves as
// evidence and for selector learning.
type AIEngine struct {
	http     *Fetcher
	browser  *BrowserFetcher
	client   *aicrawler.Client
	cache    *aicrawler.Cache
	maxChars int
	schema   map[string]any
	log      *zap.Logger
}

// NewAIEngine builds the engine for client's provider; it returns nil when
// client is nil (the engine is not configured), so the router skips it.
// browser may be nil.
func NewAIEngine(httpEngine *Fetcher, browser *BrowserFetcher, client *aicrawler.Client, cache *aicrawler.Cache, maxChars int, log *zap.Logger) *AIEngine {
	if client == nil {
		return nil
	}
	return &AIEngine{http: httpEngine, browser: browser, client: client, cache: cache, maxChars: maxChars, schema: aicrawler.ProductSchema(), log: log}
}

// Name is the provider's engine: "ai-crawler-avalai" or "ai-crawler-cloudflare".
func (e *AIEngine) Name() string { return e.client.Engine() }

// Client returns the LLM client, for selector learning.
func (e *AIEngine) Client() *aicrawler.Client { return e.client }

// Fetch fetches target, then extracts the product with the LLM.
func (e *AIEngine) Fetch(ctx context.Context, site *siteconfig.Site, target *url.URL) (*Page, *diagnose.Failure) {
	if site.Fetch.AIFetch == siteconfig.AIFetchWebSearch {
		return e.webSearch(ctx, site, target)
	}
	browserFirst := site.Fetch.AIFetch == EngineBrowser
	if browserFirst && e.browser == nil {
		return &Page{RequestedURL: target.String()}, diagnose.New(diagnose.EngineUnavailable, diagnose.ConfidenceHigh,
			"The site config sets fetch.ai_fetch to \"browser\", but the browser engine is not enabled on this instance.").
			WithAction("Set APP_BROWSER_ENABLED=true on this instance, or remove fetch.ai_fetch from the site config.")
	}

	fetchedWith := EngineHTTP
	var page *Page
	var fail *diagnose.Failure
	if browserFirst {
		fetchedWith = EngineBrowser
		page, fail = e.browser.Fetch(ctx, site, target)
	} else {
		page, fail = e.http.Fetch(ctx, site, target)
	}
	if fail != nil {
		return page, fail
	}
	if f := checkPage(page); f != nil {
		// A JavaScript shell is rendered once in Chrome when the browser
		// engine is enabled (APP_BROWSER_ENABLED).
		if f.Code != diagnose.JSRenderedPage || browserFirst || e.browser == nil {
			return page, f
		}
		e.log.Debug("ai crawler: javascript page, rendering in the browser", zap.String("url", target.String()))
		fetchedWith = EngineBrowser
		page, fail = e.browser.Fetch(ctx, site, target)
		if fail != nil {
			return page, fail
		}
		if f := checkPage(page); f != nil {
			return page, f
		}
	}

	final := page.FinalURL
	if final == nil {
		final = target
	}
	clean, err := aicrawler.Clean(page.Body, final, e.maxChars)
	if err != nil {
		return page, diagnose.New(diagnose.InternalError, diagnose.ConfidenceHigh, "The HTML could not be parsed: %v.", err).At(diagnose.StagePageCheck)
	}
	ai := &AIPage{Clean: clean, Model: e.client.Model(), PromptVersion: aicrawler.PromptVersion, FetchedWith: fetchedWith}
	ai.Evidence = diagnose.AIEvidence{Model: ai.Model, Provider: e.client.Provider(), InputChars: utf8.RuneCountInString(clean.Text)}
	page.AI = ai

	ctx = aicrawler.WithCall(ctx, aicrawler.PurposeExtract, target.Hostname())
	key := cacheKey(e.Name(), ai.Model, aicrawler.PromptVersion, final.String(), clean.Text)
	if c, ok := e.cache.Get(key); ok {
		e.client.CacheHit(ctx)
		ai.Product, ai.Cached = c.Product, true
		if c.Model != "" {
			ai.Model, ai.Evidence.Model = c.Model, c.Model
		}
		ai.Evidence.InputTokens, ai.Evidence.OutputTokens, ai.Evidence.ProviderRequestID = c.InputTokens, c.OutputTokens, c.RequestID
		return page, nil
	}

	msgs := []aicrawler.Message{
		{Role: "system", Content: aicrawler.SystemPrompt},
		{Role: "user", Content: aicrawler.UserPrompt(final.String(), clean.Text)},
	}
	prod, fail := e.ask(ctx, msgs, ai)
	if fail != nil {
		return page, fail
	}
	ai.Product = prod
	cached := aicrawler.Cached{Product: prod, InputTokens: ai.Evidence.InputTokens, OutputTokens: ai.Evidence.OutputTokens, RequestID: ai.Evidence.ProviderRequestID}
	if ai.Model != e.client.Model() {
		cached.Model = ai.Model
	}
	e.cache.Put(key, cached)
	return page, nil
}

// ask calls the model and parses its answer. An answer that is not valid
// JSON is asked for once more.
func (e *AIEngine) ask(ctx context.Context, msgs []aicrawler.Message, ai *AIPage) (*aicrawler.Product, *diagnose.Failure) {
	return e.askWith(ctx, msgs, ai, func(ctx context.Context, msgs []aicrawler.Message) (*aicrawler.Completion, *aicrawler.CallError) {
		return e.client.Complete(ctx, msgs, "product", e.schema)
	})
}

// askWith is ask with the call made by complete.
func (e *AIEngine) askWith(ctx context.Context, msgs []aicrawler.Message, ai *AIPage,
	complete func(context.Context, []aicrawler.Message) (*aicrawler.Completion, *aicrawler.CallError)) (*aicrawler.Product, *diagnose.Failure) {
	for attempt := 0; ; attempt++ {
		comp, cerr := complete(ctx, msgs)
		if comp != nil {
			ai.Evidence.ProviderRequestID = comp.RequestID
			ai.Evidence.HTTPStatus = comp.Status
			ai.Evidence.FinishReason = comp.FinishReason
			ai.Evidence.InputTokens += comp.InputTokens
			ai.Evidence.OutputTokens += comp.OutputTokens
			ai.Evidence.Output = truncate(comp.Content, 500)
			ai.Evidence.GatewayCache = comp.GatewayCache
			if len(comp.Sources) > 0 {
				ai.Sources = comp.Sources
			}
			if comp.GatewayCache == "HIT" {
				e.log.Warn("ai crawler: the AI gateway answered from its cache although cf-aig-skip-cache is sent",
					zap.String("engine", e.Name()), zap.String("request_id", comp.RequestID))
			}
			if comp.Model != "" {
				// A Cloudflare dynamic route: the model that answered.
				ai.Model, ai.Evidence.Model = comp.Model, comp.Model
			}
		}
		if cerr != nil {
			ai.Evidence.HTTPStatus, ai.Evidence.ProviderCode = cerr.Status, cerr.ProviderCode
			if cerr.RequestID != "" {
				ai.Evidence.ProviderRequestID = cerr.RequestID
			}
			return nil, diagnose.New(cerr.Code, diagnose.ConfidenceHigh, "Model %s: %s.", ai.Model, cerr.Message)
		}
		if comp.Refusal != "" {
			return nil, diagnose.New(diagnose.AIBadOutput, diagnose.ConfidenceHigh,
				"Model %s refused to answer: %s.", ai.Model, truncate(comp.Refusal, 200))
		}
		if comp.FinishReason != "" && comp.FinishReason != "stop" {
			return nil, diagnose.New(diagnose.AIBadOutput, diagnose.ConfidenceHigh,
				"Model %s stopped with finish_reason %q before finishing its answer.", ai.Model, comp.FinishReason).
				WithAction("Raise APP_AI_CRAWLER_MAX_OUTPUT_TOKENS if finish_reason is \"length\"; otherwise retry.")
		}
		prod, err := aicrawler.ParseProduct(comp.Content)
		if err == nil {
			return prod, nil
		}
		if attempt > 0 || ctx.Err() != nil {
			return nil, diagnose.New(diagnose.AIBadOutput, diagnose.ConfidenceHigh,
				"Model %s did not return valid product JSON after one repair request: %v.", ai.Model, err)
		}
		msgs = append(msgs,
			aicrawler.Message{Role: "assistant", Content: comp.Content},
			aicrawler.Message{Role: "user", Content: aicrawler.RepairPrompt})
		ctx = aicrawler.WithCall(ctx, aicrawler.PurposeRepair, aicrawler.CallHost(ctx))
	}
}

// webSearch serves fetch.ai_fetch "web_search": the site is never
// contacted. Only the URL goes to the provider's search model, which looks
// the product up on the web and answers with the product JSON and its
// sources. At least one source must be on the site's own domains, so an
// answer built only from other shops is refused. The values cannot be
// checked against a page the service never saw; extract marks them
// unverified.
func (e *AIEngine) webSearch(ctx context.Context, site *siteconfig.Site, target *url.URL) (*Page, *diagnose.Failure) {
	page := &Page{RequestedURL: target.String(), FinalURL: target}
	model := site.Fetch.WebSearchModel(e.client.SearchModel())
	if model == "" {
		return page, diagnose.New(diagnose.EngineUnavailable, diagnose.ConfidenceHigh,
			"The site config sets fetch.ai_fetch to \"web_search\", but engine %s has no search model on this instance.", e.Name()).
			WithAction("Set APP_AI_CRAWLER_SEARCH_MODEL (for example sonar) and use engine ai-crawler-avalai, or change fetch.ai_fetch.")
	}
	ai := &AIPage{Model: model, PromptVersion: aicrawler.WebPromptVersion, FetchedWith: siteconfig.AIFetchWebSearch}
	ai.Evidence = diagnose.AIEvidence{Model: model, Provider: e.client.Provider()}
	page.AI = ai

	ctx = aicrawler.WithCall(ctx, aicrawler.PurposeWeb, target.Hostname())
	key := cacheKey(e.Name()+"/web", model, aicrawler.WebPromptVersion, target.String(), "")
	if c, ok := e.cache.Get(key); ok {
		e.client.CacheHit(ctx)
		ai.Product, ai.Cached, ai.Sources = c.Product, true, c.Sources
		ai.Clean = aicrawler.UncheckedPage(priceText(c.Product))
		ai.Evidence.InputTokens, ai.Evidence.OutputTokens, ai.Evidence.ProviderRequestID = c.InputTokens, c.OutputTokens, c.RequestID
		return page, nil
	}

	msgs := []aicrawler.Message{
		{Role: "system", Content: aicrawler.WebSystemPrompt},
		{Role: "user", Content: aicrawler.WebUserPrompt(target.String())},
	}
	prod, fail := e.askWith(ctx, msgs, ai, func(ctx context.Context, msgs []aicrawler.Message) (*aicrawler.Completion, *aicrawler.CallError) {
		return e.client.CompleteWeb(ctx, model, msgs, target, site.Domains)
	})
	if fail != nil {
		return page, fail
	}
	if !onSite(ai.Sources, site) {
		f := diagnose.New(diagnose.SearchNoResult, diagnose.ConfidenceMedium,
			"The search model %s cited no page on %v for this product (sources: %v), so its answer was not used.", model, site.Domains, truncateList(ai.Sources, 5)).
			WithAction("Retry later, or use a search engine (duckduckgo, brave) or another fetch.ai_fetch for this site.")
		return page, f
	}
	ai.Product = prod
	ai.Clean = aicrawler.UncheckedPage(priceText(prod))
	e.cache.Put(key, aicrawler.Cached{Product: prod, InputTokens: ai.Evidence.InputTokens, OutputTokens: ai.Evidence.OutputTokens,
		RequestID: ai.Evidence.ProviderRequestID, Sources: ai.Sources})
	return page, nil
}

// onSite reports whether one of sources is on the site's domains (or a
// subdomain of one).
func onSite(sources []string, site *siteconfig.Site) bool {
	for _, s := range sources {
		u, err := url.Parse(s)
		if err != nil {
			continue
		}
		h := siteconfig.NormalizeHost(u.Hostname())
		for _, d := range site.Domains {
			if h == d || strings.HasSuffix(h, "."+d) {
				return true
			}
		}
	}
	return false
}

// priceText is the model's price texts, so currency words can be read.
func priceText(p *aicrawler.Product) string {
	if p == nil {
		return ""
	}
	return aicrawler.Str(p.Price.CurrentText) + " " + aicrawler.Str(p.Price.RegularText)
}

func truncateList(s []string, n int) []string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// checkPage runs the page checks the selector pipeline runs: a challenge
// page, an empty page or a JavaScript shell is not sent to the model.
func checkPage(p *Page) *diagnose.Failure {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(p.Body))
	if err != nil {
		return diagnose.New(diagnose.InternalError, diagnose.ConfidenceHigh, "The HTML could not be parsed: %v.", err).At(diagnose.StagePageCheck)
	}
	s := diagnose.Signals(doc, p.Body, p.Headers)
	if f := diagnose.CheckBlocked(s, p.Status); f != nil {
		return f
	}
	if f := diagnose.ClassifyMissingProduct(s, p.Status); f != nil {
		if f.Code == diagnose.JSRenderedPage {
			f.WithAction("Enable the browser engine on this instance (APP_BROWSER_ENABLED=true): the AI crawler then renders JavaScript pages in Chrome.")
		}
		return f
	}
	return nil
}

// cacheKey includes the engine: the same model name on two providers is
// not the same model.
func cacheKey(engine, model, promptVersion, pageURL, text string) string {
	h := sha256.New()
	for _, s := range []string{engine, model, promptVersion, pageURL, text} {
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

var _ Engine = (*AIEngine)(nil)
