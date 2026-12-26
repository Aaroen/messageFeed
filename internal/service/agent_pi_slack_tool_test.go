package service

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"messagefeed/internal/notifier"
)

type fakeSlackOperator struct {
	mu sync.Mutex

	posts     []notifier.SlackMessage
	postUsers []int64
	updates   []notifier.SlackUpdateMessage
	deletes   [][2]string
	reactions []string
	uploads   []notifier.SlackFileUpload

	channels []notifier.SlackChannelInfo
	history  []notifier.SlackHistoryMessage
	replies  []notifier.SlackHistoryMessage

	postResult   notifier.SlackSendResult
	updateResult notifier.SlackSendResult
	uploadResult notifier.SlackFileUploadResult
	err          error

	historyLimit  int
	historyOldest string
	historyLatest string
	repliesLimit  int
	listTypes     string
	listLimit     int
}

func (f *fakeSlackOperator) PostMessage(_ context.Context, userID int64, message notifier.SlackMessage) (notifier.SlackSendResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.posts = append(f.posts, message)
	f.postUsers = append(f.postUsers, userID)
	if f.err != nil {
		return notifier.SlackSendResult{}, f.err
	}
	result := f.postResult
	if result.TS == "" {
		result.TS = "1700000000.000900"
	}
	if result.Channel == "" {
		result.Channel = message.Channel
	}
	return result, nil
}

func (f *fakeSlackOperator) UpdateMessage(_ context.Context, userID int64, message notifier.SlackUpdateMessage) (notifier.SlackSendResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updates = append(f.updates, message)
	if f.err != nil {
		return notifier.SlackSendResult{}, f.err
	}
	result := f.updateResult
	if result.Channel == "" {
		result.Channel = message.Channel
	}
	if result.TS == "" {
		result.TS = message.TS
	}
	return result, nil
}

func (f *fakeSlackOperator) DeleteMessage(_ context.Context, userID int64, channel, ts string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deletes = append(f.deletes, [2]string{channel, ts})
	return f.err
}

func (f *fakeSlackOperator) AddReaction(_ context.Context, userID int64, channel, ts, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reactions = append(f.reactions, channel+"|"+ts+"|"+name)
	return f.err
}

func (f *fakeSlackOperator) ListChannels(_ context.Context, userID int64, types string, limit int) ([]notifier.SlackChannelInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listTypes = types
	f.listLimit = limit
	if f.err != nil {
		return nil, f.err
	}
	return f.channels, nil
}

func (f *fakeSlackOperator) GetChannelHistory(_ context.Context, userID int64, channel string, limit int, oldest, latest string) ([]notifier.SlackHistoryMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.historyLimit = limit
	f.historyOldest = oldest
	f.historyLatest = latest
	if f.err != nil {
		return nil, f.err
	}
	return f.history, nil
}

func (f *fakeSlackOperator) GetThreadReplies(_ context.Context, userID int64, channel, ts string, limit int) ([]notifier.SlackHistoryMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.repliesLimit = limit
	if f.err != nil {
		return nil, f.err
	}
	return f.replies, nil
}

func (f *fakeSlackOperator) UploadFile(_ context.Context, userID int64, upload notifier.SlackFileUpload) (notifier.SlackFileUploadResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.uploads = append(f.uploads, upload)
	if f.err != nil {
		return notifier.SlackFileUploadResult{}, f.err
	}
	return f.uploadResult, nil
}

func newSlackManageTestService(operator AgentSlackOperator, opts ...AgentConversationServiceOption) *AgentConversationService {
	options := []AgentConversationServiceOption{
		WithAgentConversationOwnerChecker(ownerCheckerFor(1)),
		WithAgentConversationSlackSender(operator),
	}
	options = append(options, opts...)
	return NewAgentConversationService(nil, options...)
}

func executeSlackManageForTest(t *testing.T, svc *AgentConversationService, args string) ExecuteInternalToolResult {
	t.Helper()
	res, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID:          1,
		SessionID:       11,
		TurnID:          22,
		ControllerRunID: 33,
		CallID:          "call_slack_manage",
		Tool:            PiToolSlackManage,
		Arguments:       json.RawMessage(args),
	})
	if err != nil {
		t.Fatalf("ExecuteInternalTool error: %v", err)
	}
	return res
}

func TestExecuteSlackManagePostBlocksAndChannelResolution(t *testing.T) {
	operator := &fakeSlackOperator{}
	svc := newSlackManageTestService(operator, WithAgentConversationSlackDefaultChannel("C_DEFAULT"))

	res := executeSlackManageForTest(t, svc, `{
		"action":"post",
		"text":"**Report**",
		"blocks":[{"type":"table"},{"type":"data_visualization"}]
	}`)
	if !res.OK || res.Capability != "slack.manage" || res.Tool != PiToolSlackManage {
		t.Fatalf("unexpected result: %+v", res)
	}
	if len(operator.posts) != 1 {
		t.Fatalf("expected 1 slack post, got %d", len(operator.posts))
	}
	post := operator.posts[0]
	if post.Channel != "C_DEFAULT" || post.Text != "**Report**" || len(post.Blocks) != 2 {
		t.Fatalf("unexpected slack post: %+v", post)
	}
	if res.StructuredContent["channel"] != "C_DEFAULT" || res.StructuredContent["ts"] != "1700000000.000900" {
		t.Fatalf("unexpected structured content: %#v", res.StructuredContent)
	}

	resolver := &fakeSlackOperator{}
	svcRecent := newSlackManageTestService(resolver, WithAgentConversationSlackChannelResolver(func(context.Context, int64) (string, error) {
		return "D_RECENT", nil
	}))
	res = executeSlackManageForTest(t, svcRecent, `{"action":"post","channel":"","thread_ts":"170.1","text":"hello"}`)
	if !res.OK || len(resolver.posts) != 1 || resolver.posts[0].Channel != "D_RECENT" || resolver.posts[0].ThreadTS != "170.1" {
		t.Fatalf("unexpected recent channel post result=%+v posts=%+v", res, resolver.posts)
	}
}

func TestExecuteSlackManageUpdateDeleteReactListHistoryThreadUpload(t *testing.T) {
	operator := &fakeSlackOperator{
		channels: []notifier.SlackChannelInfo{
			{ID: "C1", Name: "general", IsChannel: true, IsMember: true, NumMembers: 8},
			{ID: "D1", IsIM: true, User: "U1"},
		},
		history: []notifier.SlackHistoryMessage{
			{Type: "message", User: "U1", Text: "hello history", TS: "170.10", ThreadTS: "170.9", ReplyCount: 2},
		},
		replies: []notifier.SlackHistoryMessage{
			{Type: "message", User: "U2", Text: "reply body", TS: "170.11"},
		},
		uploadResult: notifier.SlackFileUploadResult{
			FileID: "F123", Title: "Report", Filename: "report.csv", Channel: "C1", ThreadTS: "170.10", TS: "170.12",
		},
	}
	svc := newSlackManageTestService(operator)

	cases := []struct {
		name     string
		args     string
		wantOK   bool
		contains string
	}{
		{
			name:     "update",
			args:     `{"action":"update","channel":"C1","ts":"170.10","text":"new text"}`,
			wantOK:   true,
			contains: "已更新 Slack 消息",
		},
		{
			name:     "delete",
			args:     `{"action":"delete","channel":"C1","ts":"170.10"}`,
			wantOK:   true,
			contains: "已删除 Slack 消息",
		},
		{
			name:     "react",
			args:     `{"action":"react","channel":"C1","ts":"170.10","emoji":":white_check_mark:"}`,
			wantOK:   true,
			contains: "white_check_mark",
		},
		{
			name:     "channels",
			args:     `{"action":"channels","types":"public_channel,im","limit":30}`,
			wantOK:   true,
			contains: "C1",
		},
		{
			name:     "history",
			args:     `{"action":"history","channel":"C1","limit":10,"oldest":"100.1","latest":"200.2"}`,
			wantOK:   true,
			contains: "hello history",
		},
		{
			name:     "thread",
			args:     `{"action":"thread","channel":"C1","ts":"170.10","limit":5}`,
			wantOK:   true,
			contains: "reply body",
		},
		{
			name:     "upload_text",
			args:     `{"action":"upload_text","channel":"C1","filename":"report.csv","title":"Report","content":"a,b\n1,2","thread_ts":"170.10","initial_comment":"请查收"}`,
			wantOK:   true,
			contains: "F123",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := executeSlackManageForTest(t, svc, tc.args)
			if res.OK != tc.wantOK || !strings.Contains(res.Content, tc.contains) {
				t.Fatalf("unexpected result: %+v", res)
			}
		})
	}

	if len(operator.updates) != 1 || operator.updates[0].Channel != "C1" || operator.updates[0].TS != "170.10" || operator.updates[0].Text != "new text" {
		t.Fatalf("unexpected updates: %+v", operator.updates)
	}
	if len(operator.deletes) != 1 || operator.deletes[0] != [2]string{"C1", "170.10"} {
		t.Fatalf("unexpected deletes: %+v", operator.deletes)
	}
	if len(operator.reactions) != 1 || operator.reactions[0] != "C1|170.10|white_check_mark" {
		t.Fatalf("unexpected reactions: %+v", operator.reactions)
	}
	if operator.listTypes != "public_channel,im" || operator.listLimit != 30 {
		t.Fatalf("unexpected list args: types=%q limit=%d", operator.listTypes, operator.listLimit)
	}
	if operator.historyLimit != 10 || operator.historyOldest != "100.1" || operator.historyLatest != "200.2" {
		t.Fatalf("unexpected history args: limit=%d oldest=%q latest=%q", operator.historyLimit, operator.historyOldest, operator.historyLatest)
	}
	if operator.repliesLimit != 5 {
		t.Fatalf("unexpected replies limit: %d", operator.repliesLimit)
	}
	if len(operator.uploads) != 1 {
		t.Fatalf("expected 1 upload, got %d", len(operator.uploads))
	}
	upload := operator.uploads[0]
	if upload.Filename != "report.csv" || upload.Title != "Report" || string(upload.Content) != "a,b\n1,2" || upload.Channel != "C1" || upload.ThreadTS != "170.10" || upload.InitialComment != "请查收" {
		t.Fatalf("unexpected upload: %+v", upload)
	}
}

func TestExecuteSlackManageValidationAndMissingScopeHint(t *testing.T) {
	operator := &fakeSlackOperator{}
	svc := newSlackManageTestService(operator, WithAgentConversationSlackDefaultChannel("C_DEFAULT"))

	if res := executeSlackManageForTest(t, svc, `{"action":""}`); res.OK || !strings.Contains(res.Content, "action") {
		t.Fatalf("expected missing action error, got %+v", res)
	}
	if res := executeSlackManageForTest(t, svc, `{"action":"unknown"}`); res.OK {
		t.Fatalf("expected unsupported action error, got %+v", res)
	}
	if res := executeSlackManageForTest(t, svc, `{"action":"post"}`); res.OK || !strings.Contains(res.Content, "text or blocks") {
		t.Fatalf("expected empty post error, got %+v", res)
	}
	if res := executeSlackManageForTest(t, svc, `{"action":"update","channel":"C1","ts":"1"}`); res.OK {
		t.Fatalf("expected update text/blocks error, got %+v", res)
	}
	if res := executeSlackManageForTest(t, svc, `{"action":"upload_text","channel":"C1","filename":"big.txt","content":"`+strings.Repeat("a", slackUploadTextMaxBytes+1)+`"}`); res.OK || !strings.Contains(res.Content, "2MB") {
		t.Fatalf("expected upload size error, got %+v", res)
	}
	if len(operator.uploads) != 0 {
		t.Fatalf("oversized upload should not reach slack: %+v", operator.uploads)
	}

	operator.err = errors.New("slack chat.postMessage failed: missing_scope (needed: chat:write)")
	res := executeSlackManageForTest(t, svc, `{"action":"post","text":"hello"}`)
	if res.OK || res.Error == "" {
		t.Fatalf("expected missing_scope failure, got %+v", res)
	}
	for _, want := range []string{
		"missing_scope", "Slack App", "chat:write", "reactions:write", "files:write",
		"channels:read", "channels:history", "im:history", "重新安装应用",
	} {
		if !strings.Contains(res.Content, want) {
			t.Fatalf("missing_scope content missing %q: %s", want, res.Content)
		}
	}
}

func TestSlackManageRegistrationAndUnavailableSender(t *testing.T) {
	mapping, ok := resolvePhase1PiToolCapability(PiToolSlackManage)
	if !ok || mapping.CapabilityKey != "slack.manage" {
		t.Fatalf("slack_manage mapping = %+v ok=%v", mapping, ok)
	}
	interactive := piInteractiveToolsForWebSearchMode("", false, false)
	if !containsString(interactive, PiToolSlackManage) {
		t.Fatalf("interactive tools missing %s: %#v", PiToolSlackManage, interactive)
	}
	for _, untrusted := range []bool{false, true} {
		proactive := proactivePiEnabledTools(untrusted)
		if !containsString(proactive, PiToolSlackManage) {
			t.Fatalf("proactive tools untrusted=%v missing %s: %#v", untrusted, PiToolSlackManage, proactive)
		}
	}

	svc := NewAgentConversationService(nil, WithAgentConversationOwnerChecker(ownerCheckerFor(1)))
	res := executeSlackManageForTest(t, svc, `{"action":"channels"}`)
	if res.OK || !strings.Contains(res.Content, "尚未配置") {
		t.Fatalf("expected unconfigured error, got %+v", res)
	}

	legacySvc := NewAgentConversationService(nil,
		WithAgentConversationOwnerChecker(ownerCheckerFor(1)),
		WithAgentConversationSlackSender(&fakeSlackSender{}),
	)
	res = executeSlackManageForTest(t, legacySvc, `{"action":"channels"}`)
	if res.OK || !strings.Contains(res.Content, "完整 Web API") {
		t.Fatalf("expected legacy sender error, got %+v", res)
	}
}

var _ AgentSlackOperator = (*fakeSlackOperator)(nil)

func slackTestPNG() []byte {
	return []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d, 'I', 'H', 'D', 'R'}
}

func writeSlackTestUpload(t *testing.T, uploadDir string, userID int64, name string, payload []byte) string {
	t.Helper()
	userDir := filepath.Join(uploadDir, "u"+strconv.FormatInt(userID, 10))
	if err := os.MkdirAll(userDir, 0o750); err != nil {
		t.Fatalf("create upload dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(userDir, name), payload, 0o640); err != nil {
		t.Fatalf("write upload file: %v", err)
	}
	return userDir
}

func TestExecuteSlackManageUploadImageSuccess(t *testing.T) {
	uploadDir := t.TempDir()
	imageID := "11111111-2222-3333-4444-555555555555.png"
	writeSlackTestUpload(t, uploadDir, 1, imageID, slackTestPNG())
	writeSlackTestUpload(t, uploadDir, 1, "chart.png", slackTestPNG())

	operator := &fakeSlackOperator{
		uploadResult: notifier.SlackFileUploadResult{
			FileID: "FIMG", Title: "Chart", Filename: "chart.png", Channel: "C1", TS: "170.20",
		},
	}
	svc := newSlackManageTestService(operator, WithAgentConversationUploadDir(uploadDir))

	res := executeSlackManageForTest(t, svc, `{"action":"upload_image","channel":"C1","image_id":"/api/v1/agent/uploads/`+imageID+`","title":"Chart","initial_comment":"看这张图"}`)
	if !res.OK || !strings.Contains(res.Content, "FIMG") {
		t.Fatalf("unexpected image upload result: %+v", res)
	}
	if res.StructuredContent["file_id"] != "FIMG" {
		t.Fatalf("unexpected structured content: %#v", res.StructuredContent)
	}

	res = executeSlackManageForTest(t, svc, `{"action":"upload_image","channel":"C1","file_path":"chart.png","filename":"chart"}`)
	if !res.OK {
		t.Fatalf("unexpected file_path upload result: %+v", res)
	}

	if len(operator.uploads) != 2 {
		t.Fatalf("expected 2 uploads, got %d", len(operator.uploads))
	}
	first := operator.uploads[0]
	if first.Filename != imageID || first.Title != "Chart" || first.InitialComment != "看这张图" || first.Channel != "C1" {
		t.Fatalf("unexpected first upload: %+v", first)
	}
	if string(first.Content) != string(slackTestPNG()) {
		t.Fatalf("unexpected first upload payload length: %d", len(first.Content))
	}
	second := operator.uploads[1]
	if second.Filename != "chart.png" {
		t.Fatalf("expected filename fallback to chart.png, got %q", second.Filename)
	}
}

func TestExecuteSlackManageUploadImageRejectsUnsafePaths(t *testing.T) {
	uploadDir := t.TempDir()
	otherImage := "99999999-2222-3333-4444-555555555555.png"
	writeSlackTestUpload(t, uploadDir, 2, otherImage, slackTestPNG())
	writeSlackTestUpload(t, uploadDir, 2, "secret.png", slackTestPNG())

	operator := &fakeSlackOperator{}
	svc := newSlackManageTestService(operator, WithAgentConversationUploadDir(uploadDir))

	cases := []struct {
		name     string
		args     string
		contains string
	}{
		{name: "parent traversal", args: `{"action":"upload_image","channel":"C1","file_path":"../u2/secret.png"}`, contains: ".."},
		{name: "absolute path", args: `{"action":"upload_image","channel":"C1","file_path":"/etc/passwd"}`, contains: "相对路径"},
		{name: "remote url", args: `{"action":"upload_image","channel":"C1","file_path":"https://example.com/a.png"}`, contains: "远程 URL"},
		{name: "image_id url", args: `{"action":"upload_image","channel":"C1","image_id":"http://127.0.0.1/a.png"}`, contains: "远程 URL"},
		{name: "image_id traversal", args: `{"action":"upload_image","channel":"C1","image_id":"../u2/` + otherImage + `"}`, contains: "image_id"},
		{name: "cross user image_id", args: `{"action":"upload_image","channel":"C1","image_id":"` + otherImage + `"}`, contains: "image_id"},
		{name: "cross user file_path", args: `{"action":"upload_image","channel":"C1","file_path":"u2/secret.png"}`, contains: "file_path"},
		{name: "missing source", args: `{"action":"upload_image","channel":"C1"}`, contains: "image_id"},
		{name: "both sources", args: `{"action":"upload_image","channel":"C1","image_id":"` + otherImage + `","file_path":"a.png"}`, contains: "只能提供一个"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := executeSlackManageForTest(t, svc, tc.args)
			if res.OK || !strings.Contains(res.Content, tc.contains) {
				t.Fatalf("expected rejection containing %q, got %+v", tc.contains, res)
			}
		})
	}
	if len(operator.uploads) != 0 {
		t.Fatalf("unsafe image requests must not reach slack: %+v", operator.uploads)
	}
}

func TestExecuteSlackManageUploadImageRejectsNonImageAndOversize(t *testing.T) {
	uploadDir := t.TempDir()
	writeSlackTestUpload(t, uploadDir, 1, "note.txt", []byte("hello plain text"))
	writeSlackTestUpload(t, uploadDir, 1, "huge.png", append(slackTestPNG(), make([]byte, slackUploadImageMaxBytes)...))

	operator := &fakeSlackOperator{}
	svc := newSlackManageTestService(operator, WithAgentConversationUploadDir(uploadDir))

	res := executeSlackManageForTest(t, svc, `{"action":"upload_image","channel":"C1","file_path":"note.txt"}`)
	if res.OK || !strings.Contains(res.Content, "不是图片") {
		t.Fatalf("expected non-image rejection, got %+v", res)
	}
	res = executeSlackManageForTest(t, svc, `{"action":"upload_image","channel":"C1","file_path":"huge.png"}`)
	if res.OK || !strings.Contains(res.Content, "10MB") {
		t.Fatalf("expected oversize rejection, got %+v", res)
	}
	if len(operator.uploads) != 0 {
		t.Fatalf("invalid images must not reach slack: %+v", operator.uploads)
	}
}

func TestExecuteSlackManageUploadImageMissingScopeHint(t *testing.T) {
	uploadDir := t.TempDir()
	writeSlackTestUpload(t, uploadDir, 1, "chart.png", slackTestPNG())

	operator := &fakeSlackOperator{err: errors.New("slack files.completeUploadExternal failed: missing_scope (needed: files:write)")}
	svc := newSlackManageTestService(operator, WithAgentConversationUploadDir(uploadDir))

	res := executeSlackManageForTest(t, svc, `{"action":"upload_image","channel":"C1","file_path":"chart.png"}`)
	if res.OK || res.Error == "" {
		t.Fatalf("expected missing_scope failure, got %+v", res)
	}
	for _, want := range []string{"missing_scope", "files:write", "Slack App", "Reinstall to Workspace"} {
		if !strings.Contains(res.Content, want) {
			t.Fatalf("missing_scope content missing %q: %s", want, res.Content)
		}
	}
}

type fakePerUserSlackOperator struct {
	*fakeSlackOperator
	enabledUsers   map[int64]bool
	defaultChannel map[int64]string
}

func (f *fakePerUserSlackOperator) HasEnabledUserSlackConfig(_ context.Context, userID int64) (bool, error) {
	return f.enabledUsers[userID], nil
}

func (f *fakePerUserSlackOperator) DefaultChannelForUser(_ context.Context, userID int64) (string, error) {
	return f.defaultChannel[userID], nil
}

func TestExecuteSlackManageAndNotificationAllowMemberWithOwnSlackApp(t *testing.T) {
	op := &fakePerUserSlackOperator{
		fakeSlackOperator: &fakeSlackOperator{},
		enabledUsers:      map[int64]bool{2: true},
		defaultChannel:    map[int64]string{2: "C_USER2_DEFAULT"},
	}
	repo := newFakeAgentConversationRepository()
	svc := NewAgentConversationService(
		repo,
		WithAgentConversationOwnerChecker(ownerCheckerFor(1)),
		WithAgentConversationSlackSender(op),
		WithAgentConversationSlackDefaultChannel("C_GLOBAL_OWNER"),
	)

	// 普通用户 2 拥有个人独立 Slack App（无外部账号绑定）：允许操作其工作区任意显式频道及个人默认频道。
	resExplicit, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID:    2,
		Tool:      PiToolSlackManage,
		Arguments: json.RawMessage(`{"action":"post","channel":"C_USER2_ANY","text":"hello any channel"}`),
	})
	if err != nil || !resExplicit.OK {
		t.Fatalf("member with own slack app explicit channel failed: res=%+v err=%v", resExplicit, err)
	}
	resDefault, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID:    2,
		Tool:      PiToolSlackManage,
		Arguments: json.RawMessage(`{"action":"post","text":"hello default channel"}`),
	})
	if err != nil || !resDefault.OK {
		t.Fatalf("member with own slack app default channel failed: res=%+v err=%v", resDefault, err)
	}
	resNotify, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID:    2,
		Tool:      PiToolNotificationSend,
		Arguments: json.RawMessage(`{"channel":"slack","target":"C_USER2_ALERT","message":"alert"}`),
	})
	if err != nil || !resNotify.OK {
		t.Fatalf("member with own slack app notification_send failed: res=%+v err=%v", resNotify, err)
	}
	if len(op.posts) != 3 || op.posts[0].Channel != "C_USER2_ANY" || op.posts[1].Channel != "C_USER2_DEFAULT" || op.posts[2].Channel != "C_USER2_ALERT" {
		t.Fatalf("unexpected member posts: %+v", op.posts)
	}
	for i, uid := range op.postUsers {
		if uid != 2 {
			t.Fatalf("post %d used userID=%d, want 2", i, uid)
		}
	}

	// 普通用户 3 未配置个人独立 Slack App 且无绑定：仍被严格拒绝，绝不回退全局频道。
	resBlocked, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID:    3,
		Tool:      PiToolSlackManage,
		Arguments: json.RawMessage(`{"action":"post","channel":"C_GLOBAL_OWNER","text":"blocked"}`),
	})
	if err != nil || resBlocked.OK {
		t.Fatalf("member without own slack app must remain blocked: res=%+v err=%v", resBlocked, err)
	}
	if len(op.posts) != 3 {
		t.Fatalf("blocked user must not send posts, count=%d", len(op.posts))
	}
}
