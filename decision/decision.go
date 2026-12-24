// Package decision defines the provider-neutral contract for decision models,
// such as TypeSafe's Jev: instead of generating text, they read some state and
// answer typed questions about it with calibrated probabilities.
//
// That suits the small judgements a voice agent makes on every turn: is the
// user talking to us, have they finished their thought, which flow should
// handle this. decision/openrouter implements the contract;
// decision/decisiontest provides a scriptable fake.
package decision

import (
	"context"

	"github.com/JasperEssien2/voxkit/llm"
)

// Model is the provider-neutral contract for a decision model.
type Model interface {
	// Decide answers every question in request, each under the same key.
	// Errors can be checked with IsRetryable.
	Decide(ctx context.Context, request Request) (Response, error)
}

// Request is the input to one Decide call.
type Request struct {
	// Source identifies the component making the request for observability.
	Source string
	// State is what the questions are about: a string, or any value that
	// encodes to a JSON object or array. It may be nil when Images is set.
	State any
	// Images are read along with State. Jev accepts PNG and JPEG only.
	Images []llm.Attachment
	// Questions are keyed by a name of your choosing.
	Questions map[string]Question
}

// Question is one of Noul, Choice, Score or Box.
type Question interface{ isQuestion() }

// Noul asks whether a statement is true. It is answered by a NoulAnswer.
type Noul struct {
	Instructions string
	// True and False optionally describe what counts as each outcome.
	True  string
	False string
}

// Choice picks one of several options. It is answered by a ChoiceAnswer.
type Choice struct {
	Instructions string
	// Options maps each option's name to its description, which may be empty.
	Options map[string]string
}

// Score rates the state on an ordered scale. It is answered by a ScoreAnswer.
type Score struct {
	Instructions string
	// Levels describes each point of the scale, lowest first. Jev accepts up
	// to 10.
	Levels []string
}

// Box locates one target in an image. It is answered by a BoxAnswer. Only Jev
// 1.14 and later support it, and it is an early feature of theirs.
//
// Box cannot answer "not found", so pair it with a Noul asking whether the
// target is there.
type Box struct {
	// Target describes what to find. It is not a command.
	Target string
}

func (Noul) isQuestion()   {}
func (Choice) isQuestion() {}
func (Score) isQuestion()  {}
func (Box) isQuestion()    {}
