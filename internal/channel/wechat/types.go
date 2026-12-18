package wechat

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// FlexString tolerates iLink IDs encoded as either JSON string or JSON number.
type FlexString string

func (f *FlexString) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*f = ""
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		*f = FlexString(strings.TrimSpace(s))
		return nil
	}
	*f = FlexString(string(trimmed))
	return nil
}

func (f FlexString) String() string {
	return string(f)
}

const (
	DefaultBaseURL        = "https://ilinkai.weixin.qq.com"
	DefaultCDNBaseURL     = "https://novac2c.cdn.weixin.qq.com/c2c"
	ChannelVersion        = "2.4.10"
	DefaultPollTimeout    = 40 * time.Second
	DefaultTokenStaleTime = time.Hour
	DefaultMediaMaxBytes  = int64(12 << 20)
	MaxImagePixels        = 25_000_000
	MaxSplitMessageBytes  = 1800

	ItemTypeText  = 1
	ItemTypeImage = 2
	ItemTypeVoice = 3
	ItemTypeFile  = 4
	ItemTypeVideo = 5

	UploadMediaImage = 1
	UploadMediaVideo = 2
	UploadMediaFile  = 3
	UploadMediaVoice = 4

	TypingStart = 1
	TypingStop  = 2
)

var (
	ErrTokenExpired = errors.New("wechat ilink token expired")
	ErrDisallowed   = errors.New("wechat ilink disallowed url")
	ErrMediaTooBig  = errors.New("wechat ilink media exceeds size limit")
)

type QRCodePayload struct {
	Ret              int    `json:"ret"`
	QRCode           string `json:"qrcode"`
	QRCodeImgContent string `json:"qrcode_img_content"`
	ImageDataURI     string `json:"-"`
}

type QRStatusPayload struct {
	Ret            int    `json:"ret"`
	Status         string `json:"status"`
	BotToken       string `json:"bot_token"`
	BaseURL        string `json:"baseurl"`
	BotID          string `json:"ilink_bot_id"`
	UserID         string `json:"user_id"`
	BindedRedirect string `json:"binded_redirect"`
	Redirect       string `json:"redirect"`
	RedirectURL    string `json:"redirect_url"`
	VerifyURL      string `json:"verify_url"`
	NeedVerifyCode bool   `json:"need_verify_code"`
}

type RawMediaRef struct {
	FullURL           string `json:"full_url"`
	EncryptQueryParam string `json:"encrypt_query_param"`
	AESKey            string `json:"aes_key"`
	EncryptType       int    `json:"encrypt_type"`
}

type RawTextItem struct {
	Text string `json:"text"`
}

type RawImageItem struct {
	Media   RawMediaRef `json:"media"`
	AESKey  string      `json:"aeskey"`
	MidSize int64       `json:"mid_size"`
}

type RawVoiceItem struct {
	Text     string      `json:"text"`
	Playtime int64       `json:"playtime"`
	Media    RawMediaRef `json:"media"`
	AESKey   string      `json:"aeskey"`
}

type RawFileItem struct {
	FileName string      `json:"file_name"`
	Media    RawMediaRef `json:"media"`
	AESKey   string      `json:"aeskey"`
	MD5      string      `json:"md5"`
	Len      string      `json:"len"`
}

type RawVideoItem struct {
	Media     RawMediaRef `json:"media"`
	AESKey    string      `json:"aeskey"`
	VideoSize int64       `json:"video_size"`
}

type RefMsgPayload struct {
	MsgID       FlexString `json:"msg_id"`
	SvrID       FlexString `json:"svr_id"`
	MessageItem *struct {
		MsgID FlexString `json:"msg_id"`
	} `json:"message_item"`
	PartialText *struct {
		Start string `json:"start"`
		End   string `json:"end"`
	} `json:"partial_text"`
}

type RawMessageItem struct {
	Type      int            `json:"type"`
	TextItem  *RawTextItem   `json:"text_item"`
	ImageItem *RawImageItem  `json:"image_item"`
	VoiceItem *RawVoiceItem  `json:"voice_item"`
	FileItem  *RawFileItem   `json:"file_item"`
	VideoItem *RawVideoItem  `json:"video_item"`
	RefMsg    *RefMsgPayload `json:"ref_msg"`
}

type RawUpdateMessage struct {
	MessageID    any              `json:"message_id"`
	SvrID        any              `json:"svr_id"`
	MessageType  int              `json:"message_type"`
	FromUserID   string           `json:"from_user_id"`
	ToUserID     string           `json:"to_user_id"`
	ContextToken string           `json:"context_token"`
	ItemList     []RawMessageItem `json:"item_list"`
}

type GetUpdatesResponse struct {
	Code          int                `json:"code"`
	Ret           int                `json:"ret"`
	ErrMsg        string             `json:"errmsg"`
	GetUpdatesBuf string             `json:"get_updates_buf"`
	Msgs          []RawUpdateMessage `json:"msgs"`
}

type SendMessageResult struct {
	Code      int        `json:"code"`
	Ret       int        `json:"ret"`
	ErrMsg    string     `json:"errmsg"`
	MessageID FlexString `json:"message_id"`
}

type SendOutcome string

const (
	SendOutcomeOK           SendOutcome = "ok"
	SendOutcomeTokenExpired SendOutcome = "token_expired"
	SendOutcomeAppError     SendOutcome = "app_error"
)

type GetUploadURLRequest struct {
	FileKey    string
	MediaType  int
	ToUserID   string
	RawSize    int
	RawFileMD5 string
	FileSize   int
	AESKeyHex  string
}

type GetUploadURLResponse struct {
	Code          int    `json:"code"`
	Ret           int    `json:"ret"`
	ErrMsg        string `json:"errmsg"`
	UploadParam   string `json:"upload_param"`
	UploadFullURL string `json:"upload_full_url"`
}

type InboundMediaItem struct {
	ItemType int
	FileName string
	Raw      RawMessageItem
	VoiceMS  int64
}

type InboundQuoteRef struct {
	TargetMessageID string
	TargetSvrID     string
	FragmentStart   string
	FragmentEnd     string
}

type InboundEvent struct {
	MessageID      string
	SvrID          string
	ExternalUserID string
	ContextToken   string
	Text           string
	Media          []InboundMediaItem
	Quotes         []InboundQuoteRef
	ReceivedAt     time.Time
}

type EchoEvent struct {
	MessageID  string
	SvrID      string
	ToUserID   string
	Kind       string
	Text       string
	ReceivedAt time.Time
}

type PollBatch struct {
	Events    []InboundEvent
	Echoes    []EchoEvent
	NewCursor string
}
