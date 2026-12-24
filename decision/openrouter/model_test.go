package openrouter

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/JasperEssien2/voxkit/decision"
	"github.com/JasperEssien2/voxkit/llm"
	"github.com/JasperEssien2/voxkit/logging"
)

var _ decision.Model = (*Model)(nil)

func newTestModel(t *testing.T, handler http.HandlerFunc) *Model {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	model, err := NewModel(Config{APIKey: "test-key", Model: "typesafe/jev-1.14", BaseURL: server.URL + "/"}, logging.Nop())
	if err != nil {
		t.Fatalf("new model: %v", err)
	}
	return model
}

func respond(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

var noulRequest = decision.Request{
	State:     "hello",
	Questions: map[string]decision.Question{"q": decision.Noul{Instructions: "Is this a greeting?"}},
}

func TestDecideSendsTypedQuestionsAndParsesAnswers(t *testing.T) {
	var got map[string]any
	model := newTestModel(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/decisions" || r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("unexpected request %s %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode request: %v", err)
		}
		_, _ = io.WriteString(w, `{
			"id":"gen-dec-1","model":"typesafe/jev-1.14","provider":"TypeSafe",
			"answers":{
				"bug":{"type":"noul","noul":0.96},
				"team":{"type":"choice","choice":"payments","confidence":0.75,"probabilities":{"payments":0.84,"other":0.16}},
				"urgency":{"type":"score","score":1.99,"confidence":0.99,"probabilities":{"0":0,"1":0.01,"2":0.99}},
				"button":{"type":"box","box":{"top":0.1,"bottom":0.2,"left":0.3,"right":0.4},"confidence":0.9},
				"other":{"type":"refusal"}
			},
			"usage":{"input_tokens":476,"output_tokens":70,"cost":0.00002}
		}`)
	})

	response, err := model.Decide(context.Background(), decision.Request{
		State:  map[string]any{"ticket": "blank screen"},
		Images: []llm.Attachment{{MIMEType: "image/png", Data: []byte("png")}},
		Questions: map[string]decision.Question{
			"bug":     decision.Noul{Instructions: "Is it a bug?", True: "Broken behaviour."},
			"team":    decision.Choice{Instructions: "Which team?", Options: map[string]string{"payments": "Billing.", "other": ""}},
			"urgency": decision.Score{Levels: []string{"low", "mid", "high"}},
			"button":  decision.Box{Target: "The Pay button"},
			"other":   decision.Noul{Instructions: "Something else?"},
		},
	})
	if err != nil {
		t.Fatalf("decide: %v", err)
	}

	var want map[string]any
	if err := json.Unmarshal([]byte(`{
		"model":"typesafe/jev-1.14",
		"state":[{"ticket":"blank screen"},{"type":"image_url","image_url":{"url":"data:image/png;base64,cG5n"}}],
		"questions":{
			"bug":{"type":"noul","instructions":"Is it a bug?","criteria":{"true":"Broken behaviour."}},
			"team":{"type":"choice","instructions":"Which team?","criteria":{"payments":"Billing.","other":null}},
			"urgency":{"type":"score","criteria":["low","mid","high"]},
			"button":{"type":"box","instructions":"The Pay button"},
			"other":{"type":"noul","instructions":"Something else?"}
		}
	}`), &want); err != nil {
		t.Fatalf("decode want: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected request body %v", got)
	}

	if bug, err := response.Noul("bug"); err != nil || bug.Probability != 0.96 {
		t.Fatalf("noul = %+v, %v", bug, err)
	}
	if team, err := response.Choice("team"); err != nil || team.Choice != "payments" || team.Probabilities["payments"] != 0.84 || team.Confidence != 0.75 {
		t.Fatalf("choice = %+v, %v", team, err)
	}
	if urgency, err := response.Score("urgency"); err != nil || urgency.Score != 1.99 || !reflect.DeepEqual(urgency.Probabilities, []float64{0, 0.01, 0.99}) {
		t.Fatalf("score = %+v, %v", urgency, err)
	}
	if button, err := response.Box("button"); err != nil || button != (decision.BoxAnswer{Top: 0.1, Bottom: 0.2, Left: 0.3, Right: 0.4, Confidence: 0.9}) {
		t.Fatalf("box = %+v, %v", button, err)
	}
	if _, err := response.Noul("other"); !errors.Is(err, decision.ErrRefused) {
		t.Fatalf("expected ErrRefused, got %v", err)
	}
	if _, err := response.Noul("team"); err == nil {
		t.Fatal("expected a type mismatch error")
	}
	if _, err := response.Noul("missing"); err == nil {
		t.Fatal("expected a missing answer error")
	}
	if response.ID != "gen-dec-1" || response.Usage.InputTokens != 476 || response.Usage.Cost != 0.00002 {
		t.Fatalf("unexpected response %+v", response)
	}
}

func TestDecideStatusErrors(t *testing.T) {
	for status, retryable := range map[int]bool{400: false, 401: false, 402: false, 429: true, 502: true, 529: true} {
		model := newTestModel(t, respond(status, `{"error":{"code":1,"message":"nope"}}`))
		_, err := model.Decide(context.Background(), noulRequest)
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.StatusCode != status || apiErr.Message != "nope" {
			t.Fatalf("status %d: unexpected error %v", status, err)
		}
		if decision.IsRetryable(err) != retryable {
			t.Fatalf("status %d: retryable = %v", status, !retryable)
		}
	}
}

func TestDecideRejectsBadResponses(t *testing.T) {
	for _, body := range []string{
		`not json`,
		`{"answers":{}}`,
		`{"answers":{"q":{"type":"noul"}}}`,
		`{"answers":{"q":{"type":"score","score":1,"probabilities":{"7":1}}}}`,
	} {
		model := newTestModel(t, respond(http.StatusOK, body))
		if _, err := model.Decide(context.Background(), noulRequest); err == nil {
			t.Fatalf("expected an error for %s", body)
		}
	}
}

func TestDecideValidatesRequestsBeforeSending(t *testing.T) {
	model := newTestModel(t, func(http.ResponseWriter, *http.Request) { t.Error("request should not be sent") })
	ask := func(question decision.Question) decision.Request {
		return decision.Request{State: "s", Questions: map[string]decision.Question{"q": question}}
	}
	for name, request := range map[string]decision.Request{
		"no questions":   {State: "s"},
		"no state":       {Questions: noulRequest.Questions},
		"blank state":    {State: " ", Questions: noulRequest.Questions},
		"nil question":   ask(nil),
		"empty noul":     ask(decision.Noul{}),
		"empty choice":   ask(decision.Choice{}),
		"empty score":    ask(decision.Score{}),
		"empty box":      ask(decision.Box{}),
		"non-image file": {Images: []llm.Attachment{{MIMEType: "application/pdf", Data: []byte("x")}}, Questions: noulRequest.Questions},
	} {
		if _, err := model.Decide(context.Background(), request); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestDecideCanceledIsNotRetryable(t *testing.T) {
	model := newTestModel(t, respond(http.StatusOK, `{}`))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := model.Decide(ctx, noulRequest)
	if !errors.Is(err, context.Canceled) || decision.IsRetryable(err) {
		t.Fatalf("unexpected error %v", err)
	}
}
