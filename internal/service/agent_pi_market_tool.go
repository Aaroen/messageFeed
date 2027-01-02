package service

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"messagefeed/internal/market"
)

func (s *AgentConversationService) marketUnavailableResult(tool, capKey string) ExecuteInternalToolResult {
	return ExecuteInternalToolResult{
		OK:         false,
		Tool:       tool,
		Capability: capKey,
		Content:    "金融行情服务尚未初始化。",
		Error:      "market service unavailable",
	}
}

func (s *AgentConversationService) executeMarketQuote(ctx context.Context, rawArgs string) (ExecuteInternalToolResult, error) {
	if s.marketService == nil {
		return s.marketUnavailableResult(PiToolMarketQuote, "market.get_quote"), nil
	}
	var args struct {
		Action       string   `json:"action"`
		Symbols      []string `json:"symbols"`
		Query        string   `json:"query"`
		Limit        int      `json:"limit"`
		ForceRefresh bool     `json:"force_refresh"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return ExecuteInternalToolResult{
			OK: false, Tool: PiToolMarketQuote, Capability: "market.get_quote",
			Content: "参数解析失败: " + err.Error(), Error: err.Error(),
		}, nil
	}

	action := strings.ToLower(strings.TrimSpace(args.Action))
	if action == "search" || (len(args.Symbols) == 0 && strings.TrimSpace(args.Query) != "" && action == "search") {
		matches, err := s.marketService.SearchSymbols(ctx, args.Query, args.Limit)
		if err != nil {
			return ExecuteInternalToolResult{
				OK: false, Tool: PiToolMarketQuote, Capability: "market.get_quote",
				Content: "搜索金融代码失败: " + err.Error(), Error: err.Error(),
			}, nil
		}
		var b strings.Builder
		b.WriteString(fmt.Sprintf("找到 %d 个相关金融标的：\n", len(matches)))
		for _, m := range matches {
			b.WriteString(fmt.Sprintf("- %s (%s) | %s | %s [%s]\n", m.Symbol, m.Name, m.Exchange, m.Type, m.Source))
		}
		return ExecuteInternalToolResult{
			OK: true, Tool: PiToolMarketQuote, Capability: "market.get_quote",
			Content: strings.TrimSpace(b.String()),
			StructuredContent: map[string]any{
				"action":  "search",
				"matches": matches,
			},
		}, nil
	}

	queries := make([]string, 0, len(args.Symbols)+1)
	for _, sym := range args.Symbols {
		if trimmed := strings.TrimSpace(sym); trimmed != "" {
			queries = append(queries, trimmed)
		}
	}
	if len(queries) == 0 && strings.TrimSpace(args.Query) != "" {
		for _, part := range strings.FieldsFunc(args.Query, func(r rune) bool { return r == ',' || r == '，' || r == ' ' }) {
			if trimmed := strings.TrimSpace(part); trimmed != "" {
				queries = append(queries, trimmed)
			}
		}
	}
	if len(queries) == 0 {
		return ExecuteInternalToolResult{
			OK: false, Tool: PiToolMarketQuote, Capability: "market.get_quote",
			Content: "请传入至少一个标的代码或名称（symbols 或 query）。", Error: "symbols is required",
		}, nil
	}

	quotes, errs := s.marketService.GetQuotesWithOptions(ctx, queries, args.ForceRefresh)
	if len(quotes) == 0 {
		errMsg := strings.Join(errs, "; ")
		return ExecuteInternalToolResult{
			OK: false, Tool: PiToolMarketQuote, Capability: "market.get_quote",
			Content: "行情查询失败：" + errMsg, Error: errMsg,
		}, nil
	}

	var b strings.Builder
	for _, q := range quotes {
		name := q.Name
		if name == "" {
			name = q.Symbol
		}
		freshnessTag := strings.TrimSpace(q.SnapshotFreshness)
		if freshnessTag == "" {
			if q.IsDelayed {
				freshnessTag = "延迟"
			} else {
				freshnessTag = "实时"
			}
		}
		if q.Cached && q.CachedAt != "" {
			freshnessTag += ", 缓存于 " + q.CachedAt
		}
		if q.AssetClass == "perp" {
			basePart := ""
			if q.PrevClose > 0 {
				basePart = fmt.Sprintf(" | 24h基准 %s", formatMarketNumber(q.PrevClose))
			}
			line := fmt.Sprintf("- **%s (%s)**: %s %s | 24h 涨跌 %+.2f%% (%s)%s | 24h 成交额 %s | 1h 资金费率 %.6f%% | 状态 %s | 来源 %s | 时间 %s (%s)\n",
				name, q.Symbol, formatMarketNumber(q.Price), q.Currency, q.ChangePct, formatSignedNumber(q.Change), basePart,
				formatMarketNumber(q.Turnover), fundingRatePct(q.FundingRate), q.MarketState, q.Source, q.AsOf, freshnessTag)
			if q.Note != "" {
				line += fmt.Sprintf("  - %s\n", q.Note)
			}
			b.WriteString(line)
			continue
		}
		changeLabel := "涨跌"
		baseLabel := "昨收"
		if q.AssetClass == "crypto" && q.Source == "coinbase_24h" {
			changeLabel = "24h 涨跌"
			baseLabel = "24h基准"
		}
		line := fmt.Sprintf("- **%s (%s)**: %s %s | %s %+.2f%% (%s)",
			name, q.Symbol, formatMarketNumber(q.Price), q.Currency, changeLabel, q.ChangePct, formatSignedNumber(q.Change))
		if q.PrevClose > 0 {
			line += fmt.Sprintf(" | %s %s", baseLabel, formatMarketNumber(q.PrevClose))
		}
		line += fmt.Sprintf(" | 最高 %s / 最低 %s", formatMarketNumber(q.High), formatMarketNumber(q.Low))
		if q.MarketState != "" {
			line += fmt.Sprintf(" | 状态 %s", q.MarketState)
		}
		if q.PostPrice != nil && q.PostChangePct != nil {
			line += fmt.Sprintf(" | 盘后 %s (%+.2f%%)", formatMarketNumber(*q.PostPrice), *q.PostChangePct)
		} else if q.PrePrice != nil && q.PreChangePct != nil {
			line += fmt.Sprintf(" | 盘前 %s (%+.2f%%)", formatMarketNumber(*q.PrePrice), *q.PreChangePct)
		}
		if q.PERatio != nil {
			line += fmt.Sprintf(" | PE %.2f", *q.PERatio)
		}
		line += fmt.Sprintf(" | 来源 %s | 时间 %s (%s)\n", q.Source, q.AsOf, freshnessTag)
		if q.Note != "" {
			line += fmt.Sprintf("  - %s\n", q.Note)
		}
		b.WriteString(line)
	}
	if len(errs) > 0 {
		b.WriteString("\n部分标的查询失败：" + strings.Join(errs, "; "))
	}

	return ExecuteInternalToolResult{
		OK: true, Tool: PiToolMarketQuote, Capability: "market.get_quote",
		Content: strings.TrimSpace(b.String()),
		StructuredContent: map[string]any{
			"quotes": quotes,
			"errors": errs,
		},
	}, nil
}

func formatSingleMarketHistoryText(res market.HistoryResult) string {
	var b strings.Builder
	header := fmt.Sprintf("%s (%s) 历史行情 [%s / %s, %s, 来源 %s]",
		firstNonEmpty(res.Name, res.Symbol), res.Symbol, res.Range, res.Interval, res.Currency, res.Source)
	if res.PrevClose > 0 {
		header += fmt.Sprintf(" | 昨收 %s", formatMarketNumber(res.PrevClose))
	}
	if res.VolumeUnit != "" {
		header += fmt.Sprintf(" | 量额单位 %s", res.VolumeUnit)
	}
	b.WriteString(header + "\n")
	if res.PeriodChangePct != nil && res.PeriodHigh != nil && res.PeriodLow != nil {
		b.WriteString(fmt.Sprintf("区间 %s ~ %s | 区间涨跌 %+.2f%% | 区间高点 %s | 区间低点 %s | 共 %d 根\n",
			res.PeriodStart, res.PeriodEnd, *res.PeriodChangePct, formatMarketNumber(*res.PeriodHigh), formatMarketNumber(*res.PeriodLow), len(res.Bars)))
	}
	startIdx := 0
	if len(res.Bars) > 15 {
		startIdx = len(res.Bars) - 15
	}
	for _, bar := range res.Bars[startIdx:] {
		volText := fmt.Sprintf("%d", bar.Volume)
		if bar.Volume == 0 && res.AssetClass == "index" {
			volText = "n/a"
		}
		b.WriteString(fmt.Sprintf("- %s: O=%s H=%s L=%s C=%s Vol=%s\n",
			bar.Date, formatMarketNumber(bar.Open), formatMarketNumber(bar.High), formatMarketNumber(bar.Low), formatMarketNumber(bar.Close), volText))
	}
	return strings.TrimSpace(b.String())
}

func (s *AgentConversationService) executeMarketHistory(ctx context.Context, rawArgs string) (ExecuteInternalToolResult, error) {
	if s.marketService == nil {
		return s.marketUnavailableResult(PiToolMarketHistory, "market.get_history"), nil
	}
	var args struct {
		Symbol   string   `json:"symbol"`
		Symbols  []string `json:"symbols"`
		Range    string   `json:"range"`
		Interval string   `json:"interval"`
		Days     int      `json:"days"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return ExecuteInternalToolResult{
			OK: false, Tool: PiToolMarketHistory, Capability: "market.get_history",
			Content: "参数解析失败: " + err.Error(), Error: err.Error(),
		}, nil
	}
	queries := make([]string, 0, len(args.Symbols)+1)
	for _, sym := range args.Symbols {
		if trimmed := strings.TrimSpace(sym); trimmed != "" {
			queries = append(queries, trimmed)
		}
	}
	if len(queries) == 0 && strings.TrimSpace(args.Symbol) != "" {
		queries = append(queries, strings.TrimSpace(args.Symbol))
	}
	if len(queries) == 0 {
		return ExecuteInternalToolResult{
			OK: false, Tool: PiToolMarketHistory, Capability: "market.get_history",
			Content: "symbol 或 symbols 不能为空。", Error: "symbol is required",
		}, nil
	}
	if len(queries) == 1 && len(args.Symbols) == 0 {
		res, err := s.marketService.GetHistoryWithDays(ctx, queries[0], args.Range, args.Interval, args.Days)
		if err != nil {
			return ExecuteInternalToolResult{
				OK: false, Tool: PiToolMarketHistory, Capability: "market.get_history",
				Content: "获取历史 K 线失败: " + err.Error(), Error: err.Error(),
			}, nil
		}
		return ExecuteInternalToolResult{
			OK: true, Tool: PiToolMarketHistory, Capability: "market.get_history",
			Content:           formatSingleMarketHistoryText(res),
			StructuredContent: map[string]any{"history": res},
		}, nil
	}
	histories, errs := s.marketService.GetHistories(ctx, queries, args.Range, args.Interval, args.Days)
	if len(histories) == 0 {
		errMsg := strings.Join(errs, "; ")
		return ExecuteInternalToolResult{
			OK: false, Tool: PiToolMarketHistory, Capability: "market.get_history",
			Content: "批量获取历史 K 线失败: " + errMsg, Error: errMsg,
		}, nil
	}
	parts := make([]string, 0, len(histories))
	for _, h := range histories {
		parts = append(parts, formatSingleMarketHistoryText(h))
	}
	content := strings.Join(parts, "\n\n")
	if len(errs) > 0 {
		content += "\n\n部分标的查询失败：" + strings.Join(errs, "; ")
	}
	return ExecuteInternalToolResult{
		OK: true, Tool: PiToolMarketHistory, Capability: "market.get_history",
		Content: content,
		StructuredContent: map[string]any{
			"histories": histories,
			"errors":    errs,
		},
	}, nil
}

func (s *AgentConversationService) executeMarketFundamentals(ctx context.Context, rawArgs string) (ExecuteInternalToolResult, error) {
	if s.marketService == nil {
		return s.marketUnavailableResult(PiToolMarketFundamentals, "market.get_fundamentals"), nil
	}
	var args struct {
		Symbol string `json:"symbol"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return ExecuteInternalToolResult{
			OK: false, Tool: PiToolMarketFundamentals, Capability: "market.get_fundamentals",
			Content: "参数解析失败: " + err.Error(), Error: err.Error(),
		}, nil
	}
	if strings.TrimSpace(args.Symbol) == "" {
		return ExecuteInternalToolResult{
			OK: false, Tool: PiToolMarketFundamentals, Capability: "market.get_fundamentals",
			Content: "symbol 不能为空。", Error: "symbol is required",
		}, nil
	}

	res, err := s.marketService.GetFundamentals(ctx, args.Symbol)
	if err != nil {
		return ExecuteInternalToolResult{
			OK: false, Tool: PiToolMarketFundamentals, Capability: "market.get_fundamentals",
			Content: "获取基本面与财报失败: " + err.Error(), Error: err.Error(),
		}, nil
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf("%s (%s) 基本面与财报（来源：%s）\n", firstNonEmpty(res.Name, res.Symbol), res.Symbol, strings.Join(res.Sources, ", ")))
	if res.MarketCap != nil {
		b.WriteString(fmt.Sprintf("- 总市值: %.2f 亿 %s", *res.MarketCap/1e8, res.Currency))
	}
	if res.PERatioTTM != nil {
		b.WriteString(fmt.Sprintf(" | PE(TTM): %.2f", *res.PERatioTTM))
	}
	if res.PBRatio != nil {
		b.WriteString(fmt.Sprintf(" | PB: %.2f", *res.PBRatio))
	}
	if res.ROE != nil {
		b.WriteString(fmt.Sprintf(" | ROE: %.2f%%", *res.ROE))
	}
	if res.Week52High != nil && res.Week52Low != nil {
		b.WriteString(fmt.Sprintf(" | 52周区间: %.2f - %.2f", *res.Week52Low, *res.Week52High))
	}
	b.WriteString("\n")
	for _, p := range res.AnnualReports {
		b.WriteString(formatFinancialPeriodLine(p))
	}
	for _, p := range res.QuarterlyReports {
		b.WriteString(formatFinancialPeriodLine(p))
	}
	for _, e := range res.RecentEarnings {
		b.WriteString(fmt.Sprintf("- 财报日历 %s (FY%d Q%d): EPS实际=%s 预期=%s\n",
			e.Date, e.Year, e.Quarter, formatOptFloat(e.EPSActual), formatOptFloat(e.EPSEstimate)))
	}

	return ExecuteInternalToolResult{
		OK: true, Tool: PiToolMarketFundamentals, Capability: "market.get_fundamentals",
		Content:           strings.TrimSpace(b.String()),
		StructuredContent: map[string]any{"fundamentals": res},
	}, nil
}

func (s *AgentConversationService) executeMarketMacro(ctx context.Context, rawArgs string) (ExecuteInternalToolResult, error) {
	if s.marketService == nil {
		return s.marketUnavailableResult(PiToolMarketMacro, "market.get_macro"), nil
	}
	var args struct {
		Action   string   `json:"action"`
		SeriesID string   `json:"series_id"`
		Query    string   `json:"query"`
		Limit    int      `json:"limit"`
		Base     string   `json:"base"`
		Targets  []string `json:"targets"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return ExecuteInternalToolResult{
			OK: false, Tool: PiToolMarketMacro, Capability: "market.get_macro",
			Content: "参数解析失败: " + err.Error(), Error: err.Error(),
		}, nil
	}

	action := strings.ToLower(strings.TrimSpace(args.Action))
	if action == "" {
		if args.Base != "" || len(args.Targets) > 0 {
			action = "fx"
		} else if args.SeriesID != "" {
			action = "series"
		} else if args.Query != "" {
			if _, ok := market.NormalizeMacroSeries(args.Query); ok {
				action = "series"
				args.SeriesID = args.Query
			} else {
				action = "search"
			}
		}
	}

	switch action {
	case "fx":
		fx, err := s.marketService.GetFXRates(ctx, args.Base, args.Targets)
		if err != nil {
			return ExecuteInternalToolResult{
				OK: false, Tool: PiToolMarketMacro, Capability: "market.get_macro",
				Content: "获取汇率失败: " + err.Error(), Error: err.Error(),
			}, nil
		}
		keys := make([]string, 0, len(fx.Rates))
		for k := range fx.Rates {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var b strings.Builder
		b.WriteString(fmt.Sprintf("官方参考汇率（基准 %s，日期 %s，来源 %s）：\n", fx.Base, fx.Date, fx.Source))
		for _, k := range keys {
			b.WriteString(fmt.Sprintf("- 1 %s = %.4f %s\n", fx.Base, fx.Rates[k], k))
		}
		return ExecuteInternalToolResult{
			OK: true, Tool: PiToolMarketMacro, Capability: "market.get_macro",
			Content:           strings.TrimSpace(b.String()),
			StructuredContent: map[string]any{"fx": fx},
		}, nil
	case "search":
		items, err := s.marketService.SearchMacro(ctx, firstNonEmpty(args.Query, args.SeriesID), args.Limit)
		if err != nil {
			return ExecuteInternalToolResult{
				OK: false, Tool: PiToolMarketMacro, Capability: "market.get_macro",
				Content: "检索宏观指标失败: " + err.Error(), Error: err.Error(),
			}, nil
		}
		var b strings.Builder
		b.WriteString(fmt.Sprintf("找到 %d 个 FRED 宏观指标：\n", len(items)))
		for _, item := range items {
			b.WriteString(fmt.Sprintf("- %s: %s (%s, %s)\n", item.SeriesID, item.Title, item.Frequency, item.Units))
		}
		return ExecuteInternalToolResult{
			OK: true, Tool: PiToolMarketMacro, Capability: "market.get_macro",
			Content:           strings.TrimSpace(b.String()),
			StructuredContent: map[string]any{"series_matches": items},
		}, nil
	default:
		key := firstNonEmpty(args.SeriesID, args.Query)
		if key == "" {
			key = "DFF"
		}
		res, err := s.marketService.GetMacro(ctx, key, args.Limit)
		if err != nil {
			return ExecuteInternalToolResult{
				OK: false, Tool: PiToolMarketMacro, Capability: "market.get_macro",
				Content: "获取宏观数据失败: " + err.Error(), Error: err.Error(),
			}, nil
		}
		var b strings.Builder
		b.WriteString(fmt.Sprintf("FRED 宏观指标 %s (%s, 频率 %s, 单位 %s)\n", res.SeriesID, res.Title, res.Frequency, res.Units))
		if res.Latest != nil {
			b.WriteString(fmt.Sprintf("- 最新值 (%s): %.4g", res.Latest.Date, res.Latest.Value))
			if res.Previous != nil && res.Delta != nil {
				b.WriteString(fmt.Sprintf("（前值 %s: %.4g, 变化 %+.4g）", res.Previous.Date, res.Previous.Value, *res.Delta))
			}
			b.WriteString("\n")
		}
		for _, obs := range res.Observations {
			b.WriteString(fmt.Sprintf("  - %s: %.4g\n", obs.Date, obs.Value))
		}
		return ExecuteInternalToolResult{
			OK: true, Tool: PiToolMarketMacro, Capability: "market.get_macro",
			Content:           strings.TrimSpace(b.String()),
			StructuredContent: map[string]any{"macro": res},
		}, nil
	}
}

func formatFinancialPeriodLine(p market.FinancialPeriod) string {
	return fmt.Sprintf("- %s %s (%s): 营收=%s 净利润=%s 稀释EPS=%s 经营现金流=%s\n",
		p.Form, p.PeriodEnd, p.FiscalPeriod,
		formatMoneyB(p.Revenue), formatMoneyB(p.NetIncome), formatOptFloat(p.EPSDiluted), formatMoneyB(p.OperatingCashFlw))
}

func formatMoneyB(v *float64) string {
	if v == nil {
		return "—"
	}
	return fmt.Sprintf("%.2fB", *v/1e9)
}

func formatOptFloat(v *float64) string {
	if v == nil {
		return "—"
	}
	return formatMarketNumber(*v)
}

func formatMarketNumber(v float64) string {
	abs := v
	if abs < 0 {
		abs = -abs
	}
	switch {
	case abs >= 1000:
		return fmt.Sprintf("%.2f", v)
	case abs >= 1 || abs == 0:
		s := fmt.Sprintf("%.3f", v)
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
		return s
	default:
		s := fmt.Sprintf("%.5f", v)
		return strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
}

func formatSignedNumber(v float64) string {
	formatted := formatMarketNumber(v)
	if v > 0 && !strings.HasPrefix(formatted, "+") {
		return "+" + formatted
	}
	return formatted
}

func fundingRatePct(v *float64) float64 {
	if v == nil {
		return 0
	}
	return *v * 100
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}
