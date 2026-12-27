// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"strings"
	"unicode"
)

// chatPath follows the address of the connection, which holds the version of the interface.
const chatPath = "/chat/completions"

// userAgent names the product and nothing of the installation.
const userAgent = "Kenwerk"

// openAICompatible speaks the chat completions protocol with streaming, which many providers and
// local models share (spec 127, "The provider interface").
type openAICompatible struct {
	client *http.Client
	// base is the address of the connection without a slash at its end.
	base, model, key string
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// chatRequest offers no tools and names no limit of tokens: providers disagree on the name of that
// field, and the reading has its own limit (D90).
type chatRequest struct {
	Model    string        `json:"model"`
	Messages []chatMessage `json:"messages"`
	Stream   bool          `json:"stream"`
}

// chatChunk is one event of the answer. Only the text is read; a tool call in it is ignored.
type chatChunk struct {
	Model   string `json:"model"`
	Choices []struct {
		Index int `json:"index"`
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Error json.RawMessage `json:"error"`
}

// Write sends the prompt in one call and reads its stream.
func (o openAICompatible) Write(ctx context.Context, p Prompt, emit func(string) error) (string, error) {
	resp, err := o.call(ctx, p)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }() // the answer was read, or is not wanted any more
	if f, refused := refusalOf(resp); refused {
		return "", f
	}
	model := ""
	err = readEvents(resp.Body, func(data []byte) error {
		if string(data) == "[DONE]" {
			return errStreamEnds
		}
		c, err := parseChunk(data)
		if err != nil {
			return err
		}
		if model == "" {
			model = plainName(c.Model)
		}
		return c.take(emit)
	})
	if errors.Is(err, errStreamEnds) {
		return model, nil
	}
	return "", brokenOff(ctx, err)
}

// parseChunk reads one event. A stream can also carry an error of the provider, after its start.
func parseChunk(data []byte) (chatChunk, error) {
	var c chatChunk
	if json.Unmarshal(data, &c) != nil || (len(c.Error) > 0 && string(c.Error) != "null") {
		return chatChunk{}, FailAnswer
	}
	return c, nil
}

// brokenOff is why a stream ended before the answer was whole; err is nil when it just ended.
func brokenOff(ctx context.Context, err error) Failure {
	var failure Failure
	switch {
	case err == nil:
		return FailBroken
	case ctx.Err() == nil && errors.As(err, &failure):
		return failure
	}
	return callFailure(ctx, err)
}

func (o openAICompatible) call(ctx context.Context, p Prompt) (*http.Response, error) {
	body, err := json.Marshal(chatRequest{Model: o.model, Stream: true,
		Messages: []chatMessage{{Role: "system", Content: p.Instructions}, {Role: "user", Content: p.Text}}})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.base+chatPath, bytes.NewReader(body))
	if err != nil {
		return nil, FailUnreachable
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("User-Agent", userAgent)
	if o.key != "" {
		req.Header.Set("Authorization", "Bearer "+o.key)
	}
	resp, err := o.client.Do(req)
	if err != nil {
		return nil, callFailure(ctx, err)
	}
	return resp, nil
}

// take gives the text of an event on, and says whether the answer ended with it, and how.
func (c chatChunk) take(emit func(string) error) error {
	for _, choice := range c.Choices {
		if choice.Index != 0 {
			continue
		}
		if choice.Delta.Content != "" {
			if err := emit(choice.Delta.Content); err != nil {
				return err
			}
		}
		switch choice.FinishReason {
		case "":
		case "stop":
			return errStreamEnds
		case "length":
			return FailCut
		case "content_filter":
			return FailFiltered
		default:
			return FailAnswer
		}
	}
	return nil
}

// refusalOf says whether an answer is no stream, and why. Its body is never read: it can repeat the
// key or the request.
func refusalOf(resp *http.Response) (Failure, bool) {
	switch status := resp.StatusCode; {
	case status == http.StatusOK:
		kind, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
		return FailAnswer, err != nil || kind != "text/event-stream"
	case status == http.StatusUnauthorized, status == http.StatusForbidden:
		return FailKey, true
	case status == http.StatusTooManyRequests, status == http.StatusPaymentRequired:
		return FailLimit, true
	case status == http.StatusNotFound:
		return FailUnknown, true
	case status == http.StatusRequestTimeout, status == http.StatusGatewayTimeout:
		return FailTimeout, true
	case status >= 500:
		return FailUnreachable, true
	case status >= 400:
		return FailRefused, true
	}
	return FailAnswer, true
}

// plainName is the name of a model as an answer gives it, made safe to show: printable, on one line
// and no longer than the name an administrator may enter.
func plainName(name string) string {
	name = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, name)
	if runes := []rune(name); len(runes) > maxModelRunes {
		name = string(runes[:maxModelRunes])
	}
	return strings.TrimSpace(name)
}
