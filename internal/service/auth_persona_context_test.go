package service

import (
	"strings"
	"testing"
)

func TestBuildUserPromptContextIncludesPersona(test *testing.T) {
	ctx := UserContextResult{
		User: AuthUserResponse{ID: 1, Username: "aroen", DisplayName: "阿仁"},
		Profile: UserProfileResponse{
			Language:   "zh-CN",
			TimeZone:   "Asia/Shanghai",
			ReplyStyle: "markdown",
			AgentNotes: "你是技术情报助理，先给结论再给依据。",
		},
		DataScope: UserDataScopeResponse{UserID: 1},
	}
	text := buildUserPromptContext(ctx)
	for _, want := range []string{"回复风格：markdown", "用户备注：你是技术情报助理，先给结论再给依据。"} {
		if !strings.Contains(text, want) {
			test.Fatalf("用户上下文缺少 %q，实际内容：%s", want, text)
		}
	}
	if !strings.Contains(text, "数据边界：只能读取和操作 user_id=1 的数据。") {
		test.Fatalf("用户上下文缺少数据边界声明：%s", text)
	}
}
