package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"messagefeed/internal/domain"
)

// tinyPNG 是 1x1 透明 PNG，用于上传校验与落盘测试。
const tinyPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8AAAwAB/AF/1wH0WQAAAABJRU5ErkJggg=="

func TestDecodeAgentImageValidatesContent(t *testing.T) {
	payload, mimeType, err := decodeAgentImage(domain.AgentImageInput{Data: tinyPNG, MimeType: "image/png"})
	if err != nil {
		t.Fatalf("decode png: %v", err)
	}
	if mimeType != "image/png" || len(payload) == 0 {
		t.Fatalf("unexpected decode result mime=%q len=%d", mimeType, len(payload))
	}

	if _, mimeType, err = decodeAgentImage(domain.AgentImageInput{Data: "data:image/png;base64," + tinyPNG}); err != nil || mimeType != "image/png" {
		t.Fatalf("decode data url: mime=%q err=%v", mimeType, err)
	}

	if _, _, err = decodeAgentImage(domain.AgentImageInput{Data: tinyPNG, MimeType: "image/jpeg"}); err == nil {
		t.Fatal("声明类型与内容不一致时必须拒绝")
	}
	if _, _, err = decodeAgentImage(domain.AgentImageInput{Data: base64.StdEncoding.EncodeToString([]byte("not an image"))}); err == nil {
		t.Fatal("非图片内容必须拒绝")
	}
	if _, _, err = decodeAgentImage(domain.AgentImageInput{Data: ""}); err == nil {
		t.Fatal("空内容必须拒绝")
	}
	oversized := base64.StdEncoding.EncodeToString(append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, bytes.Repeat([]byte{0x00}, domain.AgentMaxImageBytes)...))
	if _, _, err = decodeAgentImage(domain.AgentImageInput{Data: oversized}); err == nil {
		t.Fatal("超过 5MB 的图片必须拒绝")
	}
}

func TestPersistAgentImagesStoresAndScopesByUser(t *testing.T) {
	dir := t.TempDir()
	svc := &AgentConversationService{uploadDir: dir}
	stored, err := svc.persistAgentImages(context.Background(), 7, []domain.AgentImageInput{
		{Data: tinyPNG, MimeType: "image/png", Name: "shot.png"},
	})
	if err != nil {
		t.Fatalf("persist: %v", err)
	}
	if len(stored) != 1 {
		t.Fatalf("expected 1 stored image, got %d", len(stored))
	}
	ref := stored[0].Ref
	if ref.MimeType != "image/png" || ref.SizeBytes == 0 || !strings.HasPrefix(ref.URL, "/api/v1/agent/uploads/") {
		t.Fatalf("unexpected ref: %+v", ref)
	}
	if !strings.Contains(stored[0].Path, "u7") {
		t.Fatalf("图片必须落在用户目录: %s", stored[0].Path)
	}

	filename := strings.TrimPrefix(ref.URL, "/api/v1/agent/uploads/")
	payload, mimeType, err := svc.OpenAgentUpload(context.Background(), CurrentAuth{Authenticated: true, User: domain.User{ID: 7}}, filename)
	if err != nil || mimeType != "image/png" || !bytes.Equal(payload, mustBase64(t, tinyPNG)) {
		t.Fatalf("open own upload: mime=%q err=%v", mimeType, err)
	}

	if _, _, err := svc.OpenAgentUpload(context.Background(), CurrentAuth{Authenticated: true, User: domain.User{ID: 8}}, filename); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("其他用户不能读取，err=%v", err)
	}
	if _, _, err := svc.OpenAgentUpload(context.Background(), CurrentAuth{}, filename); err == nil {
		t.Fatal("未登录必须拒绝")
	}
	for _, bad := range []string{"../u7/" + filename, filename + ".bak", "abc.png"} {
		if _, _, err := svc.OpenAgentUpload(context.Background(), CurrentAuth{Authenticated: true, User: domain.User{ID: 7}}, bad); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("非法文件名 %q 必须返回 not found，err=%v", bad, err)
		}
	}
}

func TestPersistAgentImagesRejectsTooManyAndLoadsForPi(t *testing.T) {
	svc := &AgentConversationService{uploadDir: t.TempDir()}
	tooMany := make([]domain.AgentImageInput, domain.AgentMaxImagesPerMessage+1)
	for i := range tooMany {
		tooMany[i] = domain.AgentImageInput{Data: tinyPNG, MimeType: "image/png"}
	}
	if _, err := svc.persistAgentImages(context.Background(), 1, tooMany); err == nil {
		t.Fatal("超过 4 张图片必须拒绝")
	}

	stored, err := svc.persistAgentImages(context.Background(), 1, []domain.AgentImageInput{{Data: tinyPNG, MimeType: "image/png"}})
	if err != nil {
		t.Fatalf("persist: %v", err)
	}
	payload := domain.AgentJSON{"images": agentImageRefs(stored)}
	images := svc.loadAgentImagesForPi(context.Background(), 1, payload)
	if len(images) != 1 || images[0].MimeType != "image/png" || images[0].Data == "" {
		t.Fatalf("unexpected pi images: %+v", images)
	}
	if got := mustBase64(t, images[0].Data); !bytes.Equal(got, mustBase64(t, tinyPNG)) {
		t.Fatal("Pi 透传的 base64 必须与原始图片一致")
	}
	if len(svc.loadAgentImagesForPi(context.Background(), 2, payload)) != 0 {
		t.Fatal("跨用户读取必须被过滤")
	}
}

func mustBase64(t *testing.T, value string) []byte {
	t.Helper()
	decoded, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		t.Fatalf("decode base64 fixture: %v", err)
	}
	return decoded
}
