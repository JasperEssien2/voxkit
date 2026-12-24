// Package openrouter implements decision.Model with OpenRouter's Decisions API.
//
// It calls the HTTP endpoint directly, as the OpenRouter Go SDK version used by
// this module predates it.
package openrouter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/JasperEssien2/voxkit/decision"
	"github.com/JasperEssien2/voxkit/internal/httpx"
	"github.com/JasperEssien2/voxkit/logging"
)

const (
	decisionsPath    = "/decisions"
	maxResponseBytes = 4 << 20
)

// Question and answer types on the wire.
const (
	typeNoul    = "noul"
	typeChoice  = "choice"
	typeScore   = "score"
	typeBox     = "box"
	typeRefusal = "refusal"
)

const (
	criteriaTrue     = "true"
	criteriaFalse    = "false"
	imageURLPartType = "image_url"
)

// Model implements decision.Model. It is safe for concurrent use.
type Model struct {
	config Config
	logger logging.Logger
}

// NewModel returns a Model. A nil or omitted logger uses the default.
func NewModel(config Config, appLoggers ...logging.Logger) (*Model, error) {
	config = config.withDefaults()
	if err := config.validate(); err != nil {
		return nil, err
	}
	return &Model{config: config, logger: logging.OrDefault(appLoggers...)}, nil
}

// APIError is a non-2xx response from OpenRouter.
type APIError struct {
	StatusCode int
	Message    string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("openrouter decisions: status %d: %s", e.StatusCode, e.Message)
}

// Decide sends one Decisions request.
func (m *Model) Decide(ctx context.Context, request decision.Request) (decision.Response, error) {
	body, err := m.requestBody(request)
	if err != nil {
		return decision.Response{}, err
	}
	startedAt := time.Now()
	m.logger.Debug("[Decision] sending request to OpenRouter", "source", request.Source)
	response, err := m.send(ctx, body)
	if err != nil {
		if ctx.Err() == nil {
			m.logger.Error("[Decision] OpenRouter request failed", "source", request.Source, "error", err)
		}
		return decision.Response{}, err
	}
	m.logger.Info("[Decision] OpenRouter response received",
		"source", request.Source,
		"questions", len(request.Questions),
		"duration", time.Since(startedAt),
	)
	return response, nil
}

func (m *Model) send(ctx context.Context, body []byte) (decision.Response, error) {
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, m.config.BaseURL+decisionsPath, bytes.NewReader(body))
	if err != nil {
		return decision.Response{}, fmt.Errorf("build openrouter decisions request: %w", err)
	}
	httpRequest.Header.Set(httpx.HeaderAuthorization, httpx.AuthBearerPrefix+m.config.APIKey)
	httpRequest.Header.Set(httpx.HeaderContentType, httpx.MediaTypeJSON)

	httpResponse, err := m.config.HTTPClient.Do(httpRequest)
	if err != nil {
		return decision.Response{}, transportError(ctx, fmt.Errorf("openrouter decisions: %w", err))
	}
	defer httpResponse.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(httpResponse.Body, maxResponseBytes))
	if err != nil {
		return decision.Response{}, transportError(ctx, fmt.Errorf("read openrouter decisions response: %w", err))
	}
	if httpResponse.StatusCode < http.StatusOK || httpResponse.StatusCode >= http.StatusMultipleChoices {
		return decision.Response{}, statusError(httpResponse.StatusCode, payload)
	}
	return parseResponse(payload)
}

// transportError marks err retryable unless the caller gave up on the request.
func transportError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return err
	}
	return decision.MarkRetryable(err)
}

func statusError(status int, payload []byte) error {
	var body struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	message := http.StatusText(status)
	if json.Unmarshal(payload, &body) == nil && body.Error.Message != "" {
		message = body.Error.Message
	}
	err := error(&APIError{StatusCode: status, Message: message})
	if status == http.StatusRequestTimeout || status == http.StatusTooManyRequests || status >= http.StatusInternalServerError {
		return decision.MarkRetryable(err)
	}
	return err
}

type wireRequest struct {
	Model     string                  `json:"model"`
	State     any                     `json:"state"`
	Questions map[string]wireQuestion `json:"questions"`
}

type wireImagePart struct {
	Type     string       `json:"type"`
	ImageURL wireImageURL `json:"image_url"`
}

type wireImageURL struct {
	URL string `json:"url"`
}

type wireQuestion struct {
	Type         string `json:"type"`
	Instructions string `json:"instructions,omitempty"`
	Criteria     any    `json:"criteria,omitempty"`
}

func (m *Model) requestBody(request decision.Request) ([]byte, error) {
	if len(request.Questions) == 0 {
		return nil, fmt.Errorf("at least one question is required")
	}
	questions := make(map[string]wireQuestion, len(request.Questions))
	for key, question := range request.Questions {
		wire, err := toWireQuestion(question)
		if err != nil {
			return nil, fmt.Errorf("question %q: %w", key, err)
		}
		questions[key] = wire
	}
	state, err := wireState(request)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(wireRequest{Model: m.config.Model, State: state, Questions: questions})
	if err != nil {
		return nil, fmt.Errorf("encode openrouter decisions request: %w", err)
	}
	return body, nil
}

func toWireQuestion(question decision.Question) (wireQuestion, error) {
	switch question := question.(type) {
	case decision.Noul:
		if strings.TrimSpace(question.Instructions) == "" {
			return wireQuestion{}, fmt.Errorf("noul instructions are required")
		}
		wire := wireQuestion{Type: typeNoul, Instructions: question.Instructions}
		criteria := map[string]string{}
		if question.True != "" {
			criteria[criteriaTrue] = question.True
		}
		if question.False != "" {
			criteria[criteriaFalse] = question.False
		}
		if len(criteria) > 0 {
			wire.Criteria = criteria
		}
		return wire, nil
	case decision.Choice:
		if len(question.Options) == 0 {
			return wireQuestion{}, fmt.Errorf("choice options are required")
		}
		// An option without a description is sent as null.
		criteria := make(map[string]*string, len(question.Options))
		for name, description := range question.Options {
			if description == "" {
				criteria[name] = nil
				continue
			}
			criteria[name] = &description
		}
		return wireQuestion{Type: typeChoice, Instructions: question.Instructions, Criteria: criteria}, nil
	case decision.Score:
		if len(question.Levels) == 0 {
			return wireQuestion{}, fmt.Errorf("score levels are required")
		}
		return wireQuestion{Type: typeScore, Instructions: question.Instructions, Criteria: question.Levels}, nil
	case decision.Box:
		if strings.TrimSpace(question.Target) == "" {
			return wireQuestion{}, fmt.Errorf("box target is required")
		}
		return wireQuestion{Type: typeBox, Instructions: question.Target}, nil
	default:
		return wireQuestion{}, fmt.Errorf("unsupported question type %T", question)
	}
}

// wireState returns State as is, or, with images, an array of State followed by
// one image_url part per image.
func wireState(request decision.Request) (any, error) {
	if text, ok := request.State.(string); ok && strings.TrimSpace(text) == "" {
		request.State = nil
	}
	if len(request.Images) == 0 {
		if request.State == nil {
			return nil, fmt.Errorf("state or images are required")
		}
		return request.State, nil
	}
	var parts []any
	if request.State != nil {
		parts = append(parts, request.State)
	}
	for _, image := range request.Images {
		if !strings.HasPrefix(image.MIMEType, httpx.ImageMIMEPrefix) || len(image.Data) == 0 {
			return nil, fmt.Errorf("image %q needs an image/* MIME type and data", image.Name)
		}
		url := httpx.DataURL(image.MIMEType, image.Data)
		parts = append(parts, wireImagePart{Type: imageURLPartType, ImageURL: wireImageURL{URL: url}})
	}
	return parts, nil
}

type wireAnswer struct {
	Type          string             `json:"type"`
	Noul          *float64           `json:"noul"`
	Choice        *string            `json:"choice"`
	Score         *float64           `json:"score"`
	Box           *wireBox           `json:"box"`
	Probabilities map[string]float64 `json:"probabilities"`
	Confidence    float64            `json:"confidence"`
}

type wireBox struct {
	Top    float64 `json:"top"`
	Bottom float64 `json:"bottom"`
	Left   float64 `json:"left"`
	Right  float64 `json:"right"`
}

func parseResponse(payload []byte) (decision.Response, error) {
	var body struct {
		ID      string                `json:"id"`
		Model   string                `json:"model"`
		Answers map[string]wireAnswer `json:"answers"`
		Usage   struct {
			InputTokens  int     `json:"input_tokens"`
			OutputTokens int     `json:"output_tokens"`
			Cost         float64 `json:"cost"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(payload, &body); err != nil {
		return decision.Response{}, fmt.Errorf("decode openrouter decisions response: %w", err)
	}
	if len(body.Answers) == 0 {
		return decision.Response{}, fmt.Errorf("openrouter decisions response had no answers")
	}
	response := decision.Response{
		ID:      body.ID,
		Model:   body.Model,
		Answers: make(map[string]decision.Answer, len(body.Answers)),
		Usage: decision.Usage{
			InputTokens:  body.Usage.InputTokens,
			OutputTokens: body.Usage.OutputTokens,
			Cost:         body.Usage.Cost,
		},
	}
	for key, wire := range body.Answers {
		answer, err := fromWireAnswer(wire)
		if err != nil {
			return decision.Response{}, fmt.Errorf("openrouter decisions answer %q: %w", key, err)
		}
		response.Answers[key] = answer
	}
	return response, nil
}

func fromWireAnswer(wire wireAnswer) (decision.Answer, error) {
	switch {
	case wire.Type == typeRefusal:
		return decision.RefusalAnswer{}, nil
	case wire.Type == typeNoul && wire.Noul != nil:
		return decision.NoulAnswer{Probability: *wire.Noul}, nil
	case wire.Type == typeChoice && wire.Choice != nil:
		return decision.ChoiceAnswer{Choice: *wire.Choice, Probabilities: wire.Probabilities, Confidence: wire.Confidence}, nil
	case wire.Type == typeScore && wire.Score != nil:
		probabilities, err := levelProbabilities(wire.Probabilities)
		if err != nil {
			return nil, err
		}
		return decision.ScoreAnswer{Score: *wire.Score, Probabilities: probabilities, Confidence: wire.Confidence}, nil
	case wire.Type == typeBox && wire.Box != nil:
		box := wire.Box
		return decision.BoxAnswer{Top: box.Top, Bottom: box.Bottom, Left: box.Left, Right: box.Right, Confidence: wire.Confidence}, nil
	default:
		return nil, fmt.Errorf("unsupported or incomplete %q answer", wire.Type)
	}
}

// levelProbabilities turns {"0": p0, "1": p1} into [p0, p1].
func levelProbabilities(byIndex map[string]float64) ([]float64, error) {
	if len(byIndex) == 0 {
		return nil, nil
	}
	probabilities := make([]float64, len(byIndex))
	for key, probability := range byIndex {
		index, err := strconv.Atoi(key)
		if err != nil || index < 0 || index >= len(probabilities) {
			return nil, fmt.Errorf("unexpected score level %q", key)
		}
		probabilities[index] = probability
	}
	return probabilities, nil
}
