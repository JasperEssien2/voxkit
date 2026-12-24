package openrouter

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/OpenRouterTeam/go-sdk/models/components"

	"github.com/JasperEssien2/voxkit/llm"
)

func TestPromptSendsAttachments(t *testing.T) {
	chat := &fakeChatSender{response: chatResponse("ok")}
	model, err := NewModel(Config{APIKey: "key", Model: "model"})
	if err != nil {
		t.Fatal(err)
	}
	model.chat = chat

	_, err = model.Prompt(context.Background(), llm.PromptRequest{
		Prompt: "read these",
		Attachments: []llm.Attachment{
			{Name: "a.png", MIMEType: "image/png", Data: []byte("png")},
			{Name: "b.pdf", MIMEType: "application/pdf", Data: []byte("pdf")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	sent, err := json.Marshal(chat.request.Messages)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"text":"read these"`, `"url":"data:image/png;base64,cG5n"`,
		`"filename":"b.pdf"`, `"file_data":"data:application/pdf;base64,cGRm"`,
	} {
		if !strings.Contains(string(sent), want) {
			t.Errorf("missing %s in %s", want, sent)
		}
	}
}

func TestPromptFailsOnATruncatedReply(t *testing.T) {
	response := chatResponse("half a rep")
	reason := components.ChatFinishReasonEnumLength
	response.ChatResult.Choices[0].FinishReason = &reason
	model, err := NewModel(Config{APIKey: "key", Model: "model"})
	if err != nil {
		t.Fatal(err)
	}
	model.chat = &fakeChatSender{response: response}

	if _, err := model.Prompt(context.Background(), llm.PromptRequest{Prompt: "write"}); !errors.Is(err, llm.ErrTruncated) {
		t.Errorf("got %v, want ErrTruncated", err)
	}
}
