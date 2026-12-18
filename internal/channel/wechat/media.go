package wechat

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/md5"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	qrcode "github.com/skip2/go-qrcode"
)

// imageTransformSem 限制并发图片编解码数为 1，避免 1GB 内存实例因并发解码大图发生 OOM。
var imageTransformSem = make(chan struct{}, 1)

func EncodeQRDataURI(content string) (string, error) {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return "", fmt.Errorf("empty qr content")
	}
	if strings.HasPrefix(trimmed, "data:image/") {
		return trimmed, nil
	}
	pngBytes, err := qrcode.Encode(trimmed, qrcode.Medium, 256)
	if err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes), nil
}

func ParseAESKey(aesKeyB64 string) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(aesKeyB64))
	if err != nil {
		return nil, fmt.Errorf("invalid base64 aes_key: %w", err)
	}
	if len(raw) == 16 {
		return raw, nil
	}
	if len(raw) == 32 {
		decodedHex, err := hex.DecodeString(string(raw))
		if err == nil && len(decodedHex) == 16 {
			return decodedHex, nil
		}
	}
	return nil, fmt.Errorf("unexpected aes_key decoded length %d", len(raw))
}

func EncryptAESECB(plaintext, key []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	padLen := aes.BlockSize - (len(plaintext) % aes.BlockSize)
	padded := make([]byte, len(plaintext)+padLen)
	copy(padded, plaintext)
	for i := len(plaintext); i < len(padded); i++ {
		padded[i] = byte(padLen)
	}
	out := make([]byte, len(padded))
	for off := 0; off < len(padded); off += aes.BlockSize {
		block.Encrypt(out[off:off+aes.BlockSize], padded[off:off+aes.BlockSize])
	}
	return out, nil
}

func DecryptAESECB(ciphertext, key []byte) ([]byte, error) {
	if len(ciphertext) == 0 || len(ciphertext)%aes.BlockSize != 0 {
		return nil, fmt.Errorf("invalid ciphertext length %d", len(ciphertext))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(ciphertext))
	for off := 0; off < len(ciphertext); off += aes.BlockSize {
		block.Decrypt(out[off:off+aes.BlockSize], ciphertext[off:off+aes.BlockSize])
	}
	padLen := int(out[len(out)-1])
	if padLen == 0 || padLen > aes.BlockSize || padLen > len(out) {
		return nil, fmt.Errorf("invalid pkcs7 padding %d", padLen)
	}
	for i := len(out) - padLen; i < len(out); i++ {
		if int(out[i]) != padLen {
			return nil, fmt.Errorf("corrupt pkcs7 padding")
		}
	}
	return out[:len(out)-padLen], nil
}

func (c *Client) validateMediaURL(raw string) error {
	if c.allowLoopback {
		parsed, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return fmt.Errorf("%w: invalid media url", ErrDisallowed)
		}
		return nil
	}
	return ValidateAllowedURL(raw, allowedMediaHosts)
}

func resolveRawMediaDescriptor(item RawMessageItem) (RawMediaRef, string, bool) {
	switch item.Type {
	case ItemTypeImage:
		if item.ImageItem == nil {
			return RawMediaRef{}, "", false
		}
		return item.ImageItem.Media, item.ImageItem.AESKey, true
	case ItemTypeVoice:
		if item.VoiceItem == nil {
			return RawMediaRef{}, "", false
		}
		return item.VoiceItem.Media, item.VoiceItem.AESKey, true
	case ItemTypeFile:
		if item.FileItem == nil {
			return RawMediaRef{}, "", false
		}
		return item.FileItem.Media, item.FileItem.AESKey, true
	case ItemTypeVideo:
		if item.VideoItem == nil {
			return RawMediaRef{}, "", false
		}
		return item.VideoItem.Media, item.VideoItem.AESKey, true
	default:
		return RawMediaRef{}, "", false
	}
}

func (c *Client) DownloadMediaItem(ctx context.Context, item RawMessageItem, maxBytes int64) ([]byte, string, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultMediaMaxBytes
	}
	media, hexAESKey, ok := resolveRawMediaDescriptor(item)
	if !ok {
		return nil, "", fmt.Errorf("unsupported media item type %d", item.Type)
	}
	keyB64 := strings.TrimSpace(media.AESKey)
	if keyB64 == "" && strings.TrimSpace(hexAESKey) != "" {
		rawHex, err := hex.DecodeString(strings.TrimSpace(hexAESKey))
		if err != nil {
			return nil, "", fmt.Errorf("invalid media aeskey hex: %w", err)
		}
		keyB64 = base64.StdEncoding.EncodeToString(rawHex)
	}
	if keyB64 == "" {
		return nil, "", fmt.Errorf("media item missing aes_key")
	}
	aesKey, err := ParseAESKey(keyB64)
	if err != nil {
		return nil, "", err
	}

	targetURL := strings.TrimSpace(media.FullURL)
	if targetURL != "" {
		if err := c.validateMediaURL(targetURL); err != nil {
			return nil, "", err
		}
	} else if eqp := strings.TrimSpace(media.EncryptQueryParam); eqp != "" {
		targetURL = strings.TrimRight(c.cdnBaseURL, "/") + "/download?encrypted_query_param=" + url.QueryEscape(eqp)
		if err := c.validateMediaURL(targetURL); err != nil {
			return nil, "", err
		}
	} else {
		return nil, "", fmt.Errorf("media item missing download url")
	}

	ciphertext, err := c.downloadWithRangeResume(ctx, targetURL, maxBytes+aes.BlockSize)
	if err != nil {
		return nil, "", err
	}
	plaintext, err := DecryptAESECB(ciphertext, aesKey)
	if err != nil {
		return nil, "", err
	}
	if int64(len(plaintext)) > maxBytes {
		return nil, "", ErrMediaTooBig
	}
	mimeType := http.DetectContentType(plaintext)
	return plaintext, mimeType, nil
}

func (c *Client) downloadWithRangeResume(ctx context.Context, targetURL string, maxBytes int64) ([]byte, error) {
	var buf bytes.Buffer
	var totalExpected int64 = -1
	var lastErr error

	for attempt := 0; attempt < 4; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(attempt) * time.Second):
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
		if err != nil {
			return nil, err
		}
		startOffset := int64(buf.Len())
		if startOffset > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", startOffset))
		}
		resp, err := c.mediaClient.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if startOffset > 0 && resp.StatusCode == http.StatusOK {
			buf.Reset()
			totalExpected = -1
		}
		if resp.StatusCode >= http.StatusBadRequest {
			_ = resp.Body.Close()
			lastErr = fmt.Errorf("cdn download status %d", resp.StatusCode)
			if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusForbidden {
				return nil, lastErr
			}
			continue
		}
		if totalExpected < 0 {
			if cl := resp.ContentLength; cl > 0 {
				if startOffset+cl > maxBytes {
					_ = resp.Body.Close()
					return nil, ErrMediaTooBig
				}
				totalExpected = startOffset + cl
			}
		}
		remaining := maxBytes - int64(buf.Len()) + 1
		n, copyErr := io.Copy(&buf, io.LimitReader(resp.Body, remaining))
		_ = resp.Body.Close()
		if int64(buf.Len()) > maxBytes {
			return nil, ErrMediaTooBig
		}
		if copyErr != nil {
			lastErr = copyErr
			if errors.Is(copyErr, context.Canceled) || errors.Is(copyErr, context.DeadlineExceeded) {
				return nil, copyErr
			}
			continue
		}
		if totalExpected > 0 && int64(buf.Len()) < totalExpected && n > 0 {
			lastErr = fmt.Errorf("incomplete range download %d/%d", buf.Len(), totalExpected)
			continue
		}
		if buf.Len() == 0 {
			return nil, fmt.Errorf("empty media download")
		}
		return buf.Bytes(), nil
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("media download exhausted retries")
}

func NormalizeOutboundImage(data []byte) ([]byte, error) {
	select {
	case imageTransformSem <- struct{}{}:
		defer func() { <-imageTransformSem }()
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decode image config: %w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > MaxImagePixels {
		return nil, fmt.Errorf("image dimensions exceed safe limit (%dx%d)", cfg.Width, cfg.Height)
	}
	if format == "jpeg" || format == "png" {
		return data, nil
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decode image: %w", err)
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 85}); err != nil {
		return nil, fmt.Errorf("encode jpeg: %w", err)
	}
	return out.Bytes(), nil
}

type UploadedMedia struct {
	EncryptQueryParam string
	AESKeyB64         string
	MD5               string
	RawSize           int
	CipherSize        int
}

func (c *Client) UploadMedia(ctx context.Context, token, toUserID string, data []byte, itemType int) (UploadedMedia, error) {
	uploadType, ok := map[int]int{
		ItemTypeImage: UploadMediaImage,
		ItemTypeVideo: UploadMediaVideo,
		ItemTypeFile:  UploadMediaFile,
		ItemTypeVoice: UploadMediaVoice,
	}[itemType]
	if !ok {
		return UploadedMedia{}, fmt.Errorf("unsupported upload item type %d", itemType)
	}
	if itemType == ItemTypeImage {
		var err error
		data, err = NormalizeOutboundImage(data)
		if err != nil {
			return UploadedMedia{}, err
		}
	}
	key := make([]byte, 16)
	fileKeyBytes := make([]byte, 16)
	if _, err := rand.Read(key); err != nil {
		return UploadedMedia{}, err
	}
	if _, err := rand.Read(fileKeyBytes); err != nil {
		return UploadedMedia{}, err
	}
	aesKeyHex := hex.EncodeToString(key)
	fileKey := hex.EncodeToString(fileKeyBytes)
	ciphertext, err := EncryptAESECB(data, key)
	if err != nil {
		return UploadedMedia{}, err
	}
	sum := md5.Sum(data)
	rawMD5 := hex.EncodeToString(sum[:])

	upResp, err := c.GetUploadURL(ctx, token, GetUploadURLRequest{
		FileKey:    fileKey,
		MediaType:  uploadType,
		ToUserID:   toUserID,
		RawSize:    len(data),
		RawFileMD5: rawMD5,
		FileSize:   len(ciphertext),
		AESKeyHex:  aesKeyHex,
	})
	if err != nil {
		return UploadedMedia{}, err
	}
	uploadURL := strings.TrimSpace(upResp.UploadFullURL)
	if uploadURL != "" {
		if err := c.validateMediaURL(uploadURL); err != nil {
			return UploadedMedia{}, err
		}
	} else if strings.TrimSpace(upResp.UploadParam) != "" {
		uploadURL = strings.TrimRight(c.cdnBaseURL, "/") + "/upload?encrypted_query_param=" + url.QueryEscape(upResp.UploadParam) + "&filekey=" + url.QueryEscape(fileKey)
		if err := c.validateMediaURL(uploadURL); err != nil {
			return UploadedMedia{}, err
		}
	} else {
		return UploadedMedia{}, fmt.Errorf("getuploadurl returned neither upload_full_url nor upload_param")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, uploadURL, bytes.NewReader(ciphertext))
	if err != nil {
		return UploadedMedia{}, err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Content-Length", strconv.Itoa(len(ciphertext)))
	resp, err := c.mediaClient.Do(req)
	if err != nil {
		return UploadedMedia{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= http.StatusBadRequest {
		return UploadedMedia{}, fmt.Errorf("cdn upload failed status %d", resp.StatusCode)
	}
	dlParam := strings.TrimSpace(resp.Header.Get("x-encrypted-param"))
	if dlParam == "" {
		return UploadedMedia{}, fmt.Errorf("cdn upload response missing x-encrypted-param")
	}
	return UploadedMedia{
		EncryptQueryParam: dlParam,
		AESKeyB64:         base64.StdEncoding.EncodeToString([]byte(aesKeyHex)),
		MD5:               rawMD5,
		RawSize:           len(data),
		CipherSize:        len(ciphertext),
	}, nil
}
