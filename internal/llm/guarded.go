package llm

import (
	"context"

	"google.golang.org/genai"
)

// generate applies the budget around the retrying Gemini call.
func (c *Client) generate(ctx context.Context, invID string, history []*genai.Content) (*genai.GenerateContentResponse, error) {
	var resp *genai.GenerateContentResponse
	err := guardedCall(ctx, c.budget, invID, func(ctx context.Context) (int64, error) {
		var err error
		resp, err = c.generateWithRetry(ctx, history)
		if resp != nil && resp.UsageMetadata != nil {
			return int64(resp.UsageMetadata.TotalTokenCount), err
		}
		return 0, err
	})
	return resp, err
}
