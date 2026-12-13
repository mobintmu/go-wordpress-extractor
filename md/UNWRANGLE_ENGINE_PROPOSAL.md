# Unwrangle product extraction engine proposal

`unwrangle` is an opt-in engine for `POST /api/v1/extract` and `POST /api/v1/extract/engine`. Unwrangle exposes retailer-specific product-detail APIs. Each supported retailer needs an explicit hostname mapping and a response adapter. The provider also offers search, categories, and reviews. The first release covers product-detail lookups by URL. [Unwrangle supported platforms](https://docs.unwrangle.com/#supported-platforms)

## Site coverage

| Site already configured in this repository | Unwrangle `platform` | Proposed rollout | Provider reference |
| --- | --- | --- | --- |
| [Ferguson Home](../configs/sites/fergusonhome.com.json) | `fergusonhome_detail` | Implemented. Pilot activation pending a successful live test | [Ferguson Home Product Data API](https://docs.unwrangle.com/fergusonhome-product-data-api/) |
| [Lowe's](../configs/sites/lowes.com.json) | `lowes_detail` | Follow-up adapter using provider defaults | [Lowe's Product Data API](https://docs.unwrangle.com/lowes-product-data-api/) |
| [Ace Hardware](../configs/sites/acehardware.com.json) | `acehardware_detail` | Follow-up adapter using general availability | [Ace Hardware Product Data API](https://docs.unwrangle.com/acehardware-product-data-api/) |

The first release accepts `fergusonhome.com` and `www.fergusonhome.com`. The code uses exact normalized hostnames to select the provider platform. Add the configured apex and `www` hostnames for Lowe's and Ace Hardware when their adapters are ready. Each additional retailer needs its own mapping, product path rules, and fixtures before it can use the engine.

## Engine selection

- Use `fetch.product_engines` to opt in one product URL at a time. An exact normalized product URL selects `unwrangle`. Other products follow the site's existing `fetch.engine` and alternates. For a site-wide switch, set `fetch.engine` to `unwrangle` and remove AI-specific settings such as `ai_fetch` and `ai_search_model`.
- Site config validation checks all declared hostnames for a site-wide selection or alternate and checks the product hostname for each URL override. HTTP and browser selections still require selectors.
- Pass `engine: "unwrangle"` to `/api/v1/extract/engine`. Require an allowlisted hostname and an enabled explicit site rule, then apply the site's existing product path check. An explicit request for an unsupported hostname returns `UNWRANGLE_UNSUPPORTED_SITE` at the config stage, even when the built-in default rule could handle that host. The fetcher checks the hostname again before sending the provider request.
- The router returns the selected engine's result directly. A disabled engine returns `ENGINE_UNAVAILABLE` for single-engine selections. Remove the product overrides to roll back the pilot.

The following is a property to merge into the existing Ferguson Home `fetch` object on the pilot instance. Include a separate key for each variant URL selected for the pilot. [Site config](../configs/sites/fergusonhome.com.json) · [Engine router](../internal/fetch/router.go)

```json
{
  "product_engines": {
    "https://www.fergusonhome.com/duravit-030549-0hole/s1666394": "unwrangle"
  }
}
```

## Provider request

Send one `GET` to `https://data.unwrangle.com/api/getter/` with `platform` from the allowlist and `url` from the validated extraction target. Use Go's `url.Values` to encode the nested URL once. Preserve identity parameters such as Ferguson Home's `uid`. For each adapter, forward only the query parameters it needs and omit unrelated tracking or credential parameters. Send the API key as `Authorization: Token <key>`. Use the fixed HTTPS endpoint in production and inject a local endpoint in tests. [Authentication and request format](https://docs.unwrangle.com/#authentication) · [Ferguson Home URL parameters](https://docs.unwrangle.com/fergusonhome-product-data-api/#query-parameters)

```bash
curl -sS --max-time 25 --get 'https://data.unwrangle.com/api/getter/' \
  -H "Authorization: Token ${UNWRANGLE_API_KEY:?set the Unwrangle API key}" \
  --data-urlencode 'platform=fergusonhome_detail' \
  --data-urlencode 'url=https://www.fergusonhome.com/kohler-k-2362-8/s560423?uid=165232'
```

With the engine enabled, the corresponding extractor request uses the extractor's own API key. The explicit endpoint allows a pilot call before adding a product override.

```bash
curl -sS --max-time 35 "${API:?set the extractor base URL}/api/v1/extract/engine" \
  -H "X-API-Key: ${KEY:?set the extractor API key}" \
  -H 'Content-Type: application/json' \
  --data-binary '{"engine":"unwrangle","url":"https://www.fergusonhome.com/kohler-k-2362-8/s560423?uid=165232"}'
```

## Response mapping

Require a valid JSON envelope with `success: true` and a usable `detail` object. Check retailer product identity when the response provides it. Return `product.url` as the validated request URL, preserving variant identity. Map fields into the existing `Product` type and set `source.engine` to `unwrangle` and `source.site_contacted` to `false` because the extractor talks directly to the provider. When a usable detail object is missing fields, return `completeness: "partial"` and list the missing fields with `NOT_IN_UNWRANGLE_RESPONSE`. Keep missing prices null, stock `unknown`, and `price.raw` empty when only structured amounts are available. [Unwrangle response format](https://docs.unwrangle.com/ecommerce-data-apis/#response-format) · [Extractor response types](../internal/extract/types.go)

| Extractor field | Ferguson Home pilot mapping |
| --- | --- |
| `title`, `description` | Use `detail.name` and convert the HTML description to plain text. |
| `image_url` | Use the first usable absolute HTTP(S) image. For a `uid` request, use images from the matching variant. |
| `price.current`, `price.currency` | Convert the decimal USD amount to integer cents. Use the matched variant's amount and currency for `uid` requests. For URLs without `uid`, use `price_range.min` when `has_range` is true, otherwise use `detail.price`. |
| `price.regular` | Leave null until a regular price can be identified. |
| `price.state` | Use explicit stock on the matching variant. For a listing without `uid`, use `has_in_stock_variants` when present. Preserve the difference between `false` and an absent value. |
| `specs` | Read grouped name/value entries from `feature_groups`, including units where supplied. Use the `specifications` object in sorted key order if grouped entries are absent. |

Match Ferguson Home's requested `uid` against the variant ID. If the requested variant is absent, mark its price, stock and image unavailable and return any usable listing-level fields. This avoids assigning another finish's price or stock to the requested URL. [Ferguson Home response attributes and example](https://docs.unwrangle.com/fergusonhome-product-data-api/#response-attributes)

For Lowe's, map `highlights` and `specifications` directly when present. Use Unwrangle's documented store and ZIP defaults by omitting location parameters. Price and stock reflect that default location. The docs describe `price` and `list_price` as cents, while the example shows `2399` for a riding mower. Confirm the price units before mapping those fields. [Lowe's query parameters and example](https://docs.unwrangle.com/lowes-product-data-api/)

For Ace Hardware, map `features`, `specifications` and `in_stock` from the documented response. Omit `store_no` to use the provider's general availability. Verify the relationship between `price` and `price_reduced` with a sale fixture before mapping the regular price. [Ace Hardware query parameters and example](https://docs.unwrangle.com/acehardware-product-data-api/)

## Configuration and failures

| Setting | Behavior |
| --- | --- |
| `APP_UNWRANGLE_ENABLED` | Defaults to `false`. Register the engine when enabled. |
| `APP_UNWRANGLE_API_KEY` | Raw service key. Takes precedence over the key file. |
| `APP_UNWRANGLE_API_KEY_FILE` | Mounted secret file. Fail startup if enabled with no usable key. |
| `APP_UNWRANGLE_TIMEOUT` | Defaults to `25s`. Use the shortest of this duration, the site timeout and the remaining request deadline. |

Reuse the existing outbound HTTP transport and request context. Bound the response body and reject redirects so the credential stays on the configured provider origin. Start with one upstream attempt per extraction. Record platform, outcome, duration and upstream status using bounded metric labels. Keep credentials, raw provider bodies and full request queries out of logs and failure evidence. Unwrangle lists 10 credits per successful product-detail request for the three proposed retailers, with lower Enterprise rates listed for Lowe's and Ace Hardware. Verify account limits and measure pilot latency and spend before expanding. [Ferguson Home cost](https://docs.unwrangle.com/fergusonhome-product-data-api/#request-cost) · [Lowe's cost](https://docs.unwrangle.com/lowes-product-data-api/#request-cost) · [Ace Hardware cost](https://docs.unwrangle.com/acehardware-product-data-api/#request-cost)

Keep completed extraction failures in the existing HTTP 200 response envelope with `status: "failed"`. The following codes are returned by the extractor. The provider's help center groups an invalid key and exhausted credits under HTTP 403, while its ecommerce guide also shows HTTP 402 for insufficient credits. Keep HTTP 403 ambiguous unless live evidence gives a reliable distinction. [Unwrangle response codes](https://help.unwrangle.com/en/articles/9943618-making-an-api-request) · [Unwrangle error handling](https://docs.unwrangle.com/ecommerce-data-apis/#4-error-handling)

| Result | Extractor failure |
| --- | --- |
| Unsupported host on explicit selection | `UNWRANGLE_UNSUPPORTED_SITE` at config stage, with zero provider calls |
| HTTP 400 | `UNWRANGLE_REQUEST_REJECTED` |
| HTTP 401 | `UNWRANGLE_AUTH_FAILED` |
| HTTP 402 | `UNWRANGLE_QUOTA_EXCEEDED` |
| HTTP 403 | `UNWRANGLE_ACCESS_DENIED` |
| HTTP 429 | `UNWRANGLE_RATE_LIMITED`, with a valid `Retry-After` in evidence when supplied |
| Successful envelope with an explicit zero results count | `UNWRANGLE_NO_RESULT` |
| HTTP 5xx including 504, malformed or oversized JSON, unusable detail, or an unexplained `success: false` | `UNWRANGLE_PROVIDER_ERROR` |
| Local timeout or request deadline | Existing timeout or deadline diagnosis |

## Verification

The Ferguson Home allowlist, provider client and product mapper are implemented. The engine is wired into the server, `sitectl`, Compose and OpenAPI. The repository's Ferguson Home config still selects its existing engine. The pilot URL override can be enabled after the live acceptance test passes. [Hostname allowlist](../internal/siteconfig/unwrangle.go) · [Provider client](../internal/fetch/unwrangle.go) · [Product mapper](../internal/extract/fromunwrangle.go)

| Run | Result |
| --- | --- |
| Full E2E suite, 2026-12-14 | 833 tests and subtests passed in 48 seconds, including the Unwrangle mocks and both browser tests. The browser run used Google Chrome and Playwright driver 1.64.1. The opt-in GapGPT, Channel3 and Unwrangle live tests skipped. |
| Live Ferguson Home, 2026-12-13 | The extractor sent one Kohler variant lookup. Unwrangle returned HTTP 403, surfaced as `UNWRANGLE_ACCESS_DENIED`. Product and variant fields remain unverified against the live provider. |

### Ferguson Home acceptance tests

| Test | Product and route | Pass criteria |
| --- | --- | --- |
| Mock Duravit, `test/e2e/unwrangle_mock_test.go` | Send `https://www.fergusonhome.com/duravit-030549-0hole/s1666394` to `POST /api/v1/extract` with a `fetch.product_engines` override for the URL. Inject a local Unwrangle endpoint with a synthetic Duravit detail fixture and dummy credentials. | The mock receives exactly one `GET /api/getter/` with `platform=fergusonhome_detail`, the original product URL decoded from `url`, and the token in the header. Assert success, `source.engine: "unwrangle"`, `source.site_contacted: false`, the request URL, and exact fixture values for title, price in cents and available fields. Check that an omitted field is reported as unavailable. Run this test in the normal suite without a provider key or external network access. |
| Live Ferguson Home, `test/e2e/unwrangle_live_test.go` | Send `https://www.fergusonhome.com/kohler-k-2362-8/s560423?uid=165232` to `POST /api/v1/extract/engine` with `engine: "unwrangle"` and the real provider endpoint. | Assert success through Unwrangle, preservation of `uid=165232`, the expected product family, and that returned variant-specific fields belong to the requested finish. Check price currency and amount when supplied, with no fixed amount or stock expectation in the automated test. Record latency and provider credits during pilot validation. |

The live test runs only when `UNWRANGLE_LIVE_TEST=1` is set. It uses `UNWRANGLE_API_KEY` if set, then checks `APP_UNWRANGLE_API_KEY` in the environment or repository `.env`. The mock suite also tests site-wide routing on the Ferguson Home apex hostname, API key file loading, and zero upstream calls when the engine is disabled. [Duravit fixture](../test/e2e/fergusonhome_test.go) · [Kohler example](https://docs.unwrangle.com/fergusonhome-product-data-api/#example)

```bash
go test ./test/e2e -run '^TestUnwrangle(MockDuravit|SiteWideRouting)$'
UNWRANGLE_LIVE_TEST=1 go test ./test/e2e -run '^TestUnwrangleLiveFergusonHome$' -count=1
```

For an HTTP 403, check the Unwrangle API key and account credits before rerunning the opt-in test. [Unwrangle response codes](https://help.unwrangle.com/en/articles/9943618-making-an-api-request)
