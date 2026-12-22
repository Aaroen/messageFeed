package notifier

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"messagefeed/internal/domain"
	"messagefeed/internal/metrics"
	"messagefeed/internal/observability"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/attribute"
)

const (
	defaultSlackAPIBaseURL = "https://slack.com/api"
	// SlackTextByteLimit 控制单条 Slack 消息长度，留出余量避免触发 4000 字符截断。
	SlackTextByteLimit = 3800
	slackChannelMetric = "slack"
)

type SlackConfig struct {
	BotToken   string
	AppToken   string
	APIBaseURL string
	HTTPClient *http.Client
}

type SlackClient struct {
	botToken   string
	appToken   string
	apiBaseURL string
	httpClient *http.Client
}

type SlackMessage struct {
	Channel  string
	ThreadTS string
	Text     string
}

type SlackSendResult struct {
	OK           bool
	Channel      string
	TS           string
	Error        string
	ResponseBody string
}

type SlackAuthInfo struct {
	TeamID string
	Team   string
	UserID string
	BotID  string
	User   string
	URL    string
}

type slackPostMessageRequest struct {
	Channel  string `json:"channel"`
	ThreadTS string `json:"thread_ts,omitempty"`
	Text     string `json:"text"`
}

type slackPostMessageResponse struct {
	OK      bool   `json:"ok"`
	Channel string `json:"channel"`
	TS      string `json:"ts"`
	Error   string `json:"error"`
}

type slackAuthTestResponse struct {
	OK     bool   `json:"ok"`
	URL    string `json:"url"`
	Team   string `json:"team"`
	User   string `json:"user"`
	TeamID string `json:"team_id"`
	UserID string `json:"user_id"`
	BotID  string `json:"bot_id"`
	Error  string `json:"error"`
}

type slackConnectionsOpenResponse struct {
	OK    bool   `json:"ok"`
	URL   string `json:"url"`
	Error string `json:"error"`
}

func NewSlackClient(cfg SlackConfig) (*SlackClient, error) {
	apiBaseURL := strings.TrimRight(strings.TrimSpace(cfg.APIBaseURL), "/")
	if apiBaseURL == "" {
		apiBaseURL = defaultSlackAPIBaseURL
	}
	if parsed, err := url.Parse(apiBaseURL); err != nil || parsed.Scheme == "" || parsed.Host == "" {
		if err == nil {
			err = fmt.Errorf("scheme and host are required")
		}
		return nil, domain.NewAppError(domain.ErrorKindInvalidInput, "slack_invalid_base_url", "invalid slack api base url", "notifier.slack.new", false, err)
	}
	botToken := strings.TrimSpace(cfg.BotToken)
	if botToken == "" {
		return nil, domain.NewAppError(domain.ErrorKindInvalidInput, "slack_missing_bot_token", "slack bot token is required", "notifier.slack.new", false, nil)
	}
	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{
			Timeout:   15 * time.Second,
			Transport: otelhttp.NewTransport(http.DefaultTransport),
		}
	}
	return &SlackClient{
		botToken:   botToken,
		appToken:   strings.TrimSpace(cfg.AppToken),
		apiBaseURL: apiBaseURL,
		httpClient: httpClient,
	}, nil
}

func (c *SlackClient) PostMessage(ctx context.Context, message SlackMessage) (SlackSendResult, error) {
	startedAt := time.Now()
	ctx, span := observability.StartSpan(ctx, "notifier.slack.post_message",
		attribute.String("notification.channel", slackChannelMetric),
	)
	status := "failed"
	var sendErr error
	defer func() {
		span.SetAttributes(attribute.String("notification.status", status))
		metrics.NotificationsTotal.WithLabelValues(slackChannelMetric, status).Inc()
		metrics.NotificationDuration.WithLabelValues(slackChannelMetric, status).Observe(time.Since(startedAt).Seconds())
		observability.EndSpan(span, sendErr)
	}()

	if c == nil || c.httpClient == nil {
		sendErr = domain.NewAppError(domain.ErrorKindUnavailable, "slack_unavailable", "slack client is unavailable", "notifier.slack.post_message", true, nil)
		return SlackSendResult{}, sendErr
	}
	channel := strings.TrimSpace(message.Channel)
	text := strings.TrimSpace(message.Text)
	if channel == "" {
		sendErr = domain.NewAppError(domain.ErrorKindInvalidInput, "slack_missing_channel", "slack channel is required", "notifier.slack.post_message", false, nil)
		return SlackSendResult{}, sendErr
	}
	if text == "" {
		sendErr = domain.NewAppError(domain.ErrorKindInvalidInput, "slack_empty_text", "slack message text is required", "notifier.slack.post_message", false, nil)
		return SlackSendResult{}, sendErr
	}

	payload, err := json.Marshal(slackPostMessageRequest{
		Channel:  channel,
		ThreadTS: strings.TrimSpace(message.ThreadTS),
		Text:     truncateUTF8Bytes(text, SlackTextByteLimit),
	})
	if err != nil {
		sendErr = err
		return SlackSendResult{}, sendErr
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.apiBaseURL+"/chat.postMessage", bytes.NewReader(payload))
	if err != nil {
		sendErr = err
		return SlackSendResult{}, sendErr
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("Authorization", "Bearer "+c.botToken)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		sendErr = domain.NewAppError(domain.ErrorKindUnavailable, "slack_request_failed", "slack post message request failed", "notifier.slack.post_message", true, err)
		return SlackSendResult{}, sendErr
	}
	defer resp.Body.Close()

	rawBody, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		sendErr = domain.NewAppError(domain.ErrorKindUnavailable, "slack_read_failed", "failed to read slack response", "notifier.slack.post_message", true, err)
		return SlackSendResult{}, sendErr
	}
	bodyText := strings.TrimSpace(string(rawBody))
	if resp.StatusCode >= http.StatusInternalServerError || resp.StatusCode == http.StatusTooManyRequests {
		sendErr = domain.NewAppError(domain.ErrorKindUnavailable, "slack_http_retryable", fmt.Sprintf("slack api returned http %d", resp.StatusCode), "notifier.slack.post_message", true, nil)
		return SlackSendResult{ResponseBody: bodyText}, sendErr
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		sendErr = domain.NewAppError(domain.ErrorKindInvalidInput, "slack_http_error", fmt.Sprintf("slack api returned http %d", resp.StatusCode), "notifier.slack.post_message", false, nil)
		return SlackSendResult{ResponseBody: bodyText}, sendErr
	}

	var parsed slackPostMessageResponse
	if err := json.Unmarshal(rawBody, &parsed); err != nil {
		sendErr = domain.NewAppError(domain.ErrorKindUnavailable, "slack_decode_failed", "failed to decode slack response", "notifier.slack.post_message", true, err)
		return SlackSendResult{ResponseBody: bodyText}, sendErr
	}
	result := SlackSendResult{
		OK:           parsed.OK,
		Channel:      parsed.Channel,
		TS:           parsed.TS,
		Error:        parsed.Error,
		ResponseBody: bodyText,
	}
	if !parsed.OK {
		retryable := parsed.Error == "ratelimited" || parsed.Error == "internal_error" || parsed.Error == "service_unavailable"
		sendErr = domain.NewAppError(domain.ErrorKindUnavailable, "slack_api_error", fmt.Sprintf("slack chat.postMessage failed: %s", parsed.Error), "notifier.slack.post_message", retryable, nil)
		return result, sendErr
	}

	status = "succeeded"
	return result, nil
}

func (c *SlackClient) DownloadFile(ctx context.Context, rawURL string, maxBytes int64) ([]byte, string, error) {
	if c == nil || c.httpClient == nil {
		return nil, "", domain.NewAppError(domain.ErrorKindUnavailable, "slack_unavailable", "slack client is unavailable", "notifier.slack.download_file", true, nil)
	}
	if maxBytes <= 0 {
		return nil, "", domain.NewAppError(domain.ErrorKindInvalidInput, "slack_file_invalid_limit", "maxBytes must be positive", "notifier.slack.download_file", false, nil)
	}
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, "", domain.NewAppError(domain.ErrorKindInvalidInput, "slack_file_url_invalid", "invalid slack file url", "notifier.slack.download_file", false, err)
	}
	if err := c.validateDownloadFileURL(parsed); err != nil {
		return nil, "", err
	}

	client := *c.httpClient
	previousRedirect := client.CheckRedirect
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return fmt.Errorf("slack file download too many redirects")
		}
		if err := c.validateDownloadFileURL(req.URL); err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+c.botToken)
		if previousRedirect != nil {
			return previousRedirect(req, via)
		}
		return nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.botToken)
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", domain.NewAppError(domain.ErrorKindUnavailable, "slack_file_download_failed", "slack file download request failed", "notifier.slack.download_file", true, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		kind, retryable := domain.ErrorKindInvalidInput, false
		if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
			kind, retryable = domain.ErrorKindUnavailable, true
		}
		return nil, "", domain.NewAppError(kind, "slack_file_download_failed", fmt.Sprintf("slack file download returned http %d", resp.StatusCode), "notifier.slack.download_file", retryable, nil)
	}

	readLimit := maxBytes + 1
	if readLimit <= 0 {
		readLimit = maxBytes
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, readLimit))
	if err != nil {
		return nil, "", domain.NewAppError(domain.ErrorKindUnavailable, "slack_file_read_failed", "failed to read slack file", "notifier.slack.download_file", true, err)
	}
	if int64(len(data)) > maxBytes {
		return nil, "", domain.NewAppError(domain.ErrorKindInvalidInput, "slack_file_too_large", "slack file exceeds size limit", "notifier.slack.download_file", false, nil)
	}
	contentType := strings.TrimSpace(resp.Header.Get("Content-Type"))
	if contentType != "" {
		if mediaType, _, parseErr := mime.ParseMediaType(contentType); parseErr == nil && mediaType != "" {
			contentType = strings.ToLower(mediaType)
		}
	} else {
		contentType = http.DetectContentType(data)
	}
	return data, contentType, nil
}

func (c *SlackClient) validateDownloadFileURL(parsed *url.URL) error {
	if parsed == nil || !strings.EqualFold(parsed.Scheme, "https") {
		return domain.NewAppError(domain.ErrorKindInvalidInput, "slack_file_url_forbidden", "slack file url must use https", "notifier.slack.download_file", false, nil)
	}
	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	if host == "files.slack.com" || strings.HasSuffix(host, ".slack.com") {
		return nil
	}
	if apiBase := strings.TrimSpace(c.apiBaseURL); apiBase != "" {
		if apiParsed, err := url.Parse(apiBase); err == nil && strings.EqualFold(apiParsed.Host, parsed.Host) {
			return nil
		}
	}
	return domain.NewAppError(domain.ErrorKindInvalidInput, "slack_file_url_forbidden", "slack file download host is not allowed", "notifier.slack.download_file", false, nil)
}

func (c *SlackClient) AuthTest(ctx context.Context) (SlackAuthInfo, error) {
	if c == nil || c.httpClient == nil {
		return SlackAuthInfo{}, domain.NewAppError(domain.ErrorKindUnavailable, "slack_unavailable", "slack client is unavailable", "notifier.slack.auth_test", true, nil)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.apiBaseURL+"/auth.test", bytes.NewReader([]byte("{}")))
	if err != nil {
		return SlackAuthInfo{}, err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("Authorization", "Bearer "+c.botToken)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return SlackAuthInfo{}, err
	}
	defer resp.Body.Close()

	rawBody, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return SlackAuthInfo{}, err
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return SlackAuthInfo{}, fmt.Errorf("slack auth.test returned http %d", resp.StatusCode)
	}
	var parsed slackAuthTestResponse
	if err := json.Unmarshal(rawBody, &parsed); err != nil {
		return SlackAuthInfo{}, err
	}
	if !parsed.OK {
		return SlackAuthInfo{}, fmt.Errorf("slack auth.test failed: %s", parsed.Error)
	}
	return SlackAuthInfo{
		TeamID: parsed.TeamID,
		Team:   parsed.Team,
		UserID: parsed.UserID,
		BotID:  parsed.BotID,
		User:   parsed.User,
		URL:    parsed.URL,
	}, nil
}

func (c *SlackClient) OpenSocketModeURL(ctx context.Context) (string, error) {
	if c == nil || c.httpClient == nil {
		return "", domain.NewAppError(domain.ErrorKindUnavailable, "slack_unavailable", "slack client is unavailable", "notifier.slack.open_socket_mode", true, nil)
	}
	if c.appToken == "" {
		return "", domain.NewAppError(domain.ErrorKindInvalidInput, "slack_missing_app_token", "slack app token is required for socket mode", "notifier.slack.open_socket_mode", false, nil)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.apiBaseURL+"/apps.connections.open", bytes.NewReader([]byte("{}")))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("Authorization", "Bearer "+c.appToken)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	rawBody, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return "", fmt.Errorf("slack apps.connections.open returned http %d", resp.StatusCode)
	}
	var parsed slackConnectionsOpenResponse
	if err := json.Unmarshal(rawBody, &parsed); err != nil {
		return "", err
	}
	if !parsed.OK || strings.TrimSpace(parsed.URL) == "" {
		return "", fmt.Errorf("slack apps.connections.open failed: %s", parsed.Error)
	}
	return strings.TrimSpace(parsed.URL), nil
}

func truncateUTF8Bytes(value string, limit int) string {
	if limit <= 0 || len(value) <= limit {
		return value
	}
	output := make([]rune, 0, len(value))
	total := 0
	for _, r := range value {
		size := len(string(r))
		if total+size > limit {
			break
		}
		output = append(output, r)
		total += size
	}
	return string(output)
}
