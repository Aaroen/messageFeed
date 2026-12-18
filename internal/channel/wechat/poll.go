package wechat

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

const (
	defaultPollMinBackoff = 1 * time.Second
	defaultPollMaxBackoff = 60 * time.Second
)

type PollCredentials struct {
	Token   string
	BaseURL string
	Cursor  string
}

type PollCallbacks struct {
	LoadCredentials func(ctx context.Context) (PollCredentials, bool, error)
	WaitSignal      func(ctx context.Context)
	OnBatch         func(ctx context.Context, batch PollBatch) error
	OnTokenStale    func(ctx context.Context, elapsed time.Duration)
	OnTokenExpired  func(ctx context.Context)
	OnHealthy       func(ctx context.Context)
	OnPollError     func(ctx context.Context, err error)
}

type PollRunner struct {
	client         *Client
	staleWindow    time.Duration
	minBackoff     time.Duration
	maxBackoff     time.Duration
	now            func() time.Time
	staleFirstSeen *time.Time
}

type PollOption func(*PollRunner)

func WithPollStaleWindow(window time.Duration) PollOption {
	return func(r *PollRunner) {
		if window > 0 {
			r.staleWindow = window
		}
	}
}

func WithPollBackoff(minBackoff, maxBackoff time.Duration) PollOption {
	return func(r *PollRunner) {
		if minBackoff > 0 {
			r.minBackoff = minBackoff
		}
		if maxBackoff > 0 {
			r.maxBackoff = maxBackoff
		}
	}
}

func WithPollNow(now func() time.Time) PollOption {
	return func(r *PollRunner) {
		if now != nil {
			r.now = now
		}
	}
}

func NewPollRunner(client *Client, opts ...PollOption) *PollRunner {
	r := &PollRunner{
		client:      client,
		staleWindow: DefaultTokenStaleTime,
		minBackoff:  defaultPollMinBackoff,
		maxBackoff:  defaultPollMaxBackoff,
		now:         time.Now,
	}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

func (r *PollRunner) Run(ctx context.Context, cb PollCallbacks, logger *slog.Logger) {
	if r == nil || r.client == nil || cb.LoadCredentials == nil || cb.OnBatch == nil {
		return
	}
	backoff := r.minBackoff
	for {
		if ctx.Err() != nil {
			return
		}
		creds, active, err := cb.LoadCredentials(ctx)
		if err != nil {
			if logger != nil {
				logger.Warn("wechat poll load credentials failed", "error", err)
			}
			if !sleepContext(ctx, backoff) {
				return
			}
			backoff = nextPollBackoff(backoff, r.maxBackoff)
			continue
		}
		if !active || strings.TrimSpace(creds.Token) == "" {
			r.staleFirstSeen = nil
			backoff = r.minBackoff
			if cb.WaitSignal != nil {
				cb.WaitSignal(ctx)
			} else if !sleepContext(ctx, 5*time.Second) {
				return
			}
			continue
		}

		client := r.client.WithBaseURL(creds.BaseURL)
		resp, err := client.GetUpdates(ctx, creds.Token, creds.Cursor)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if cb.OnPollError != nil {
				cb.OnPollError(ctx, err)
			}
			if logger != nil {
				logger.Warn("wechat getupdates transport error", "error", err)
			}
			if !sleepContext(ctx, backoff) {
				return
			}
			backoff = nextPollBackoff(backoff, r.maxBackoff)
			continue
		}

		if resp.Code == -14 {
			now := r.now().UTC()
			if r.staleFirstSeen == nil {
				r.staleFirstSeen = &now
			}
			elapsed := now.Sub(*r.staleFirstSeen)
			if elapsed >= r.staleWindow {
				r.staleFirstSeen = nil
				if cb.OnTokenExpired != nil {
					cb.OnTokenExpired(ctx)
				}
				backoff = r.minBackoff
				continue
			}
			if cb.OnTokenStale != nil {
				cb.OnTokenStale(ctx, elapsed)
			}
			if !sleepContext(ctx, backoff) {
				return
			}
			backoff = nextPollBackoff(backoff, r.maxBackoff)
			continue
		}

		if resp.Code != 0 {
			appErr := fmt.Errorf("wechat getupdates error code=%d ret=%d msg=%s", resp.Code, resp.Ret, resp.ErrMsg)
			if cb.OnPollError != nil {
				cb.OnPollError(ctx, appErr)
			}
			if !sleepContext(ctx, backoff) {
				return
			}
			backoff = nextPollBackoff(backoff, r.maxBackoff)
			continue
		}

		r.staleFirstSeen = nil
		backoff = r.minBackoff
		if cb.OnHealthy != nil {
			cb.OnHealthy(ctx)
		}

		batch := NormalizeUpdateBatch(resp, creds.Cursor, r.now().UTC())
		if len(batch.Events) > 0 || len(batch.Echoes) > 0 || batch.NewCursor != creds.Cursor {
			if err := cb.OnBatch(ctx, batch); err != nil && logger != nil {
				logger.Warn("wechat poll batch handling error", "error", err)
			}
		}
	}
}

func NormalizeUpdateBatch(resp GetUpdatesResponse, prevCursor string, now time.Time) PollBatch {
	newCursor := strings.TrimSpace(resp.GetUpdatesBuf)
	if newCursor == "" {
		newCursor = prevCursor
	}
	batch := PollBatch{NewCursor: newCursor}
	for _, msg := range resp.Msgs {
		msgID := anyIDString(msg.MessageID)
		svrID := anyIDString(msg.SvrID)
		if msg.MessageType == 2 {
			kind, text := extractEchoSummary(msg.ItemList)
			batch.Echoes = append(batch.Echoes, EchoEvent{
				MessageID:  msgID,
				SvrID:      svrID,
				ToUserID:   strings.TrimSpace(msg.ToUserID),
				Kind:       kind,
				Text:       text,
				ReceivedAt: now,
			})
			continue
		}
		if msg.MessageType != 1 {
			continue
		}
		fromUser := strings.TrimSpace(msg.FromUserID)
		if fromUser == "" {
			continue
		}
		event := InboundEvent{
			MessageID:      msgID,
			SvrID:          svrID,
			ExternalUserID: fromUser,
			ContextToken:   strings.TrimSpace(msg.ContextToken),
			ReceivedAt:     now,
		}
		var textParts []string
		for _, item := range msg.ItemList {
			if item.RefMsg != nil {
				refID := strings.TrimSpace(item.RefMsg.MsgID.String())
				if item.RefMsg.MessageItem != nil && strings.TrimSpace(item.RefMsg.MessageItem.MsgID.String()) != "" {
					refID = strings.TrimSpace(item.RefMsg.MessageItem.MsgID.String())
				}
				var start, end string
				if item.RefMsg.PartialText != nil {
					start = strings.TrimSpace(item.RefMsg.PartialText.Start)
					end = strings.TrimSpace(item.RefMsg.PartialText.End)
				}
				event.Quotes = append(event.Quotes, InboundQuoteRef{
					TargetMessageID: refID,
					TargetSvrID:     strings.TrimSpace(item.RefMsg.SvrID.String()),
					FragmentStart:   start,
					FragmentEnd:     end,
				})
			}
			switch item.Type {
			case ItemTypeText:
				if item.TextItem != nil && strings.TrimSpace(item.TextItem.Text) != "" {
					textParts = append(textParts, strings.TrimSpace(item.TextItem.Text))
				}
			case ItemTypeVoice:
				if item.VoiceItem != nil {
					if tx := strings.TrimSpace(item.VoiceItem.Text); tx != "" {
						textParts = append(textParts, tx)
					} else {
						textParts = append(textParts, fmt.Sprintf("[语音消息 %ds]", item.VoiceItem.Playtime/1000))
					}
					event.Media = append(event.Media, InboundMediaItem{
						ItemType: ItemTypeVoice,
						VoiceMS:  item.VoiceItem.Playtime,
						Raw:      item,
					})
				}
			case ItemTypeImage:
				if item.ImageItem != nil {
					event.Media = append(event.Media, InboundMediaItem{
						ItemType: ItemTypeImage,
						Raw:      item,
					})
				}
			case ItemTypeFile:
				if item.FileItem != nil {
					name := strings.TrimSpace(item.FileItem.FileName)
					if name == "" {
						name = "attachment"
					}
					textParts = append(textParts, fmt.Sprintf("[文件: %s]", name))
					event.Media = append(event.Media, InboundMediaItem{
						ItemType: ItemTypeFile,
						FileName: name,
						Raw:      item,
					})
				}
			case ItemTypeVideo:
				if item.VideoItem != nil {
					textParts = append(textParts, "[视频消息]")
					event.Media = append(event.Media, InboundMediaItem{
						ItemType: ItemTypeVideo,
						Raw:      item,
					})
				}
			default:
				textParts = append(textParts, fmt.Sprintf("[未知消息类型 %d]", item.Type))
			}
		}
		event.Text = strings.TrimSpace(strings.Join(textParts, "\n"))
		batch.Events = append(batch.Events, event)
	}
	return batch
}

func extractEchoSummary(items []RawMessageItem) (string, string) {
	var parts []string
	kind := "text"
	for _, item := range items {
		switch item.Type {
		case ItemTypeText:
			if item.TextItem != nil && strings.TrimSpace(item.TextItem.Text) != "" {
				parts = append(parts, strings.TrimSpace(item.TextItem.Text))
			}
		case ItemTypeImage:
			kind = "image"
			parts = append(parts, "[图片]")
		case ItemTypeFile:
			kind = "file"
			name := ""
			if item.FileItem != nil {
				name = strings.TrimSpace(item.FileItem.FileName)
			}
			if name != "" {
				parts = append(parts, fmt.Sprintf("[文件: %s]", name))
			} else {
				parts = append(parts, "[文件]")
			}
		case ItemTypeVideo:
			kind = "video"
			parts = append(parts, "[视频]")
		}
	}
	return kind, strings.Join(parts, "\n")
}

func anyIDString(v any) string {
	switch typed := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(typed)
	case float64:
		return fmt.Sprintf("%.0f", typed)
	case int64:
		return fmt.Sprintf("%d", typed)
	case int:
		return fmt.Sprintf("%d", typed)
	default:
		return strings.TrimSpace(fmt.Sprintf("%v", typed))
	}
}

func SplitWeChatMarkdown(text string, maxBytes int) []string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil
	}
	if maxBytes <= 0 {
		maxBytes = MaxSplitMessageBytes
	}
	if len(trimmed) <= maxBytes {
		return []string{trimmed}
	}
	paragraphs := strings.Split(trimmed, "\n\n")
	var chunks []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			chunks = append(chunks, strings.TrimSpace(cur.String()))
			cur.Reset()
		}
	}
	for _, p := range paragraphs {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if cur.Len() == 0 {
			if len(p) <= maxBytes {
				cur.WriteString(p)
				continue
			}
			chunks = append(chunks, splitByUTF8Bytes(p, maxBytes)...)
			continue
		}
		if cur.Len()+2+len(p) <= maxBytes {
			cur.WriteString("\n\n")
			cur.WriteString(p)
			continue
		}
		flush()
		if len(p) <= maxBytes {
			cur.WriteString(p)
		} else {
			chunks = append(chunks, splitByUTF8Bytes(p, maxBytes)...)
		}
	}
	flush()
	return chunks
}

func splitByUTF8Bytes(s string, maxBytes int) []string {
	if len(s) <= maxBytes {
		return []string{s}
	}
	var out []string
	for len(s) > maxBytes {
		cut := maxBytes
		for cut > 0 && (s[cut]&0xC0) == 0x80 {
			cut--
		}
		if nl := strings.LastIndexByte(s[:cut], '\n'); nl > cut/2 {
			cut = nl + 1
		}
		if cut == 0 {
			cut = maxBytes
		}
		part := strings.TrimSpace(s[:cut])
		if part != "" {
			out = append(out, part)
		}
		s = strings.TrimSpace(s[cut:])
	}
	if s != "" {
		out = append(out, s)
	}
	return out
}

func sleepContext(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func nextPollBackoff(cur, max time.Duration) time.Duration {
	next := cur * 2
	if next > max {
		return max
	}
	return next
}
