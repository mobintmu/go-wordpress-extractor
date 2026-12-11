# Channel3 product URL engine

`channel3` is a fetch engine a product can select in [`configs/sites/`](../configs/sites/). It submits the product URL to Channel3 and maps the structured response into the existing `POST /api/v1/extract` response. Channel3 can fetch the merchant page when its catalog record is missing or stale.

## Channel3 skill for Codex

`channel3-api` is Channel3's development guide for coding agents. It packages a `SKILL.md` file and supporting references with examples for URL lookup, merchant offers, variants and other Channel3 endpoints. Codex loads the instructions when you select the skill or when the skill description matches your request. [Channel3 API skill guide](https://channel3.ai/docs/skills/channel3-api) · [Published skill source](https://github.com/channel3-ai/skills/tree/main/skills/channel3-api) · [OpenAI skill documentation](https://learn.chatgpt.com/docs/build-skills)

Run the publisher's command from the repository root with Node.js 22.20 or newer. `npx` runs the `skills` CLI, which downloads the selected skill from GitHub. By default the install applies to the current project. Choose Codex if prompted. [Channel3 installation guide](https://channel3.ai/docs/skills/channel3-api) · [Skills CLI documentation](https://github.com/vercel-labs/skills)

```bash
npx skills add channel3-ai/skills --skill channel3-api
```

To select Codex without prompts, use the following form. Verify the project installation by checking that `.agents/skills/channel3-api/SKILL.md` is readable. Codex CLI and the IDE extension expose installed skills through `/skills` or the `$` picker. Restart Codex if the new entry is missing after installation. [Skills CLI command reference](https://github.com/vercel-labs/skills/blob/main/docs/commands.md) · [OpenAI skill discovery and invocation](https://learn.chatgpt.com/docs/build-skills)

```bash
npx skills add channel3-ai/skills --skill channel3-api --agent codex --yes
```

The project installation was verified at [`.agents/skills/channel3-api/SKILL.md`](../.agents/skills/channel3-api/SKILL.md). The CLI also recorded the GitHub source and content hash in [skills-lock.json](../skills-lock.json).

Example integration prompt

```text
Use $channel3-api and md/CHANNEL3_ENGINE_PROPOSAL.md to implement the
channel3 fetch engine and per-product engine selection in this Go repository.
Use POST /v1/lookup and preserve the requested URL, including variant query parameters.
Map available product fields and accept partial results. Test the
request and response handling with a mock HTTP server.
```

The installer sets up the coding agent's reference material. The engine is implemented in Go. At runtime, the extractor uses Go's HTTP client and the Channel3 API key from the service environment. Node.js is used for skill installation, and the Go service has no runtime dependency on it. The skill's curl example and the lookup OpenAPI schema provide the request and response contract for the Go implementation. [Channel3 skill source](https://github.com/channel3-ai/skills/blob/main/skills/channel3-api/SKILL.md) · [Lookup OpenAPI schema](https://channel3.ai/docs/api-reference/v1/lookup-product.md)

The skill reports that uncached lookups typically take 2–10 seconds, with sub-second responses for cached lookups. The proposed 20-second timeout gives the pilot room for an uncached request. Measure both timings with the repository samples before choosing a production timeout. [Channel3 skill lookup notes](https://github.com/channel3-ai/skills/blob/main/skills/channel3-api/SKILL.md)

## Channel3 API contract

- Send `POST https://api.trychannel3.com/v1/lookup` with `Content-Type: application/json`, an `x-api-key` header and a JSON object containing `url`. HTTP 200 returns an object with a `product` property. The response includes a Channel3 product ID and can include images, descriptions, variants, attributes and merchant offers. Catalog IDs can be used with the product detail endpoint. The lookup reference describes display-only results for merchants outside the catalog. [Getting started](https://channel3.ai/docs) · [URL lookup guide](https://channel3.ai/docs/guides/url-lookup) · [Product Lookup API](https://channel3.ai/product-lookup-api) · [Lookup API reference and OpenAPI schema](https://channel3.ai/docs/api-reference/v1/lookup-product)
- The request also accepts `max_staleness_hours` (default `3`, minimum `1`) and `realtime_fetch` (default `true`). With `realtime_fetch: false`, Channel3 serves catalog data even when stale and returns 404 for URLs outside the catalog. The E2E suite defaults to catalog-only lookup, with one real-time case. [Lookup OpenAPI schema](https://channel3.ai/docs/api-reference/v1/lookup-product.md)
- The linked dashboard was inaccessible during review. Account usage, available credits and account-specific limits for the selected November 4–December 4, 2026 window remain unverified. Channel3 documents 5 lookups per second per key on its default plan and a daily quota shared across endpoints. [Channel3 dashboard](https://trychannel3.com/dashboard?tz=Asia%2FTehran&startDate=2026-11-04&endDate=2026-12-04) · [Rate limits](https://channel3.ai/docs/faq/rate-limits)

## Environment variables

Use `sudo ./deploy.sh channel3 enable` or option 10 in `./menu.sh` to enable Channel3 and enter the provider key. The scripts save a newly entered key in `secrets/channel3_api_key`. The deployment command also provides `channel3 status` and `channel3 disable`. Restart the server after changing the engine settings.

These are the service settings. Enable the engine and supply one credential source. The defaults cover the other engine settings.

| Variable | Required | Default and behavior |
| --- | --- | --- |
| `APP_CHANNEL3_ENABLED` | Yes, to enable the engine | `false`. Set to `true` on the pilot instance. |
| `APP_CHANNEL3_API_KEY` | One key source is required when enabled | Empty. Raw Channel3 key sent in the upstream `x-api-key` header. Takes precedence over the file. |
| `APP_CHANNEL3_API_KEY_FILE` | Alternative to the raw key | Empty. Path to a file containing only the key. Use a mounted file such as `/app/secrets/channel3_api_key` in Docker. |
| `APP_CHANNEL3_TIMEOUT` | Optional | `20s`. Upper bound for the outbound call. Use the shortest of this duration, the site's `fetch.timeout_seconds` when set, and the remaining request deadline. |
| `APP_CHANNEL3_MIN_INTERVAL_MS` | Optional | `250`. Minimum interval between lookup starts per process, across sites. The shared per-key limit still applies across replicas and other callers. |

```dotenv
APP_CHANNEL3_ENABLED=true
APP_CHANNEL3_API_KEY_FILE=/app/secrets/channel3_api_key
APP_CHANNEL3_TIMEOUT=20s
APP_CHANNEL3_MIN_INTERVAL_MS=250
```

The server trims the key and fails startup if Channel3 is enabled and no usable key is configured. [.env.example](../.env.example) lists all five settings and [docker-compose.yaml](../docker-compose.yaml) passes them to the extractor. The production endpoint is fixed. The mock tests inject their own endpoint.

Existing settings still apply. `APP_MAX_REQUEST_DURATION` (default `3m`) limits the whole extraction, including waits. Set `APP_PROXY_HOST` and `APP_PROXY_PORT` together if deployment egress requires the existing proxy. `APP_SITE_CONFIG_DIR` (default `configs`, `/app/configs` in Compose) locates the site files. The extractor continues to use its existing client authentication with `APP_API_KEYS_FILE` and `APP_API_KEY_PEPPER`. In the examples below, `KEY` is the extractor client key, `API` is its base URL (for example `http://127.0.0.1`), and `CHANNEL3_API_KEY` is Channel3's documented shell variable for direct calls. [Extractor key setup](SETUP_KEYS.md) · [Extractor curl examples](CURL_EXAMPLES.md) · [Channel3 URL lookup guide](https://channel3.ai/docs/guides/url-lookup)

## Request and response examples

Both success bodies below use synthetic values with the existing Ferguson Home fixture URL. They illustrate the documented Channel3 schema and the extractor mapping. Live lookup results for the repository samples remain unverified.

### Direct Channel3 request

```bash
curl -sS -i --max-time 25 -X POST 'https://api.trychannel3.com/v1/lookup' \
  -H "x-api-key: ${CHANNEL3_API_KEY:?set the Channel3 API key}" \
  -H 'Content-Type: application/json' \
  --data-binary '{"url":"https://www.fergusonhome.com/duravit-030549-0hole/s1666394"}'
```

Example Channel3 HTTP 200 body. [Lookup OpenAPI schema](https://channel3.ai/docs/api-reference/v1/lookup-product.md)

```json
{
  "product": {
    "id": "sample-duravit-030549",
    "title": "Duravit Starck 3 Undermount Bathroom Sink",
    "description": "White ceramic undermount bathroom sink.",
    "images": [
      {
        "url": "https://images.example.com/duravit-starck-3.jpg",
        "is_main_image": true
      }
    ],
    "offers": [
      {
        "url": "https://www.fergusonhome.com/duravit-030549-0hole/s1666394",
        "domain": "fergusonhome.com",
        "price": {
          "price": 156.66,
          "compare_at_price": 180.00,
          "currency": "USD"
        },
        "availability": "InStock"
      }
    ]
  }
}
```

### Extractor request

Use `fetch.product_engines` in each site's JSON file to select engines by normalized product URL. A matching entry selects one engine for that request. URLs without an entry use the site's existing `fetch.engine` selection. Normalize configured URLs and incoming URLs using the same rules, preserving variant query parameters such as `uid`. Validate each configured URL against the site's domains and product paths.

For example, add this property inside the existing `fetch` block in [the Ferguson Home site config](../configs/sites/fergusonhome.com.json) and bump the config version. The entry selects Channel3 for the Duravit URL in the request below.

```json
{
  "product_engines": {
    "https://www.fergusonhome.com/duravit-030549-0hole/s1666394": "channel3"
  }
}
```

Set `fetch.channel3_realtime_fetch` to `true` for a site when Channel3 may fetch stale or uncatalogued URLs. It defaults to `false` for catalog-only requests.

```bash
curl -sS -i --max-time 190 -X POST "${API:?set the extractor base URL}/api/v1/extract" \
  -H "X-API-Key: ${KEY:?set the extractor client key}" \
  -H 'Content-Type: application/json' \
  --data-binary '{"url":"https://www.fergusonhome.com/duravit-030549-0hole/s1666394","request_id":"channel3-ferguson-duravit"}'
```

Example extractor HTTP 200 body. The fixture response has price and availability, with specifications absent.

```json
{
  "status": "success",
  "request_id": "channel3-ferguson-duravit",
  "url": "https://www.fergusonhome.com/duravit-030549-0hole/s1666394",
  "site_id": "fergusonhome",
  "config_version": "2026-12-11.1",
  "config_origin": "config",
  "started_at": "2026-12-11T09:00:00Z",
  "finished_at": "2026-12-11T09:00:02Z",
  "duration_ms": 2000,
  "source": {
    "engine": "channel3",
    "site_contacted": false
  },
  "completeness": "partial",
  "product": {
    "title": "Duravit Starck 3 Undermount Bathroom Sink",
    "url": "https://www.fergusonhome.com/duravit-030549-0hole/s1666394",
    "image_url": "https://images.example.com/duravit-starck-3.jpg",
    "description": "White ceramic undermount bathroom sink.",
    "price": {
      "current": 15666,
      "regular": 18000,
      "currency": "USD",
      "raw": "",
      "state": "available"
    }
  },
  "unavailable_fields": [
    {
      "field": "specs",
      "reason": "NOT_IN_CHANNEL3_RESPONSE",
      "message": "Channel3 did not return specifications for this product."
    }
  ],
  "warnings": []
}
```

## Optional product fields

Every extracted field is optional, including title, price, stock status and variant image. A successful lookup containing a product object, even an empty one, returns `status: "success"`. Missing fields produce `completeness: "partial"` and appear in `unavailable_fields`. The request URL is still returned as `product.url`. Channel3 uses a single lookup per request, with no LLM calls or supplemental field verification.

| Extractor field | Mapping |
| --- | --- |
| `product.title`, `description`, `features` | Use trimmed `product.title`, `description`, and `key_features` when supplied. |
| `product.url` | Keep the requested merchant URL, including variant parameters such as Ferguson Home's `uid`. |
| `product.image_url` | Use the first absolute HTTP(S) image marked `is_main_image`, then the first absolute HTTP(S) `images[].url`. |
| `product.price` | Use the first offer Channel3 labels with the requested merchant's domain. Map `price.price` and `price.compare_at_price` to `current` and `regular`, converting USD/EUR amounts to integer cents and using IRT only when the amount is in toman. Use null for absent or unsupported amounts and leave `raw` empty. |
| `product.price.state` | Map `InStock` and `OutOfStock` from that offer to `available` and `out_of_stock`. Use `unknown` when that offer or a supported stock value is absent. |
| `product.specs` | Map `structured_attributes` arrays to name/value pairs in stable attribute-key order when supplied. |
| `source`, `completeness` | Set `source.engine=channel3` and `site_contacted=false` for direct contact by the extractor. Use the existing completeness and missing-field arrays, with reason `NOT_IN_CHANNEL3_RESPONSE` for missing title, image, description, price, stock or specifications. |

Price, stock and images reflect the values reported by Channel3. For variant URLs, the returned fields may describe the merchant listing as a whole. [Channel3 Product and ProductOffer schemas](https://channel3.ai/docs/api-reference/v1/lookup-product.md) · [Extractor response types](../internal/extract/types.go)

## Failure behavior

Return Channel3 lookup failures directly to the caller. A request routed to `channel3` uses that engine only. Keep the extractor's HTTP 200 envelope for completed extraction failures. Set `status: "failed"`, `error.stage: "fetch"` for upstream failures and `source.engine: "channel3"` when the engine ran. Add Channel3-specific failure evidence for upstream HTTP status, attempt count and a validated `Retry-After` if present. Keep the upstream body and credentials out of evidence.

| Channel3 result | Extractor code |
| --- | --- |
| 401 | `CHANNEL3_AUTH_FAILED` |
| 402 | `CHANNEL3_QUOTA_EXCEEDED` |
| 404 | `CHANNEL3_NO_RESULT` |
| 422 for a rejected URL or disallowed domain | `CHANNEL3_URL_REJECTED` |
| 429 | `CHANNEL3_RATE_LIMITED` with retry timing when supplied |
| Provider 504 or outbound lookup timeout | `FETCH_TIMEOUT` |
| Overall extraction deadline expires | `DEADLINE_EXCEEDED` |
| Other unexpected HTTP status, malformed or oversized JSON, missing product envelope, or upstream transport failure | `CHANNEL3_PROVIDER_ERROR` |

For example, Channel3 can return HTTP 404 with `{"detail":"Product not found"}`. The extractor would return HTTP 200 with `status: "failed"` and `error.code: "CHANNEL3_NO_RESULT"`. The engine makes a single upstream attempt per request. A site configured for Channel3 on an instance where it is disabled receives the existing `ENGINE_UNAVAILABLE` failure. [Lookup OpenAPI schema](https://channel3.ai/docs/api-reference/v1/lookup-product.md) · [Rate limits](https://channel3.ai/docs/faq/rate-limits) · [Router](../internal/fetch/router.go)

## Implementation and tests

- [The Channel3 engine](../internal/fetch/channel3.go) uses the egress client with a fixed HTTPS endpoint, redirects disabled, and a 2 MiB response limit. The rate limiter and timeout respect the request context. The engine is wired into the [server](../internal/app/app.go) and [`sitectl`](../internal/sitectl/sitectl.go).
- [The router](../internal/fetch/router.go) resolves `fetch.product_engines` before using the site-level selection. [The extraction service](../internal/extract/fromchannel3.go) maps the provider's JSON directly into a product with optional fields.
- Prometheus exposes `extract_channel3_lookup_duration_seconds`, a histogram labeled by upstream HTTP status and failure code. The histogram count gives the number of lookups.
- The [mock E2E suite](../test/e2e/channel3_mock_test.go) checks the outbound request, product overrides, optional fields, price conversion, timeouts, malformed JSON, provider status mapping and disabled routing.

```bash
go test ./test/e2e -run '^TestChannel3(Mock|Disabled)$' -count=1 -v
```

The live cases use the [Ferguson Home PROFLO White variant](https://www.fergusonhome.com/proflo-pf1812u/s1078963?uid=2591004) and the [West Elm Yamazaki console table](https://www.westelm.com/products/yamazaki-sofa-back-console-table-w-shelf-d18054/).

Run the [live E2E cases](../test/e2e/channel3_live_test.go) with `CHANNEL3_API_KEY` already exported. A full run sends two requests with zero retries. Ferguson Home sends `realtime_fetch: true` and West Elm sends `realtime_fetch: false`. A catalog miss is reported as a failed case. A product object with any or all fields missing passes.

```bash
CHANNEL3_LIVE_TEST=1 go test ./test/e2e -run '^TestChannel3Live$' -count=1 -v
```

Roll out Channel3 by editing the desired product entries in `configs/sites/`. Success rate and response time are observational metrics. To switch a product back, restore its previous engine entry.
