// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// ask sends one prompt to the fake and gathers what came back.
func ask(ctx context.Context, f *fakeProvider, key string) (text, model string, err error) {
	var b strings.Builder
	p := openAICompatible{client: noRedirects(f.srv.Client()), base: f.srv.URL + "/v1", model: "local/model", key: key}
	model, err = p.Write(ctx, Prompt{Instructions: "Write a page.", Text: "A plan"}, func(piece string) error {
		b.WriteString(piece)
		return nil
	})
	return b.String(), model, err
}

// noRedirects is what every client of internal/outward does with a redirect.
func noRedirects(c *http.Client) *http.Client {
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return c
}

func TestAWholeAnswerIsReadPieceByPiece(t *testing.T) {
	f := newFake(t)
	text, model, err := ask(context.Background(), f, randomKey())
	if err != nil || text != "# A plan\n\nFirst step." || model != "fake-model-1" {
		t.Fatalf("got %q of %q: %v", text, model, err)
	}
	if n := len(f.got()); n != 1 {
		t.Fatalf("%d calls were made, want one", n)
	}
}

func TestTheCallGoesToThePathOfTheProtocolWithTheKey(t *testing.T) {
	f := newFake(t)
	key := randomKey()
	if _, _, err := ask(context.Background(), f, key); err != nil {
		t.Fatal(err)
	}
	c := f.got()[0]
	if c.path != "POST /v1/chat/completions" || c.authorization != "Bearer "+key || c.userAgent != "Kenwerk" {
		t.Errorf("the call was %q with user agent %q", c.path, c.userAgent)
	}
	if c.contentType != "application/json" {
		t.Errorf("the body was sent as %q", c.contentType)
	}
}

func TestTheCallHoldsThePromptAndOffersNoTools(t *testing.T) {
	f := newFake(t)
	if _, _, err := ask(context.Background(), f, ""); err != nil {
		t.Fatal(err)
	}
	c := f.got()[0]
	if c.body.Model != "local/model" || !c.body.Stream || len(c.body.Messages) != 2 ||
		c.body.Messages[0]["role"] != "system" || c.body.Messages[1]["content"] != "A plan" {
		t.Errorf("the body was %s", c.raw)
	}
	if strings.Contains(c.raw, "tools") {
		t.Errorf("the AI was offered tools: %s", c.raw)
	}
}

func TestAModelWithoutAKeyIsAskedWithoutOne(t *testing.T) {
	f := newFake(t)
	if _, _, err := ask(context.Background(), f, ""); err != nil {
		t.Fatal(err)
	}
	if got := f.got()[0].authorization; got != "" {
		t.Errorf("a header was sent without a key: %q", got)
	}
}

// The forms a stream may take: comments, an event without a choice, CRLF, no space after the colon,
// a tool call, and an end that only one of the two marks says.
func TestEveryFormOfAWholeStreamIsRead(t *testing.T) {
	toolCall := chunk(map[string]any{"tool_calls": []any{map[string]any{"index": 0, "function": map[string]any{"name": "delete_page", "arguments": "{}"}}}}, nil)
	for name, events := range map[string][]string{
		"comments":          {": keep-alive\n\n", piece("Text"), ": keep-alive\n\n", chunk(map[string]any{}, "stop"), doneLine},
		"an empty choice":   {piece("Text"), `data: {"model":"m","choices":[],"usage":{"total_tokens":3}}` + "\n\n", doneLine},
		"CRLF":              {strings.ReplaceAll(piece("Text")+doneLine, "\n", "\r\n")},
		"no space":          {strings.ReplaceAll(piece("Text")+doneLine, "data: ", "data:")},
		"other fields":      {"event: message\nid: 7\nretry: 5\n" + piece("Text"), doneLine},
		"only a reason":     {piece("Text"), chunk(map[string]any{}, "stop")},
		"only the end line": {piece("Text"), doneLine},
		"a tool call":       {toolCall, piece("Text"), chunk(map[string]any{}, "stop"), doneLine},
		"two data lines":    {"data: {\"choices\":[{\"index\":0,\ndata: \"delta\":{\"content\":\"Text\"}}]}\n\n", doneLine},
		"a second choice":   {`data: {"choices":[{"index":1,"delta":{"content":"Other"},"finish_reason":"length"},{"index":0,"delta":{"content":"Text"}}]}` + "\n\n", doneLine},
		"a null error":      {`data: {"error":null,"choices":[{"index":0,"delta":{"content":"Text"}}]}` + "\n\n", doneLine},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			f.answers(streamOf(events...))
			if text, _, err := ask(context.Background(), f, ""); err != nil || text != "Text" {
				t.Fatalf("got %q: %v", text, err)
			}
			if n := len(f.got()); n != 1 {
				t.Fatalf("%d calls were made, want one", n)
			}
		})
	}
}

func TestAnAnswerThatIsNotWholeIsAFailure(t *testing.T) {
	for name, c := range map[string]struct {
		events []string
		want   Failure
	}{
		"broken off":            {[]string{piece("Text")}, FailBroken},
		"an unfinished event":   {[]string{piece("Text"), "data: [DONE]"}, FailBroken},
		"cut at a limit":        {[]string{piece("Text"), chunk(map[string]any{}, "length"), doneLine}, FailCut},
		"filtered":              {[]string{piece("Text"), chunk(map[string]any{}, "content_filter"), doneLine}, FailFiltered},
		"ended for a tool":      {[]string{piece("Text"), chunk(map[string]any{}, "tool_calls"), doneLine}, FailAnswer},
		"an error in it":        {[]string{piece("Text"), `data: {"error":{"message":"secret words"}}` + "\n\n"}, FailAnswer},
		"not JSON":              {[]string{"data: hello\n\n"}, FailAnswer},
		"a line without an end": {[]string{"data: " + strings.Repeat("x", maxLineBytes+1)}, FailTooLong},
		"an endless comment":    {[]string{":" + strings.Repeat("x", maxLineBytes) + "\n", piece("Text"), doneLine}, FailTooLong},
		"many lines":            {[]string{strings.Repeat("data: "+strings.Repeat("x", 1000)+"\n", 300)}, FailTooLong},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			f.answers(streamOf(c.events...))
			_, _, err := ask(context.Background(), f, "")
			if !errors.Is(err, c.want) {
				t.Fatalf("got %v, want %v", err, c.want)
			}
			if strings.Contains(err.Error(), "secret words") {
				t.Errorf("the provider's own words came through: %v", err)
			}
		})
	}
}

func TestAStreamPastItsLimitIsStopped(t *testing.T) {
	f := newFake(t)
	f.answers(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		comment := ":" + strings.Repeat("x", 64<<10) + "\n"
		for r.Context().Err() == nil {
			if _, err := io.WriteString(w, comment); err != nil {
				return
			}
		}
	})
	if _, _, err := ask(context.Background(), f, ""); !errors.Is(err, FailTooLong) {
		t.Fatalf("an endless stream ended with %v", err)
	}
}

func TestEveryRefusalHasFixedWords(t *testing.T) {
	for status, want := range map[int]Failure{
		http.StatusUnauthorized: FailKey, http.StatusForbidden: FailKey, http.StatusTooManyRequests: FailLimit,
		http.StatusPaymentRequired: FailLimit, http.StatusNotFound: FailUnknown, http.StatusBadRequest: FailRefused,
		http.StatusInternalServerError: FailUnreachable, http.StatusServiceUnavailable: FailUnreachable,
		http.StatusGatewayTimeout: FailTimeout, http.StatusRequestTimeout: FailTimeout, http.StatusFound: FailAnswer,
	} {
		f := newFake(t)
		key := randomKey()
		f.answers(statusOf(status, `{"error":{"message":"your key `+key+` is wrong"}}`))
		_, _, err := ask(context.Background(), f, key)
		if !errors.Is(err, want) {
			t.Errorf("status %d became %v, want %v", status, err, want)
		}
		if err != nil && strings.Contains(err.Error(), key) {
			t.Errorf("status %d let the key into the error", status)
		}
		if want.Message() == "" {
			t.Errorf("%v has no words", want)
		}
	}
}

func TestAnAnswerThatIsNoStreamIsAFailure(t *testing.T) {
	f := newFake(t)
	f.answers(statusOf(http.StatusOK, `{"choices":[{"message":{"content":"Text"}}]}`))
	if _, _, err := ask(context.Background(), f, ""); !errors.Is(err, FailAnswer) {
		t.Fatalf("a plain answer became %v", err)
	}
}

func TestARedirectIsNotFollowed(t *testing.T) {
	f := newFake(t)
	other := newFake(t)
	f.answers(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.srv.URL, http.StatusTemporaryRedirect)
	})
	if _, _, err := ask(context.Background(), f, randomKey()); !errors.Is(err, FailAnswer) {
		t.Fatalf("a redirect became %v", err)
	}
	if n := len(other.got()); n != 0 {
		t.Fatalf("the redirect was followed %d times", n)
	}
}

func TestAProviderThatIsGoneIsNotReachable(t *testing.T) {
	f := newFake(t)
	f.srv.Close()
	if _, _, err := ask(context.Background(), f, ""); !errors.Is(err, FailUnreachable) {
		t.Fatalf("got %v", err)
	}
}

// roundTrip answers a call without a network.
type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestANetworkThatTakesTooLongIsATimeout(t *testing.T) {
	slow := roundTrip(func(*http.Request) (*http.Response, error) { return nil, os.ErrDeadlineExceeded })
	p := openAICompatible{client: &http.Client{Transport: slow}, base: "http://ai.example.com", model: "m"}
	_, err := p.Write(context.Background(), Prompt{Text: "A plan"}, func(string) error { return nil })
	if !errors.Is(err, FailTimeout) {
		t.Fatalf("got %v", err)
	}
}

// The name of the model comes from the provider and is shown in the administration.
func TestTheNameOfTheModelIsMadeSafeToShow(t *testing.T) {
	for sent, want := range map[string]string{
		`line\nbreak \u202eturned\u0007`: "linebreak turned",
		strings.Repeat("é", 300):         strings.Repeat("é", maxModelRunes),
	} {
		f := newFake(t)
		f.answers(streamOf(`data: {"model":"`+sent+`","choices":[]}`+"\n\n", piece("Text"), doneLine))
		if _, model, err := ask(context.Background(), f, ""); err != nil || model != want {
			t.Errorf("the model is %q: %v", model, err)
		}
	}
}

func TestStopIsTheReasonWhenAPieceIsRefusedAfterIt(t *testing.T) {
	f := newFake(t)
	ctx, cancel := context.WithCancel(context.Background())
	p := openAICompatible{client: f.srv.Client(), base: f.srv.URL, model: "m"}
	_, err := p.Write(ctx, Prompt{Text: "A plan"}, func(string) error {
		cancel()
		return FailTooLong
	})
	if !errors.Is(err, FailStopped) {
		t.Fatalf("got %v", err)
	}
}

func TestAnEndlessAnswerRunsOutOfTime(t *testing.T) {
	f := newFake(t)
	f.answers(f.neverEnding)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, _, err := ask(ctx, f, ""); !errors.Is(err, FailTimeout) {
		t.Fatalf("got %v", err)
	}
}

func TestLeavingStopsTheCallToTheProvider(t *testing.T) {
	f := newFake(t)
	f.answers(f.neverEnding)
	ctx, cancel := context.WithCancel(context.Background())
	p := openAICompatible{client: f.srv.Client(), base: f.srv.URL, model: "m"}
	_, err := p.Write(ctx, Prompt{Text: "A plan"}, func(string) error {
		cancel()
		return nil
	})
	if !errors.Is(err, FailStopped) {
		t.Fatalf("got %v", err)
	}
	select {
	case <-f.left:
	case <-time.After(5 * time.Second):
		t.Fatal("the provider was still answering after the caller left")
	}
}

func TestARefusalOfAPieceEndsTheAnswer(t *testing.T) {
	f := newFake(t)
	p := openAICompatible{client: f.srv.Client(), base: f.srv.URL, model: "m"}
	if _, err := p.Write(context.Background(), Prompt{Text: "x"}, func(string) error { return FailTooLong }); !errors.Is(err, FailTooLong) {
		t.Fatalf("got %v", err)
	}
}

// Someone who left the version out of the address gets the same answer as someone who named a
// model that does not exist.
func TestNotFoundNamesTheVersionOfTheAddressAndTheModel(t *testing.T) {
	got := FailUnknown.Message()
	if !strings.Contains(got, "/v1") || !strings.Contains(got, "model name") {
		t.Fatalf("%q", got)
	}
}
