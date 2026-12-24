package decisiontest

import (
	"context"
	"testing"

	"github.com/JasperEssien2/voxkit/decision"
)

func TestFixedAnswersAndRecords(t *testing.T) {
	model := Fixed(map[string]decision.Answer{"q": decision.NoulAnswer{Probability: 0.9}})
	response, err := model.Decide(context.Background(), decision.Request{Source: "test"})
	if err != nil {
		t.Fatalf("decide: %v", err)
	}
	if answer, err := response.Noul("q"); err != nil || answer.Probability != 0.9 {
		t.Fatalf("noul = %+v, %v", answer, err)
	}
	if len(model.Requests()) != 1 || model.LastRequest().Source != "test" {
		t.Fatalf("unexpected requests %+v", model.Requests())
	}
}

func TestUnscriptedModelFails(t *testing.T) {
	if _, err := (&Model{}).Decide(context.Background(), decision.Request{}); err == nil {
		t.Fatal("expected an error")
	}
}
