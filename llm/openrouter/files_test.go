package openrouter

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/JasperEssien2/voxkit/llm"
	"github.com/JasperEssien2/voxkit/logging"
)

func fileModel(t *testing.T, handler http.HandlerFunc) *FileModel {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	model, err := NewFileModel(FileConfig{APIKey: "key", Model: "m", AllowedDomains: []string{"pypi.org"}}, logging.Nop())
	if err != nil {
		t.Fatal(err)
	}
	model.baseURL = server.URL
	return model
}

func TestGenerateFilesDownloadsTheNewestOutput(t *testing.T) {
	var sent string
	model := fileModel(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/responses":
			body, _ := io.ReadAll(r.Body)
			sent = string(body)
			_, _ = w.Write([]byte(`{"status":"completed","output":[{"type":"openrouter:shell","container_id":"c1"}]}`))
		case r.URL.Path == "/containers/c1/files" && r.URL.Query().Get("after") == "":
			_, _ = w.Write([]byte(`{"data":[{"id":"old","path":"/workspace/home/outputs/deck.pdf","created_at":1},
				{"id":"draft","path":"/workspace/home/deck.pdf","created_at":9}],"has_more":true,"last_id":"draft"}`))
		case r.URL.Path == "/containers/c1/files":
			_, _ = w.Write([]byte(`{"data":[{"id":"new","path":"outputs/deck.pdf","created_at":2}],"has_more":false}`))
		case r.URL.Path == "/containers/c1/files/new/content":
			_, _ = w.Write([]byte("%PDF-new"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	files, err := model.GenerateFiles(context.Background(),
		llm.PromptRequest{SystemPrompt: "design", Prompt: "go"}, []string{"deck.pdf", "notes.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || string(files[0].Data) != "%PDF-new" || files[0].MIMEType != "application/pdf" {
		t.Fatalf("files %+v", files)
	}
	var request map[string]any
	if err := json.Unmarshal([]byte(sent), &request); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"openrouter:shell", "allowlist", "pypi.org", outputDirectory} {
		if !strings.Contains(sent, want) {
			t.Errorf("request is missing %q: %s", want, sent)
		}
	}
}

func TestGenerateFilesFailures(t *testing.T) {
	for name, test := range map[string]struct {
		status int
		reply  string
		want   error
	}{
		"no commands": {200, `{"status":"completed","output":[]}`, llm.ErrNoFiles},
		"truncated":   {200, `{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"}}`, llm.ErrTruncated},
		"no file":     {200, `{"output":[{"container_id":"c1"}],"data":[]}`, llm.ErrNoFiles},
		"rejected":    {401, `{"error":"bad key"}`, nil},
	} {
		model := fileModel(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(test.status)
			_, _ = w.Write([]byte(test.reply))
		})
		_, err := model.GenerateFiles(context.Background(), llm.PromptRequest{Prompt: "go"}, []string{"deck.pdf"})
		if err == nil || test.want != nil && !errors.Is(err, test.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
