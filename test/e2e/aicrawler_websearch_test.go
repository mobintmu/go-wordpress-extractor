package e2e

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"go-wordpress/internal/aicrawler"
)

// fetch.ai_fetch "web_search": the site is never contacted. Only the URL
// goes to the provider's default or site-specific search model, which
// answers with the product and its sources, like Perplexity's sonar.

const webTestModel = "sonar-test"

func webSiteConfig() map[string]any {
	c := aiSiteConfig()
	c["fetch"].(map[string]any)["ai_fetch"] = "web_search"
	return c
}

// sonarAnswer writes a chat completion with Perplexity's extra fields.
func sonarAnswer(w http.ResponseWriter, model, content string, citations []string) {
	results := []any{}
	for _, u := range citations {
		results = append(results, map[string]any{"url": u, "title": "page", "snippet": "..."})
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("avalai-request-id", "req_web_1")
	b, _ := json.Marshal(map[string]any{
		"id": "chatcmpl-web", "object": "chat.completion", "created": 1763500000, "model": model,
		"choices": []any{map[string]any{"index": 0, "finish_reason": "stop",
			"message": map[string]any{"role": "assistant", "content": content}}},
		"usage":          map[string]any{"prompt_tokens": 70, "completion_tokens": 300, "total_tokens": 370},
		"citations":      citations,
		"search_results": results,
	})
	w.Write(b)
}

type webSearchResponse struct {
	content      string
	searchURLs   []string
	citationURLs []string
	incomplete   bool
}

func (response webSearchResponse) write(t *testing.T, w http.ResponseWriter, model string) {
	t.Helper()
	var output []any
	if len(response.searchURLs) > 0 {
		sources := make([]map[string]string, 0, len(response.searchURLs))
		for _, url := range response.searchURLs {
			sources = append(sources, map[string]string{"type": "url", "url": url})
		}
		output = append(output, map[string]any{"id": "ws_1", "type": "web_search_call", "status": "completed",
			"action": map[string]any{"type": "search", "sources": sources}})
	}
	annotations := make([]map[string]any, 0, len(response.citationURLs))
	for _, url := range response.citationURLs {
		annotations = append(annotations, map[string]any{"type": "url_citation", "url": url,
			"title": "Product listing", "start_index": 0, "end_index": 1})
	}
	status := "completed"
	if response.incomplete {
		status = "incomplete"
	}
	output = append(output, map[string]any{"id": "msg_1", "type": "message", "role": "assistant", "status": status,
		"content": []any{map[string]any{"type": "output_text", "text": response.content, "annotations": annotations}}})
	body := map[string]any{
		"id": "resp_ferguson", "object": "response", "model": model, "status": status, "output": output,
		"usage": map[string]any{"input_tokens": 700, "output_tokens": 120, "total_tokens": 820},
	}
	if response.incomplete {
		body["incomplete_details"] = map[string]string{"reason": "max_output_tokens"}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("avalai-request-id", "req_responses_1")
	if err := json.NewEncoder(w).Encode(body); err != nil {
		t.Error(err)
	}
}

func webEnv(llm *fakeLLM, extra map[string]string) map[string]string {
	env := map[string]string{"APP_AI_CRAWLER_SEARCH_MODEL": webTestModel, "APP_AI_CRAWLER_CACHE_TTL": "1h"}
	for k, v := range extra {
		env[k] = v
	}
	return aiEnv(llm, env)
}

func TestAICrawlerWebSearch(t *testing.T) {
	llm := newFakeLLM(t)
	e := Start(t, Options{Env: webEnv(llm, nil), ExtraSites: map[string]map[string]any{hostAISite: webSiteConfig()}})
	target := e.Shop.URL(hostAISite, "/p/oak-chair")
	// The model's answer, with Perplexity-style citation markers in it.
	answer := strings.Replace(oakChair.answer(e.Shop, hostAISite), "finished by hand.", "finished by hand.[1][2]", 1)
	llm.respond = func(w http.ResponseWriter, c llmCall, n int) {
		sonarAnswer(w, c.Model, answer, []string{target, "https://other-shop.example/oak-chair"})
	}

	r := e.Extract(target)
	r.Success(t)
	wantStr(t, r, map[string]string{
		"site_id":               "aisite",
		"source.engine":         "ai-crawler-avalai",
		"source.fetched_with":   "web_search",
		"source.model":          webTestModel,
		"source.prompt_version": "web-3",
		"source.sources.0":      target,
		"product.title":         "Oak Chair",
		"product.description":   oakChair.desc,
		"product.specs.0.value": "45 cm",
	})
	if r.At("source.site_contacted") != false {
		t.Errorf("source.site_contacted = %v, want false", r.At("source.site_contacted"))
	}
	if got := r.Int("product.price.current"); got != 12900 {
		t.Errorf("price.current = %d, want 12900", got)
	}
	if !hasWarning(r, "AI_UNVERIFIED") || !hasWarning(r, "AI_EXTRACTED") {
		t.Errorf("want warnings AI_UNVERIFIED and AI_EXTRACTED: %s", r.At("warnings"))
	}
	if got := unavailableReason(r, "availability"); got != "" && got != "NOT_IN_SEARCH_RESULTS" {
		t.Errorf("unavailable reason = %q, want NOT_IN_SEARCH_RESULTS", got)
	}
	if n := e.Shop.Hits("/p/oak-chair"); n != 0 {
		t.Errorf("the shop was contacted %d times; web_search must never fetch the site", n)
	}

	calls := llm.Calls()
	if len(calls) != 1 {
		t.Fatalf("LLM calls = %d, want 1", len(calls))
	}
	c := calls[0]
	if c.Model != webTestModel || c.ResponseFormat != "" || c.PageURL != target {
		t.Errorf("model %q, response_format %q, url %q", c.Model, c.ResponseFormat, c.PageURL)
	}
	if c.System != aicrawler.WebSystemPrompt || c.User != aicrawler.WebUserPrompt(target) {
		t.Errorf("web search prompt expected, got system %.80q / user %.120q", c.System, c.User)
	}

	// The same URL is served from the cache.
	r2 := e.Extract(target)
	r2.Success(t)
	if r2.At("source.cached") != true || len(llm.Calls()) != 1 || r2.Str("source.sources.0") != target {
		t.Errorf("second call: cached %v, LLM calls %d, sources %v", r2.At("source.cached"), len(llm.Calls()), r2.At("source.sources"))
	}
}

func TestFergusonHomeWebSearchModel(t *testing.T) {
	const fergusonHost = "fergusonhome.com"
	config := fergusonConfig(t)
	fetch := config["fetch"].(map[string]any)
	fergusonModel, _ := fetch["ai_search_model"].(string)
	if fergusonModel != "gemini-4-carbon" {
		t.Fatalf("Ferguson Home configured model = %q, want gemini-4-carbon", fergusonModel)
	}
	fergusonURL := "https://www." + fergusonHost + fergusonPath + "?uid=3938155"
	llm := newFakeLLM(t)
	var lookups atomic.Int32
	llm.respondSearch = func(w http.ResponseWriter, r *http.Request) {
		lookups.Add(1)
		var req struct {
			Query string `json:"query"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Query != "site:fergusonhome.com duravit 030549 0hole s1666394 3938155" {
			t.Errorf("search query = %q, decode error = %v", req.Query, err)
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]any{"results": []map[string]string{
			{"url": strings.Replace(fergusonURL, "3938155", "3938156", 1), "title": "Wrong finish"},
			{"url": fergusonURL, "title": "Duravit Starck 3", "snippet": "White undermount sink"},
		}}); err != nil {
			t.Error(err)
		}
	}
	llm.respond = func(w http.ResponseWriter, c llmCall, n int) {
		if c.Model == fergusonModel {
			if c.System == aicrawler.WebSystemPrompt || !strings.Contains(c.System, "supplied retailer search result") {
				t.Errorf("Gemini should receive the retailer-search prompt, got %q", c.System)
			}
			if !strings.Contains(c.User, "White undermount sink") || strings.Contains(c.User, "Wrong finish") || c.ReasoningEffort != "low" {
				t.Errorf("Gemini request did not use the matching retailer evidence and low reasoning effort: %+v", c)
			}
			chatOK(w, `{"is_product":true,"name":"Product from `+c.Model+`","image":null}`, "stop")
			return
		}
		sonarAnswer(w, c.Model, `{"is_product":true,"name":"Product from `+c.Model+`"}`, []string{c.PageURL})
	}
	e := Start(t, Options{Env: webEnv(llm, nil),
		ExtraSites: map[string]map[string]any{fergusonHost: config, hostAISite: webSiteConfig()}})
	defaultURL := e.Shop.URL(hostAISite, "/p/oak-chair")

	assertSearch := func(target, model string, cached bool) {
		t.Helper()
		r := e.Extract(target)
		r.Success(t)
		wantStr(t, r, map[string]string{
			"source.model": model, "source.sources.0": target, "source.fetched_with": "web_search",
			"source.prompt_version": "web-3", "product.title": "Product from " + model,
		})
		if (r.At("source.cached") == true) != cached || r.At("source.site_contacted") != false {
			t.Errorf("%s: cache hit = %v (want %t), site contacted = %v (want false)", target, r.At("source.cached"), cached, r.At("source.site_contacted"))
		}
		if model == fergusonModel && unavailableReason(r, "image_url") != "NOT_IN_SEARCH_RESULTS" {
			t.Errorf("image_url unavailable reason = %q, want NOT_IN_SEARCH_RESULTS", unavailableReason(r, "image_url"))
		}
	}
	assertSearch(fergusonURL, fergusonModel, false)
	assertSearch(defaultURL, webTestModel, false)
	assertSearch(fergusonURL, fergusonModel, true)

	_, byID := e.listSites(t, e.Key)
	for siteID, model := range map[string]string{"fergusonhome": fergusonModel, "aisite": webTestModel} {
		if byID[siteID]["model"] != model {
			t.Errorf("site %s model = %v, want %s", siteID, byID[siteID]["model"], model)
		}
	}

	// Removing the override must skip the answer cached under the site model for
	// this same URL and make a fresh request with the instance's default model.
	delete(fetch, "ai_search_model")
	e.WriteSite(fergusonHost, config)
	eventually(t, func() bool {
		_, sites := e.listSites(t, e.Key)
		return sites["fergusonhome"]["model"] == webTestModel
	})
	assertSearch(fergusonURL, webTestModel, false)
	assertSearch(fergusonURL, webTestModel, true)

	calls := llm.Calls()
	wantCalls := []struct{ url, model, path string }{
		{fergusonURL, fergusonModel, "/v1/chat/completions"},
		{defaultURL, webTestModel, "/v1/chat/completions"},
		{fergusonURL, webTestModel, "/v1/chat/completions"},
	}
	if len(calls) != len(wantCalls) {
		t.Fatalf("LLM calls = %d, want %d", len(calls), len(wantCalls))
	}
	for i, want := range wantCalls {
		if call := calls[i]; call.PageURL != want.url || call.Model != want.model || call.Path != want.path || call.ResponseFormat != "" {
			t.Errorf("call %d: URL = %q, model = %q, path = %q, response format = %q; want %q, %q, %q, and no response format", i+1, call.PageURL, call.Model, call.Path, call.ResponseFormat, want.url, want.model, want.path)
		}
	}
	if n := lookups.Load(); n != 1 {
		t.Errorf("retailer search calls = %d, want 1", n)
	}
}

func TestFergusonHomeResponsesOutput(t *testing.T) {
	const host = "fergusonhome.com"
	target := "https://www." + host + fergusonPath + "?uid=3938155"
	_, fixture := fergusonFixture(t)
	imageURL := fixture["image_url"].(string)
	product, err := json.Marshal(map[string]any{"is_product": true, "name": fixture["title"], "image": imageURL, "url": target})
	must(t, err)

	for _, tc := range []struct {
		name     string
		response webSearchResponse
		check    func(*testing.T, *Result)
	}{
		{
			name:     "retailer annotation keeps the exact image and deduplicates citations",
			response: webSearchResponse{content: string(product), citationURLs: []string{target, target}},
			check: func(t *testing.T, r *Result) {
				r.Success(t)
				wantStr(t, r, map[string]string{"product.image_url": imageURL, "source.sources.0": target})
				if r.Int("source.tokens.input") != 700 || r.Int("source.tokens.output") != 120 {
					t.Errorf("source.tokens = %v, want 700 input and 120 output", r.At("source.tokens"))
				}
				if r.At("source.sources.1") != nil || !hasWarning(r, "AI_UNVERIFIED") {
					t.Errorf("expected one source and the AI_UNVERIFIED warning, got %s", r.Raw)
				}
			},
		},
		{
			name:     "other retailer sources fail even when JSON names Ferguson Home",
			response: webSearchResponse{content: string(product), searchURLs: []string{"https://other-shop.example/sink"}},
			check: func(t *testing.T, r *Result) {
				r.Failed(t, "SEARCH_NO_RESULT", "fetch", "source_site", false)
			},
		},
		{
			name:     "token limit reports an incomplete response",
			response: webSearchResponse{content: `{"is_product":true,"name":"Duravit`, searchURLs: []string{target}, incomplete: true},
			check: func(t *testing.T, r *Result) {
				r.Failed(t, "AI_BAD_OUTPUT", "extract", "service", true)
				wantStr(t, r, map[string]string{"evidence.ai.finish_reason": "length", "evidence.ai.provider_request_id": "req_responses_1"})
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			llm := newFakeLLM(t)
			llm.respondResponses = func(w http.ResponseWriter, c llmCall, n int) {
				tc.response.write(t, w, c.Model)
			}
			config := fergusonConfig(t)
			config["fetch"].(map[string]any)["ai_search_model"] = "gpt-6.2-sol"
			e := Start(t, Options{Env: webEnv(llm, nil), ExtraSites: map[string]map[string]any{host: config}})
			tc.check(t, e.Extract(target))
			calls := llm.Calls()
			if len(calls) != 1 {
				t.Fatalf("model calls = %d, want one", len(calls))
			}
			search := calls[0]
			if search.System != aicrawler.WebSystemPrompt || search.User != aicrawler.WebUserPrompt(target) {
				t.Errorf("Responses request did not contain the web-search prompt for %s", target)
			}
			if search.SearchTool != "web_search" || !slices.Contains(search.SearchDomains, host) || !slices.Contains(search.Include, "web_search_call.action.sources") {
				t.Errorf("Responses search tool = %q, domains = %v, include = %v", search.SearchTool, search.SearchDomains, search.Include)
			}
		})
	}
}

// An answer whose sources are all on other sites is not used.
func TestAICrawlerWebSearchNeedsSiteSource(t *testing.T) {
	llm := newFakeLLM(t)
	e := Start(t, Options{Env: webEnv(llm, nil), ExtraSites: map[string]map[string]any{hostAISite: webSiteConfig()}})
	target := e.Shop.URL(hostAISite, "/p/oak-chair")
	llm.respond = func(w http.ResponseWriter, c llmCall, n int) {
		sonarAnswer(w, c.Model, oakChair.answer(e.Shop, hostAISite), []string{"https://other-shop.example/oak-chair"})
	}
	r := e.Extract(target)
	r.Failed(t, "SEARCH_NO_RESULT", "fetch", "source_site", false)
	if !strings.Contains(r.Str("error.root_cause"), "other-shop.example") {
		t.Errorf("root_cause = %q", r.Str("error.root_cause"))
	}
}

// Without a search model, a web_search site gets ENGINE_UNAVAILABLE.
func TestAICrawlerWebSearchWithoutModel(t *testing.T) {
	llm := newFakeLLM(t)
	e := Start(t, Options{Env: webEnv(llm, map[string]string{"APP_AI_CRAWLER_SEARCH_MODEL": "none"}),
		ExtraSites: map[string]map[string]any{"fergusonhome.com": fergusonConfig(t), hostAISite: webSiteConfig()}})
	for _, target := range []string{
		"https://www.fergusonhome.com" + fergusonPath + "?uid=3938155",
		e.Shop.URL(hostAISite, "/p/oak-chair"),
	} {
		e.Extract(target).Failed(t, "ENGINE_UNAVAILABLE", "fetch", "service", true)
	}
	if n := len(llm.Calls()); n != 0 {
		t.Errorf("LLM called %d times", n)
	}
}
