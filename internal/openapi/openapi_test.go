package openapi

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go-wordpress/docs"
)

func build(t *testing.T) map[string]any {
	t.Helper()
	raw, err := FromSwagger2([]byte(docs.SwaggerInfo.ReadDoc()))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func obj(v any) map[string]any { x, _ := v.(map[string]any); return x }

func TestFromSwagger2IsOpenAPI3(t *testing.T) {
	doc := build(t)
	if v, _ := doc["openapi"].(string); !strings.HasPrefix(v, "3.") {
		t.Fatalf("openapi = %v", doc["openapi"])
	}
	if _, ok := doc["swagger"]; ok {
		t.Error("converted doc still has a swagger field")
	}
	servers, _ := doc["servers"].([]any)
	if len(servers) != 1 || obj(servers[0])["url"] != "/" {
		t.Errorf("servers = %v, want [{url: /}]", doc["servers"])
	}
	schemes := obj(obj(doc["components"])["securitySchemes"])
	if obj(schemes["ApiKeyAuth"])["name"] != "X-API-Key" {
		t.Errorf("ApiKeyAuth = %v", schemes["ApiKeyAuth"])
	}
}

func TestExtractExamples(t *testing.T) {
	op := obj(obj(obj(build(t)["paths"])[ExtractPath])["post"])
	description, _ := op["description"].(string)
	media := obj(obj(obj(op["requestBody"])["content"])["application/json"])
	if _, ok := media["example"]; ok {
		t.Error("a single example would override the Examples dropdown")
	}
	got := obj(media["examples"])
	if len(got) != len(ExtractExamples) {
		t.Fatalf("%d examples in doc, want %d", len(got), len(ExtractExamples))
	}

	sites, err := filepath.Glob(filepath.Join("..", "..", "configs", "sites", "*.json"))
	if err != nil || len(sites) == 0 {
		t.Fatalf("no site configs: %v", err)
	}
	perSite := 0
	for _, ex := range ExtractExamples {
		if !ex.AIRule {
			perSite++
		}
	}
	if perSite != len(sites) {
		t.Errorf("%d examples for %d site configs; add one example per site", perSite, len(sites))
	}

	seen := map[string]bool{}
	for i, ex := range ExtractExamples {
		e := obj(got[ExampleKey(i)])
		if e == nil {
			t.Errorf("example %s missing", ExampleKey(i))
			continue
		}
		if e["summary"] == "" || e["summary"] == nil {
			t.Errorf("%s has no summary", ex.Key)
		}
		v := obj(e["value"])
		if v["url"] != ex.URL || v["request_id"] != ex.RequestID {
			t.Errorf("%s value = %v", ex.Key, v)
		}
		if len(ex.RequestID) > 128 {
			t.Errorf("%s request_id is over 128 chars", ex.Key)
		}
		u, err := url.Parse(ex.URL)
		if err != nil || u.Scheme != "https" {
			t.Errorf("%s url %q is not an https URL", ex.Key, ex.URL)
			continue
		}
		if !strings.Contains(description, "](<"+u.String()+">") {
			t.Errorf("the extraction description is missing a link to %s", u)
		}
		domain := strings.TrimPrefix(u.Hostname(), "www.")
		if ex.AIRule {
			// Served by the AI crawler's default rule, so it must have no config.
			if _, err := os.Stat(filepath.Join("..", "..", "configs", "sites", domain+".json")); err == nil {
				t.Errorf("%s is marked AIRule but configs/sites/%s.json exists", ex.Key, domain)
			}
			continue
		}
		if _, err := os.Stat(filepath.Join("..", "..", "configs", "sites", domain+".json")); err != nil {
			t.Errorf("%s: no site config for %s", ex.Key, domain)
		}
		if seen[domain] {
			t.Errorf("two examples for %s", domain)
		}
		seen[domain] = true
	}
}

func TestEngineExamples(t *testing.T) {
	doc := build(t)
	paths := obj(doc["paths"])
	engineOp := obj(obj(paths[extractEnginePath])["post"])
	engineDescription, _ := engineOp["description"].(string)
	extractOp := obj(obj(paths[ExtractPath])["post"])
	description, _ := extractOp["description"].(string)
	if id, _ := engineOp["operationId"].(string); id == "" || !strings.Contains(description, "(#/Extraction/"+id+")") {
		t.Error("the extraction description is missing a link to the engine operation")
	}
	media := obj(obj(obj(engineOp["requestBody"])["content"])["application/json"])
	examples := obj(media["examples"])
	schemas := obj(obj(doc["components"])["schemas"])
	engine := obj(obj(obj(schemas["ExtractEngineRequest"])["properties"])["engine"])
	allowed, _ := engine["enum"].([]any)
	if len(allowed) == 0 || len(examples) != len(allowed) {
		t.Fatalf("got %d examples for %d allowed engines", len(examples), len(allowed))
	}

	seen := make(map[string]bool, len(examples))
	for key, example := range examples {
		value := obj(obj(example)["value"])
		name, _ := value["engine"].(string)
		if seen[name] {
			t.Errorf("duplicate example for engine %q", name)
		}
		seen[name] = true
		target, _ := value["url"].(string)
		product, err := url.Parse(target)
		if err != nil || product.Scheme != "https" || product.Hostname() == "" {
			t.Errorf("%s has an invalid product URL %q", key, target)
		}
		if !strings.Contains(description, "| `"+name+"` | ") {
			t.Errorf("the extraction description is missing engine %q", name)
		}
	}
	for _, name := range allowed {
		if !seen[name.(string)] {
			t.Errorf("missing example for engine %q", name)
		}
		if !strings.Contains(engineDescription, "\n| `"+name.(string)+"`") {
			t.Errorf("the engine operation is missing a table row for %q", name)
		}
	}
}
