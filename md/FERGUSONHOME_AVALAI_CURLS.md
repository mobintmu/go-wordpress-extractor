# Ferguson Home AvalAI curl requests

Set `AVALAI_API_KEY` to your AvalAI key before running these commands. Each command saves the raw response to its own JSON file in the current directory. For the four Sonar models, compare the extracted content in `choices[0].message.content` and check the response citations against Ferguson Home variant `3938155`. [AvalAI Perplexity API examples](https://docs.avalai.org/en/providers/perplexity)

See the [shortlist and pricing](FERGUSONHOME_AI_MODEL_BENCHMARK.md#shortlisted-models-and-pricing) for token rates and search fees.

## `sonar-deep-research`

```bash
curl --silent --show-error --fail-with-body 'https://api.avalai.ir/v1/chat/completions' \
  --header "Authorization: Bearer ${AVALAI_API_KEY:?Set AVALAI_API_KEY}" \
  --header 'Content-Type: application/json' \
  --output 'sonar-deep-research.json' \
  --data-binary @- <<'JSON'
{
  "model": "sonar-deep-research",
  "messages": [
    {
      "role": "user",
      "content": "Search Ferguson Home for https://www.fergusonhome.com/duravit-030549-0hole/s1666394?uid=3938155. Extract data for product s1666394 and the exact variant uid=3938155. Return one JSON object with title, canonical_url, brand, model_number, sku, finish, description, current_price, regular_price, currency, availability, image_urls, features, specifications (group, name, value), and source_urls. Include every specification you can verify. Use only evidence for this listing and variant. Use null for unknown values and empty arrays for missing lists. Keep prices and availability tied to the same variant."
    }
  ]
}
JSON
```

## `sonar-pro`

```bash
curl --silent --show-error --fail-with-body 'https://api.avalai.ir/v1/chat/completions' \
  --header "Authorization: Bearer ${AVALAI_API_KEY:?Set AVALAI_API_KEY}" \
  --header 'Content-Type: application/json' \
  --output 'sonar-pro.json' \
  --data-binary @- <<'JSON'
{
  "model": "sonar-pro",
  "messages": [
    {
      "role": "user",
      "content": "Search Ferguson Home for https://www.fergusonhome.com/duravit-030549-0hole/s1666394?uid=3938155. Extract data for product s1666394 and the exact variant uid=3938155. Return one JSON object with title, canonical_url, brand, model_number, sku, finish, description, current_price, regular_price, currency, availability, image_urls, features, specifications (group, name, value), and source_urls. Include every specification you can verify. Use only evidence for this listing and variant. Use null for unknown values and empty arrays for missing lists. Keep prices and availability tied to the same variant."
    }
  ]
}
JSON
```

## `sonar-reasoning`

```bash
curl --silent --show-error --fail-with-body 'https://api.avalai.ir/v1/chat/completions' \
  --header "Authorization: Bearer ${AVALAI_API_KEY:?Set AVALAI_API_KEY}" \
  --header 'Content-Type: application/json' \
  --output 'sonar-reasoning.json' \
  --data-binary @- <<'JSON'
{
  "model": "sonar-reasoning",
  "messages": [
    {
      "role": "user",
      "content": "Search Ferguson Home for https://www.fergusonhome.com/duravit-030549-0hole/s1666394?uid=3938155. Extract data for product s1666394 and the exact variant uid=3938155. Return one JSON object with title, canonical_url, brand, model_number, sku, finish, description, current_price, regular_price, currency, availability, image_urls, features, specifications (group, name, value), and source_urls. Include every specification you can verify. Use only evidence for this listing and variant. Use null for unknown values and empty arrays for missing lists. Keep prices and availability tied to the same variant."
    }
  ]
}
JSON
```

## `sonar-reasoning-pro`

```bash
curl --silent --show-error --fail-with-body 'https://api.avalai.ir/v1/chat/completions' \
  --header "Authorization: Bearer ${AVALAI_API_KEY:?Set AVALAI_API_KEY}" \
  --header 'Content-Type: application/json' \
  --output 'sonar-reasoning-pro.json' \
  --data-binary @- <<'JSON'
{
  "model": "sonar-reasoning-pro",
  "messages": [
    {
      "role": "user",
      "content": "Search Ferguson Home for https://www.fergusonhome.com/duravit-030549-0hole/s1666394?uid=3938155. Extract data for product s1666394 and the exact variant uid=3938155. Return one JSON object with title, canonical_url, brand, model_number, sku, finish, description, current_price, regular_price, currency, availability, image_urls, features, specifications (group, name, value), and source_urls. Include every specification you can verify. Use only evidence for this listing and variant. Use null for unknown values and empty arrays for missing lists. Keep prices and availability tied to the same variant."
    }
  ]
}
JSON
```

## `perplexity-search`

This endpoint returns search hits and snippets in its raw response. Use the result URLs and snippets as evidence when comparing the four generated extractions. [AvalAI Direct Search API](https://docs.avalai.org/en/providers/perplexity#direct-search-api-without-llm)

Put the tool name in the URL path and send `query` in a JSON POST body. The live endpoint returned `missing_search_query` for `GET` with `q` and `missing_search_tool` for `POST /v1/search` with `tool`. If you use the bare `/v1/search` path, the live error names `search_tool_name` as the body field for the tool.

```bash
curl --silent --show-error --fail-with-body --request POST \
  'https://api.avalai.ir/v1/search/perplexity-search' \
  --header "Authorization: Bearer ${AVALAI_API_KEY:?Set AVALAI_API_KEY}" \
  --header 'Content-Type: application/json' \
  --output 'perplexity-search.json' \
  --data-binary @- <<'JSON'
{
  "query": "site:fergusonhome.com Duravit Starck 3 030549 s1666394 variant 3938155 https://www.fergusonhome.com/duravit-030549-0hole/s1666394?uid=3938155"
}
JSON
```
