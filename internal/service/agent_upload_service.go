package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"messagefeed/internal/domain"
)

// agentUploadFilenamePattern 限定上传文件名形态，同时用于防止路径穿越。
var agentUploadFilenamePattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\.(png|jpg|webp|gif)$`)

// storedAgentImage 是落盘后的图片信息，供消息元数据与 Pi 透传共用。
type storedAgentImage struct {
	Ref  domain.AgentImageRef
	Path string
}

func (s *AgentConversationService) agentUploadUserDir(userID int64) string {
	return filepath.Join(s.agentUploadDir(), fmt.Sprintf("u%d", userID))
}

func (s *AgentConversationService) agentUploadDir() string {
	dir := strings.TrimSpace(s.uploadDir)
	if dir == "" {
		dir = "./data/agent-uploads"
	}
	return dir
}

// persistAgentImages 校验并落盘上传图片，返回轻量引用与磁盘路径。
func (s *AgentConversationService) persistAgentImages(ctx context.Context, userID int64, images []domain.AgentImageInput) ([]storedAgentImage, error) {
	if len(images) == 0 {
		return nil, nil
	}
	if len(images) > domain.AgentMaxImagesPerMessage {
		return nil, fmt.Errorf("%w: 单条消息最多允许 %d 张图片", domain.ErrInvalidInput, domain.AgentMaxImagesPerMessage)
	}
	userDir := s.agentUploadUserDir(userID)
	if err := os.MkdirAll(userDir, 0o750); err != nil {
		return nil, fmt.Errorf("create agent upload dir: %w", err)
	}
	stored := make([]storedAgentImage, 0, len(images))
	for index, image := range images {
		payload, mimeType, err := decodeAgentImage(image)
		if err != nil {
			return nil, fmt.Errorf("第 %d 张图片无效: %w", index+1, err)
		}
		extension, ok := domain.AgentImageExtension(mimeType)
		if !ok {
			return nil, fmt.Errorf("%w: 第 %d 张图片类型 %q 不受支持", domain.ErrInvalidInput, index+1, mimeType)
		}
		filename, err := newAgentUploadFilename(extension)
		if err != nil {
			return nil, err
		}
		target := filepath.Join(userDir, filename)
		if err := os.WriteFile(target, payload, 0o640); err != nil {
			return nil, fmt.Errorf("write agent image: %w", err)
		}
		stored = append(stored, storedAgentImage{
			Path: target,
			Ref: domain.AgentImageRef{
				Name:      agentImageDisplayName(image.Name, index, extension),
				MimeType:  mimeType,
				SizeBytes: int64(len(payload)),
				URL:       "/api/v1/agent/uploads/" + filename,
			},
		})
	}
	return stored, nil
}

// agentImageRefs 提取引用切片，便于写入消息元数据。
func agentImageRefs(images []storedAgentImage) []domain.AgentImageRef {
	if len(images) == 0 {
		return nil
	}
	refs := make([]domain.AgentImageRef, 0, len(images))
	for _, image := range images {
		refs = append(refs, image.Ref)
	}
	return refs
}

func decodeAgentImage(image domain.AgentImageInput) ([]byte, string, error) {
	raw := strings.TrimSpace(image.Data)
	if raw == "" {
		return nil, "", fmt.Errorf("%w: data 不能为空", domain.ErrInvalidInput)
	}
	declared := strings.ToLower(strings.TrimSpace(image.MimeType))
	if strings.HasPrefix(raw, "data:") {
		comma := strings.Index(raw, ",")
		if comma < 0 {
			return nil, "", fmt.Errorf("%w: data URL 缺少逗号分隔符", domain.ErrInvalidInput)
		}
		header := raw[len("data:"):comma]
		raw = raw[comma+1:]
		if strings.Contains(header, ";base64") {
			if declared == "" {
				declared = strings.ToLower(strings.TrimSuffix(header, ";base64"))
			}
		} else {
			return nil, "", fmt.Errorf("%w: 仅支持 base64 编码的 data URL", domain.ErrInvalidInput)
		}
	}
	raw = strings.Map(func(r rune) rune {
		switch r {
		case '\n', '\r', ' ', '\t':
			return -1
		default:
			return r
		}
	}, raw)
	payload, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		if payload, err = base64.RawStdEncoding.DecodeString(raw); err != nil {
			return nil, "", fmt.Errorf("%w: base64 解码失败", domain.ErrInvalidInput)
		}
	}
	if len(payload) == 0 {
		return nil, "", fmt.Errorf("%w: 图片内容为空", domain.ErrInvalidInput)
	}
	if len(payload) > domain.AgentMaxImageBytes {
		return nil, "", fmt.Errorf("%w: 单张图片不能超过 %d MB", domain.ErrInvalidInput, domain.AgentMaxImageBytes>>20)
	}
	sniffed := detectAgentImageMimeType(payload)
	if sniffed == "" {
		return nil, "", fmt.Errorf("%w: 无法识别图片格式", domain.ErrInvalidInput)
	}
	if declared != "" && declared != sniffed {
		return nil, "", fmt.Errorf("%w: 声明类型 %s 与实际内容 %s 不一致", domain.ErrInvalidInput, declared, sniffed)
	}
	return payload, sniffed, nil
}

// detectAgentImageMimeType 用文件头识别图片类型，避免信任客户端声明。
func detectAgentImageMimeType(payload []byte) string {
	switch {
	case len(payload) >= 8 && bytes.Equal(payload[:8], []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}):
		return "image/png"
	case len(payload) >= 3 && payload[0] == 0xff && payload[1] == 0xd8 && payload[2] == 0xff:
		return "image/jpeg"
	case len(payload) >= 6 && (bytes.Equal(payload[:6], []byte("GIF87a")) || bytes.Equal(payload[:6], []byte("GIF89a"))):
		return "image/gif"
	case len(payload) >= 12 && bytes.Equal(payload[:4], []byte("RIFF")) && bytes.Equal(payload[8:12], []byte("WEBP")):
		return "image/webp"
	default:
		return ""
	}
}

func agentImageDisplayName(raw string, index int, extension string) string {
	name := strings.TrimSpace(raw)
	if name != "" {
		name = filepath.Base(name)
	}
	if name == "" || name == "." || name == "/" {
		name = fmt.Sprintf("image-%d.%s", index+1, extension)
	}
	return truncateRunes(name, 120)
}

func newAgentUploadFilename(extension string) (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("generate upload filename: %w", err)
	}
	hexed := hex.EncodeToString(buf[:])
	return fmt.Sprintf("%s-%s-%s-%s-%s.%s", hexed[0:8], hexed[8:12], hexed[12:16], hexed[16:20], hexed[20:32], extension), nil
}

// OpenAgentUpload 按当前登录用户的归属打开上传图片。
func (s *AgentConversationService) OpenAgentUpload(ctx context.Context, auth CurrentAuth, filename string) ([]byte, string, error) {
	if !auth.Authenticated || auth.User.ID < 1 {
		return nil, "", domain.ErrInvalidInput
	}
	return s.openAgentUploadFile(auth.User.ID, filename)
}

// openAgentUploadFile 按归属打开上传图片，严格校验文件名形态与用户目录。
func (s *AgentConversationService) openAgentUploadFile(userID int64, filename string) ([]byte, string, error) {
	if userID < 1 {
		return nil, "", domain.ErrInvalidInput
	}
	name := strings.TrimSpace(filename)
	if !agentUploadFilenamePattern.MatchString(name) {
		return nil, "", domain.ErrNotFound
	}
	path := filepath.Join(s.agentUploadUserDir(userID), name)
	if !strings.HasPrefix(path, s.agentUploadUserDir(userID)+string(os.PathSeparator)) {
		return nil, "", domain.ErrNotFound
	}
	file, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, "", domain.ErrNotFound
		}
		return nil, "", err
	}
	defer file.Close()
	payload, err := io.ReadAll(io.LimitReader(file, domain.AgentMaxImageBytes+1))
	if err != nil {
		return nil, "", err
	}
	mimeType := detectAgentImageMimeType(payload)
	if mimeType == "" {
		return nil, "", fmt.Errorf("%w: 无法识别图片格式", domain.ErrInvalidInput)
	}
	return payload, mimeType, nil
}

// decodeAgentImageRefs 兼容 JSONB 反序列化后的 []any 与结构化切片。
func decodeAgentImageRefs(raw any) []domain.AgentImageRef {
	switch typed := raw.(type) {
	case []domain.AgentImageRef:
		return typed
	case []any:
		refs := make([]domain.AgentImageRef, 0, len(typed))
		for _, item := range typed {
			fields, ok := item.(map[string]any)
			if !ok {
				continue
			}
			ref := domain.AgentImageRef{}
			if value, ok := fields["name"].(string); ok {
				ref.Name = value
			}
			if value, ok := fields["mime_type"].(string); ok {
				ref.MimeType = value
			}
			if value, ok := fields["url"].(string); ok {
				ref.URL = value
			}
			if value, ok := fields["size_bytes"].(float64); ok {
				ref.SizeBytes = int64(value)
			}
			if ref.URL != "" {
				refs = append(refs, ref)
			}
		}
		return refs
	default:
		return nil
	}
}

// loadAgentImagesForPi 从消息元数据中的图片引用读取文件并转换为 Pi 输入。
func (s *AgentConversationService) loadAgentImagesForPi(ctx context.Context, userID int64, payload domain.AgentJSON) []AgentPiImageInput {
	if len(payload) == 0 {
		return nil
	}
	raw, ok := payload["images"]
	if !ok || raw == nil {
		return nil
	}
	refs := decodeAgentImageRefs(raw)
	if len(refs) == 0 {
		return nil
	}
	output := make([]AgentPiImageInput, 0, len(refs))
	for _, ref := range refs {
		name := strings.TrimPrefix(ref.URL, "/api/v1/agent/uploads/")
		payloadBytes, mimeType, err := s.openAgentUploadFile(userID, name)
		if err != nil {
			continue
		}
		if ref.MimeType != "" {
			mimeType = ref.MimeType
		}
		output = append(output, AgentPiImageInput{
			Data:     base64.StdEncoding.EncodeToString(payloadBytes),
			MimeType: mimeType,
			Name:     ref.Name,
		})
	}
	return output
}
