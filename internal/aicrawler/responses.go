package aicrawler

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"go-wordpress/internal/diagnose"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/responses"
	"github.com/openai/openai-go/v3/shared"
)

func (c *Client) searchResponses(ctx context.Context, model string, msgs []Message, domains []string) (*Completion, *CallError) {
	if err := c.wait(ctx); err != nil {
		return nil, &CallError{Code: diagnose.AIUnavailable, Message: "the request's time limit was reached while waiting for the AI rate gate"}
	}
	input := make(responses.ResponseInputParam, 0, len(msgs))
	for _, msg := range msgs {
		input = append(input, responses.ResponseInputItemParamOfMessage(msg.Content, responses.EasyInputMessageRole(msg.Role)))
	}
	params := responses.ResponseNewParams{
		Model:           model,
		Input:           responses.ResponseNewParamsInputUnion{OfInputItemList: input},
		MaxOutputTokens: openai.Int(int64(c.s.MaxOutputTokens)),
		Reasoning:       shared.ReasoningParam{Effort: shared.ReasoningEffortLow},
		Include:         []responses.ResponseIncludable{responses.ResponseIncludableWebSearchCallActionSources},
		Tools: []responses.ToolUnionParam{{OfWebSearch: &responses.WebSearchToolParam{
			Type:    responses.WebSearchToolTypeWebSearch,
			Filters: responses.WebSearchToolFiltersParam{AllowedDomains: domains},
		}}},
	}
	var httpResp *http.Response
	res, err := c.oc.Responses.New(ctx, params, option.WithResponseInto(&httpResp))
	requestID := c.requestID(httpResp)
	if err != nil {
		return nil, c.mapError(ctx, err, requestID, httpResp)
	}
	out := &Completion{
		Content: res.OutputText(), FinishReason: "stop", RequestID: requestID,
		InputTokens: res.Usage.InputTokens, OutputTokens: res.Usage.OutputTokens,
	}
	if httpResp != nil {
		out.Status = httpResp.StatusCode
	}
	if res.Status != responses.ResponseStatusCompleted {
		out.FinishReason = string(res.Status)
		if res.IncompleteDetails.Reason == "max_output_tokens" {
			out.FinishReason = "length"
		}
	}
	addSource := func(url string) {
		url = strings.TrimSpace(url)
		if url != "" && !slices.Contains(out.Sources, url) {
			out.Sources = append(out.Sources, url)
		}
	}
	for _, item := range res.Output {
		switch item.Type {
		case "web_search_call":
			if item.Status == "completed" {
				for _, source := range item.Action.Sources {
					addSource(source.URL)
				}
			}
		case "message":
			for _, part := range item.Content {
				if part.Type == "refusal" {
					out.Refusal = part.Refusal
				}
				for _, annotation := range part.Annotations {
					if annotation.Type == "url_citation" {
						addSource(annotation.URL)
					}
				}
			}
		}
	}
	return out, nil
}
