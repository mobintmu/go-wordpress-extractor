# AvalAI model recommendation for Ferguson Home

Ferguson Home uses `gemini-4-carbon` with evidence from AvalAI direct search. The instance default is `sonar`. The Sonar shortlist below remains available for comparison. [Search Arena review and model results](FERGUSONHOME_SEARCH_ARENA_REVIEW.md)

## Gemini 4 Carbon live check

The updated Go client returned HTTP 200 in 7.5 seconds for variant `3938155`. Gemini returned the product name and five specification rows, with an empty image field. AvalAI direct search supplied the matching retailer URL and snippet. The crawler passes the retrieved evidence to Gemini as the only language model for this site.

## GPT-6.2 Sol live checks

These runs used `web-2`. Use the restored `web-3` prompt when repeating the comparison with the current crawler.

| December 1, 2026 run | HTTP status | Time | Spec rows returned | Image |
| --- | ---: | ---: | ---: | --- |
| Direct Responses request | 200 | 9.9 s | 29, including all 27 reference rows | Missing |
| Updated Go client | 200 | 9.8 s | 30 | Missing |

Both runs included the matching Ferguson Home listing in the provider's search sources. The Go client call used the default 2,000-token output limit and reported 9,745 input tokens and 1,051 output tokens. Its 30 rows are a returned count. Exact fixture matches were counted for the direct run. Search can leave `image_url` empty even when the product and its specs are available. The HTML fixture contains the exact gallery URL for variant `3938155`. [Direct request](FERGUSONHOME_AVALAI_CURLS.md#gpt-62-sol), [Expected fixture](../testdata/sites/fergusonhome/duravit-starck-3-undermount-sink.json)

## Shortlisted models and pricing

AvalAI rates in USD, checked December 1, 2026. Token rates are per million tokens, and search fees are per query. [AvalAI pricing](https://docs.avalai.org/en/pricing)

| Shortlisted model | Input | Cached input | Output | Search fee (low / medium / high) |
| --- | ---: | ---: | ---: | ---: |
| `sonar-deep-research` | $2.00 | $1.00 | $8.00 | $0.005 / $0.005 / $0.005 |
| `sonar-reasoning-pro` | $2.00 | $1.00 | $8.00 | $0.006 / $0.010 / $0.014 |
| `sonar-pro` | $3.00 | $1.50 | $15.00 | $0.006 / $0.010 / $0.014 |

Deep Research also charges $3.00 per million reasoning tokens and $2.00 per million citation tokens. [AvalAI Deep Research pricing](https://docs.avalai.org/en/models/sonar-deep-research)

With 1,000 uncached input tokens, 1,000 output tokens, and one medium-context search, the estimated cost is $0.015 for `sonar-deep-research` before reasoning and citation charges, $0.020 for `sonar-reasoning-pro`, and $0.028 for `sonar-pro`. Use the AvalAI Usages dashboard to confirm billed amounts. [AvalAI usage and cost guide](https://docs.avalai.org/en/product-guides/developer/usage)

## What to compare

Use the [Duravit Starck 3 listing for variant `3938155`](https://www.fergusonhome.com/duravit-030549-0hole/s1666394?uid=3938155) with the full query string on every run. The [Ferguson Home config](../configs/sites/fergusonhome.com.json) uses `fetch.ai_fetch: web_search`. With AvalAI as the default engine, Ferguson Home selects `gemini-4-carbon` through `fetch.ai_search_model`. The instance default is `APP_AI_CRAWLER_SEARCH_MODEL`. `APP_AI_CRAWLER_MODEL` selects the model for extraction from fetched HTML. Selector learning requires page HTML and is irrelevant to this search benchmark. [Search implementation](../internal/fetch/aiengine.go#L228)

Compare `gemini-4-carbon`, `gpt-6.2-sol`, and the three shortlisted Sonar models on the same variant, with `sonar` as the baseline. Use the direct AvalAI requests to inspect provider responses and the local extractor to compare normalized product fields. [Ferguson Home curl requests](FERGUSONHOME_AVALAI_CURLS.md)

For a cross-provider comparison, give `deepseek-v4.1-flash` and `gemini-3.5-flash` the same saved page text and extraction prompt. That measures how well each model reads the same evidence. A live cross-provider comparison would need an explicit search integration and citation parsing for the chosen route, because search and citation formats vary by provider. [Saved HTML](../testdata/sites/fergusonhome/duravit-starck-3-undermount-sink.html), [AvalAI Gemini model card](https://docs.avalai.org/en/models/gemini-3.5-flash), [AvalAI search tools](https://docs.avalai.org/en/guides/tools)

## How to run the comparison

Load the AvalAI key through `APP_AI_CRAWLER_API_KEY` or `APP_AI_CRAWLER_API_KEY_FILE`. Use an extractor API key for requests to the local Go server. [Local setup](../README.md#run-locally)

Copy `configs` to a temporary directory and remove `fetch.ai_search_model` from the copied Ferguson Home config. Set `APP_SITE_CONFIG_DIR` to that copy so the benchmark uses the instance default. Start a local server with these temporary overrides. Restart it for each candidate, changing only `APP_AI_CRAWLER_SEARCH_MODEL`.

```bash
APP_SITE_CONFIG_DIR=/path/to/benchmark/configs \
APP_HTTP_PORT=8080 \
APP_AI_CRAWLER_ENABLED=true \
APP_DEFAULT_ENGINE=ai-crawler-avalai \
APP_AI_CRAWLER_BASE_URL=https://api.avalai.ir/v1 \
APP_AI_CRAWLER_SEARCH_MODEL=sonar \
APP_AI_CRAWLER_CACHE_TTL=0s \
APP_AI_CRAWLER_LEARN_SELECTORS=false \
go run ./cmd/server
```

Make one smoke-test request per candidate. Then collect five uncached responses per compatible model over a short window, keeping the prompt, temperature, limits, and target URL fixed. Save one JSON file per attempt, including failed responses. Use the same time window for both models where practical.

```bash
curl --silent --show-error --max-time 60 \
  --request POST http://127.0.0.1:8080/api/v1/extract \
  --header "X-API-Key: ${EXTRACTOR_API_KEY:?Set the local extractor API key}" \
  --header 'Content-Type: application/json' \
  --data '{"url":"https://www.fergusonhome.com/duravit-030549-0hole/s1666394?uid=3938155"}'
```

Record `status`, `error.code`, `source.model`, `source.fetched_with`, `source.sources`, `source.tokens`, `duration_ms`, and the product fields. A successful search result requires a Ferguson Home source and carries `AI_UNVERIFIED`. Check the listing and variant when scoring, since the crawler's source check verifies the domain. Use the saved fixture as the reference for the gallery URL and stable specs. [Search implementation](../internal/fetch/aiengine.go#L228)

## How to choose the winner

1. **Check identity and evidence.** Match product `s1666394` and the requested white variant `3938155`. The canonical product URL may omit `uid`. Count wrong or unconfirmed variant matches separately and give those runs zero verified coverage.
2. **Score stable fields.** Compare the title, canonical URL, primary image, description, and 27 specification rows with the [expected fixture JSON](../testdata/sites/fergusonhome/duravit-starck-3-undermount-sink.json). Verify features against the [saved HTML](../testdata/sites/fergusonhome/duravit-starck-3-undermount-sink.html). Deduplicate specs and allow equivalent units or formatting when the measurement and field mean the same thing. Report verified spec recall (`matched rows / 27`) and precision (`verified rows / unique rows returned`). Count unsupported or incorrect values as unverified for precision. Duravit can corroborate shared product specs where the exact attribute matches. [Duravit product data](https://la.pro.duravit.com/pro/html/default/402880943a1b6e1b013a1bd2494e0047.es-es.html?ncat=washbasins&nser=2100&product=613327)
3. **Check price and availability separately.** The fixture was captured on November 12, 2026 and shows a $140.99 sale price and $164.22 regular price. Score current price, currency, and availability only against a timestamped Ferguson Home reference for the same variant. Mark them unverified when current evidence is unavailable.
4. **Rank by verified coverage across attempts.** Report the verified field count, unsupported values, and usable response rate. Choose the model with the most repeatable verified coverage and no wrong-variant results in the pilot. Use total AvalAI cost per usable response, including search fees and failed attempts, and median latency to break ties. Keep `sonar` as the benchmark choice if the shortlist produces no repeatable gain. A finding on this URL applies to this product until checked on other Ferguson Home listings.
