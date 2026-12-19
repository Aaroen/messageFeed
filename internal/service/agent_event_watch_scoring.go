package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"messagefeed/internal/domain"
)

var (
	eventURLRegex       = regexp.MustCompile(`https?://[^\s)\]"'<>，。；、！？【】《》]+`)
	eventHTMLTagRegex   = regexp.MustCompile(`(?i)</?(font|span|div|script|style|br\s*/?)\b[^>]*>`)
	eventInternalIDRe   = regexp.MustCompile(`(?i)(?:cluster_id|rule_id|memory_id|turn_id|session_id|target_channel)\s*[:=]\s*[^\s,;，；）)]+`)
	eventHashNumberRe   = regexp.MustCompile(`(^|[\s（(])#\d+\b`)
	eventWeChatTokenRe  = regexp.MustCompile(`(?i)\bwechat_ilink\b`)
	eventFirsthandHosts = []string{
		"openai.com", "anthropic.com", "deepmind.google", "blog.google", "ai.meta.com",
		"nvidianews.nvidia.com", "developer.nvidia.com", "news.microsoft.com", "blogs.microsoft.com",
		"apple.com", "aws.amazon.com", "huggingface.co", "github.com", "arxiv.org",
		"sec.gov", "federalreserve.gov", "ecb.europa.eu", "treasury.gov", "bls.gov",
		"cisa.gov", "nvd.nist.gov", "whitehouse.gov", "bis.doc.gov", "europa.eu",
		"tsmc.com", "asml.com", "amd.com", "intel.com", "qualcomm.com", "apple.com",
		"qwenlm.github.io", "deepseek.com", "x.ai", "mistral.ai",
	}
	eventMainstreamHosts = []string{
		"reuters.com", "bloomberg.com", "wsj.com", "ft.com", "cnbc.com", "apnews.com",
		"nytimes.com", "washingtonpost.com", "economist.com", "bbc.com", "bbc.co.uk",
		"theverge.com", "techcrunch.com", "arstechnica.com", "wired.com", "theinformation.com",
		"nikkei.com", "scmp.com", "caixin.com", "wallstreetcn.com", "36kr.com", "yicai.com",
		"cls.cn", "ithome.com", "jiqizhixin.com", "qbitai.com", "tomshardware.com", "semianalysis.com",
	}
	eventHighSignalTerms = []string{
		// AI & labs
		"openai", "anthropic", "claude", "gpt-5", "gpt-4", "gemini", "deepmind", "llama", "deepseek",
		"qwen", "grok", "mistral", "sora", "agi", "frontier model", "release", "launch", "open source",
		"open-source", "weights", "benchmark", "大模型", "发布", "开源", "融资", "收购", "ipo",
		// Chips & supply chain
		"nvidia", "英伟达", "blackwell", "rubin", "h200", "h100", "b200", "tsmc", "台积电", "asml",
		"amd", "intel", "broadcom", "博通", "semiconductor", "芯片", "算力", "光刻机", "出口管制",
		"export control", "sanction", "ban", "关税", "tariff", "禁令", "管制",
		// Security
		"cve-", "zero-day", "0day", "rce", "vulnerability", "breach", "exploit", "hack", "ransomware",
		"漏洞", "攻击", "泄露", "入侵", "紧急修复", "critical security",
		// Macro / geopolitics / markets
		"fed ", "federal reserve", "fomc", "美联储", "cpi", "pce", "nonfarm", "非农", "降息", "加息",
		"rate cut", "rate hike", "treasury", "美债", "ecb", "央行", "earnings", "财报", "guidance",
		"guidance", "war", "missile", "ceasefire", "冲突", "停火", "战争", "制裁", "监管", "antitrust",
		"反垄断", "lawsuit", "起诉", "破产", "bankrupt", "暴跌", "暴涨", "surge", "plunge", "halt",
		"sec ", "fda", "bitcoin", "btc", "etf", "gold", "oil", "crude",
	}
	eventStopWords = map[string]struct{}{
		"the": {}, "and": {}, "for": {}, "that": {}, "this": {}, "with": {}, "from": {}, "into": {},
		"over": {}, "after": {}, "about": {}, "will": {}, "says": {}, "said": {}, "new": {}, "how": {},
		"why": {}, "what": {}, "when": {}, "where": {}, "who": {}, "its": {}, "are": {}, "was": {},
		"were": {}, "has": {}, "have": {}, "had": {}, "not": {}, "but": {}, "all": {}, "can": {},
		"out": {}, "more": {}, "news": {}, "report": {}, "reports": {}, "today": {}, "now": {},
		"via": {}, "http": {}, "https": {}, "www": {}, "com": {}, "org": {},
	}
)

func classifyEventSourceTier(sourceURL, itemURL, sourceName string, tags []string) string {
	host := extractHost(sourceURL)
	itemHost := extractHost(itemURL)
	for _, h := range []string{itemHost, host} {
		if h == "" {
			continue
		}
		for _, suffix := range eventFirsthandHosts {
			if h == suffix || strings.HasSuffix(h, "."+suffix) {
				return domain.AgentEventSourceTierFirsthand
			}
		}
	}
	if strings.Contains(strings.ToLower(sourceName), "official") || strings.Contains(sourceName, "官方") || hasTagFold(tags, "official") {
		return domain.AgentEventSourceTierFirsthand
	}
	for _, h := range []string{itemHost, host} {
		if h == "" {
			continue
		}
		for _, suffix := range eventMainstreamHosts {
			if h == suffix || strings.HasSuffix(h, "."+suffix) {
				return domain.AgentEventSourceTierMainstream
			}
		}
	}
	return domain.AgentEventSourceTierSecondary
}

func sourceTierRank(tier string) int {
	switch tier {
	case domain.AgentEventSourceTierFirsthand:
		return 3
	case domain.AgentEventSourceTierMainstream:
		return 2
	case domain.AgentEventSourceTierSecondary:
		return 1
	default:
		return 0
	}
}

func higherSourceTier(a, b string) string {
	if sourceTierRank(b) > sourceTierRank(a) {
		return b
	}
	return a
}

func computeEventHardScore(title, summary, sourceTier string, sourceWeight int, watchlistMatch bool) int {
	score := 25
	switch sourceTier {
	case domain.AgentEventSourceTierFirsthand:
		score += 24
	case domain.AgentEventSourceTierMainstream:
		score += 14
	default:
		score += 6
	}
	if sourceWeight > 0 {
		bonus := sourceWeight
		if bonus > 12 {
			bonus = 12
		}
		score += bonus
	}
	text := strings.ToLower(title + " " + summary)
	hits := 0
	for _, term := range eventHighSignalTerms {
		if strings.Contains(text, term) {
			hits++
		}
	}
	if hits > 0 {
		termBonus := hits * 10
		if termBonus > 34 {
			termBonus = 34
		}
		score += termBonus
	}
	if watchlistMatch {
		score += 35
	}
	if score > 100 {
		score = 100
	}
	if score < 0 {
		score = 0
	}
	return score
}

func normalizeEventTokens(title string) map[string]struct{} {
	lower := strings.ToLower(strings.TrimSpace(title))
	tokens := map[string]struct{}{}
	var asciiBuf strings.Builder
	var cjkRunes []rune

	flushASCII := func() {
		if asciiBuf.Len() == 0 {
			return
		}
		word := asciiBuf.String()
		asciiBuf.Reset()
		if len(word) < 2 {
			return
		}
		if _, isStop := eventStopWords[word]; isStop {
			return
		}
		tokens[word] = struct{}{}
	}
	flushCJK := func() {
		if len(cjkRunes) == 0 {
			return
		}
		if len(cjkRunes) == 1 {
			tokens[string(cjkRunes)] = struct{}{}
		} else {
			for i := 0; i < len(cjkRunes)-1; i++ {
				tokens[string(cjkRunes[i:i+2])] = struct{}{}
			}
		}
		cjkRunes = cjkRunes[:0]
	}

	for _, r := range lower {
		if unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) {
			flushASCII()
			cjkRunes = append(cjkRunes, r)
		} else if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' {
			flushCJK()
			asciiBuf.WriteRune(r)
		} else {
			flushASCII()
			flushCJK()
		}
	}
	flushASCII()
	flushCJK()
	return tokens
}

func eventTokenJaccard(a, b map[string]struct{}) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	inter := 0
	for k := range a {
		if _, ok := b[k]; ok {
			inter++
		}
	}
	if inter == 0 {
		return 0
	}
	union := len(a) + len(b) - inter
	return float64(inter) / float64(union)
}

func computeEventFingerprint(title, normalizedURL string) string {
	tokens := normalizeEventTokens(title)
	sorted := make([]string, 0, len(tokens))
	for k := range tokens {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)
	seed := strings.Join(sorted, "|")
	if seed == "" {
		seed = strings.ToLower(strings.TrimSpace(normalizedURL))
	}
	sum := sha256.Sum256([]byte(seed))
	return hex.EncodeToString(sum[:8])
}

func matchesAnyKeywordFold(text string, keywords []string) bool {
	if len(keywords) == 0 {
		return false
	}
	lower := strings.ToLower(text)
	for _, kw := range keywords {
		trimmed := strings.ToLower(strings.TrimSpace(kw))
		if trimmed != "" && strings.Contains(lower, trimmed) {
			return true
		}
	}
	return false
}

func appendUniqueInt64(slice []int64, v int64) []int64 {
	if v < 1 || containsInt64(slice, v) {
		return slice
	}
	return append(slice, v)
}

func appendUniqueString(slice []string, v string) []string {
	trimmed := strings.TrimSpace(v)
	if trimmed == "" {
		return slice
	}
	for _, item := range slice {
		if strings.EqualFold(item, trimmed) {
			return slice
		}
	}
	return append(slice, trimmed)
}

func hasTagFold(tags []string, target string) bool {
	for _, t := range tags {
		if strings.EqualFold(strings.TrimSpace(t), target) {
			return true
		}
	}
	return false
}

func extractHost(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}

func normalizeURLForCompare(rawURL string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(rawURL), ".,;:!?)]")
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return strings.ToLower(trimmed)
	}
	u.Fragment = ""
	u.Host = strings.ToLower(u.Host)
	u.Path = strings.TrimRight(u.Path, "/")
	return u.String()
}

func extractURLsFromText(text string) []string {
	if text == "" {
		return nil
	}
	raw := eventURLRegex.FindAllString(text, -1)
	seen := map[string]struct{}{}
	out := make([]string, 0, len(raw))
	for _, match := range raw {
		cleaned := strings.TrimRight(match, ".,;:!?)]")
		if cleaned == "" {
			continue
		}
		if _, ok := seen[cleaned]; ok {
			continue
		}
		seen[cleaned] = struct{}{}
		out = append(out, cleaned)
	}
	return out
}

func filterGroundedURLs(candidates []string, allowedSet map[string]struct{}) []string {
	out := make([]string, 0, len(candidates))
	seen := map[string]struct{}{}
	for _, raw := range candidates {
		norm := normalizeURLForCompare(raw)
		if norm == "" {
			continue
		}
		if _, ok := allowedSet[norm]; !ok {
			continue
		}
		if _, dup := seen[norm]; dup {
			continue
		}
		seen[norm] = struct{}{}
		out = append(out, strings.TrimRight(strings.TrimSpace(raw), ".,;:!?)]"))
	}
	return out
}

func sanitizeEventCardMarkdown(md string, allowedSet map[string]struct{}) string {
	cleaned := eventHTMLTagRegex.ReplaceAllString(md, "")
	cleaned = eventInternalIDRe.ReplaceAllString(cleaned, "")
	cleaned = eventWeChatTokenRe.ReplaceAllString(cleaned, "个人微信")
	cleaned = eventHashNumberRe.ReplaceAllString(cleaned, "$1")
	if len(allowedSet) > 0 {
		cleaned = eventURLRegex.ReplaceAllStringFunc(cleaned, func(raw string) string {
			candidate := strings.TrimRight(raw, ".,;:!?)]")
			norm := normalizeURLForCompare(candidate)
			if _, ok := allowedSet[norm]; ok {
				return raw
			}
			return ""
		})
	}
	return strings.TrimSpace(cleaned)
}

func extractJSONObject(raw string, out any) error {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "```") {
		if idx := strings.Index(trimmed, "\n"); idx >= 0 {
			trimmed = trimmed[idx+1:]
		}
		if end := strings.LastIndex(trimmed, "```"); end >= 0 {
			trimmed = trimmed[:end]
		}
		trimmed = strings.TrimSpace(trimmed)
	}
	start := strings.IndexByte(trimmed, '{')
	end := strings.LastIndexByte(trimmed, '}')
	if start >= 0 && end > start {
		trimmed = trimmed[start : end+1]
	}
	return json.Unmarshal([]byte(trimmed), out)
}

func mergeUniqueStrings(base, additions []string) []string {
	out := make([]string, 0, len(base)+len(additions))
	for _, s := range base {
		out = appendUniqueString(out, s)
	}
	for _, s := range additions {
		out = appendUniqueString(out, s)
	}
	return out
}

func removeStringsFold(base, removals []string) []string {
	rm := map[string]struct{}{}
	for _, s := range removals {
		if t := strings.ToLower(strings.TrimSpace(s)); t != "" {
			rm[t] = struct{}{}
		}
	}
	out := make([]string, 0, len(base))
	for _, s := range base {
		if _, drop := rm[strings.ToLower(strings.TrimSpace(s))]; !drop {
			out = append(out, s)
		}
	}
	return out
}

func mergeUniqueInt64s(base, additions []int64) []int64 {
	out := make([]int64, 0, len(base)+len(additions))
	for _, v := range base {
		out = appendUniqueInt64(out, v)
	}
	for _, v := range additions {
		out = appendUniqueInt64(out, v)
	}
	return out
}

func removeInt64s(base, removals []int64) []int64 {
	rm := map[int64]struct{}{}
	for _, v := range removals {
		rm[v] = struct{}{}
	}
	out := make([]int64, 0, len(base))
	for _, v := range base {
		if _, drop := rm[v]; !drop {
			out = append(out, v)
		}
	}
	return out
}
