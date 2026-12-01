# How Search Arena applies to Ferguson Home extraction

**Yes, Search Arena is relevant to finding product information on the web.** Use it to shortlist search-enabled models. Choose the production model using the answers from your AvalAI route, scored against the exact Ferguson Home variant and its saved HTML. The ability to find a listing, the ability to retrieve its gallery image, and the ability to return parseable product JSON can vary independently.

## What the leaderboard measures

Search Arena ranks search-enabled systems using votes from head-to-head comparisons across a broad range of real-world questions. The standard score reflects which answer voters prefer. The optional Factuality view blends in claim verification. For this project, the Factuality view is a useful second check because the wrong finish, an invented image URL, or a stale price can make an otherwise complete answer unusable. The benchmark still leaves exact-variant matching, image retrieval, and schema compliance for us to measure. [Search Arena introduction](https://arena.ai/blog/search-arena), [Factuality methodology](https://help.arena.ai/articles/9441325417-how-to-see-ai-rankings-in-factuality-leaderboards)

The leaderboard snapshot dated November 20, 2026 placed Qwen3.8-Max at **#2**, Sonar Reasoning Pro (High) at **#40**, and Sonar Pro (High) at **#42**. Qwen's rank spread was **1–5**. These ranks describe the systems tested by Arena. Availability, search settings, and billing can differ when the same model name is called through AvalAI. Arena also omits Qwen3.8-Max from its cost chart because it has insufficient cost data. [Search Arena leaderboard](https://arena.ai/leaderboard/chat/search), [Qwen3.8-Max Arena profile](https://arena.ai/leaderboard/chat/search/models/qwen3.8-max-42hj)

## What the Ferguson Home runs showed

The target is White variant `3938155`, Duravit model `0305490017`. I compared the product JSON in the saved API responses against the fixture's 27 specification rows and its main gallery URL. A matching row has the same group, name, and value. [Ferguson Home listing](https://www.fergusonhome.com/duravit-030549-0hole/s1666394?uid=3938155), [Expected fixture JSON](../testdata/sites/fergusonhome/duravit-starck-3-undermount-sink.json)

| AvalAI model | Evidence available in the run | Spec rows returned / exact fixture matches | Image result |
| --- | --- | ---: | --- |
| `sonar-reasoning-pro` | URL-only prompt to the search model | 33 / 27 | Empty image array |
| `gemini-4-carbon` | URL-only prompt with Google Search requested. Provider grounding metadata was empty. | 36 / 27 | Correct image filename with different CDN parameters. The returned URL was unverified. |
| `qwen3.8-max` | AvalAI rejected the web-search request with HTTP 400. The successful retry received fields extracted from the saved HTML. | 27 / 27 on the HTML-based retry | Preserved the exact gallery URL supplied in the input |
| `gpt-6.2-sol` | URL-only prompt via AvalAI Responses. The search metadata included the matching Ferguson Home listing. | 29 / 27 in the direct run | Empty image field |

The successful Qwen run already had the image and specs in its input, so it measured how faithfully the model preserved those fields. GPT-6.2 Sol retrieved the listing through AvalAI. Ferguson Home now uses Gemini 4 Carbon with evidence from AvalAI direct search. A live check with the updated Go client returned 30 specification rows and the matching source, with an empty image field. [Live check results](FERGUSONHOME_AI_MODEL_BENCHMARK.md#gpt-62-sol-live-checks)

## How to use the ranking for this crawler

1. **Test retrieval with a URL-only prompt.** Pass the complete variant URL, use each provider's supported search settings, and record route errors, citations, and whether the response includes a verifiable gallery URL. Confirm that the exact model and endpoint work through AvalAI before changing the site's model. [AvalAI Alibaba provider guide](https://docs.avalai.org/en/providers/alibaba)
2. **Use the HTML selector when the page is available.** The Ferguson Home config selects the main gallery image from the HTML. If you compare models on saved content, give each the same evidence and score how well it preserves the image URL and other fields. [Ferguson Home site config](../configs/sites/fergusonhome.com.json)
3. **Decide with verified coverage and cost.** Confirm the finish and model number, validate the image, and report matched and unsupported spec rows separately. Score price and stock only against timestamped evidence for the same variant. Track valid response rate and billed cost per usable product across repeated runs. [Ferguson Home benchmark and pricing](FERGUSONHOME_AI_MODEL_BENCHMARK.md)

For variant `3938155`, use the saved HTML to verify the gallery image. Evaluate future model changes on whether they improve verified coverage, especially the exact image URL, at an acceptable cost per usable response.
