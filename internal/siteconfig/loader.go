package siteconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/andybalholm/cascadia"
)

const (
	TemplatesDir = "templates"
	SitesDir     = "sites"

	defaultUserAgent = "ProductExtractor/1.0"
	defaultDelayMS   = 1000
	defaultTimeout   = 30
	defaultRetries   = 2
)

var (
	siteIDPattern  = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	hostPattern    = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9-]{2,63}$`)
	templateNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
)

// Entry is one site file after loading. When the file is invalid, Site is
// nil and Err explains why; the entry still claims its domains so requests
// get CONFIG_INVALID instead of SITE_NOT_CONFIGURED.
type Entry struct {
	File     string
	SiteID   string
	Version  string
	Template string
	Domains  []string
	Site     *Site
	Err      error
	// Origin is OriginConfig (configs/sites/), OriginLearned
	// (configs/learned/) or OriginDefault (the built-in AI rule).
	Origin string
}

// Entry origins.
const (
	OriginConfig  = "config"
	OriginLearned = "learned"
	OriginDefault = "default"
)

// Status returns enabled, disabled, or invalid.
func (e *Entry) Status() string {
	switch {
	case e.Err != nil:
		return "invalid"
	case !e.Site.IsEnabled():
		return "disabled"
	default:
		return "enabled"
	}
}

// LoadDir reads templates and sites from dir. Individual bad files become
// invalid entries; an error is returned only when the directory itself
// cannot be read.
func LoadDir(dir string) ([]*Entry, error) {
	templates, err := readTemplates(filepath.Join(dir, TemplatesDir))
	if err != nil {
		return nil, err
	}
	files, err := filepath.Glob(filepath.Join(dir, SitesDir, "*.json"))
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(filepath.Join(dir, SitesDir)); err != nil {
		return nil, fmt.Errorf("read sites directory: %w", err)
	}
	sort.Strings(files)
	entries := make([]*Entry, 0, len(files))
	for _, f := range files {
		entries = append(entries, loadSite(f, templates))
	}
	markDuplicateDomains(entries)
	return entries, nil
}

type rawTemplate struct {
	data map[string]any
	err  error
}

func readTemplates(dir string) (map[string]rawTemplate, error) {
	out := map[string]rawTemplate{}
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".json")
		m, err := readObject(f)
		out[name] = rawTemplate{data: m, err: err}
	}
	return out, nil
}

func readObject(path string) (map[string]any, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}
	if m == nil {
		return nil, errors.New("file must contain a JSON object")
	}
	return m, nil
}

func loadSite(path string, templates map[string]rawTemplate) *Entry {
	e := &Entry{File: path, Origin: OriginConfig}
	// Fallback identity from the file name, so a broken file still claims its domain.
	base := strings.TrimSuffix(filepath.Base(path), ".json")
	e.Domains = []string{NormalizeHost(base)}
	e.SiteID = base

	raw, err := readObject(path)
	if err != nil {
		e.Err = err
		return e
	}
	if id, ok := raw["site_id"].(string); ok && id != "" {
		e.SiteID = id
	}
	if v, ok := raw["version"].(string); ok {
		e.Version = v
	}
	if t, ok := raw["extends"].(string); ok {
		e.Template = t
	}
	if ds, ok := raw["domains"].([]any); ok && len(ds) > 0 {
		var domains []string
		for _, d := range ds {
			if s, ok := d.(string); ok {
				domains = append(domains, NormalizeHost(s))
			}
		}
		if len(domains) > 0 {
			e.Domains = domains
		}
	}

	merged, err := resolve(raw, templates, map[string]bool{})
	if err != nil {
		e.Err = err
		return e
	}
	site, err := decodeSite(merged)
	if err != nil {
		e.Err = err
		return e
	}
	if err := Validate(site); err != nil {
		e.Err = err
		return e
	}
	e.Site = site
	e.SiteID, e.Version, e.Domains = site.SiteID, site.Version, site.Domains
	return e
}

// resolve applies the extends chain: each parent is merged under its child.
func resolve(obj map[string]any, templates map[string]rawTemplate, seen map[string]bool) (map[string]any, error) {
	parentName, _ := obj["extends"].(string)
	if parentName == "" {
		return obj, nil
	}
	if !templateNameRe.MatchString(parentName) {
		return nil, fmt.Errorf("extends: invalid template name %q", parentName)
	}
	if seen[parentName] {
		return nil, fmt.Errorf("extends: template cycle at %q", parentName)
	}
	seen[parentName] = true
	t, ok := templates[parentName]
	if !ok {
		return nil, fmt.Errorf("extends: template %q not found in %s/", parentName, TemplatesDir)
	}
	if t.err != nil {
		return nil, fmt.Errorf("template %q: %w", parentName, t.err)
	}
	parent, err := resolve(t.data, templates, seen)
	if err != nil {
		return nil, err
	}
	merged := Merge(parent, obj)
	merged["extends"] = obj["extends"]
	return merged, nil
}

// Merge deep-merges override onto base. Objects merge key by key; arrays
// and scalars in override replace base. Neither input is modified.
func Merge(base, override map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(override))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range override {
		if bm, ok := out[k].(map[string]any); ok {
			if om, ok := v.(map[string]any); ok {
				out[k] = Merge(bm, om)
				continue
			}
		}
		out[k] = v
	}
	return out
}

func decodeSite(m map[string]any) (*Site, error) {
	stripMeta(m)
	b, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var s Site
	if err := dec.Decode(&s); err != nil {
		return nil, fmt.Errorf("schema: %w", err)
	}
	return &s, nil
}

var regionPattern = regexp.MustCompile(`^[a-z]{2}-[a-z]{2}$`)

// validateSearch checks fetch.alternate_engines and fetch.search, and fills
// the search defaults for search sites.
func validateSearch(s *Site, add func(string, ...any)) {
	search := IsSearchEngine(s.Fetch.Engine)
	if len(s.Fetch.AlternateEngines) > 0 && !search {
		add("fetch.alternate_engines is only allowed when fetch.engine is a search engine (%s)", SearchEngineList())
	}
	seen := map[string]bool{s.Fetch.Engine: true}
	for i, e := range s.Fetch.AlternateEngines {
		if !IsSearchEngine(e) && e != EngineUnwrangle {
			add("fetch.alternate_engines[%d] %q must be a search engine (%s) or %q", i, e, SearchEngineList(), EngineUnwrangle)
		}
		if seen[e] {
			add("fetch.alternate_engines[%d] %q is listed twice or repeats fetch.engine", i, e)
		}
		seen[e] = true
	}
	if !search {
		if s.Fetch.Search != nil {
			add("fetch.search is only allowed when fetch.engine is a search engine (%s)", SearchEngineList())
		}
		return
	}
	if s.Fetch.Search == nil {
		s.Fetch.Search = &Search{}
	}
	sc := s.Fetch.Search
	if sc.Region == "" {
		sc.Region = "wt-wt"
	}
	if !regionPattern.MatchString(sc.Region) {
		add("fetch.search.region %q must look like \"us-en\" (<country>-<lang>), or \"wt-wt\" for no region", sc.Region)
	}
	if len(sc.Queries) == 0 {
		sc.Queries = []string{QuerySiteSlug, QueryURL}
	}
	if len(sc.Queries) > 2 {
		add("fetch.search.queries may list at most 2 queries")
	}
	used := map[string]bool{}
	for i, q := range sc.Queries {
		if q != QuerySiteSlug && q != QueryURL {
			add("fetch.search.queries[%d] %q must be %q or %q", i, q, QuerySiteSlug, QueryURL)
		}
		if used[q] {
			add("fetch.search.queries[%d] %q is listed twice", i, q)
		}
		used[q] = true
	}
	for i, t := range sc.TitleStrip {
		if strings.TrimSpace(t) == "" {
			add("fetch.search.title_strip[%d] must not be empty", i)
		}
	}
	for i, p := range sc.IgnoreParams {
		if strings.TrimSpace(p) == "" {
			add("fetch.search.ignore_params[%d] must not be empty", i)
		}
	}
}

// SearchWarnings lists fetch settings that have no effect for a search
// site, because the site is never fetched. sitectl validate prints them.
func SearchWarnings(s *Site) []string {
	if s == nil || !IsSearchEngine(s.Fetch.Engine) {
		return nil
	}
	var out []string
	if s.Fetch.UserAgent != "" && s.Fetch.UserAgent != defaultUserAgent || len(s.Fetch.UserAgents) > 0 {
		out = append(out, "fetch.user_agents has no effect with a search engine: the site is never fetched")
	}
	if s.Fetch.RespectRobotsTxt != nil && !*s.Fetch.RespectRobotsTxt {
		out = append(out, "fetch.respect_robots_txt has no effect with a search engine: the site is never fetched")
	}
	if sc := s.Fetch.Search; sc != nil && sc.Region != "" && sc.Region != "wt-wt" && !EngineUsesRegion(s.Fetch.Engine) {
		out = append(out, fmt.Sprintf("fetch.search.region has no effect with the %s engine: it has no region parameter", s.Fetch.Engine))
	}
	return out
}

// stripMeta removes "$schema", "$comment", and other "$" keys at any depth.
func stripMeta(m map[string]any) {
	for k, v := range m {
		if strings.HasPrefix(k, "$") {
			delete(m, k)
			continue
		}
		if child, ok := v.(map[string]any); ok {
			stripMeta(child)
		}
	}
}

// Validate applies defaults and checks a decoded site. It mirrors
// configs/schema/site-config.v1.json and adds checks JSON Schema cannot
// express, such as compiling selectors and regular expressions.
func Validate(s *Site) error {
	var errs []string
	add := func(format string, a ...any) { errs = append(errs, fmt.Sprintf(format, a...)) }

	if s.SchemaVersion != 1 {
		add("schema_version must be 1")
	}
	if !siteIDPattern.MatchString(s.SiteID) {
		add("site_id %q must be lowercase letters, digits, '-' or '_'", s.SiteID)
	}
	if strings.TrimSpace(s.Version) == "" {
		add("version is required")
	}
	if len(s.Domains) == 0 {
		add("domains must list at least one hostname")
	}
	for i, d := range s.Domains {
		n := NormalizeHost(d)
		if !hostPattern.MatchString(n) {
			add("domains[%d] %q is not a valid hostname", i, d)
		}
		s.Domains[i] = n
	}

	// Fetch defaults and ranges.
	switch s.Fetch.Engine {
	case "":
		s.Fetch.Engine = EngineHTTP
	case EngineHTTP, EngineBrowser, EngineDefault, EngineChannel3, EngineUnwrangle:
	default:
		if !IsAIEngine(s.Fetch.Engine) && !IsSearchEngine(s.Fetch.Engine) {
			add("fetch.engine %q must be %q, %q, %q, %q, %q, an AI engine (%s) or a search engine (%s)", s.Fetch.Engine, EngineHTTP, EngineBrowser, EngineDefault, EngineChannel3, EngineUnwrangle, strings.Join(AIEngines, ", "), SearchEngineList())
		}
	}
	ai := s.IsAI()
	structured := s.Fetch.Engine == EngineChannel3 || s.Fetch.Engine == EngineUnwrangle
	needsSelectors := !ai && !structured
	if s.Fetch.Engine == EngineUnwrangle || slices.Contains(s.Fetch.AlternateEngines, EngineUnwrangle) {
		for _, host := range s.Domains {
			if UnwranglePlatform(host) == "" {
				add("unwrangle does not support hostname %q", host)
			}
		}
	}
	for _, engine := range s.Fetch.ProductEngines {
		if engine == EngineHTTP || engine == EngineBrowser {
			needsSelectors = true
		}
	}
	switch s.Fetch.AIFetch {
	case "", EngineHTTP, EngineBrowser, AIFetchWebSearch:
		if s.Fetch.AIFetch != "" && !ai {
			add("fetch.ai_fetch requires %q or an AI engine (%s)", EngineDefault, strings.Join(AIEngines, ", "))
		}
	default:
		add("fetch.ai_fetch must be %q, %q or %q", EngineHTTP, EngineBrowser, AIFetchWebSearch)
	}
	if model := s.Fetch.AISearchModel; model != "" {
		if s.Fetch.AIFetch != AIFetchWebSearch || (s.Fetch.Engine != EngineAICrawler && s.Fetch.Engine != EngineDefault) {
			add("fetch.ai_search_model requires fetch.ai_fetch %q and fetch.engine %q or %q", AIFetchWebSearch, EngineAICrawler, EngineDefault)
		}
		if strings.IndexFunc(model, unicode.IsSpace) >= 0 || strings.EqualFold(model, "none") {
			add("fetch.ai_search_model must be a model id without whitespace and cannot be none")
		}
	}
	validateSearch(s, add)
	for i, ua := range s.Fetch.UserAgents {
		if strings.TrimSpace(ua) == "" {
			add("fetch.user_agents[%d] must not be empty", i)
		}
	}
	if s.Fetch.UserAgent == "" {
		s.Fetch.UserAgent = defaultUserAgent
	}
	if s.Fetch.DelayMS == nil {
		s.Fetch.DelayMS = intPtr(defaultDelayMS)
	}
	if s.Fetch.TimeoutSeconds == 0 {
		s.Fetch.TimeoutSeconds = defaultTimeout
	}
	if s.Fetch.Retries == nil {
		s.Fetch.Retries = intPtr(defaultRetries)
	}
	if s.Fetch.RespectRobotsTxt == nil {
		t := true
		s.Fetch.RespectRobotsTxt = &t
	}
	if *s.Fetch.DelayMS < 0 || *s.Fetch.DelayMS > 60000 {
		add("fetch.delay_ms must be between 0 and 60000")
	}
	if s.Fetch.TimeoutSeconds < 1 || s.Fetch.TimeoutSeconds > 120 {
		add("fetch.timeout_seconds must be between 1 and 120")
	}
	if *s.Fetch.Retries < 0 || *s.Fetch.Retries > 5 {
		add("fetch.retries must be between 0 and 5")
	}

	// Locale.
	if s.Locale.PriceUnit == "" {
		s.Locale.PriceUnit = UnitToman
	}
	switch s.Locale.PriceUnit {
	case UnitToman, UnitRial, UnitUSD, UnitEUR:
	case UnitAuto:
		if (!ai && !structured) || needsSelectors {
			add("locale.price_unit %q requires %q, %q, %q or an AI engine (%s) without HTTP or browser overrides", UnitAuto, EngineDefault, EngineChannel3, EngineUnwrangle, strings.Join(AIEngines, ", "))
		}
	default:
		add("locale.price_unit must be %q, %q, %q, or %q", UnitToman, UnitRial, UnitUSD, UnitEUR)
	}

	// Product page.
	p := &s.Pages.Product
	if len(p.Match) == 0 {
		add("pages.product.match must list at least one pattern")
	}
	s.compiledMatch = nil
	for i, m := range p.Match {
		re, err := regexp.Compile(m)
		if err != nil {
			add("pages.product.match[%d]: %v", i, err)
			continue
		}
		s.compiledMatch = append(s.compiledMatch, re)
	}
	validateProductEngines(s, add)
	checkSelector := func(name, sel string, required bool) {
		if sel == "" {
			if required {
				add("%s is required", name)
			}
			return
		}
		if _, err := cascadia.Compile(sel); err != nil {
			add("%s: invalid selector %q: %v", name, sel, err)
		}
	}
	// AI and structured lookup engines can build a product without selectors.
	checkSelector("pages.product.root", p.Root, needsSelectors)
	checkSelector("pages.product.price_area", p.PriceArea, false)
	checkSelector("pages.product.availability.out_of_stock", p.Availability.OutOfStock, false)
	checkSelector("pages.product.availability.order_button", p.Availability.OrderButton, false)
	if sp := p.Specs; sp != nil {
		checkSelector("pages.product.specs.group", sp.Group, false)
		checkSelector("pages.product.specs.title", sp.Title, false)
		siblings := sp.Layout == SpecsSiblings
		switch sp.Layout {
		case "", SpecsRows:
		case SpecsSiblings:
			if sp.Row != "" {
				add("pages.product.specs.row is not used with layout siblings")
			}
		default:
			add("pages.product.specs.layout must be rows or siblings")
		}
		checkSelector("pages.product.specs.row", sp.Row, !siblings)
		checkSelector("pages.product.specs.name", sp.Name, true)
		checkSelector("pages.product.specs.value", sp.Value, !siblings)
		checkSelector("pages.product.specs.exclude", sp.Exclude, false)
		if sp.Title != "" && sp.Group == "" {
			add("pages.product.specs.title needs pages.product.specs.group")
		}
	}
	if p.Features != nil {
		checkSelector("pages.product.features.selector", p.Features.Selector, true)
	}
	if len(p.Fields) == 0 && needsSelectors {
		add("pages.product.fields must define at least title")
	}
	for name, f := range p.Fields {
		if !isKnownField(name) {
			add("pages.product.fields.%s is not a known field (known: %s)", name, strings.Join(KnownFields, ", "))
			continue
		}
		checkSelector("pages.product.fields."+name+".selector", f.Selector, true)
		switch f.Pick {
		case "":
			f.Pick = PickFirst
		case PickFirst, PickLast, PickJoin:
		default:
			add("pages.product.fields.%s.pick must be first, last, or join", name)
		}
		for _, a := range f.Attr {
			if strings.TrimSpace(a) == "" {
				add("pages.product.fields.%s.attr must not contain empty names", name)
			}
		}
		p.Fields[name] = f
	}

	// Validation rules.
	if s.Validation.RequiredFields == nil {
		s.Validation.RequiredFields = []string{FieldTitle}
	}
	for _, rf := range s.Validation.RequiredFields {
		if !isKnownField(rf) {
			add("validation.required_fields: unknown field %q", rf)
		} else if _, ok := p.Fields[rf]; !ok && needsSelectors {
			add("validation.required_fields: %q has no selector in pages.product.fields", rf)
		}
	}

	if s.Learned != nil {
		validateLearned(s, add)
	}

	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

func validateProductEngines(s *Site, add func(string, ...any)) {
	if len(s.Fetch.ProductEngines) == 0 {
		return
	}
	normalized := make(map[string]string, len(s.Fetch.ProductEngines))
	for raw, engine := range s.Fetch.ProductEngines {
		target, err := NormalizeProductURL(raw)
		if err != nil {
			add("fetch.product_engines[%q]: %v", raw, err)
			continue
		}
		if !s.HasDomain(target.Hostname()) || !s.MatchesProductPath(target.Path) {
			add("fetch.product_engines[%q] must match this site's domains and product paths", raw)
			continue
		}
		switch engine {
		case EngineHTTP, EngineBrowser, EngineDefault, EngineChannel3, EngineUnwrangle:
		default:
			if !IsAIEngine(engine) && !IsSearchEngine(engine) {
				add("fetch.product_engines[%q]: unknown fetch engine %q", raw, engine)
				continue
			}
		}
		if engine == EngineUnwrangle && UnwranglePlatform(target.Hostname()) == "" {
			add("fetch.product_engines[%q]: unwrangle does not support hostname %q", raw, target.Hostname())
			continue
		}
		key := target.String()
		if _, exists := normalized[key]; exists {
			add("fetch.product_engines contains duplicate normalized URL %q", key)
			continue
		}
		normalized[key] = engine
	}
	if len(normalized) == len(s.Fetch.ProductEngines) {
		s.Fetch.ProductEngines = normalized
	}
}

func isKnownField(name string) bool {
	for _, k := range KnownFields {
		if k == name {
			return true
		}
	}
	return false
}

func markDuplicateDomains(entries []*Entry) {
	owner := map[string]*Entry{}
	for _, e := range entries {
		for _, d := range e.Domains {
			if prev, ok := owner[d]; ok && prev != e {
				msg := fmt.Errorf("domain %q is claimed by both %s and %s", d, filepath.Base(prev.File), filepath.Base(e.File))
				prev.Err, prev.Site = msg, nil
				e.Err, e.Site = msg, nil
				continue
			}
			owner[d] = e
		}
	}
}

// NormalizeHost lowercases a hostname and removes a trailing dot.
func NormalizeHost(h string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(h)), ".")
}

func intPtr(v int) *int { return &v }
