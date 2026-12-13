package e2e

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"go-wordpress/internal/aicrawler"
	"go-wordpress/internal/diagnose"
	"go-wordpress/internal/fetch"
	"go-wordpress/internal/fetch/search"
	"go-wordpress/internal/openapi"
	"go-wordpress/internal/siteconfig"
)

func TestSwaggerEngineExamples(t *testing.T) {
	const path = "/api/v1/extract/engine"
	names := []string{siteconfig.EngineHTTP, siteconfig.EngineBrowser, siteconfig.EngineChannel3, siteconfig.EngineUnwrangle}
	names = append(names, siteconfig.AIEngines...)
	names = append(names, siteconfig.SearchEngines...)
	engines := make([]fetch.Engine, 0, len(names))
	for _, name := range names {
		engines = append(engines, exampleEngine(name))
	}

	// The published URLs pass through real site lookup and remain intact.
	// One fixture rule handles all sample domains without reaching them.
	domains := make([]string, 0, len(openapi.ExtractExamples))
	for _, example := range openapi.ExtractExamples {
		target, err := url.Parse(example.URL)
		must(t, err)
		domains = append(domains, target.Hostname())
	}
	settings := opsEnv(t)
	settings["APP_AI_CRAWLER_ENABLED"] = "false"
	settings["APP_DEFAULT_ENGINE"] = "none"
	env := Start(t, Options{
		Env:     settings,
		Engines: engines,
		ExtraSites: map[string]map[string]any{"swagger-examples": {
			"schema_version": 1,
			"site_id":        "swagger-examples",
			"version":        "1",
			"domains":        domains,
			"fetch":          map[string]any{"engine": siteconfig.EngineHTTP},
			"pages": map[string]any{"product": map[string]any{
				"match":  []string{`^/`},
				"root":   "main",
				"fields": map[string]any{"title": map[string]any{"selector": "h1"}},
			}},
		}},
	})
	doc := env.Get("/swagger/doc.json", map[string]string{"Authorization": opsAuthHeader()})
	if doc.Status != http.StatusOK {
		t.Fatalf("loading Swagger document: %s", doc)
	}
	paths := m(doc.JSON["paths"])
	originalDescription, _ := m(m(paths[openapi.ExtractPath])["post"])["description"].(string)
	if !strings.Contains(originalDescription, "(#/Extraction/post_api_v1_extract_engine)") {
		t.Fatal("original extraction operation is missing the engine operation link")
	}
	op := m(m(paths[path])["post"])
	content := m(m(op["requestBody"])["content"])
	examples := m(m(content["application/json"])["examples"])
	if len(examples) != len(names) {
		t.Fatalf("Swagger served %d examples, want %d", len(examples), len(names))
	}
	requests := make(map[string]map[string]any, len(examples))
	for _, example := range examples {
		body := m(m(example)["value"])
		name, _ := body["engine"].(string)
		requests[name] = body
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			body := requests[name]
			if body == nil {
				t.Fatalf("Swagger is missing an example for %s", name)
			}
			if !strings.Contains(originalDescription, "| `"+name+"` | ") {
				t.Errorf("original extraction operation is missing %s", name)
			}
			target, _ := body["url"].(string)
			requestID, _ := body["request_id"].(string)
			if target == "" || requestID == "" {
				t.Fatalf("Swagger example needs a URL and request ID: %v", body)
			}
			if !strings.Contains(originalDescription, "](<"+target+">") {
				t.Errorf("original extraction operation is missing a link to %s", target)
			}
			result := env.Post(path, env.Key, body)
			result.Success(t)
			wantStr(t, result, map[string]string{
				"source.engine": name, "product.title": "Example from " + name,
				"url": target, "product.url": target, "request_id": requestID,
			})
			contacted := !siteconfig.IsSearchEngine(name) && name != siteconfig.EngineChannel3 && name != siteconfig.EngineUnwrangle
			if result.At("source.site_contacted") != contacted {
				t.Errorf("source.site_contacted should be %t: %s", contacted, result)
			}
		})
	}
	t.Run("requires an API key", func(t *testing.T) {
		env.Post(path, "", requests[siteconfig.EngineHTTP]).APIError(t, http.StatusUnauthorized, "UNAUTHORIZED")
	})
}

type exampleEngine string

func (e exampleEngine) Name() string { return string(e) }

func (e exampleEngine) Fetch(_ context.Context, _ *siteconfig.Site, target *url.URL) (*fetch.Page, *diagnose.Failure) {
	name := e.Name()
	title := "Example from " + name
	page := &fetch.Page{RequestedURL: target.String(), FinalURL: target}
	switch {
	case siteconfig.IsSearchEngine(name):
		page.Search = &fetch.SearchPage{Engine: name, Result: &search.Result{Title: title, URL: target.String(), Rank: 1}}
	case name == siteconfig.EngineUnwrangle:
		page.Unwrangle = &fetch.UnwrangleProduct{Name: title}
	case name == siteconfig.EngineChannel3:
		page.Channel3 = &fetch.Channel3Product{Title: title}
	default:
		page.Status = http.StatusOK
		page.Body = []byte("<main><h1>" + title + "</h1></main>")
		if siteconfig.IsAIEngine(name) {
			clean, err := aicrawler.Clean(page.Body, target, 2048)
			if err != nil {
				return page, diagnose.New(diagnose.InternalError, diagnose.ConfidenceHigh, "Could not clean the mock page: %v", err)
			}
			page.AI = &fetch.AIPage{
				Product: &aicrawler.Product{IsProduct: true, Name: &title},
				Clean:   clean, Model: "mock-model", FetchedWith: siteconfig.EngineHTTP,
			}
		}
	}
	return page, nil
}
