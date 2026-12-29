package notifier

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"messagefeed/internal/domain"

	"go.opentelemetry.io/otel/attribute"
)

type slackResponseMetadata struct {
	Messages []string `json:"messages"`
}

type slackSimpleResponse struct {
	OK               bool                  `json:"ok"`
	Error            string                `json:"error"`
	Needed           string                `json:"needed"`
	Provided         string                `json:"provided"`
	ResponseMetadata slackResponseMetadata `json:"response_metadata,omitempty"`
}

type slackConversationsListResponse struct {
	OK               bool                  `json:"ok"`
	Channels         []SlackChannelInfo    `json:"channels"`
	Error            string                `json:"error"`
	Needed           string                `json:"needed"`
	Provided         string                `json:"provided"`
	ResponseMetadata slackResponseMetadata `json:"response_metadata,omitempty"`
}

type slackConversationsHistoryResponse struct {
	OK               bool                  `json:"ok"`
	Messages         []SlackHistoryMessage `json:"messages"`
	HasMore          bool                  `json:"has_more"`
	Error            string                `json:"error"`
	Needed           string                `json:"needed"`
	Provided         string                `json:"provided"`
	ResponseMetadata slackResponseMetadata `json:"response_metadata,omitempty"`
}

type slackUploadURLResponse struct {
	OK               bool                  `json:"ok"`
	UploadURL        string                `json:"upload_url"`
	FileID           string                `json:"file_id"`
	Error            string                `json:"error"`
	Needed           string                `json:"needed"`
	Provided         string                `json:"provided"`
	ResponseMetadata slackResponseMetadata `json:"response_metadata,omitempty"`
}

type slackCompleteUploadResponse struct {
	OK    bool `json:"ok"`
	Files []struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		Name  string `json:"name"`
	} `json:"files"`
	Channel          string                `json:"channel"`
	TS               string                `json:"ts"`
	Error            string                `json:"error"`
	Needed           string                `json:"needed"`
	Provided         string                `json:"provided"`
	ResponseMetadata slackResponseMetadata `json:"response_metadata,omitempty"`
}

func (c *SlackClient) UpdateMessage(ctx context.Context, message SlackUpdateMessage) (SlackSendResult, error) {
	channel := strings.TrimSpace(message.Channel)
	ctx, endSpan := slackOperationSpan(ctx, "update_message", attribute.String("slack.channel", channel))
	var opErr error
	defer func() { endSpan(opErr) }()

	if c == nil || c.httpClient == nil {
		opErr = domain.NewAppError(domain.ErrorKindUnavailable, "slack_unavailable", "slack client is unavailable", "notifier.slack.update_message", true, nil)
		return SlackSendResult{}, opErr
	}
	ts := strings.TrimSpace(message.TS)
	if channel == "" || ts == "" {
		opErr = domain.NewAppError(domain.ErrorKindInvalidInput, "slack_missing_target", "slack channel and ts are required", "notifier.slack.update_message", false, nil)
		return SlackSendResult{}, opErr
	}
	text, blocks, autoBlock, contentErr := prepareSlackMessageContent(message.Text, message.Blocks, message.DisableMarkdownBlock, "notifier.slack.update_message")
	if contentErr != nil {
		opErr = contentErr
		return SlackSendResult{}, opErr
	}
	request := slackUpdateMessageRequest{
		Channel: channel,
		TS:      ts,
		Text:    text,
		Blocks:  blocks,
	}
	result, parsed, callErr := c.postSlackMessage(ctx, "update_message", "/chat.update", "chat.update", request)
	if callErr != nil && autoBlock && isSlackMarkdownFallbackError(parsed.Error) {
		request.Blocks = nil
		result, _, callErr = c.postSlackMessage(ctx, "update_message", "/chat.update", "chat.update", request)
	}
	if callErr != nil {
		opErr = callErr
		return result, opErr
	}
	return result, nil
}

func (c *SlackClient) DeleteMessage(ctx context.Context, channel, ts string) error {
	channel = strings.TrimSpace(channel)
	ctx, endSpan := slackOperationSpan(ctx, "delete_message", attribute.String("slack.channel", channel))
	var opErr error
	defer func() { endSpan(opErr) }()

	if c == nil || c.httpClient == nil {
		opErr = domain.NewAppError(domain.ErrorKindUnavailable, "slack_unavailable", "slack client is unavailable", "notifier.slack.delete_message", true, nil)
		return opErr
	}
	ts = strings.TrimSpace(ts)
	if channel == "" || ts == "" {
		opErr = domain.NewAppError(domain.ErrorKindInvalidInput, "slack_missing_target", "slack channel and ts are required", "notifier.slack.delete_message", false, nil)
		return opErr
	}
	rawBody, _, callErr := c.callSlackAPI(ctx, "delete_message", http.MethodPost, "/chat.delete", nil, map[string]any{
		"channel": channel,
		"ts":      ts,
	})
	if callErr != nil {
		opErr = callErr
		return opErr
	}
	opErr = parseSlackSimpleResponse("delete_message", "chat.delete", []byte(rawBody))
	return opErr
}

func (c *SlackClient) AddReaction(ctx context.Context, channel, ts, name string) error {
	channel = strings.TrimSpace(channel)
	ctx, endSpan := slackOperationSpan(ctx, "add_reaction", attribute.String("slack.channel", channel))
	var opErr error
	defer func() { endSpan(opErr) }()

	if c == nil || c.httpClient == nil {
		opErr = domain.NewAppError(domain.ErrorKindUnavailable, "slack_unavailable", "slack client is unavailable", "notifier.slack.add_reaction", true, nil)
		return opErr
	}
	ts = strings.TrimSpace(ts)
	reaction := strings.Trim(strings.TrimSpace(name), ":")
	if channel == "" || ts == "" || reaction == "" {
		opErr = domain.NewAppError(domain.ErrorKindInvalidInput, "slack_missing_reaction_target", "slack channel, ts and reaction name are required", "notifier.slack.add_reaction", false, nil)
		return opErr
	}
	rawBody, _, callErr := c.callSlackAPI(ctx, "add_reaction", http.MethodPost, "/reactions.add", nil, map[string]any{
		"channel":   channel,
		"timestamp": ts,
		"name":      reaction,
	})
	if callErr != nil {
		opErr = callErr
		return opErr
	}
	opErr = parseSlackSimpleResponse("add_reaction", "reactions.add", []byte(rawBody))
	return opErr
}

func (c *SlackClient) ListChannels(ctx context.Context, types string, limit int) ([]SlackChannelInfo, error) {
	ctx, endSpan := slackOperationSpan(ctx, "list_channels")
	var opErr error
	defer func() { endSpan(opErr) }()

	if c == nil || c.httpClient == nil {
		opErr = domain.NewAppError(domain.ErrorKindUnavailable, "slack_unavailable", "slack client is unavailable", "notifier.slack.list_channels", true, nil)
		return nil, opErr
	}
	types = strings.TrimSpace(types)
	if types == "" {
		types = "public_channel,private_channel,im"
	}
	limit = normalizeSlackLimit(limit, 50, 200)
	query := url.Values{}
	query.Set("types", types)
	query.Set("limit", strconv.Itoa(limit))
	rawBody, _, callErr := c.callSlackAPI(ctx, "list_channels", http.MethodGet, "/conversations.list", query, nil)
	if callErr != nil {
		opErr = callErr
		return nil, opErr
	}
	var parsed slackConversationsListResponse
	if err := json.Unmarshal([]byte(rawBody), &parsed); err != nil {
		opErr = domain.NewAppError(domain.ErrorKindUnavailable, "slack_decode_failed", "failed to decode slack response", "notifier.slack.list_channels", true, err)
		return nil, opErr
	}
	if !parsed.OK {
		opErr = slackAPIError("list_channels", "conversations.list", parsed.Error, parsed.Needed, parsed.ResponseMetadata.Messages)
		return nil, opErr
	}
	if parsed.Channels == nil {
		parsed.Channels = []SlackChannelInfo{}
	}
	return parsed.Channels, nil
}

func (c *SlackClient) GetChannelHistory(ctx context.Context, channel string, limit int, oldest, latest string) ([]SlackHistoryMessage, error) {
	channel = strings.TrimSpace(channel)
	ctx, endSpan := slackOperationSpan(ctx, "channel_history", attribute.String("slack.channel", channel))
	var opErr error
	defer func() { endSpan(opErr) }()

	if c == nil || c.httpClient == nil {
		opErr = domain.NewAppError(domain.ErrorKindUnavailable, "slack_unavailable", "slack client is unavailable", "notifier.slack.channel_history", true, nil)
		return nil, opErr
	}
	if channel == "" {
		opErr = domain.NewAppError(domain.ErrorKindInvalidInput, "slack_missing_channel", "slack channel is required", "notifier.slack.channel_history", false, nil)
		return nil, opErr
	}
	query := url.Values{}
	query.Set("channel", channel)
	query.Set("limit", strconv.Itoa(normalizeSlackLimit(limit, 20, 100)))
	if value := strings.TrimSpace(oldest); value != "" {
		query.Set("oldest", value)
	}
	if value := strings.TrimSpace(latest); value != "" {
		query.Set("latest", value)
	}
	return c.fetchSlackConversationMessages(ctx, "channel_history", "/conversations.history", query)
}

func (c *SlackClient) GetThreadReplies(ctx context.Context, channel, ts string, limit int) ([]SlackHistoryMessage, error) {
	channel = strings.TrimSpace(channel)
	ctx, endSpan := slackOperationSpan(ctx, "thread_replies", attribute.String("slack.channel", channel))
	var opErr error
	defer func() { endSpan(opErr) }()

	if c == nil || c.httpClient == nil {
		opErr = domain.NewAppError(domain.ErrorKindUnavailable, "slack_unavailable", "slack client is unavailable", "notifier.slack.thread_replies", true, nil)
		return nil, opErr
	}
	ts = strings.TrimSpace(ts)
	if channel == "" || ts == "" {
		opErr = domain.NewAppError(domain.ErrorKindInvalidInput, "slack_missing_target", "slack channel and ts are required", "notifier.slack.thread_replies", false, nil)
		return nil, opErr
	}
	query := url.Values{}
	query.Set("channel", channel)
	query.Set("ts", ts)
	query.Set("limit", strconv.Itoa(normalizeSlackLimit(limit, 20, 100)))
	return c.fetchSlackConversationMessages(ctx, "thread_replies", "/conversations.replies", query)
}

func (c *SlackClient) fetchSlackConversationMessages(ctx context.Context, operation, path string, query url.Values) ([]SlackHistoryMessage, error) {
	rawBody, _, callErr := c.callSlackAPI(ctx, operation, http.MethodGet, path, query, nil)
	if callErr != nil {
		return nil, callErr
	}
	var parsed slackConversationsHistoryResponse
	if err := json.Unmarshal([]byte(rawBody), &parsed); err != nil {
		return nil, domain.NewAppError(domain.ErrorKindUnavailable, "slack_decode_failed", "failed to decode slack response", "notifier.slack."+operation, true, err)
	}
	if !parsed.OK {
		return nil, slackAPIError(operation, strings.TrimPrefix(path, "/"), parsed.Error, parsed.Needed, parsed.ResponseMetadata.Messages)
	}
	if parsed.Messages == nil {
		parsed.Messages = []SlackHistoryMessage{}
	}
	return parsed.Messages, nil
}

func (c *SlackClient) UploadFile(ctx context.Context, upload SlackFileUpload) (SlackFileUploadResult, error) {
	ctx, endSpan := slackOperationSpan(ctx, "upload_file", attribute.String("slack.channel", strings.TrimSpace(upload.Channel)))
	var opErr error
	defer func() { endSpan(opErr) }()

	if c == nil || c.httpClient == nil {
		opErr = domain.NewAppError(domain.ErrorKindUnavailable, "slack_unavailable", "slack client is unavailable", "notifier.slack.upload_file", true, nil)
		return SlackFileUploadResult{}, opErr
	}
	filename := strings.TrimSpace(upload.Filename)
	if filename == "" || len(upload.Content) == 0 {
		opErr = domain.NewAppError(domain.ErrorKindInvalidInput, "slack_invalid_upload", "slack filename and content are required", "notifier.slack.upload_file", false, nil)
		return SlackFileUploadResult{}, opErr
	}
	title := strings.TrimSpace(upload.Title)
	channel := strings.TrimSpace(upload.Channel)
	threadTS := strings.TrimSpace(upload.ThreadTS)
	initialComment := strings.TrimSpace(upload.InitialComment)

	uploadForm := url.Values{}
	uploadForm.Set("filename", filename)
	uploadForm.Set("length", strconv.Itoa(len(upload.Content)))
	rawBody, _, callErr := c.callSlackAPI(ctx, "upload_file", http.MethodPost, "/files.getUploadURLExternal", nil, uploadForm)
	if callErr != nil {
		opErr = callErr
		return SlackFileUploadResult{}, opErr
	}
	var uploadURLResponse slackUploadURLResponse
	if err := json.Unmarshal([]byte(rawBody), &uploadURLResponse); err != nil {
		opErr = domain.NewAppError(domain.ErrorKindUnavailable, "slack_decode_failed", "failed to decode slack upload url response", "notifier.slack.upload_file", true, err)
		return SlackFileUploadResult{}, opErr
	}
	if !uploadURLResponse.OK {
		opErr = slackAPIError("upload_file", "files.getUploadURLExternal", uploadURLResponse.Error, uploadURLResponse.Needed, uploadURLResponse.ResponseMetadata.Messages)
		return SlackFileUploadResult{}, opErr
	}
	uploadURL := strings.TrimSpace(uploadURLResponse.UploadURL)
	fileID := strings.TrimSpace(uploadURLResponse.FileID)
	if uploadURL == "" || fileID == "" {
		opErr = domain.NewAppError(domain.ErrorKindUnavailable, "slack_upload_url_missing", "slack upload url response is incomplete", "notifier.slack.upload_file", true, nil)
		return SlackFileUploadResult{}, opErr
	}
	if err := c.uploadSlackContent(ctx, uploadURL, upload.Content); err != nil {
		opErr = err
		return SlackFileUploadResult{}, opErr
	}

	fileEntry := map[string]any{"id": fileID}
	if title != "" {
		fileEntry["title"] = title
	}
	completePayload := map[string]any{"files": []map[string]any{fileEntry}}
	if channel != "" {
		completePayload["channel_id"] = channel
	}
	if threadTS != "" {
		completePayload["thread_ts"] = threadTS
	}
	if initialComment != "" {
		completePayload["initial_comment"] = initialComment
	}
	rawBody, _, callErr = c.callSlackAPI(ctx, "upload_file", http.MethodPost, "/files.completeUploadExternal", nil, completePayload)
	if callErr != nil {
		opErr = callErr
		return SlackFileUploadResult{}, opErr
	}
	var completeResponse slackCompleteUploadResponse
	if err := json.Unmarshal([]byte(rawBody), &completeResponse); err != nil {
		opErr = domain.NewAppError(domain.ErrorKindUnavailable, "slack_decode_failed", "failed to decode slack complete upload response", "notifier.slack.upload_file", true, err)
		return SlackFileUploadResult{}, opErr
	}
	if !completeResponse.OK {
		opErr = slackAPIError("upload_file", "files.completeUploadExternal", completeResponse.Error, completeResponse.Needed, completeResponse.ResponseMetadata.Messages)
		return SlackFileUploadResult{}, opErr
	}
	result := SlackFileUploadResult{
		FileID:   fileID,
		Title:    title,
		Filename: filename,
		Channel:  channel,
		ThreadTS: threadTS,
		TS:       strings.TrimSpace(completeResponse.TS),
	}
	if len(completeResponse.Files) > 0 {
		first := completeResponse.Files[0]
		if value := strings.TrimSpace(first.ID); value != "" {
			result.FileID = value
		}
		if value := strings.TrimSpace(first.Title); value != "" {
			result.Title = value
		}
		if value := strings.TrimSpace(first.Name); value != "" {
			result.Filename = value
		}
	}
	if result.Title == "" {
		result.Title = result.Filename
	}
	if value := strings.TrimSpace(completeResponse.Channel); value != "" {
		result.Channel = value
	}
	return result, nil
}

func (c *SlackClient) uploadSlackContent(ctx context.Context, rawURL string, content []byte) error {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return domain.NewAppError(domain.ErrorKindInvalidInput, "slack_file_url_invalid", "invalid slack upload url", "notifier.slack.upload_file", false, err)
	}
	if err := c.validateExternalSlackURL(parsed, "upload_file"); err != nil {
		return err
	}
	client := *c.httpClient
	previousRedirect := client.CheckRedirect
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return fmt.Errorf("slack upload too many redirects")
		}
		if err := c.validateExternalSlackURL(req.URL, "upload_file"); err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+c.botToken)
		if previousRedirect != nil {
			return previousRedirect(req, via)
		}
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, parsed.String(), bytes.NewReader(content))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.botToken)
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := client.Do(req)
	if err != nil {
		return domain.NewAppError(domain.ErrorKindUnavailable, "slack_upload_failed", "slack upload content request failed", "notifier.slack.upload_file", true, err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= http.StatusInternalServerError || resp.StatusCode == http.StatusTooManyRequests {
		return domain.NewAppError(domain.ErrorKindUnavailable, "slack_upload_http_retryable", fmt.Sprintf("slack upload returned http %d", resp.StatusCode), "notifier.slack.upload_file", true, nil)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return domain.NewAppError(domain.ErrorKindInvalidInput, "slack_upload_http_error", fmt.Sprintf("slack upload returned http %d", resp.StatusCode), "notifier.slack.upload_file", false, nil)
	}
	return nil
}

func (c *SlackClient) validateExternalSlackURL(parsed *url.URL, operation string) error {
	if parsed == nil || !strings.EqualFold(parsed.Scheme, "https") {
		return domain.NewAppError(domain.ErrorKindInvalidInput, "slack_file_url_forbidden", "slack file url must use https", "notifier.slack."+operation, false, nil)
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
	return domain.NewAppError(domain.ErrorKindInvalidInput, "slack_file_url_forbidden", "slack file host is not allowed", "notifier.slack."+operation, false, nil)
}

func parseSlackSimpleResponse(operation, methodName string, rawBody []byte) error {
	var parsed slackSimpleResponse
	if err := json.Unmarshal(rawBody, &parsed); err != nil {
		return domain.NewAppError(domain.ErrorKindUnavailable, "slack_decode_failed", "failed to decode slack response", "notifier.slack."+operation, true, err)
	}
	if !parsed.OK {
		return slackAPIError(operation, methodName, parsed.Error, parsed.Needed, parsed.ResponseMetadata.Messages)
	}
	return nil
}

func normalizeSlackLimit(limit, fallback, max int) int {
	if limit <= 0 {
		limit = fallback
	}
	if limit > max {
		limit = max
	}
	return limit
}
