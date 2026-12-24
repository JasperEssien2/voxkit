package decision

import (
	"errors"
	"fmt"
)

// ErrRefused is returned by the Response accessors when the provider declined
// to answer that question.
var ErrRefused = errors.New("decision model refused to answer")

// Response holds the answers to one Request.
type Response struct {
	// ID and Model identify the generation, and Model is the exact version that
	// answered.
	ID      string
	Model   string
	Answers map[string]Answer
	Usage   Usage
}

// Usage reports what a request consumed. Cost is in the provider's credits.
type Usage struct {
	InputTokens  int
	OutputTokens int
	Cost         float64
}

// Answer is one of NoulAnswer, ChoiceAnswer, ScoreAnswer, BoxAnswer or
// RefusalAnswer.
type Answer interface{ isAnswer() }

// NoulAnswer answers a Noul.
type NoulAnswer struct {
	// Probability that the statement is true, from 0 to 1. Choose a threshold
	// that fits the cost of being wrong.
	Probability float64
}

// ChoiceAnswer answers a Choice.
//
// Confidence, here and on other answers, measures how concentrated the
// probabilities are, not whether the answer is correct. It is zero when the
// provider does not report it.
type ChoiceAnswer struct {
	Choice        string
	Probabilities map[string]float64
	Confidence    float64
}

// ScoreAnswer answers a Score.
type ScoreAnswer struct {
	// Score is the probability-weighted position on the scale, where 0 is the
	// first level. It can fall between levels.
	Score float64
	// Probabilities is indexed like Score.Levels. It is nil when the provider
	// does not report it.
	Probabilities []float64
	Confidence    float64
}

// BoxAnswer answers a Box. The edges are fractions of the image: Top and
// Bottom of its height, Left and Right of its width.
type BoxAnswer struct {
	Top        float64
	Bottom     float64
	Left       float64
	Right      float64
	Confidence float64
}

// RefusalAnswer reports that the provider declined to answer one question. The
// others in the same request can still have answers.
type RefusalAnswer struct{}

func (NoulAnswer) isAnswer()    {}
func (ChoiceAnswer) isAnswer()  {}
func (ScoreAnswer) isAnswer()   {}
func (BoxAnswer) isAnswer()     {}
func (RefusalAnswer) isAnswer() {}

// Noul returns the answer to the Noul question named key.
func (r Response) Noul(key string) (NoulAnswer, error) { return answer[NoulAnswer](r, key) }

// Choice returns the answer to the Choice question named key.
func (r Response) Choice(key string) (ChoiceAnswer, error) { return answer[ChoiceAnswer](r, key) }

// Score returns the answer to the Score question named key.
func (r Response) Score(key string) (ScoreAnswer, error) { return answer[ScoreAnswer](r, key) }

// Box returns the answer to the Box question named key.
func (r Response) Box(key string) (BoxAnswer, error) { return answer[BoxAnswer](r, key) }

func answer[T Answer](r Response, key string) (T, error) {
	var zero T
	switch got := r.Answers[key].(type) {
	case T:
		return got, nil
	case nil:
		return zero, fmt.Errorf("no answer for question %q", key)
	case RefusalAnswer:
		return zero, fmt.Errorf("question %q: %w", key, ErrRefused)
	default:
		return zero, fmt.Errorf("question %q was answered with %T, not %T", key, got, zero)
	}
}
