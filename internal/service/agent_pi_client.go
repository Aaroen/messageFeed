package service

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"messagefeed/internal/agent"
	"messagefeed/internal/domain"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

var approvalTokenPattern = regexp.MustCompile(`/agent/approvals/([A-Za-z0-9_-]{8,})`)

const maxPiStreamLineBytes = 16 * 1024 * 1024

var errPiEngineFallback = errors.New("agent pi engine fallback")

func readPiStreamLine(reader *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		fragment, err := reader.ReadSlice('\n')
		if len(line)+len(fragment) > maxPiStreamLineBytes {
			return nil, fmt.Errorf("pi stream line exceeds %d bytes", maxPiStreamLineBytes)
		}
		line = append(line, fragment...)
		if err == nil {
			return line, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) {
			if len(line) > 0 {
				return line, nil
			}
			return nil, io.EOF
		}
		return nil, err
	}
}

// friendlyAgentImageError 在携带图片的轮次失败时补充切换视觉模型的提示。
func friendlyAgentImageError(err error) error {
	if err == nil {
		return nil
	}
	message := err.Error()
	lower := strings.ToLower(message)
	mentionsImage := strings.Contains(lower, "image") || strings.Contains(lower, "vision") || strings.Contains(lower, "multimodal")
	unsupported := strings.Contains(lower, "not supported") || strings.Contains(lower, "unsupported") ||
		strings.Contains(lower, "400") || strings.Contains(lower, "422") || strings.Contains(lower, "invalid")
	if !mentionsImage || !unsupported {
		return err
	}
	return fmt.Errorf("%s（当前模型可能不支持图片输入，请在设置中切换到支持视觉的模型后重试）", message)
}

type AgentPiClientOptions struct {
	BaseURL         string
	CallbackBaseURL string
	InternalToken   string
	WakeCmd         string
	Timeout         time.Duration
	HTTPClient      *http.Client
}

type AgentPiClient struct {
	baseURL         string
	callbackBaseURL string
	internalToken   string
	wakeCmd         string
	timeout         time.Duration
	httpClient      *http.Client
	compactClient   *http.Client
	wakeMu          sync.Mutex
}

func NewAgentPiClient(options AgentPiClientOptions) *AgentPiClient {
	baseURL := strings.TrimRight(strings.TrimSpace(options.BaseURL), "/")
	if baseURL == "" {
		return nil
	}
	callbackBaseURL := strings.TrimRight(strings.TrimSpace(options.CallbackBaseURL), "/")
	timeout := options.Timeout
	if timeout <= 0 {
		timeout = 480 * time.Second
	}
	httpClient := options.HTTPClient
	compactClient := options.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{
			Transport: &http.Transport{
				DialContext: (&net.Dialer{
					Timeout: 3 * time.Second,
				}).DialContext,
				ResponseHeaderTimeout: 30 * time.Second,
			},
		}
		// 后台会话压缩耗时可能超过 30s，响应头超时放开，由 ctx 超时统一控制。
		compactClient = &http.Client{
			Transport: &http.Transport{
				DialContext: (&net.Dialer{
					Timeout: 3 * time.Second,
				}).DialContext,
				ResponseHeaderTimeout: 0,
			},
		}
	}
	return &AgentPiClient{
		baseURL:         baseURL,
		callbackBaseURL: callbackBaseURL,
		internalToken:   strings.TrimSpace(options.InternalToken),
		wakeCmd:         strings.TrimSpace(options.WakeCmd),
		timeout:         timeout,
		httpClient:      httpClient,
		compactClient:   compactClient,
	}
}

type AgentPiLLMConfig struct {
	Provider        string `json:"provider"`
	BaseURL         string `json:"base_url"`
	APIKey          string `json:"api_key"`
	Model           string `json:"model"`
	ModelKey        string `json:"model_key"`
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
	ContextWindow   int    `json:"context_window,omitempty"`
	MaxTokens       int    `json:"max_tokens,omitempty"`
}

type AgentPiHistoryItem struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type AgentPiCallback struct {
	ToolExecuteURL string `json:"tool_execute_url"`
	InternalToken  string `json:"internal_token"`
}

type AgentPiProactiveContext struct {
	TriggerKind string `json:"trigger_kind,omitempty"`
	RuleName    string `json:"rule_name,omitempty"`
	RuleID      int64  `json:"rule_id,omitempty"`
}

type AgentPiResearchGuard struct {
	SoftToolCalls        int  `json:"soft_tool_calls,omitempty"`
	HardToolCalls        int  `json:"hard_tool_calls,omitempty"`
	SoftDurationMs       int  `json:"soft_duration_ms,omitempty"`
	HardDurationMs       int  `json:"hard_duration_ms,omitempty"`
	PerToolTimeoutMs     int  `json:"per_tool_timeout_ms,omitempty"`
	StepIdleTimeoutMs    int  `json:"step_idle_timeout_ms,omitempty"`
	MaxConsecutiveErrors int  `json:"max_consecutive_errors,omitempty"`
	WrapUpTimeoutMs      int  `json:"wrap_up_timeout_ms,omitempty"`
	EphemeralCleanup     bool `json:"ephemeral_cleanup,omitempty"`
	ReadOnlyMemory       bool `json:"read_only_memory,omitempty"`
}

type AgentPiResearchMeta struct {
	ToolCallsCount    int      `json:"tool_calls_count"`
	WrapUpTriggered   bool     `json:"wrap_up_triggered"`
	BlockedDuplicates int      `json:"blocked_duplicates"`
	ObservedURLs      []string `json:"observed_urls,omitempty"`
}

type AgentPiToolObservation struct {
	ToolName string
	Result   string
	IsError  bool
}

type AgentPiSessionAppendRequest struct {
	SessionKey string         `json:"session_key"`
	CustomType string         `json:"custom_type,omitempty"`
	Content    string         `json:"content"`
	Display    bool           `json:"display"`
	Details    map[string]any `json:"details,omitempty"`
}

type AgentPiSessionAppendResult struct {
	Status      string `json:"status"`
	Reason      string `json:"reason,omitempty"`
	EntryID     string `json:"entry_id,omitempty"`
	SessionFile string `json:"session_file,omitempty"`
}

type AgentPiSteerRequest struct {
	SessionKey string              `json:"session_key"`
	Message    string              `json:"message,omitempty"`
	Images     []AgentPiImageInput `json:"images,omitempty"`
	Mode       string              `json:"mode,omitempty"`
}

type AgentPiSteerResult struct {
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
	TurnID int64  `json:"turn_id,omitempty"`
}

type AgentPiImageInput struct {
	Data     string `json:"data"`
	MimeType string `json:"mime_type"`
	Name     string `json:"name,omitempty"`
}

type AgentPiTurnRequest struct {
	SessionKey           string                   `json:"session_key"`
	SessionID            int64                    `json:"session_id"`
	TurnID               int64                    `json:"turn_id"`
	UserID               int64                    `json:"user_id"`
	ControllerRunID      int64                    `json:"controller_run_id"`
	Channel              string                   `json:"channel"`
	Message              string                   `json:"message"`
	Images               []AgentPiImageInput      `json:"images,omitempty"`
	UserContext          string                   `json:"user_context,omitempty"`
	WebSearchMode        string                   `json:"web_search_mode,omitempty"`
	EnabledTools         []string                 `json:"enabled_tools"`
	SearchBackendContext string                   `json:"search_backend_context,omitempty"`
	ActiveSkill          string                   `json:"active_skill,omitempty"`
	Proactive            *AgentPiProactiveContext `json:"proactive,omitempty"`
	ResearchGuard        *AgentPiResearchGuard    `json:"research_guard,omitempty"`
	RequestID            string                   `json:"request_id,omitempty"`
	TraceID              string                   `json:"trace_id,omitempty"`
	LLM                  AgentPiLLMConfig         `json:"llm"`
	History              []AgentPiHistoryItem     `json:"history,omitempty"`
	Callback             AgentPiCallback          `json:"callback"`
	Capabilities         *AgentPiTurnCapabilities `json:"capabilities,omitempty"`
}

type AgentPiStreamEvent struct {
	Type          string                        `json:"type"`
	ItemID        string                        `json:"item_id,omitempty"`
	Delta         string                        `json:"delta,omitempty"`
	ToolName      string                        `json:"tool_name,omitempty"`
	ToolCallID    string                        `json:"tool_call_id,omitempty"`
	Arguments     map[string]any                `json:"arguments,omitempty"`
	Result        string                        `json:"result,omitempty"`
	IsError       bool                          `json:"is_error,omitempty"`
	DurationMs    int64                         `json:"duration_ms,omitempty"`
	Reply         string                        `json:"reply,omitempty"`
	ModelKey      string                        `json:"model_key,omitempty"`
	PiSessionFile string                        `json:"pi_session_file,omitempty"`
	Error         string                        `json:"error,omitempty"`
	Recoverable   bool                          `json:"recoverable,omitempty"`
	Usage         map[string]any                `json:"usage,omitempty"`
	UsageStep     *domain.AgentTurnUsageStep    `json:"usage_step,omitempty"`
	UsageSteps    []domain.AgentTurnUsageStep   `json:"usage_steps,omitempty"`
	UsageSummary  *domain.AgentTurnUsageSummary `json:"usage_summary,omitempty"`
	ResearchMeta  *AgentPiResearchMeta          `json:"research_meta,omitempty"`
}

type AgentPiStreamResult struct {
	Reply         string
	ModelKey      string
	PiSessionFile string
	Usage         map[string]any
	UsageSteps    []domain.AgentTurnUsageStep
	UsageSummary  *domain.AgentTurnUsageSummary
	ResearchMeta  *AgentPiResearchMeta
	ToolResults   []AgentPiToolObservation
}

func (c *AgentPiClient) StreamTurn(ctx context.Context, req AgentPiTurnRequest, onEvent func(AgentPiStreamEvent) error) (AgentPiStreamResult, error) {
	if c == nil {
		return AgentPiStreamResult{}, fmt.Errorf("%w: client is nil", errPiEngineFallback)
	}
	timeout := c.timeout
	if req.ResearchGuard != nil && req.ResearchGuard.HardDurationMs > 0 {
		researchTimeout := time.Duration(req.ResearchGuard.HardDurationMs)*time.Millisecond + 60*time.Second
		if researchTimeout > timeout {
			timeout = researchTimeout
		}
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	if req.Callback.ToolExecuteURL == "" && c.callbackBaseURL != "" {
		req.Callback.ToolExecuteURL = c.callbackBaseURL + "/internal/agent-tools/execute"
	}
	if req.Callback.InternalToken == "" {
		req.Callback.InternalToken = c.internalToken
	}

	payload, err := json.Marshal(req)
	if err != nil {
		return AgentPiStreamResult{}, err
	}

	resp, err := c.postTurnRequest(callCtx, payload)
	if err != nil && c.wakeCmd != "" && isPiConnectionRefused(err) {
		if wakeErr := c.ensureAwake(callCtx); wakeErr == nil {
			resp, err = c.postTurnRequest(callCtx, payload)
		} else {
			return AgentPiStreamResult{}, fmt.Errorf("%w: wake failed: %v (dial err: %v)", errPiEngineFallback, wakeErr, err)
		}
	}
	if err != nil {
		return AgentPiStreamResult{}, fmt.Errorf("%w: %v", errPiEngineFallback, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 500 || resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusUnauthorized {
		bodySnippet, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return AgentPiStreamResult{}, fmt.Errorf("%w: pi engine status %d: %s", errPiEngineFallback, resp.StatusCode, strings.TrimSpace(string(bodySnippet)))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		bodySnippet, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return AgentPiStreamResult{}, fmt.Errorf("pi engine rejected request (%d): %s", resp.StatusCode, strings.TrimSpace(string(bodySnippet)))
	}

	reader := bufio.NewReaderSize(resp.Body, 64*1024)

	var (
		streamedAny bool
		result      AgentPiStreamResult
		textBuf     strings.Builder
	)
	for {
		lineBytes, readErr := readPiStreamLine(reader)
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			if !streamedAny {
				return AgentPiStreamResult{}, fmt.Errorf("%w: stream read error: %v", errPiEngineFallback, readErr)
			}
			return AgentPiStreamResult{}, readErr
		}
		line := strings.TrimSpace(string(lineBytes))
		if line == "" {
			continue
		}
		var ev AgentPiStreamEvent
		if decodeErr := json.Unmarshal([]byte(line), &ev); decodeErr != nil {
			if !streamedAny {
				return AgentPiStreamResult{}, fmt.Errorf("%w: invalid stream frame: %v", errPiEngineFallback, decodeErr)
			}
			return AgentPiStreamResult{}, fmt.Errorf("invalid pi stream frame: %w", decodeErr)
		}
		switch ev.Type {
		case "turn_started", "heartbeat", "compaction_start", "steer_applied":
			// 侧车响应头刷出、长耗时阶段保活与引导事件帧，不计入 streamedAny，避免掩盖空流错误。
		case "steer_reset":
			textBuf.Reset()
		case "text_delta":
			streamedAny = true
			textBuf.WriteString(ev.Delta)
		case "thinking_delta", "tool_start":
			streamedAny = true
		case "tool_end":
			streamedAny = true
			if ev.ToolName != "" {
				snippet := strings.TrimSpace(ev.Result)
				if len([]rune(snippet)) > 1200 {
					snippet = string([]rune(snippet)[:1200])
				}
				result.ToolResults = append(result.ToolResults, AgentPiToolObservation{
					ToolName: ev.ToolName,
					Result:   snippet,
					IsError:  ev.IsError,
				})
			}
		case "usage_step":
			if ev.UsageStep != nil {
				result.UsageSteps = append(result.UsageSteps, *ev.UsageStep)
			}
		case "done":
			if ev.Reply != "" {
				result.Reply = ev.Reply
			} else {
				result.Reply = textBuf.String()
			}
			result.ModelKey = ev.ModelKey
			result.PiSessionFile = ev.PiSessionFile
			result.Usage = ev.Usage
			result.ResearchMeta = ev.ResearchMeta
			if len(ev.UsageSteps) > 0 {
				result.UsageSteps = ev.UsageSteps
			}
			if ev.UsageSummary != nil {
				result.UsageSummary = ev.UsageSummary
			}
		case "error":
			msg := strings.TrimSpace(ev.Error)
			if msg == "" {
				msg = "pi engine turn error"
			}
			if !streamedAny && ev.Recoverable {
				return AgentPiStreamResult{}, fmt.Errorf("%w: %s", errPiEngineFallback, msg)
			}
			return AgentPiStreamResult{}, errors.New(msg)
		}
		if onEvent != nil {
			if cbErr := onEvent(ev); cbErr != nil {
				return AgentPiStreamResult{}, cbErr
			}
		}
	}
	if strings.TrimSpace(result.Reply) == "" {
		result.Reply = textBuf.String()
	}
	if strings.TrimSpace(result.Reply) == "" && !streamedAny {
		return AgentPiStreamResult{}, fmt.Errorf("%w: pi engine returned empty stream", errPiEngineFallback)
	}
	return result, nil
}

func (c *AgentPiClient) postTurnRequest(ctx context.Context, payload []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/v1/turns", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.internalToken != "" {
		req.Header.Set("X-Internal-Agent-Token", c.internalToken)
	}
	return c.httpClient.Do(req)
}

type AgentPiCompactRequest struct {
	SessionKey         string           `json:"session_key"`
	LLM                AgentPiLLMConfig `json:"llm"`
	MinTokens          int              `json:"min_tokens,omitempty"`
	MinFileBytes       int64            `json:"min_file_bytes,omitempty"`
	MinIdleMs          int64            `json:"min_idle_ms,omitempty"`
	Force              bool             `json:"force,omitempty"`
	CustomInstructions string           `json:"custom_instructions,omitempty"`
}

type AgentPiCompactResult struct {
	Status          string `json:"status"`
	Reason          string `json:"reason,omitempty"`
	SessionFile     string `json:"session_file,omitempty"`
	FileBytesBefore int64  `json:"file_bytes_before"`
	FileBytesAfter  int64  `json:"file_bytes_after"`
	IdleMs          int64  `json:"idle_ms"`
	TokensBefore    int    `json:"tokens_before"`
	TokensAfter     int    `json:"tokens_after"`
	SummaryPreview  string `json:"summary_preview,omitempty"`
}

func (c *AgentPiClient) CompactSession(ctx context.Context, req AgentPiCompactRequest) (AgentPiCompactResult, error) {
	if c == nil {
		return AgentPiCompactResult{}, fmt.Errorf("%w: client is nil", errPiEngineFallback)
	}
	if c.wakeCmd != "" {
		if err := c.ensureAwake(ctx); err != nil {
			return AgentPiCompactResult{}, fmt.Errorf("%w: wake failed: %v", errPiEngineFallback, err)
		}
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return AgentPiCompactResult{}, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/v1/sessions/compact", bytes.NewReader(payload))
	if err != nil {
		return AgentPiCompactResult{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if c.internalToken != "" {
		httpReq.Header.Set("X-Internal-Agent-Token", c.internalToken)
	}
	client := c.compactClient
	if client == nil {
		client = c.httpClient
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return AgentPiCompactResult{}, fmt.Errorf("%w: %v", errPiEngineFallback, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return AgentPiCompactResult{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return AgentPiCompactResult{}, fmt.Errorf("pi session compact failed: status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var result AgentPiCompactResult
	if err := json.Unmarshal(body, &result); err != nil {
		return AgentPiCompactResult{}, fmt.Errorf("pi session compact decode failed: %w", err)
	}
	return result, nil
}

func (c *AgentPiClient) AppendSessionEntry(ctx context.Context, input AgentPiSessionAppendRequest) (AgentPiSessionAppendResult, error) {
	if c == nil {
		return AgentPiSessionAppendResult{}, fmt.Errorf("pi client is not configured")
	}
	if err := c.ensureAwake(ctx); err != nil {
		return AgentPiSessionAppendResult{}, err
	}
	payload, err := json.Marshal(input)
	if err != nil {
		return AgentPiSessionAppendResult{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/v1/sessions/append", bytes.NewReader(payload))
	if err != nil {
		return AgentPiSessionAppendResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Internal-Agent-Token", c.internalToken)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return AgentPiSessionAppendResult{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return AgentPiSessionAppendResult{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return AgentPiSessionAppendResult{}, fmt.Errorf("pi session append failed: status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var result AgentPiSessionAppendResult
	if err := json.Unmarshal(body, &result); err != nil {
		return AgentPiSessionAppendResult{}, fmt.Errorf("pi session append decode failed: %w", err)
	}
	return result, nil
}

func (c *AgentPiClient) SteerSession(ctx context.Context, input AgentPiSteerRequest) (AgentPiSteerResult, error) {
	if c == nil {
		return AgentPiSteerResult{}, fmt.Errorf("pi client is not configured")
	}
	payload, err := json.Marshal(input)
	if err != nil {
		return AgentPiSteerResult{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/v1/sessions/steer", bytes.NewReader(payload))
	if err != nil {
		return AgentPiSteerResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Internal-Agent-Token", c.internalToken)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return AgentPiSteerResult{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return AgentPiSteerResult{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return AgentPiSteerResult{}, fmt.Errorf("pi session steer failed: status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var result AgentPiSteerResult
	if err := json.Unmarshal(body, &result); err != nil {
		return AgentPiSteerResult{}, fmt.Errorf("pi session steer decode failed: %w", err)
	}
	return result, nil
}

func (c *AgentPiClient) DescribeMCP(ctx context.Context) (McpConfigSummary, error) {
	if c == nil {
		return McpConfigSummary{}, fmt.Errorf("pi client is not configured")
	}
	if err := c.ensureAwake(ctx); err != nil {
		return McpConfigSummary{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/v1/admin/mcp", nil)
	if err != nil {
		return McpConfigSummary{}, err
	}
	req.Header.Set("X-Internal-Agent-Token", c.internalToken)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return McpConfigSummary{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return McpConfigSummary{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return McpConfigSummary{}, fmt.Errorf("pi mcp describe failed: status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var summary McpConfigSummary
	if err := json.Unmarshal(body, &summary); err != nil {
		return McpConfigSummary{}, fmt.Errorf("pi mcp describe decode failed: %w", err)
	}
	return summary, nil
}

func (c *AgentPiClient) ApplyMCPChange(ctx context.Context, input McpApplyInput) (McpApplyResult, error) {
	if c == nil {
		return McpApplyResult{}, fmt.Errorf("pi client is not configured")
	}
	if err := c.ensureAwake(ctx); err != nil {
		return McpApplyResult{}, err
	}
	payload, err := json.Marshal(input)
	if err != nil {
		return McpApplyResult{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/v1/admin/mcp/apply", bytes.NewReader(payload))
	if err != nil {
		return McpApplyResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Internal-Agent-Token", c.internalToken)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return McpApplyResult{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return McpApplyResult{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return McpApplyResult{}, fmt.Errorf("pi mcp apply failed: status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var result McpApplyResult
	if err := json.Unmarshal(body, &result); err != nil {
		return McpApplyResult{}, fmt.Errorf("pi mcp apply decode failed: %w", err)
	}
	return result, nil
}

func (c *AgentPiClient) ensureAwake(ctx context.Context) error {
	c.wakeMu.Lock()
	defer c.wakeMu.Unlock()

	if c.checkHealth(ctx) {
		return nil
	}
	cmd := exec.CommandContext(ctx, "sh", "-c", c.wakeCmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("wake command error: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if c.checkHealth(ctx) {
			return nil
		}
		time.Sleep(150 * time.Millisecond)
	}
	return fmt.Errorf("pi engine healthz timed out after wake")
}

func (c *AgentPiClient) checkHealth(ctx context.Context) bool {
	healthCtx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(healthCtx, http.MethodGet, c.baseURL+"/healthz", nil)
	if err != nil {
		return false
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}

func isPiConnectionRefused(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return true
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr.Op == "dial" {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "connection refused") || strings.Contains(msg, "connect: ")
}

func (s *AgentConversationService) processPiEngineTurn(
	ctx context.Context,
	account domain.ExternalAccount,
	inbound domain.AgentInboundMessage,
	session domain.AgentSession,
	turn domain.AgentTurn,
	controllerRun domain.AgentRun,
	activeProcess *agentActiveProcess,
	input ReceiveChannelMessageInput,
	span trace.Span,
) (ReceiveChannelMessageResult, error) {
	llmRuntime := s.resolvePiLLMRuntime()
	if llmRuntime == nil {
		return ReceiveChannelMessageResult{}, fmt.Errorf("%w: llm runtime unavailable for pi engine", errPiEngineFallback)
	}
	directLLM, err := llmRuntime.ResolveDirectConfig(ctx, account.UserID)
	if err != nil {
		return ReceiveChannelMessageResult{}, fmt.Errorf("%w: resolve direct llm config: %v", errPiEngineFallback, err)
	}
	if strings.TrimSpace(directLLM.BaseURL) == "" && strings.EqualFold(directLLM.Provider, "openai") {
		directLLM.BaseURL = "https://api.openai.com/v1"
	}

	userContextText := ""
	if s.userCtx != nil {
		if uc, ucErr := s.userCtx.BuildAgentUserContext(ctx, account.UserID); ucErr == nil {
			userContextText = strings.TrimSpace(uc.Prompt.PlainText)
		}
	}

	history := make([]AgentPiHistoryItem, 0, 12)
	if entries, histErr := s.repository.ListRecentTranscriptEntries(ctx, domain.AgentTranscriptListOptions{
		SessionID:    session.ID,
		UserID:       account.UserID,
		BeforeTurnID: turn.ID,
		Roles:        []domain.AgentTranscriptRole{domain.AgentTranscriptRoleUser, domain.AgentTranscriptRoleAssistant},
		Limit:        16,
	}); histErr == nil {
		for _, entry := range entries {
			text := strings.TrimSpace(entry.Content)
			if text == "" {
				continue
			}
			role := "user"
			if entry.Role == domain.AgentTranscriptRoleAssistant {
				role = "assistant"
				if isEventSync, _ := entry.Metadata["event_sync"].(bool); isEventSync && !strings.HasPrefix(text, "[系统已主动推送") {
					text = "[系统已主动推送归档，非用户发言] " + text
				}
			}
			history = append(history, AgentPiHistoryItem{
				Role:    role,
				Content: safeSummary(text, 4000),
			})
		}
	}

	webSearchMode := normalizeWebSearchMode(metadataString(inbound.Payload, "web_search_mode"))
	userIsOwner := s.isOwner(ctx, account.UserID)
	searchBackendStatus := s.resolveUserSearchBackendStatus(ctx, account.UserID, webSearchMode)
	enabledTools := piInteractiveToolsForSearchStatus(webSearchMode, s.proactiveService != nil, userIsOwner, searchBackendStatus)
	modelKey := directLLM.ModelKey

	var (
		plan          domain.AgentPlan
		planCreated   bool
		answerItemID  = fmt.Sprintf("turn-%d-answer", turn.ID)
		thinkItemID   = fmt.Sprintf("turn-%d-thinking", turn.ID)
		seq           int64
		textPending   strings.Builder
		thinkPending  strings.Builder
		lastFlushAt   = s.now().UTC()
		observations  []agent.CapabilityObservation
		toolStartArgs = map[string]map[string]any{}
	)

	ensurePlan := func() {
		if planCreated {
			return
		}
		planCreated = true
		now := s.now().UTC()
		created, createErr := s.repository.CreateAgentPlan(ctx, domain.AgentPlan{
			UserID:             account.UserID,
			SessionID:          session.ID,
			TurnID:             turn.ID,
			ControllerRunID:    controllerRun.ID,
			Status:             domain.AgentPlanStatusExecuting,
			Goal:               safeSummary(input.TextContent, 240),
			Summary:            "Pi 主会话引擎执行",
			ImpactSummary:      "只读资讯、历史记忆与联网检索能力",
			RiskLevel:          "low",
			ConfirmationPolicy: "auto",
			AllowedScopes:      enabledTools,
			PolicyDecision:     string(agent.PolicyDecisionAllow),
			PolicyReason:       "phase1_pi_read_only_tools",
			Metadata: domain.AgentJSON{
				"engine":           "pi",
				"session_key":      session.ChannelSessionKey,
				"provider_channel": inbound.Provider,
				"model_key":        modelKey,
			},
			CreatedAt: now,
			UpdatedAt: now,
		}, nil)
		if createErr != nil {
			slog.Warn("create pi agent plan failed", "turn_id", turn.ID, "session_id", session.ID, "error", createErr)
		} else if created.ID > 0 {
			plan = created
			s.bindAgentProcessPlan(turn.ID, plan.ID)
		}
	}

	appendEvents := func(events []domain.AgentStreamEvent) {
		if s.runManager == nil || len(events) == 0 {
			return
		}
		_ = s.runManager.AppendStreamEvents(ctx, events)
	}

	flushBuffers := func(force bool) {
		now := s.now().UTC()
		if !force && textPending.Len() < 48 && thinkPending.Len() < 64 && now.Sub(lastFlushAt) < 80*time.Millisecond {
			return
		}
		var batch []domain.AgentStreamEvent
		if thinkPending.Len() > 0 {
			seq++
			sVal := seq
			batch = append(batch, domain.AgentStreamEvent{
				UserID:    account.UserID,
				SessionID: session.ID,
				TurnID:    turn.ID,
				RunID:     controllerRun.ID,
				Sequence:  &sVal,
				Kind:      "thinking",
				ItemID:    thinkItemID,
				Name:      "reasoning",
				Delta:     thinkPending.String(),
				Metadata: domain.AgentJSON{
					"stage":     "generation",
					"model_key": modelKey,
				},
				CreatedAt: now,
			})
			thinkPending.Reset()
		}
		if textPending.Len() > 0 {
			seq++
			sVal := seq
			batch = append(batch, domain.AgentStreamEvent{
				UserID:    account.UserID,
				SessionID: session.ID,
				TurnID:    turn.ID,
				RunID:     controllerRun.ID,
				Sequence:  &sVal,
				Kind:      "text",
				ItemID:    answerItemID,
				Name:      "assistant",
				Delta:     textPending.String(),
				Metadata: domain.AgentJSON{
					"stage":     "generation",
					"phase":     "final_answer",
					"model_key": modelKey,
				},
				CreatedAt: now,
			})
			textPending.Reset()
		}
		if len(batch) > 0 {
			appendEvents(batch)
			lastFlushAt = now
		}
	}

	_ = activeProcess
	// 主动轮次与普通对话都可能携带图片，从消息元数据里的轻量引用重新读取文件。
	piImages := s.loadAgentImagesForPi(ctx, account.UserID, inbound.Payload)
	result, streamErr := s.piClient.StreamTurn(ctx, AgentPiTurnRequest{
		SessionKey:           session.ChannelSessionKey,
		SessionID:            session.ID,
		TurnID:               turn.ID,
		UserID:               account.UserID,
		ControllerRunID:      controllerRun.ID,
		Channel:              inbound.Provider,
		Message:              input.TextContent,
		Images:               piImages,
		UserContext:          userContextText,
		WebSearchMode:        webSearchMode,
		EnabledTools:         enabledTools,
		SearchBackendContext: searchBackendStatus.Context,
		Capabilities:         buildAgentPiCapabilities(userIsOwner),
		RequestID:            input.RequestID,
		TraceID:              input.TraceID,
		LLM: AgentPiLLMConfig{
			Provider:        directLLM.Provider,
			BaseURL:         directLLM.BaseURL,
			APIKey:          directLLM.APIKey,
			Model:           directLLM.Model,
			ModelKey:        directLLM.ModelKey,
			ReasoningEffort: directLLM.ReasoningEffort,
			ContextWindow:   directLLM.ContextWindow,
		},
		History: history,
	}, func(ev AgentPiStreamEvent) error {
		ensurePlan()
		switch ev.Type {
		case "steer_applied":
			flushBuffers(true)
			seq++
			sVal := seq
			appendEvents([]domain.AgentStreamEvent{{
				UserID:    account.UserID,
				SessionID: session.ID,
				TurnID:    turn.ID,
				RunID:     controllerRun.ID,
				Sequence:  &sVal,
				Kind:      "steer",
				ItemID:    fmt.Sprintf("steer-%d", seq),
				Name:      "user_steer",
				Delta:     ev.Delta,
				Metadata: domain.AgentJSON{
					"stage": "steer_applied",
				},
				CreatedAt: s.now().UTC(),
			}})
		case "steer_reset":
			textPending.Reset()
		case "thinking_delta":
			if ev.Delta != "" {
				thinkPending.WriteString(ev.Delta)
				flushBuffers(false)
			}
		case "text_delta":
			if ev.Delta != "" {
				textPending.WriteString(ev.Delta)
				flushBuffers(false)
			}
		case "tool_start":
			flushBuffers(true)
			if ev.ToolCallID != "" && ev.Arguments != nil {
				toolStartArgs[ev.ToolCallID] = ev.Arguments
			}
			now := s.now().UTC()
			seq++
			sVal := seq
			capKey := ev.ToolName
			if m, ok := resolvePhase1PiToolCapability(ev.ToolName); ok {
				capKey = m.CapabilityKey
			}
			appendEvents([]domain.AgentStreamEvent{{
				UserID:    account.UserID,
				SessionID: session.ID,
				TurnID:    turn.ID,
				RunID:     controllerRun.ID,
				Sequence:  &sVal,
				Kind:      "tool",
				ItemID:    ev.ToolCallID,
				Name:      capKey,
				Metadata: domain.AgentJSON{
					"stage":   "tool_start",
					"pi_tool": ev.ToolName,
				},
				CreatedAt: now,
			}})
		case "tool_end":
			flushBuffers(true)
			capKey := ev.ToolName
			if m, ok := resolvePhase1PiToolCapability(ev.ToolName); ok {
				capKey = m.CapabilityKey
			}
			status := "succeeded"
			if ev.IsError {
				status = "failed"
			}
			observations = append(observations, agent.CapabilityObservation{
				Capability: capKey,
				Decision:   string(agent.PolicyDecisionAllow),
				Status:     status,
				Summary:    safeSummary(ev.Result, 400),
				Metadata: domain.AgentJSON{
					"pi_tool":     ev.ToolName,
					"arguments":   toolStartArgs[ev.ToolCallID],
					"is_error":    ev.IsError,
					"duration_ms": ev.DurationMs,
				},
			})
			now := s.now().UTC()
			seq++
			sVal := seq
			toolEvents := []domain.AgentStreamEvent{{
				UserID:    account.UserID,
				SessionID: session.ID,
				TurnID:    turn.ID,
				RunID:     controllerRun.ID,
				Sequence:  &sVal,
				Kind:      "tool",
				ItemID:    ev.ToolCallID,
				Name:      capKey,
				Metadata: domain.AgentJSON{
					"stage":       "tool_end",
					"pi_tool":     ev.ToolName,
					"status":      status,
					"duration_ms": ev.DurationMs,
				},
				CreatedAt: now,
			}}
			seenApproval := map[string]struct{}{}
			for _, match := range approvalTokenPattern.FindAllStringSubmatch(ev.Result, -1) {
				if len(match) < 2 {
					continue
				}
				tok := strings.TrimSpace(match[1])
				if tok == "" {
					continue
				}
				if _, dup := seenApproval[tok]; dup {
					continue
				}
				seenApproval[tok] = struct{}{}
				seq++
				aSeq := seq
				toolEvents = append(toolEvents, domain.AgentStreamEvent{
					UserID:    account.UserID,
					SessionID: session.ID,
					TurnID:    turn.ID,
					RunID:     controllerRun.ID,
					Sequence:  &aSeq,
					Kind:      "approval",
					ItemID:    tok,
					Name:      capKey,
					Delta:     tok,
					Metadata: domain.AgentJSON{
						"stage":   "approval",
						"pi_tool": ev.ToolName,
					},
					CreatedAt: now,
				})
			}
			appendEvents(toolEvents)
		}
		return nil
	})
	flushBuffers(true)

	if streamErr != nil {
		if len(piImages) > 0 {
			streamErr = friendlyAgentImageError(streamErr)
		}
		if planCreated && plan.ID > 0 {
			_, _ = s.repository.UpdateAgentPlanStatus(context.WithoutCancel(ctx), account.UserID, plan.ID, domain.AgentPlanStatusFailed, s.now().UTC(), streamErr.Error())
		}
		if errors.Is(streamErr, errPiEngineFallback) {
			return ReceiveChannelMessageResult{}, streamErr
		}
		if s.runManager != nil && controllerRun.ID > 0 {
			_, _ = s.runManager.FailRun(context.WithoutCancel(ctx), controllerRun, streamErr)
		}
		return ReceiveChannelMessageResult{}, streamErr
	}

	reply := strings.TrimSpace(result.Reply)
	if reply == "" {
		emptyErr := fmt.Errorf("pi engine produced empty reply")
		if planCreated && plan.ID > 0 {
			_, _ = s.repository.UpdateAgentPlanStatus(context.WithoutCancel(ctx), account.UserID, plan.ID, domain.AgentPlanStatusFailed, s.now().UTC(), emptyErr.Error())
		}
		if s.runManager != nil && controllerRun.ID > 0 {
			_, _ = s.runManager.FailRun(context.WithoutCancel(ctx), controllerRun, emptyErr)
		}
		return ReceiveChannelMessageResult{}, emptyErr
	}

	if span != nil {
		span.SetAttributes(
			attribute.String("agent.engine", "pi"),
			attribute.String("agent.pi_session_file", filepath.Base(result.PiSessionFile)),
		)
	}

	if plan.ID > 0 {
		plan.Metadata = cloneApprovalMetadata(plan.Metadata)
		plan.Metadata["pi_session_file"] = filepath.Base(result.PiSessionFile)
		if result.ModelKey != "" {
			plan.Metadata["model_key"] = result.ModelKey
		}
		if result.Usage != nil {
			plan.Metadata["usage"] = result.Usage
		}
		if updatedMeta, metaErr := s.repository.UpdateAgentPlanMetadata(ctx, account.UserID, plan.ID, plan.Metadata, s.now().UTC()); metaErr == nil {
			plan = updatedMeta
		}
		// 仅在内存中置为 completed，由 finishTurnWithReply 在同一事务中原子提交 plan/turn/transcript，
		// 避免提前落库终态导致 CommitAgentTurnCompletion 报错 "agent plan is already terminal"。
		plan.Status = domain.AgentPlanStatusCompleted
	}

	if usageStore, ok := s.repository.(agentTurnUsageStore); ok && (result.UsageSummary != nil || len(result.UsageSteps) > 0) {
		if err := usageStore.SaveAgentTurnUsage(context.WithoutCancel(ctx), account.UserID, session.ID, turn.ID, controllerRun.ID, result.UsageSummary, result.UsageSteps); err != nil {
			slog.WarnContext(ctx, "保存 Agent 轮次用量失败", "turn_id", turn.ID, "error", err)
		}
		turn.UsageSummary = result.UsageSummary
	}
	llmRuntime.recordPiTurnUsage(ctx, account.UserID, directLLM.ConfigUserID, session.ID, turn.ID, directLLM.Provider, directLLM.Model, result.UsageSummary)

	// 当存在关联 plan（且绑定了 controllerRun）时，controllerRun 由 finishTurnWithReply -> CommitAgentTurnResult
	// 在同一事务中从 running 原子更新为 succeeded；若提前 CompleteRun 会导致 CommitAgentTurnResult 命中 0 行返回 ErrNotFound。
	if s.runManager != nil && controllerRun.ID > 0 && (plan.ID == 0 || plan.ControllerRunID == 0) {
		resultRef := "pi:" + filepath.Base(result.PiSessionFile)
		_, _ = s.runManager.CompleteRun(ctx, controllerRun, resultRef)
	}

	return s.finishTurnWithReply(ctx, account, inbound, session, turn, input, plan, reply, observations, "succeeded")
}

func (s *AgentConversationService) resolvePiLLMRuntime() *AgentLLMRuntime {
	if s == nil {
		return nil
	}
	if s.llmRuntime != nil {
		return s.llmRuntime
	}
	if runtime, ok := any(s.llmClient).(*AgentLLMRuntime); ok {
		return runtime
	}
	return nil
}

func LoopbackCallbackBaseURL(bindAddr string) string {
	host, port, err := net.SplitHostPort(strings.TrimSpace(bindAddr))
	if err != nil || port == "" {
		return "http://127.0.0.1:60001"
	}
	host = strings.TrimSpace(host)
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}
