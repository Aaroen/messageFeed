package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"messagefeed/internal/notifier"
	"messagefeed/internal/observability"

	"github.com/gorilla/websocket"
)

const (
	defaultReconnectMinBackoff = 1 * time.Second
	defaultReconnectMaxBackoff = 30 * time.Second
	defaultSocketOrigin        = "https://slack.com"
	socketReadIdleTimeout      = 2 * time.Minute
	socketAdmissionTimeout     = 2 * time.Second
	socketAckTimeout           = 500 * time.Millisecond
)

var botMentionPrefixPattern = regexp.MustCompile(`^\s*<@([A-Z0-9_]+)(?:\|[^>]+)?>[\s,:：，-]*`)

type InboundFile struct {
	ID                 string `json:"id"`
	Name               string `json:"name"`
	MimeType           string `json:"mimetype"`
	URLPrivateDownload string `json:"url_private_download"`
	URLPrivate         string `json:"url_private"`
	Size               int64  `json:"size"`
}

// InboundEvent 表示从 Slack Socket Mode 归一化后的入站消息事件。
type InboundEvent struct {
	EventID        string
	TeamID         string
	BotUserID      string
	ExternalUserID string
	ChannelID      string
	ChatType       string // "group" 或 "direct"
	ThreadTS       string
	MessageTS      string
	Text           string
	EventType      string // "app_mention" 或 "message"
	Files          []InboundFile
}

type SocketModeClientAPI interface {
	AuthTest(ctx context.Context) (notifier.SlackAuthInfo, error)
	OpenSocketModeURL(ctx context.Context) (string, error)
}

type InboundEventHandler func(ctx context.Context, event InboundEvent) error

type SocketModeRunner struct {
	client     SocketModeClientAPI
	handler    InboundEventHandler
	logger     *slog.Logger
	origin     string
	minBackoff time.Duration
	maxBackoff time.Duration
}

type SocketModeOption func(*SocketModeRunner)

func WithSocketModeLogger(logger *slog.Logger) SocketModeOption {
	return func(r *SocketModeRunner) {
		if logger != nil {
			r.logger = logger
		}
	}
}

func WithSocketModeBackoff(minBackoff, maxBackoff time.Duration) SocketModeOption {
	return func(r *SocketModeRunner) {
		if minBackoff > 0 {
			r.minBackoff = minBackoff
		}
		if maxBackoff > 0 {
			r.maxBackoff = maxBackoff
		}
	}
}

func NewSocketModeRunner(client SocketModeClientAPI, handler InboundEventHandler, options ...SocketModeOption) *SocketModeRunner {
	runner := &SocketModeRunner{
		client:     client,
		handler:    handler,
		logger:     slog.Default(),
		origin:     defaultSocketOrigin,
		minBackoff: defaultReconnectMinBackoff,
		maxBackoff: defaultReconnectMaxBackoff,
	}
	for _, option := range options {
		option(runner)
	}
	return runner
}

type socketEnvelope struct {
	EnvelopeID string          `json:"envelope_id"`
	Type       string          `json:"type"`
	Payload    json.RawMessage `json:"payload"`
	Reason     string          `json:"reason"`
}

type socketAck struct {
	EnvelopeID string `json:"envelope_id"`
}

type eventsAPIPayload struct {
	TeamID  string          `json:"team_id"`
	EventID string          `json:"event_id"`
	Event   slackInnerEvent `json:"event"`
}

type slackInnerEvent struct {
	Type        string        `json:"type"`
	Subtype     string        `json:"subtype"`
	User        string        `json:"user"`
	BotID       string        `json:"bot_id"`
	Text        string        `json:"text"`
	Channel     string        `json:"channel"`
	ChannelType string        `json:"channel_type"`
	TS          string        `json:"ts"`
	ThreadTS    string        `json:"thread_ts"`
	Files       []InboundFile `json:"files"`
}

// Run 持续维护 Slack Socket Mode 长连接并在断线时指数退避重连，直到 ctx 取消。
func (r *SocketModeRunner) Run(ctx context.Context) error {
	if r == nil || r.client == nil {
		return fmt.Errorf("slack socket mode client is not configured")
	}
	backoff := r.minBackoff
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		connectedAt := time.Now()
		err := r.runSession(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if time.Since(connectedAt) > 30*time.Second {
			backoff = r.minBackoff
		}
		if err != nil {
			r.logger.Warn("slack socket mode disconnected, scheduling reconnect", "error", err, "backoff", backoff)
		} else {
			r.logger.Info("slack socket mode requested reconnect", "backoff", backoff)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
		}
		backoff *= 2
		if backoff > r.maxBackoff {
			backoff = r.maxBackoff
		}
	}
}

func (r *SocketModeRunner) runSession(ctx context.Context) error {
	authInfo, err := r.client.AuthTest(ctx)
	if err != nil {
		return fmt.Errorf("slack auth.test: %w", err)
	}
	wsURL, err := r.client.OpenSocketModeURL(ctx)
	if err != nil {
		return fmt.Errorf("slack apps.connections.open: %w", err)
	}

	dialer := websocket.Dialer{HandshakeTimeout: 15 * time.Second}
	conn, response, err := dialer.DialContext(ctx, wsURL, http.Header{"Origin": []string{r.origin}})
	if err != nil {
		if response != nil {
			return fmt.Errorf("slack websocket handshake returned http %d", response.StatusCode)
		}
		return fmt.Errorf("slack websocket dial: %w", err)
	}
	defer conn.Close()
	conn.SetReadLimit(1 << 20)
	handlePing := conn.PingHandler()
	conn.SetPingHandler(func(message string) error {
		if err := conn.SetReadDeadline(time.Now().Add(socketReadIdleTimeout)); err != nil {
			return err
		}
		return handlePing(message)
	})

	// 当 ctx 取消时主动关闭连接，解除阻塞读取。
	done := make(chan struct{})
	defer close(done)
	observability.SafeGo(r.logger, "slack.socket_mode.closer", func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-done:
		}
	})

	r.logger.Info("slack socket mode connected", "team_id", authInfo.TeamID, "bot_user_id", authInfo.UserID)

	for {
		if err := conn.SetReadDeadline(time.Now().Add(socketReadIdleTimeout)); err != nil {
			return err
		}
		_, raw, err := conn.ReadMessage()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("slack websocket read: %w", err)
		}
		var env socketEnvelope
		if err := json.Unmarshal(raw, &env); err != nil {
			r.logger.Warn("failed to decode slack socket envelope", "error", err)
			continue
		}
		switch env.Type {
		case "hello":
			r.logger.Info("slack socket mode hello received")
		case "disconnect":
			r.logger.Info("slack socket mode disconnect notice received", "reason", env.Reason)
			return nil
		case "events_api":
			event, ok := ParseEventsAPIPayload(env.Payload, authInfo)
			if !ok {
				trimmed := bytes.TrimSpace(env.Payload)
				if len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
					eventType, subtype, channelType := slackEventFilterDiagnostics(trimmed)
					r.logger.Debug("slack inbound event filtered", "event_type", eventType, "subtype", subtype, "channel_type", channelType)
				}
				break
			}
			if r.handler != nil {
				admissionCtx, cancel := context.WithTimeout(ctx, socketAdmissionTimeout)
				err := r.handler(admissionCtx, event)
				cancel()
				if err != nil {
					r.logger.Warn("slack inbound event handler failed", "event_id", event.EventID, "error", err)
					continue
				}
			}
		}
		if env.EnvelopeID != "" {
			if err := conn.SetWriteDeadline(time.Now().Add(socketAckTimeout)); err != nil {
				return err
			}
			if err := conn.WriteJSON(socketAck{EnvelopeID: env.EnvelopeID}); err != nil {
				return fmt.Errorf("slack websocket ack: %w", err)
			}
		}
	}
}

// ParseEventsAPIPayload 解析并过滤 Slack Events API 载荷，仅保留群聊 @ 提及与私聊用户消息（包含 file_share 图片消息）。
func ParseEventsAPIPayload(payload json.RawMessage, authInfo notifier.SlackAuthInfo) (InboundEvent, bool) {
	if len(payload) == 0 {
		return InboundEvent{}, false
	}
	var outer eventsAPIPayload
	if err := json.Unmarshal(payload, &outer); err != nil {
		return InboundEvent{}, false
	}
	ev := outer.Event
	subtype := strings.TrimSpace(ev.Subtype)
	// 忽略机器人自身消息、除 file_share 外的系统子类型消息以及无发送者消息，防止自循环。
	if strings.TrimSpace(ev.BotID) != "" || (subtype != "" && subtype != "file_share") {
		return InboundEvent{}, false
	}
	userID := strings.TrimSpace(ev.User)
	if userID == "" || (authInfo.UserID != "" && userID == authInfo.UserID) {
		return InboundEvent{}, false
	}
	channelID := strings.TrimSpace(ev.Channel)
	messageTS := strings.TrimSpace(ev.TS)
	if channelID == "" || messageTS == "" {
		return InboundEvent{}, false
	}

	var chatType string
	switch ev.Type {
	case "app_mention":
		chatType = "group"
	case "message":
		if ev.ChannelType != "im" {
			return InboundEvent{}, false
		}
		chatType = "direct"
	default:
		return InboundEvent{}, false
	}

	files := normalizeInboundFiles(ev.Files)
	text := StripLeadingBotMention(ev.Text, authInfo.UserID)
	if text == "" && len(files) == 0 {
		return InboundEvent{}, false
	}

	threadTS := strings.TrimSpace(ev.ThreadTS)
	if threadTS == "" {
		// 统一锚定到首条消息的 ts，确保进度与最终汇报始终聚合在对应 Thread 中。
		threadTS = messageTS
	}
	teamID := strings.TrimSpace(outer.TeamID)
	if teamID == "" {
		teamID = strings.TrimSpace(authInfo.TeamID)
	}
	botUserID := strings.TrimSpace(authInfo.UserID)
	if teamID == "" || botUserID == "" || (authInfo.TeamID != "" && teamID != authInfo.TeamID) {
		return InboundEvent{}, false
	}

	return InboundEvent{
		EventID:        strings.TrimSpace(outer.EventID),
		TeamID:         teamID,
		BotUserID:      botUserID,
		ExternalUserID: userID,
		ChannelID:      channelID,
		ChatType:       chatType,
		ThreadTS:       threadTS,
		MessageTS:      messageTS,
		Text:           text,
		EventType:      ev.Type,
		Files:          files,
	}, true
}

func normalizeInboundFiles(files []InboundFile) []InboundFile {
	if len(files) == 0 {
		return nil
	}
	out := make([]InboundFile, 0, len(files))
	for _, file := range files {
		file.ID = strings.TrimSpace(file.ID)
		file.Name = strings.TrimSpace(file.Name)
		file.MimeType = strings.ToLower(strings.TrimSpace(file.MimeType))
		file.URLPrivateDownload = strings.TrimSpace(file.URLPrivateDownload)
		file.URLPrivate = strings.TrimSpace(file.URLPrivate)
		if file.Size < 0 {
			file.Size = 0
		}
		if file.URLPrivateDownload == "" && file.URLPrivate == "" {
			continue
		}
		out = append(out, file)
	}
	return out
}

func slackEventFilterDiagnostics(payload json.RawMessage) (eventType, subtype, channelType string) {
	var outer eventsAPIPayload
	if err := json.Unmarshal(payload, &outer); err != nil {
		return "", "", ""
	}
	return strings.TrimSpace(outer.Event.Type), strings.TrimSpace(outer.Event.Subtype), strings.TrimSpace(outer.Event.ChannelType)
}

// StripLeadingBotMention 剥离消息开头的 <@BOT_ID> 提及标记。
func StripLeadingBotMention(text string, botUserID string) string {
	trimmed := strings.TrimSpace(text)
	for {
		match := botMentionPrefixPattern.FindStringSubmatchIndex(trimmed)
		if match == nil {
			break
		}
		mentionedID := trimmed[match[2]:match[3]]
		if botUserID != "" && mentionedID != botUserID {
			break
		}
		trimmed = strings.TrimSpace(trimmed[match[1]:])
	}
	return trimmed
}
