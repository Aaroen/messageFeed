package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"messagefeed/internal/domain"

	"github.com/mmcdole/gofeed"
	"golang.org/x/net/html"
)

const xSourcePrefix = "https://x.com/"

var xAccountName = regexp.MustCompile(`^[a-z0-9_]{1,15}$`)
var xListIDPattern = regexp.MustCompile(`^[0-9]{1,24}$`)
var xPostPath = regexp.MustCompile(`^/(?:[A-Za-z0-9_]{1,15}/status|i/web/status|i/status)/([0-9]{1,24})/?$`)

type XWriteResult struct {
	OK             bool   `json:"ok"`
	Action         string `json:"action"`
	Handle         string `json:"handle"`
	UserID         string `json:"user_id"`
	ListID         string `json:"list_id,omitempty"`
	Following      bool   `json:"following,omitempty"`
	DailyRemaining int    `json:"daily_remaining"`
	Error          string `json:"error,omitempty"`
}

var ErrXAuthorization = errors.New("请在订阅管理中授权 X 账号")
var ErrXInputFocus = errors.New("请先选中 X 登录窗口中的输入框")

type XConnector struct {
	BrowserEndpoints map[int64]*url.URL
	client           *http.Client
	bridge           map[int64]xBridgeBinding
	writeTokens      map[int64]string
}

type xBridgeBinding struct {
	URL       string `json:"url"`
	ReadToken string `json:"read_token"`
	endpoint  *url.URL
}

type XConnectionStatus struct {
	Connected bool   `json:"connected"`
	Mode      string `json:"mode"`
	Handle    string `json:"handle,omitempty"`
}

func (connection *XConnector) ConfigureBridge(bindings, writeTokens string) error {
	if strings.TrimSpace(bindings) == "" && strings.TrimSpace(writeTokens) == "" {
		return nil
	}
	if err := json.Unmarshal([]byte(bindings), &connection.bridge); err != nil || len(connection.bridge) == 0 {
		return errors.New("X_BRIDGE_BINDINGS 的配置无效")
	}
	if strings.TrimSpace(writeTokens) != "" {
		if err := json.Unmarshal([]byte(writeTokens), &connection.writeTokens); err != nil || len(connection.writeTokens) != len(connection.bridge) {
			return errors.New("X_BRIDGE_WRITE_TOKENS 的配置无效")
		}
	}
	hosts, tokens := map[string]bool{}, map[string]bool{}
	for userID, binding := range connection.bridge {
		endpoint, err := url.Parse(binding.URL)
		if err != nil || userID < 1 || endpoint.Scheme != "http" || endpoint.Hostname() == "" || endpoint.User != nil || endpoint.Path != "" || endpoint.RawQuery != "" || endpoint.ForceQuery || endpoint.Fragment != "" {
			return fmt.Errorf("用户 %d 的 X Bridge 地址无效", userID)
		}
		host := strings.ToLower(strings.TrimSuffix(endpoint.Hostname(), "."))
		if hosts[host] || !validXCredential(binding.ReadToken) || len(binding.ReadToken) < 32 || tokens[binding.ReadToken] {
			return errors.New("每个用户必须使用独立的 X Bridge 地址和令牌")
		}
		hosts[host], tokens[binding.ReadToken] = true, true
		if connection.writeTokens != nil {
			token := connection.writeTokens[userID]
			if !validXCredential(token) || len(token) < 32 || tokens[token] {
				return errors.New("每个用户必须使用独立的 X Bridge 读取与写入令牌")
			}
			tokens[token] = true
		}
		binding.endpoint = endpoint
		connection.bridge[userID] = binding
	}
	return nil
}

func validXCredential(value string) bool {
	return value != "" && len(value) <= 512 && strings.IndexFunc(value, func(char rune) bool {
		return char < 33 || char > 126 || char == ';' || char == ','
	}) < 0
}

func (connection *XConnector) hasBridge() bool {
	return connection != nil && len(connection.bridge) > 0
}

func (connection *XConnector) Lightweight(userID int64) bool {
	return connection.hasBridge() && connection.bridge[userID].endpoint != nil
}

func NewXConnector(bindings string) (*XConnector, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	connection := &XConnector{BrowserEndpoints: make(map[int64]*url.URL), client: &http.Client{
		Transport: transport, Timeout: 40 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	if strings.TrimSpace(bindings) == "" {
		return connection, nil
	}
	var endpoints map[int64]string
	if err := json.Unmarshal([]byte(bindings), &endpoints); err != nil {
		return nil, errors.New("X_BROWSER_BINDINGS 的 JSON 格式无效")
	}
	hosts := make(map[string]bool, len(endpoints))
	for userID, address := range endpoints {
		endpoint, err := url.Parse(address)
		if err != nil || userID < 1 || endpoint.Scheme != "http" || endpoint.Hostname() == "" ||
			endpoint.User != nil || endpoint.Path != "" || endpoint.RawQuery != "" || endpoint.ForceQuery || endpoint.Fragment != "" {
			return nil, fmt.Errorf("用户 %d 的 X 浏览器地址无效", userID)
		}
		host := strings.ToLower(strings.TrimSuffix(endpoint.Hostname(), "."))
		if hosts[host] {
			return nil, errors.New("每个用户必须使用独立的 X 浏览器实例")
		}
		hosts[host] = true
		connection.BrowserEndpoints[userID] = endpoint
	}
	return connection, nil
}

func (connection *XConnector) Connected(ctx context.Context, userID int64) (bool, error) {
	status, err := connection.Status(ctx, userID)
	return status.Connected, err
}

func (connection *XConnector) Status(ctx context.Context, userID int64) (XConnectionStatus, error) {
	body, err := connection.request(ctx, userID, http.MethodGet, "/status", nil)
	if err != nil {
		return XConnectionStatus{}, err
	}
	var status XConnectionStatus
	err = json.Unmarshal(body, &status)
	status.Mode = "browser"
	if connection.Lightweight(userID) {
		status.Mode = "lightweight"
	}
	return status, err
}

func (connection *XConnector) SaveCredentials(ctx context.Context, userID int64, authToken, csrfToken string) (XConnectionStatus, error) {
	if !connection.Lightweight(userID) {
		return XConnectionStatus{}, fmt.Errorf("%w: 当前 X 连接模式不支持会话凭据", domain.ErrInvalidInput)
	}
	if !validXCredential(authToken) || !validXCredential(csrfToken) {
		return XConnectionStatus{}, fmt.Errorf("%w: 请填写有效的 auth_token 和 ct0", domain.ErrInvalidInput)
	}
	body, err := json.Marshal(map[string]string{"auth_token": authToken, "ct0": csrfToken})
	if err != nil {
		return XConnectionStatus{}, err
	}
	data, err := connection.request(ctx, userID, http.MethodPut, "/credentials", bytes.NewReader(body))
	if err != nil {
		return XConnectionStatus{}, err
	}
	var status XConnectionStatus
	err = json.Unmarshal(data, &status)
	status.Mode = "lightweight"
	return status, err
}

func (connection *XConnector) InsertText(ctx context.Context, userID int64, text string) error {
	if connection.Lightweight(userID) {
		return fmt.Errorf("%w: 当前 X 连接模式不支持浏览器输入", domain.ErrInvalidInput)
	}
	if text == "" || utf8.RuneCountInString(text) > 1024 || strings.ContainsAny(text, "\r\n\x00") {
		return fmt.Errorf("%w: 请输入不超过 1024 个字符的单行文本", domain.ErrInvalidInput)
	}
	body, err := json.Marshal(map[string]string{"text": text})
	if err != nil {
		return err
	}
	_, err = connection.request(ctx, userID, http.MethodPost, "/input", bytes.NewReader(body))
	return err
}

func normalizeXHandle(raw string) (string, error) {
	handle := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(raw), "@"))
	if !xAccountName.MatchString(handle) || handle == "home" {
		return "", fmt.Errorf("%w: 请输入有效的 X 用户名", domain.ErrInvalidInput)
	}
	return handle, nil
}

func (connection *XConnector) postXWrite(ctx context.Context, userID int64, path string, payload map[string]string) (XWriteResult, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return XWriteResult{}, err
	}
	data, err := connection.request(ctx, userID, http.MethodPost, path, bytes.NewReader(body))
	if err != nil {
		return XWriteResult{}, err
	}
	var result XWriteResult
	if err := json.Unmarshal(data, &result); err != nil {
		return XWriteResult{}, errors.New("X 服务返回的写操作结果无法解析")
	}
	if !result.OK || result.UserID == "" || (payload["target_id"] != "" && result.UserID != payload["target_id"]) {
		return XWriteResult{}, errors.New("X 未确认写入操作")
	}
	return result, nil
}

func (connection *XConnector) resolveTarget(ctx context.Context, userID int64, handle string) (targetID, accountID string, err error) {
	data, err := connection.request(ctx, userID, http.MethodGet, "/x/user/"+handle, nil)
	if err != nil {
		return "", "", err
	}
	var result struct {
		TargetID  string `json:"user_id"`
		AccountID string `json:"account_id"`
	}
	if err := json.Unmarshal(data, &result); err != nil || !xListIDPattern.MatchString(result.TargetID) || !xListIDPattern.MatchString(result.AccountID) {
		return "", "", errors.New("X 未返回有效的绑定账号和目标账号")
	}
	return result.TargetID, result.AccountID, nil
}

func (connection *XConnector) FollowUser(ctx context.Context, userID int64, handle string) (XWriteResult, error) {
	normalized, err := normalizeXHandle(handle)
	if err != nil {
		return XWriteResult{}, err
	}
	return connection.postXWrite(ctx, userID, "/x/follow", map[string]string{"handle": normalized})
}

func (connection *XConnector) UnfollowUser(ctx context.Context, userID int64, handle string) (XWriteResult, error) {
	normalized, err := normalizeXHandle(handle)
	if err != nil {
		return XWriteResult{}, err
	}
	return connection.postXWrite(ctx, userID, "/x/unfollow", map[string]string{"handle": normalized})
}

func (connection *XConnector) AddListMember(ctx context.Context, userID int64, listID string, handle string) (XWriteResult, error) {
	cleanListID := strings.TrimSpace(listID)
	if !xListIDPattern.MatchString(cleanListID) {
		return XWriteResult{}, fmt.Errorf("%w: 请输入有效的 X List ID", domain.ErrInvalidInput)
	}
	normalized, err := normalizeXHandle(handle)
	if err != nil {
		return XWriteResult{}, err
	}
	return connection.postXWrite(ctx, userID, "/x/list/add", map[string]string{"list_id": cleanListID, "handle": normalized})
}

func (connection *XConnector) RemoveListMember(ctx context.Context, userID int64, listID string, handle string) (XWriteResult, error) {
	cleanListID := strings.TrimSpace(listID)
	if !xListIDPattern.MatchString(cleanListID) {
		return XWriteResult{}, fmt.Errorf("%w: 请输入有效的 X List ID", domain.ErrInvalidInput)
	}
	normalized, err := normalizeXHandle(handle)
	if err != nil {
		return XWriteResult{}, err
	}
	return connection.postXWrite(ctx, userID, "/x/list/remove", map[string]string{"list_id": cleanListID, "handle": normalized})
}

func (connection *XConnector) request(ctx context.Context, userID int64, method string, path string, body io.Reader) ([]byte, error) {
	return connection.requestWithQuery(ctx, userID, method, path, "", body)
}

func (connection *XConnector) requestWithQuery(ctx context.Context, userID int64, method string, path string, query string, body io.Reader) ([]byte, error) {
	endpoint := connection.BrowserEndpoints[userID]
	port, token := "1201", ""
	if binding, ok := connection.bridge[userID]; ok {
		endpoint, token = binding.endpoint, binding.ReadToken
		if endpoint.Port() != "" {
			port = endpoint.Port()
		}
		if method != http.MethodGet {
			token = connection.writeTokens[userID]
			if token == "" {
				return nil, ErrXAuthorization
			}
		}
	} else if path == "/credentials" || strings.HasPrefix(path, "/x/") || strings.HasPrefix(path, "/twitter/list/") {
		return nil, fmt.Errorf("%w: 当前 X 连接模式不支持此操作", domain.ErrInvalidInput)
	}
	if endpoint == nil {
		return nil, ErrXAuthorization
	}
	address := url.URL{Scheme: "http", Host: net.JoinHostPort(endpoint.Hostname(), port), Path: path, RawQuery: query}
	request, err := http.NewRequestWithContext(ctx, method, address.String(), body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := connection.client.Do(request)
	if err != nil {
		return nil, errors.New("暂时无法连接 X 服务")
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusOK, http.StatusNoContent:
	case http.StatusUnauthorized:
		return nil, ErrXAuthorization
	case http.StatusConflict:
		if connection.Lightweight(userID) {
			return nil, fmt.Errorf("%w: X 账号与当前绑定或审批不一致", domain.ErrConflict)
		}
		return nil, ErrXInputFocus
	case http.StatusBadRequest:
		return nil, fmt.Errorf("%w: X 未接受提交的参数", domain.ErrInvalidInput)
	case http.StatusNotFound:
		return nil, fmt.Errorf("%w: X 未返回此账号的时间线", domain.ErrNotFound)
	case http.StatusTooManyRequests:
		return nil, domain.NewAppError(domain.ErrorKindRateLimited, "x_rate_limited", "X 暂时限制请求频率，请稍后再试", "service.x.request", true, nil)
	default:
		return nil, errors.New("暂时无法从 X 读取数据，请稍后重试")
	}
	const bodyLimit = 4 << 20
	data, err := io.ReadAll(io.LimitReader(response.Body, bodyLimit+1))
	if err != nil || len(data) > bodyLimit {
		return nil, errors.New("X 服务返回的数据无法读取")
	}
	return data, nil
}

func xSubscription(value string) (sourceURL string, route string, name string, err error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return xSourcePrefix + "home", "/twitter/home_latest", "X 关注动态", nil
	}
	if listID, ok := strings.CutPrefix(strings.ToLower(trimmed), "list:"); ok {
		listID = strings.TrimSpace(listID)
		if !xListIDPattern.MatchString(listID) {
			return "", "", "", fmt.Errorf("%w: 请输入有效的 X List ID", domain.ErrInvalidInput)
		}
		return xSourcePrefix + "i/lists/" + listID, "/twitter/list/" + listID, "X List #" + listID, nil
	}
	if listID, ok := strings.CutPrefix(strings.ToLower(trimmed), "i/lists/"); ok {
		listID = strings.TrimSpace(strings.TrimSuffix(listID, "/"))
		if !xListIDPattern.MatchString(listID) {
			return "", "", "", fmt.Errorf("%w: 请输入有效的 X List ID", domain.ErrInvalidInput)
		}
		return xSourcePrefix + "i/lists/" + listID, "/twitter/list/" + listID, "X List #" + listID, nil
	}
	account := strings.ToLower(strings.TrimPrefix(trimmed, "@"))
	if !xAccountName.MatchString(account) || account == "home" {
		return "", "", "", fmt.Errorf("%w: 请输入有效的 X 用户名", domain.ErrInvalidInput)
	}
	return xSourcePrefix + account, "/twitter/user/" + account, "X @" + account, nil
}

func (s *SourceService) SubscribeX(ctx context.Context, connection *XConnector, userID int64, account string) (FetchSourceResult, error) {
	address, route, name, err := xSubscription(account)
	if err != nil {
		return FetchSourceResult{}, err
	}
	if strings.HasPrefix(route, "/twitter/list/") && !connection.Lightweight(userID) {
		return FetchSourceResult{}, fmt.Errorf("%w: 当前 X 连接模式不支持列表订阅", domain.ErrInvalidInput)
	}
	connected, err := connection.Connected(ctx, userID)
	if err != nil {
		return FetchSourceResult{}, err
	}
	if !connected {
		return FetchSourceResult{}, ErrXAuthorization
	}
	next := s.now().UTC().Add(time.Hour)
	source, err := s.createOrReactivateSource(ctx, CreateSourceInput{
		UserID: userID, Name: name, Type: domain.SourceTypeInternal, URL: address, NextFetchAt: &next,
	})
	if err != nil {
		return FetchSourceResult{}, err
	}
	if source.Type != domain.SourceTypeInternal {
		return FetchSourceResult{}, fmt.Errorf("%w: 此 X 地址已被其他订阅使用", domain.ErrConflict)
	}
	return s.TriggerFetch(ctx, FetchSourceInput{UserID: userID, ID: source.ID})
}

type xSourceFetcher struct {
	connection *XConnector
	public     FeedFetcher
	latestID   func(context.Context, int64, int64) (string, error)
}

func WithXSourceFetcher(public FeedFetcher, connection *XConnector, latestID func(context.Context, int64, int64) (string, error)) FeedFetcher {
	return xSourceFetcher{connection: connection, public: public, latestID: latestID}
}

func (fetcher xSourceFetcher) Fetch(ctx context.Context, source domain.Source) (domain.FeedFetchResult, error) {
	account, matched := strings.CutPrefix(source.NormalizedURL, xSourcePrefix)
	if source.Type != domain.SourceTypeInternal || !matched {
		return fetcher.public.Fetch(ctx, source)
	}
	if account == "home" {
		account = ""
	}
	_, route, _, err := xSubscription(account)
	if err != nil {
		return domain.FeedFetchResult{}, err
	}
	var query string
	if fetcher.connection.Lightweight(source.UserID) {
		cursor, err := fetcher.latestID(ctx, source.UserID, source.ID)
		if err != nil {
			return domain.FeedFetchResult{}, err
		}
		if cursor != "" {
			query = url.Values{"after": {cursor}}.Encode()
		}
	}
	body, err := fetcher.connection.requestWithQuery(ctx, source.UserID, http.MethodGet, route, query, nil)
	if err != nil {
		return domain.FeedFetchResult{}, err
	}
	return parseXFeed(body, source.ID, time.Now().UTC())
}

func parseXFeed(body []byte, sourceID int64, fetchedAt time.Time) (domain.FeedFetchResult, error) {
	feed, err := gofeed.NewParser().Parse(bytes.NewReader(body))
	if err != nil {
		return domain.FeedFetchResult{}, errors.New("X 返回的订阅数据无效")
	}
	items := make([]domain.Item, 0, len(feed.Items))
	seen := make(map[string]bool, len(feed.Items))
	for _, post := range feed.Items {
		link, err := url.Parse(post.Link)
		if err != nil || link.Scheme != "https" || link.User != nil ||
			(link.Host != "x.com" && link.Host != "twitter.com" && link.Host != "www.x.com" && link.Host != "www.twitter.com") {
			continue
		}
		match := xPostPath.FindStringSubmatch(link.Path)
		if len(match) != 2 || seen[match[1]] {
			continue
		}
		postID := match[1]
		seen[postID] = true
		link.Host, link.RawQuery, link.Fragment, link.RawPath, link.ForceQuery = "x.com", "", "", "", false
		content := xPlainText(post.Description)
		title := xPlainText(post.Title)
		if title == "" {
			title = "X 推文"
		}
		normalized := xSourcePrefix + "i/web/status/" + postID
		item := domain.Item{SourceID: sourceID, Title: title, URL: link.String(), NormalizedURL: normalized, RawGUID: postID,
			ContentHash: fmt.Sprintf("%x", sha256.Sum256([]byte(title+"\n"+content))), ContentSnippet: content, FetchedAt: fetchedAt}
		if len(post.Authors) > 0 && post.Authors[0] != nil {
			item.Author = post.Authors[0].Name
		}
		if post.PublishedParsed != nil && !post.PublishedParsed.After(fetchedAt) {
			published := post.PublishedParsed.UTC()
			item.PublishedAt, item.PublicationVerified = &published, true
		}
		items = append(items, item)
	}
	if len(feed.Items) > 0 && len(items) == 0 {
		return domain.FeedFetchResult{}, errors.New("X 返回的数据没有可识别的推文地址")
	}
	return domain.FeedFetchResult{Items: items}, nil
}

func xPlainText(value string) string {
	tokens := html.NewTokenizer(strings.NewReader(value))
	var text strings.Builder
	for tokenType := tokens.Next(); tokenType != html.ErrorToken; tokenType = tokens.Next() {
		if tokenType == html.TextToken {
			text.Write(tokens.Text())
		} else if tokenType == html.StartTagToken || tokenType == html.EndTagToken || tokenType == html.SelfClosingTagToken {
			tag, _ := tokens.TagName()
			switch string(tag) {
			case "p", "br", "div", "blockquote", "li":
				text.WriteByte(' ')
			}
		}
	}
	return strings.Join(strings.Fields(text.String()), " ")
}
