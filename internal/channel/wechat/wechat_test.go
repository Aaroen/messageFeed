package wechat

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestClientHeadersQRAndSSRFValidation(t *testing.T) {
	var sawAuthType, sawUIN, sawBearer string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawAuthType = r.Header.Get("AuthorizationType")
		sawUIN = r.Header.Get("X-WECHAT-UIN")
		sawBearer = r.Header.Get("Authorization")
		switch r.URL.Path {
		case "/ilink/bot/get_bot_qrcode":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ret":                0,
				"qrcode":             "qr123",
				"qrcode_img_content": "https://liteapp.weixin.qq.com/q/test?qrcode=qr123",
			})
		case "/ilink/bot/get_qrcode_status":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ret":          0,
				"status":       "confirmed",
				"bot_token":    "bot-secret",
				"baseurl":      "https://ilinkai.weixin.qq.com",
				"ilink_bot_id": "bot-999",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := NewClient(ClientOptions{BaseURL: srv.URL, AllowLoopback: true})
	qr, err := client.GetBotQRCode(context.Background())
	if err != nil {
		t.Fatalf("GetBotQRCode() error = %v", err)
	}
	if qr.QRCode != "qr123" || !strings.HasPrefix(qr.ImageDataURI, "data:image/png;base64,") {
		t.Fatalf("unexpected qr payload = %+v", qr)
	}
	if sawAuthType != "ilink_bot_token" || sawUIN == "" || sawBearer != "" {
		t.Fatalf("unexpected headers authType=%q uin=%q bearer=%q", sawAuthType, sawUIN, sawBearer)
	}

	st, err := client.GetQRCodeStatus(context.Background(), "qr123", "")
	if err != nil || st.Status != "confirmed" || st.BotToken != "bot-secret" || st.BotID != "bot-999" {
		t.Fatalf("GetQRCodeStatus() = %+v, err=%v", st, err)
	}

	// SSRF host allowlist checks
	for _, badURL := range []string{
		"http://ilinkai.weixin.qq.com/ilink",
		"https://user:pass@ilinkai.weixin.qq.com/ilink",
		"https://ilinkai.weixin.qq.com:8443/ilink",
		"https://evil-weixin.qq.com/ilink",
		"https://127.0.0.1/ilink",
		"//ilinkai.weixin.qq.com/ilink",
	} {
		if err := ValidateAllowedURL(badURL, []string{"weixin.qq.com"}); err == nil {
			t.Fatalf("expected SSRF url %q to be rejected", badURL)
		}
	}
	if err := ValidateAllowedURL("https://novac2c.cdn.weixin.qq.com/c2c/download?a=1", allowedMediaHosts); err != nil {
		t.Fatalf("expected valid weixin CDN url to pass: %v", err)
	}
}

func TestAESKeyParsingAndMediaRoundTrip(t *testing.T) {
	rawKey := []byte("0123456789abcdef")
	k1, err := ParseAESKey(base64.StdEncoding.EncodeToString(rawKey))
	if err != nil || !bytes.Equal(k1, rawKey) {
		t.Fatalf("16-byte ParseAESKey failed: %v", err)
	}
	k2, err := ParseAESKey(base64.StdEncoding.EncodeToString([]byte(hex.EncodeToString(rawKey))))
	if err != nil || !bytes.Equal(k2, rawKey) {
		t.Fatalf("32-byte hex ParseAESKey failed: %v", err)
	}

	var imgBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.Set(1, 1, color.RGBA{R: 255, A: 255})
	if err := png.Encode(&imgBuf, img); err != nil {
		t.Fatal(err)
	}

	var uploadedCipher []byte
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ilink/bot/getuploadurl":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ret":             0,
				"code":            0,
				"upload_full_url": srv.URL + "/upload",
			})
		case "/upload":
			uploadedCipher, _ = io.ReadAll(r.Body)
			w.Header().Set("x-encrypted-param", "dl-param-1")
			w.WriteHeader(http.StatusOK)
		case "/download":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(uploadedCipher)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := NewClient(ClientOptions{BaseURL: srv.URL, CDNBaseURL: srv.URL, AllowLoopback: true})
	up, err := client.UploadMedia(context.Background(), "tok", "u1@im.wechat", imgBuf.Bytes(), ItemTypeImage)
	if err != nil {
		t.Fatalf("UploadMedia() error = %v", err)
	}
	if up.EncryptQueryParam != "dl-param-1" || len(uploadedCipher) == 0 {
		t.Fatalf("unexpected upload result = %+v", up)
	}

	plain, mimeType, err := client.DownloadMediaItem(context.Background(), RawMessageItem{
		Type: ItemTypeImage,
		ImageItem: &RawImageItem{
			Media: RawMediaRef{
				EncryptQueryParam: up.EncryptQueryParam,
				AESKey:            up.AESKeyB64,
				EncryptType:       1,
			},
		},
	}, 1<<20)
	if err != nil {
		t.Fatalf("DownloadMediaItem() error = %v", err)
	}
	if mimeType != "image/png" || !bytes.Equal(plain, imgBuf.Bytes()) {
		t.Fatalf("decrypted image mismatch mime=%s len=%d want=%d", mimeType, len(plain), imgBuf.Len())
	}
}

func TestClassifySendResponseAndTokenlessRetry(t *testing.T) {
	if got := ClassifySendResponse(SendMessageResult{Code: -14}, true); got != SendOutcomeTokenExpired {
		t.Fatalf("expected token_expired, got %v", got)
	}
	if got := ClassifySendResponse(SendMessageResult{Code: 0, MessageID: ""}, true); got != SendOutcomeAppError {
		t.Fatalf("expected app_error when message_id missing, got %v", got)
	}
	if got := ClassifySendResponse(SendMessageResult{Code: 0, MessageID: "m1"}, true); got != SendOutcomeOK {
		t.Fatalf("expected ok, got %v", got)
	}
	if !NeedsTokenlessRetry(SendMessageResult{Code: 0, Ret: -2, ErrMsg: "prepare failed"}) {
		t.Fatal("expected ret=-2 without message_id to trigger tokenless retry")
	}
	if NeedsTokenlessRetry(SendMessageResult{Code: 0, Ret: -2, MessageID: "m1"}) {
		t.Fatal("must NOT retry tokenless when message_id already returned")
	}
	if NeedsTokenlessRetry(SendMessageResult{Code: -14}) {
		t.Fatal("must NOT retry tokenless on -14")
	}
}

func TestSendMessageDecodesNumericMessageID(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"ret":0,"message_id":9876543210123}`))
	}))
	defer srv.Close()

	client := NewClient(ClientOptions{BaseURL: srv.URL, AllowLoopback: true})
	res, err := client.SendText(context.Background(), "tok", "u1@im.wechat", "ctx-1", "cid-1", "hello")
	if err != nil {
		t.Fatalf("SendText() numeric message_id error = %v", err)
	}
	if got := res.MessageID.String(); got != "9876543210123" {
		t.Fatalf("MessageID = %q, want 9876543210123", got)
	}
	if got := ClassifySendResponse(res, true); got != SendOutcomeOK {
		t.Fatalf("ClassifySendResponse = %v, want ok", got)
	}
}

func TestPollRunnerTwoStageExpiryAndNormalize(t *testing.T) {
	var round atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := round.Add(1)
		if n <= 2 {
			_ = json.NewEncoder(w).Encode(map[string]any{"code": -14, "errmsg": "stale"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code":            0,
			"get_updates_buf": "cur-2",
			"msgs": []map[string]any{
				{
					"message_id":   100,
					"message_type": 2,
					"to_user_id":   "u1@im.wechat",
					"item_list":    []map[string]any{{"type": 1, "text_item": map[string]any{"text": "bot reply"}}},
				},
				{
					"message_id":    101,
					"svr_id":        "svr-101",
					"message_type":  1,
					"from_user_id":  "u1@im.wechat",
					"context_token": "ctx-1",
					"item_list": []map[string]any{
						{
							"type":      1,
							"text_item": map[string]any{"text": "hello"},
							"ref_msg":   map[string]any{"msg_id": "100"},
						},
					},
				},
			},
		})
	}))
	defer srv.Close()

	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	runner := NewPollRunner(
		NewClient(ClientOptions{BaseURL: srv.URL, AllowLoopback: true}),
		WithPollStaleWindow(5*time.Minute),
		WithPollBackoff(5*time.Millisecond, 10*time.Millisecond),
		WithPollNow(func() time.Time { return now }),
	)

	var staleCalled, expiredCalled atomic.Int32
	var gotBatch PollBatch
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go runner.Run(ctx, PollCallbacks{
		LoadCredentials: func(context.Context) (PollCredentials, bool, error) {
			return PollCredentials{Token: "t", BaseURL: srv.URL, Cursor: "cur-1"}, true, nil
		},
		OnTokenStale: func(_ context.Context, _ time.Duration) {
			staleCalled.Add(1)
			now = now.Add(6 * time.Minute)
		},
		OnTokenExpired: func(context.Context) {
			expiredCalled.Add(1)
		},
		OnBatch: func(_ context.Context, batch PollBatch) error {
			gotBatch = batch
			cancel()
			return nil
		},
	}, nil)

	<-ctx.Done()
	if staleCalled.Load() != 1 || expiredCalled.Load() != 1 {
		t.Fatalf("stale=%d expired=%d, want 1 and 1", staleCalled.Load(), expiredCalled.Load())
	}
	if gotBatch.NewCursor != "cur-2" || len(gotBatch.Echoes) != 1 || len(gotBatch.Events) != 1 {
		t.Fatalf("unexpected batch = %+v", gotBatch)
	}
	if gotBatch.Events[0].Quotes[0].TargetMessageID != "100" || gotBatch.Events[0].Text != "hello" {
		t.Fatalf("unexpected event = %+v", gotBatch.Events[0])
	}

	chunks := SplitWeChatMarkdown(strings.Repeat("段落一内容。\n\n", 10), 40)
	if len(chunks) < 2 {
		t.Fatalf("expected markdown split into multiple chunks, got %d", len(chunks))
	}
}
