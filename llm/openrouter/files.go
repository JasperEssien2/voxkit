package openrouter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/JasperEssien2/voxkit/llm"
	"github.com/JasperEssien2/voxkit/logging"
)

var _ llm.FileModel = (*FileModel)(nil)

const (
	apiBaseURL = "https://openrouter.ai/api/v1"
	// outputDirectory is where the model is told to leave its files. Only the sandbox's home directory is kept.
	outputDirectory        = "/workspace/home/outputs"
	defaultFileTokens      = 32000
	defaultToolCalls       = 15
	defaultMaxFileBytes    = 25 << 20
	maxReplyBytes          = 16 << 20
	errorBodyLimit         = 512
	filesPageSize          = 1000
	incompleteOutputTokens = "max_output_tokens"
)

// FileConfig configures a FileModel.
type FileConfig struct {
	APIKey string
	// Model must support tool calls and be good at writing code.
	Model           string
	Temperature     *float64
	MaxOutputTokens int
	// MaxToolCalls bounds how many times the model may run commands. OpenRouter allows 30.
	MaxToolCalls int
	// AllowedDomains are the only hosts the sandbox may reach, for example to install packages. It has no network when
	// empty.
	AllowedDomains []string
	// MaxFileBytes is the largest file accepted.
	MaxFileBytes int64
}

// FileModel implements llm.FileModel with OpenRouter's shell tool, which is in beta. The model writes and runs code in
// an isolated container, and the files are downloaded from it.
type FileModel struct {
	config  FileConfig
	baseURL string
	client  *http.Client
	logger  logging.Logger
}

// NewFileModel creates a FileModel. Generation takes minutes, so requests are bounded by their context only.
func NewFileModel(config FileConfig, appLoggers ...logging.Logger) (*FileModel, error) {
	if strings.TrimSpace(config.APIKey) == "" {
		return nil, fmt.Errorf("OPENROUTER_API_KEY is required")
	}
	if strings.TrimSpace(config.Model) == "" {
		return nil, fmt.Errorf("OPENROUTER_MODEL is required")
	}
	if config.MaxOutputTokens == 0 {
		config.MaxOutputTokens = defaultFileTokens
	}
	if config.MaxToolCalls == 0 {
		config.MaxToolCalls = defaultToolCalls
	}
	if config.MaxFileBytes == 0 {
		config.MaxFileBytes = defaultMaxFileBytes
	}
	return &FileModel{
		config: config, baseURL: apiBaseURL, client: &http.Client{}, logger: logging.OrDefault(appLoggers...),
	}, nil
}

type responsesRequest struct {
	Model           string   `json:"model"`
	Instructions    string   `json:"instructions,omitempty"`
	Input           string   `json:"input"`
	Temperature     *float64 `json:"temperature,omitempty"`
	MaxOutputTokens int      `json:"max_output_tokens"`
	MaxToolCalls    int      `json:"max_tool_calls"`
	Store           bool     `json:"store"`
	Tools           []any    `json:"tools"`
}

type shellTool struct {
	Type       string          `json:"type"`
	Parameters shellParameters `json:"parameters"`
}

type shellParameters struct {
	Engine      string           `json:"engine"`
	Environment shellEnvironment `json:"environment"`
}

type shellEnvironment struct {
	Type          string        `json:"type"`
	NetworkPolicy networkPolicy `json:"network_policy"`
}

type networkPolicy struct {
	Type           string   `json:"type"`
	AllowedDomains []string `json:"allowed_domains,omitempty"`
}

type responsesReply struct {
	Status string `json:"status"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
	IncompleteDetails *struct {
		Reason string `json:"reason"`
	} `json:"incomplete_details"`
	Output []struct {
		Type        string `json:"type"`
		ContainerID string `json:"container_id"`
	} `json:"output"`
}

type containerFile struct {
	ID        string `json:"id"`
	Path      string `json:"path"`
	Bytes     int64  `json:"bytes"`
	CreatedAt int64  `json:"created_at"`
}

type containerFiles struct {
	Data    []containerFile `json:"data"`
	LastID  string          `json:"last_id"`
	HasMore bool            `json:"has_more"`
}

// GenerateFiles implements llm.FileModel. Names are plain file names, such as "deck.pdf".
func (m *FileModel) GenerateFiles(ctx context.Context, request llm.PromptRequest, names []string) ([]llm.File, error) {
	if strings.TrimSpace(request.Prompt) == "" {
		return nil, fmt.Errorf("prompt is required")
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("file names are required")
	}
	if len(request.Attachments) > 0 || len(request.History) > 0 {
		return nil, fmt.Errorf("file generation takes neither attachments nor history")
	}

	startedAt := time.Now()
	reply, err := m.respond(ctx, request, names)
	if err != nil {
		return nil, err
	}
	container := ""
	for _, item := range reply.Output {
		if item.ContainerID != "" {
			container = item.ContainerID
		}
	}
	truncated := reply.IncompleteDetails != nil && reply.IncompleteDetails.Reason == incompleteOutputTokens
	switch {
	case reply.Error != nil:
		return nil, fmt.Errorf("openrouter response: %s", reply.Error.Message)
	case container == "" && truncated:
		return nil, llm.ErrTruncated
	case container == "":
		return nil, fmt.Errorf("%w: it ran no commands (status %q)", llm.ErrNoFiles, reply.Status)
	}

	files, err := m.download(ctx, container, names)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		if truncated {
			return nil, llm.ErrTruncated
		}
		return nil, llm.ErrNoFiles
	}
	m.logger.Info("[LLM] OpenRouter files generated",
		"source", request.Source, "files", len(files), "duration", time.Since(startedAt))
	return files, nil
}

func (m *FileModel) respond(ctx context.Context, request llm.PromptRequest, names []string) (responsesReply, error) {
	var reply responsesReply
	instructions := []string{request.SystemPrompt, request.Instructions}
	if strings.TrimSpace(request.Resource) != "" {
		instructions = append(instructions, resourcePreamble+request.Resource)
	}
	instructions = append(instructions, fmt.Sprintf(
		"Save the finished files in %s with exactly these names: %s. Files anywhere else are lost.",
		outputDirectory, strings.Join(names, ", ")))

	policy := networkPolicy{Type: "disabled"}
	if len(m.config.AllowedDomains) > 0 {
		policy = networkPolicy{Type: "allowlist", AllowedDomains: m.config.AllowedDomains}
	}
	tools := []any{shellTool{Type: "openrouter:shell", Parameters: shellParameters{
		Engine:      "openrouter",
		Environment: shellEnvironment{Type: "container_auto", NetworkPolicy: policy},
	}}}
	if request.WebSearch {
		tools = append(tools, webSearchTool(""))
	}
	body, err := json.Marshal(responsesRequest{
		Model:        m.config.Model,
		Instructions: strings.TrimSpace(strings.Join(instructions, "\n\n")),
		Input:        request.Prompt, Temperature: m.config.Temperature,
		MaxOutputTokens: m.config.MaxOutputTokens, MaxToolCalls: m.config.MaxToolCalls,
		Tools: tools,
	})
	if err != nil {
		return reply, fmt.Errorf("encode openrouter request: %w", err)
	}
	data, err := m.call(ctx, http.MethodPost, "/responses", body, maxReplyBytes)
	if err != nil {
		return reply, err
	}
	if err := json.Unmarshal(data, &reply); err != nil {
		return reply, fmt.Errorf("decode openrouter response: %w", err)
	}
	return reply, nil
}

// download fetches the named files from the output directory of a container, the newest of each name.
func (m *FileModel) download(ctx context.Context, container string, names []string) ([]llm.File, error) {
	base := "/containers/" + url.PathEscape(container) + "/files"
	newest := map[string]containerFile{}
	for after := ""; ; {
		query := url.Values{"limit": {strconv.Itoa(filesPageSize)}}
		if after != "" {
			query.Set("after", after)
		}
		data, err := m.call(ctx, http.MethodGet, base+"?"+query.Encode(), nil, maxReplyBytes)
		if err != nil {
			return nil, err
		}
		var page containerFiles
		if err := json.Unmarshal(data, &page); err != nil {
			return nil, fmt.Errorf("decode openrouter file list: %w", err)
		}
		for _, file := range page.Data {
			for _, name := range names {
				inOutputs := strings.HasSuffix("/"+file.Path, "/"+path.Base(outputDirectory)+"/"+name)
				if inOutputs && file.CreatedAt >= newest[name].CreatedAt {
					newest[name] = file
				}
			}
		}
		if !page.HasMore || page.LastID == "" || page.LastID == after {
			break
		}
		after = page.LastID
	}

	var files []llm.File
	for _, name := range names {
		found, ok := newest[name]
		if !ok {
			continue
		}
		if found.Bytes > m.config.MaxFileBytes {
			return nil, fmt.Errorf("%s is %d bytes, over the limit of %d", name, found.Bytes, m.config.MaxFileBytes)
		}
		data, err := m.call(ctx, http.MethodGet, base+"/"+url.PathEscape(found.ID)+"/content", nil, m.config.MaxFileBytes)
		if err != nil {
			return nil, err
		}
		files = append(files, llm.File{Name: name, MIMEType: mime.TypeByExtension(path.Ext(name)), Data: data})
	}
	return files, nil
}

func (m *FileModel) call(ctx context.Context, method, route string, body []byte, limit int64) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, method, m.baseURL+route, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("build openrouter request: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+m.config.APIKey)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := m.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("openrouter request: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read openrouter response: %w", err)
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return nil, fmt.Errorf("openrouter %s: %s: %s", method, response.Status, data[:min(len(data), errorBodyLimit)])
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("openrouter response is over %d bytes", limit)
	}
	return data, nil
}
