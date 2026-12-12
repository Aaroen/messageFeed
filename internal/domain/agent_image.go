package domain

// AgentImageInput 是前端提交的单张图片载荷；Data 支持纯 base64 或 data URL。
type AgentImageInput struct {
	Data     string `json:"data"`
	MimeType string `json:"mime_type"`
	Name     string `json:"name,omitempty"`
}

// AgentImageRef 是持久化到消息元数据中的轻量图片引用。
type AgentImageRef struct {
	Name      string `json:"name"`
	MimeType  string `json:"mime_type"`
	SizeBytes int64  `json:"size_bytes"`
	URL       string `json:"url"`
}

const (
	// AgentMaxImagesPerMessage 限制单条消息可携带的图片数量。
	AgentMaxImagesPerMessage = 4
	// AgentMaxImageBytes 限制单张图片解码后的字节上限。
	AgentMaxImageBytes = 5 << 20
)

// AgentImageExtension 返回允许的 MIME 类型对应的文件扩展名。
func AgentImageExtension(mimeType string) (string, bool) {
	switch mimeType {
	case "image/png":
		return "png", true
	case "image/jpeg":
		return "jpg", true
	case "image/webp":
		return "webp", true
	case "image/gif":
		return "gif", true
	default:
		return "", false
	}
}
