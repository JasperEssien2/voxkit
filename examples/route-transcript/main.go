// Command route-transcript asks a decision model what a voice agent should do
// with something the user said.
//
//	OPENROUTER_API_KEY=... go run ./examples/route-transcript "Um, I was charged twice for"
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/JasperEssien2/voxkit/decision"
	"github.com/JasperEssien2/voxkit/decision/openrouter"
)

func main() {
	transcript := strings.Join(os.Args[1:], " ")
	if transcript == "" {
		log.Fatal("usage: route-transcript <what the user said>")
	}
	model, err := openrouter.NewModel(openrouter.Config{
		APIKey: os.Getenv("OPENROUTER_API_KEY"),
		Model:  "typesafe/jev-1.14",
	})
	if err != nil {
		log.Fatal(err)
	}

	response, err := model.Decide(context.Background(), decision.Request{
		Source: "route_transcript",
		State:  transcript,
		Questions: map[string]decision.Question{
			"finished": decision.Noul{Instructions: "The speaker has finished their thought."},
			"intent": decision.Choice{
				Instructions: "What does the speaker want?",
				Options: map[string]string{
					"billing": "Charges, refunds or payments.",
					"support": "Something is broken.",
					"other":   "Anything else.",
				},
			},
			"frustration": decision.Score{
				Instructions: "How frustrated is the speaker?",
				Levels:       []string{"Calm", "Annoyed", "Angry"},
			},
		},
	})
	if err != nil {
		log.Fatal(err)
	}

	finished, err := response.Noul("finished")
	if err != nil {
		log.Fatal(err)
	}
	intent, err := response.Choice("intent")
	if err != nil {
		log.Fatal(err)
	}
	frustration, err := response.Score("frustration")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("finished: %.2f\nintent: %s (confidence %.2f)\nfrustration: %.2f of 2\n",
		finished.Probability, intent.Choice, intent.Confidence, frustration.Score)
}
