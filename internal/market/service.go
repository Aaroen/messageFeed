package market

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"messagefeed/internal/fetcher"
)

type Options struct {
	FinnhubAPIKey           string
	FREDAPIKey              string
	UserAgent               string
	HTTPClient              *http.Client
	AllowLoopback           bool
	YahooBaseURL            string
	YahooSearchURL          string
	TencentBaseURL          string
	TencentKLineURL         string
	FinnhubBaseURL          string
	FREDBaseURL             string
	SECBrowseURL            string
	SECDataURL              string
	CoinbaseBaseURL         string
	CoinbaseExchangeBaseURL string
	TWSEBaseURL             string
	FrankfurterBaseURL      string
	HyperliquidBaseURL      string
	Now                     func() time.Time
}

type Service struct {
	finnhubAPIKey       string
	fredAPIKey          string
	userAgent           string
	httpClient          *http.Client
	yahooBaseURL        string
	yahooSearchURL      string
	tencentBaseURL      string
	tencentKLineBaseURL string
	finnhubBaseURL      string
	fredBaseURL         string
	secBrowseURL        string
	secDataURL          string
	coinbaseBaseURL     string
	coinbaseExchangeURL string
	twseBaseURL         string
	frankfurterBaseURL  string
	hyperliquidBaseURL  string
	cache               *ttlCache
	now                 func() time.Time
}

func NewService(opts Options) *Service {
	client := opts.HTTPClient
	if client == nil {
		if opts.AllowLoopback {
			client = &http.Client{Timeout: 12 * time.Second}
		} else {
			client = &http.Client{Timeout: 12 * time.Second, Transport: fetcher.NewSafeTransport()}
		}
	}
	ua := strings.TrimSpace(opts.UserAgent)
	if ua == "" {
		ua = "messageFeed/0.3 (https://aroen.eu.cc; contact@aroen.eu.cc)"
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	return &Service{
		finnhubAPIKey:       strings.TrimSpace(opts.FinnhubAPIKey),
		fredAPIKey:          strings.TrimSpace(opts.FREDAPIKey),
		userAgent:           ua,
		httpClient:          client,
		yahooBaseURL:        strings.TrimRight(firstNonEmpty(opts.YahooBaseURL, defaultYahooBaseURL), "/"),
		yahooSearchURL:      strings.TrimRight(firstNonEmpty(opts.YahooSearchURL, defaultYahooSearchURL), "/"),
		tencentBaseURL:      strings.TrimRight(firstNonEmpty(opts.TencentBaseURL, defaultTencentBaseURL), "/"),
		tencentKLineBaseURL: strings.TrimRight(firstNonEmpty(opts.TencentKLineURL, defaultTencentKLineURL), "/"),
		finnhubBaseURL:      strings.TrimRight(firstNonEmpty(opts.FinnhubBaseURL, defaultFinnhubBaseURL), "/"),
		fredBaseURL:         strings.TrimRight(firstNonEmpty(opts.FREDBaseURL, defaultFREDBaseURL), "/"),
		secBrowseURL:        strings.TrimRight(firstNonEmpty(opts.SECBrowseURL, defaultSECBrowseURL), "/"),
		secDataURL:          strings.TrimRight(firstNonEmpty(opts.SECDataURL, defaultSECDataURL), "/"),
		coinbaseBaseURL:     strings.TrimRight(firstNonEmpty(opts.CoinbaseBaseURL, defaultCoinbaseBaseURL), "/"),
		coinbaseExchangeURL: strings.TrimRight(firstNonEmpty(opts.CoinbaseExchangeBaseURL, defaultCoinbaseExchangeURL), "/"),
		twseBaseURL:         strings.TrimRight(firstNonEmpty(opts.TWSEBaseURL, defaultTWSEBaseURL), "/"),
		frankfurterBaseURL:  strings.TrimRight(firstNonEmpty(opts.FrankfurterBaseURL, defaultFrankfurterBaseURL), "/"),
		hyperliquidBaseURL:  strings.TrimRight(firstNonEmpty(opts.HyperliquidBaseURL, defaultHyperliquidBaseURL), "/"),
		cache:               newTTLCache(512, nowFn),
		now:                 nowFn,
	}
}

func (s *Service) resolveInputSymbol(ctx context.Context, query string) (string, string, error) {
	if sym, cls, ok := NormalizeSymbol(query); ok {
		return sym, cls, nil
	}
	matches, err := s.SearchSymbols(ctx, query, 1)
	if err != nil {
		return "", "", fmt.Errorf("cannot resolve symbol %q: %w", query, err)
	}
	if len(matches) == 0 {
		return "", "", fmt.Errorf("no matching financial symbol found for %q", query)
	}
	sym := matches[0].Symbol
	return sym, ClassifySymbol(sym), nil
}

type resolvedMarketTarget struct {
	raw    string
	symbol string
	class  string
}

func (s *Service) resolveAndDedupeQueries(ctx context.Context, queries []string, maxCount int) ([]resolvedMarketTarget, []string) {
	trimmed := make([]string, 0, len(queries))
	for _, raw := range queries {
		q := strings.TrimSpace(raw)
		if q == "" {
			continue
		}
		trimmed = append(trimmed, q)
		if maxCount > 0 && len(trimmed) >= maxCount {
			break
		}
	}
	type resolveItem struct {
		symbol string
		class  string
		err    string
	}
	resolved := make([]resolveItem, len(trimmed))
	var needSearch []int
	for i, q := range trimmed {
		if sym, cls, ok := NormalizeSymbol(q); ok {
			resolved[i] = resolveItem{symbol: sym, class: cls}
		} else {
			needSearch = append(needSearch, i)
		}
	}
	if len(needSearch) > 0 {
		sem := make(chan struct{}, 4)
		var wg sync.WaitGroup
		for _, idx := range needSearch {
			wg.Add(1)
			go func(slot int, q string) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				sym, cls, err := s.resolveInputSymbol(ctx, q)
				if err != nil {
					resolved[slot] = resolveItem{err: fmt.Sprintf("%s: %v", q, err)}
					return
				}
				resolved[slot] = resolveItem{symbol: sym, class: cls}
			}(idx, trimmed[idx])
		}
		wg.Wait()
	}
	seen := make(map[string]struct{}, len(trimmed))
	targets := make([]resolvedMarketTarget, 0, len(trimmed))
	var errs []string
	for i, r := range resolved {
		if r.err != "" {
			errs = append(errs, r.err)
			continue
		}
		key := strings.ToUpper(strings.TrimSpace(r.symbol))
		if key == "" {
			continue
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		targets = append(targets, resolvedMarketTarget{
			raw:    trimmed[i],
			symbol: r.symbol,
			class:  r.class,
		})
	}
	return targets, errs
}

type cachedQuoteEntry struct {
	quote    Quote
	cachedAt time.Time
}

func exchangeLocationForSymbol(symbol string) *time.Location {
	u := strings.ToUpper(strings.TrimSpace(symbol))
	switch {
	case strings.HasSuffix(u, ".SS"), strings.HasSuffix(u, ".SZ"), strings.HasSuffix(u, ".HK"),
		u == "^HSI", u == "^HSCE", u == "HSTECH.HK":
		if loc, err := time.LoadLocation("Asia/Shanghai"); err == nil {
			return loc
		}
		return time.FixedZone("CST", 8*3600)
	case u == "^TWII", strings.HasSuffix(u, ".TW"):
		if loc, err := time.LoadLocation("Asia/Taipei"); err == nil {
			return loc
		}
		return time.FixedZone("CST", 8*3600)
	case u == "^N225", strings.HasSuffix(u, ".T"):
		if loc, err := time.LoadLocation("Asia/Tokyo"); err == nil {
			return loc
		}
		return time.FixedZone("JST", 9*3600)
	case u == "^KS11", strings.HasSuffix(u, ".KS"):
		if loc, err := time.LoadLocation("Asia/Seoul"); err == nil {
			return loc
		}
		return time.FixedZone("KST", 9*3600)
	default:
		if loc, err := time.LoadLocation("America/New_York"); err == nil {
			return loc
		}
		return time.UTC
	}
}

func computeSnapshotFreshness(q Quote, now time.Time) string {
	if q.AssetClass == "crypto" || q.AssetClass == "perp" {
		return "24h实时"
	}
	state := strings.ToUpper(strings.TrimSpace(q.MarketState))
	if state == "PRE_OPEN" {
		return "盘前未开盘"
	}
	loc := exchangeLocationForSymbol(q.Symbol)
	if q.AsOf != "" {
		if parsed, err := time.Parse(time.RFC3339, q.AsOf); err == nil {
			asOfDate := parsed.In(loc).Format("2006-01-02")
			todayDate := now.In(loc).Format("2006-01-02")
			if asOfDate < todayDate {
				return "非当日旧快照"
			}
		}
	}
	switch state {
	case "CLOSED", "POST", "POSTPOST":
		return "当日收盘"
	}
	if q.IsDelayed {
		return "延迟"
	}
	return "当日实时"
}

func (s *Service) GetQuotes(ctx context.Context, queries []string) ([]Quote, []string) {
	return s.GetQuotesWithOptions(ctx, queries, false)
}

func (s *Service) GetQuotesWithOptions(ctx context.Context, queries []string, forceRefresh bool) ([]Quote, []string) {
	targets, resolveErrs := s.resolveAndDedupeQueries(ctx, queries, 30)
	type item struct {
		idx   int
		quote Quote
		err   string
	}
	results := make([]item, len(targets))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, target := range targets {
		wg.Add(1)
		go func(idx int, tgt resolvedMarketTarget) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			quote, err := s.getSingleQuoteResolved(ctx, tgt.symbol, tgt.class, forceRefresh)
			if err != nil {
				results[idx] = item{idx: idx, err: fmt.Sprintf("%s: %v", tgt.raw, err)}
				return
			}
			results[idx] = item{idx: idx, quote: quote}
		}(i, target)
	}
	wg.Wait()

	var quotes []Quote
	errs := append([]string(nil), resolveErrs...)
	for _, r := range results {
		if r.err != "" {
			errs = append(errs, r.err)
		} else if r.quote.Symbol != "" {
			quotes = append(quotes, r.quote)
		}
	}
	return quotes, errs
}

func (s *Service) getSingleQuoteResolved(ctx context.Context, symbol, class string, forceRefresh bool) (Quote, error) {
	cacheKey := "quote:" + symbol
	if !forceRefresh {
		if cached, ok := s.cache.Get(cacheKey); ok {
			if entry, isEntry := cached.(cachedQuoteEntry); isEntry {
				q := entry.quote
				q.Cached = true
				q.CachedAt = entry.cachedAt.UTC().Format(time.RFC3339)
				q.SnapshotFreshness = computeSnapshotFreshness(q, s.now().UTC())
				return q, nil
			}
		}
	}

	var q Quote
	var fetchErr error
	switch class {
	case "cn", "hk":
		q, fetchErr = s.fetchTencentQuote(ctx, symbol)
		if fetchErr != nil {
			q, fetchErr = s.fetchYahooQuote(ctx, symbol)
		}
	case "index":
		if strings.HasPrefix(symbol, "000") || strings.HasPrefix(symbol, "399") || symbol == "^HSI" || symbol == "HSTECH.HK" || symbol == "^HSCE" {
			q, fetchErr = s.fetchTencentQuote(ctx, symbol)
			if fetchErr == nil {
				break
			}
		}
		q, fetchErr = s.fetchYahooQuote(ctx, symbol)
		if strings.EqualFold(symbol, "^TWII") {
			needTWSE := fetchErr != nil
			loc := exchangeLocationForSymbol("^TWII")
			todayDate := s.now().In(loc).Format("2006-01-02")
			if !needTWSE {
				if parsed, pErr := time.Parse(time.RFC3339, q.AsOf); pErr != nil || parsed.In(loc).Format("2006-01-02") < todayDate {
					needTWSE = true
				}
			}
			if needTWSE {
				if twseQ, _, twseErr := s.fetchTWSEWeightedIndex(ctx); twseErr == nil {
					if fetchErr != nil {
						q, fetchErr = twseQ, nil
					} else if twseQ.AsOf > q.AsOf {
						q = twseQ
					}
				}
			}
		}
	case "crypto":
		q, fetchErr = s.fetchCoinbaseStats(ctx, symbol)
		if fetchErr == nil {
			break
		}
		q, fetchErr = s.fetchCoinbaseSpot(ctx, symbol)
		if yq, yErr := s.fetchYahooQuote(ctx, symbol); yErr == nil {
			if fetchErr != nil {
				q = yq
				fetchErr = nil
			} else {
				q.Name = firstNonEmpty(yq.Name, q.Name)
				q.PrevClose = yq.PrevClose
				q.High = yq.High
				q.Low = yq.Low
				if q.PrevClose > 0 {
					q.Change = round4(q.Price - q.PrevClose)
					q.ChangePct = round4((q.Change / q.PrevClose) * 100)
				}
			}
		}
	case "perp":
		q, fetchErr = s.fetchHyperliquidPerpQuote(ctx, symbol)
	case "us":
		var fhQ, yQ Quote
		var fhErr, yErr error
		var wg sync.WaitGroup
		if s.finnhubAPIKey != "" {
			wg.Add(1)
			go func() {
				defer wg.Done()
				fhQ, fhErr = s.fetchFinnhubQuote(ctx, symbol)
			}()
		} else {
			fhErr = fmt.Errorf("finnhub disabled")
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			yQ, yErr = s.fetchYahooQuote(ctx, symbol)
		}()
		wg.Wait()

		switch {
		case fhErr == nil && yErr == nil:
			q = yQ
			q.Price = fhQ.Price
			if fhQ.PrevClose > 0 {
				q.PrevClose = fhQ.PrevClose
			}
			if fhQ.Open > 0 {
				q.Open = fhQ.Open
			}
			if fhQ.High > 0 {
				q.High = fhQ.High
			}
			if fhQ.Low > 0 {
				q.Low = fhQ.Low
			}
			q.Change = fhQ.Change
			q.ChangePct = fhQ.ChangePct
			if fhQ.AsOf > yQ.AsOf {
				q.AsOf = fhQ.AsOf
			}
			q.Source = "finnhub+yahoo"
			q.IsDelayed = false
		case fhErr == nil:
			q = fhQ
		case yErr == nil:
			q = yQ
		default:
			fetchErr = fmt.Errorf("finnhub(%v); yahoo(%v)", fhErr, yErr)
		}
	default:
		q, fetchErr = s.fetchYahooQuote(ctx, symbol)
	}

	if fetchErr != nil {
		return Quote{}, fetchErr
	}
	fetchedAt := s.now().UTC()
	q.Cached = false
	q.CachedAt = ""
	q.SnapshotFreshness = computeSnapshotFreshness(q, fetchedAt)
	s.cache.Set(cacheKey, cachedQuoteEntry{quote: q, cachedAt: fetchedAt}, 20*time.Second)
	return q, nil
}

func (s *Service) SearchSymbols(ctx context.Context, query string, limit int) ([]SymbolMatch, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, fmt.Errorf("query is required")
	}
	if limit <= 0 || limit > 15 {
		limit = 6
	}
	cacheKey := fmt.Sprintf("search:%s:%d", strings.ToLower(q), limit)
	if cached, ok := s.cache.Get(cacheKey); ok {
		return cached.([]SymbolMatch), nil
	}

	u := fmt.Sprintf("%s/v1/finance/search?q=%s&quotesCount=%d&newsCount=0", s.yahooSearchURL, url.QueryEscape(q), limit)
	var yResp struct {
		Quotes []struct {
			Symbol    string `json:"symbol"`
			ShortName string `json:"shortname"`
			LongName  string `json:"longname"`
			ExchDisp  string `json:"exchDisp"`
			QuoteType string `json:"quoteType"`
		} `json:"quotes"`
	}
	candidates := perpSearchCandidates(q, limit)
	if err := s.doGetJSON(ctx, u, map[string]string{"User-Agent": defaultBrowserUA}, maxJSONReadBytes, &yResp); err == nil && len(yResp.Quotes) > 0 {
		out := make([]SymbolMatch, 0, len(yResp.Quotes)+len(candidates))
		for _, item := range yResp.Quotes {
			if strings.TrimSpace(item.Symbol) == "" {
				continue
			}
			out = append(out, SymbolMatch{
				Symbol:   item.Symbol,
				Name:     firstNonEmpty(item.LongName, item.ShortName, item.Symbol),
				Exchange: item.ExchDisp,
				Type:     item.QuoteType,
				Source:   "yahoo",
			})
			if len(out)+len(candidates) >= limit {
				break
			}
		}
		out = mergeSearchCandidates(candidates, out, limit)
		if len(out) > 0 {
			s.cache.Set(cacheKey, out, 30*time.Minute)
			return out, nil
		}
	}

	if s.finnhubAPIKey != "" {
		fu := fmt.Sprintf("%s/search?q=%s", s.finnhubBaseURL, url.QueryEscape(q))
		var fResp struct {
			Result []struct {
				Symbol      string `json:"symbol"`
				Description string `json:"description"`
				Type        string `json:"type"`
			} `json:"result"`
		}
		if err := s.doGetJSON(ctx, fu, map[string]string{"X-Finnhub-Token": s.finnhubAPIKey}, maxJSONReadBytes, &fResp); err == nil && len(fResp.Result) > 0 {
			out := make([]SymbolMatch, 0, len(fResp.Result)+len(candidates))
			for _, item := range fResp.Result {
				if strings.TrimSpace(item.Symbol) == "" {
					continue
				}
				out = append(out, SymbolMatch{
					Symbol: item.Symbol,
					Name:   firstNonEmpty(item.Description, item.Symbol),
					Type:   item.Type,
					Source: "finnhub",
				})
				if len(out)+len(candidates) >= limit {
					break
				}
			}
			out = mergeSearchCandidates(candidates, out, limit)
			if len(out) > 0 {
				s.cache.Set(cacheKey, out, 30*time.Minute)
				return out, nil
			}
		}
	}
	if len(candidates) > 0 {
		s.cache.Set(cacheKey, candidates, 30*time.Minute)
		return candidates, nil
	}
	return nil, fmt.Errorf("no matching symbols found for %q", q)
}

var perpSearchCatalog = []string{
	"xyz:SP500",
	"xyz:XYZ100",
	"xyz:GOLD",
	"xyz:SILVER",
	"xyz:CL",
	"xyz:BRENTOIL",
	"xyz:JP225",
	"xyz:JPY",
	"xyz:EUR",
	"PAXG-USD",
}

func perpSearchCandidates(query string, limit int) []SymbolMatch {
	upper := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(query), " ", ""))
	if upper == "" {
		return nil
	}
	if strings.HasPrefix(upper, "XYZ:") {
		sym, cls, ok := NormalizeSymbol(query)
		if !ok || cls != "perp" {
			return nil
		}
		return []SymbolMatch{{Symbol: sym, Name: perpFriendlyName(sym), Exchange: "Hyperliquid", Type: "PERP", Source: "hyperliquid"}}
	}
	isPerpHint := strings.Contains(upper, "永续") || strings.Contains(upper, "PERP")
	out := make([]SymbolMatch, 0, len(perpSearchCatalog))
	for _, symbol := range perpSearchCatalog {
		matched := false
		for alias, target := range symbolAliases {
			if target.Symbol != symbol {
				continue
			}
			aliasUpper := strings.ToUpper(strings.ReplaceAll(alias, " ", ""))
			if aliasUpper == upper || (isPerpHint && target.Class == "perp" && strings.Contains(aliasUpper, upper)) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		item := SymbolMatch{Symbol: symbol, Name: perpFriendlyName(symbol), Exchange: "Hyperliquid", Type: "PERP", Source: "hyperliquid"}
		if symbol == "PAXG-USD" {
			item.Exchange = "Coinbase"
			item.Type = "CRYPTO"
			item.Source = "coinbase"
		}
		out = append(out, item)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func mergeSearchCandidates(candidates, other []SymbolMatch, limit int) []SymbolMatch {
	out := make([]SymbolMatch, 0, len(candidates)+len(other))
	seen := make(map[string]struct{})
	for _, list := range [][]SymbolMatch{candidates, other} {
		for _, m := range list {
			key := strings.ToUpper(m.Symbol)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, m)
			if len(out) >= limit {
				return out
			}
		}
	}
	return out
}

func perpFriendlyName(symbol string) string {
	switch strings.ToLower(strings.TrimSpace(symbol)) {
	case "xyz:sp500":
		return "标普500永续 (Hyperliquid)"
	case "xyz:xyz100":
		return "纳指100永续 (Hyperliquid)"
	case "xyz:gold":
		return "黄金永续 (Hyperliquid)"
	case "xyz:silver":
		return "白银永续 (Hyperliquid)"
	case "xyz:cl":
		return "WTI原油永续 (Hyperliquid)"
	case "xyz:brentoil":
		return "布伦特原油永续 (Hyperliquid)"
	case "xyz:jp225":
		return "日经225永续 (Hyperliquid)"
	case "paxg-usd":
		return "PAXG 黄金代币 (Coinbase)"
	}
	return symbol
}

func normalizeRangeAndInterval(rangeStr, interval string) (string, string) {
	r := strings.ToLower(strings.TrimSpace(rangeStr))
	switch r {
	case "1d", "5d", "10d", "1mo", "3mo", "6mo", "1y", "2y", "5y":
	case "":
		r = "1mo"
	default:
		r = "1mo"
	}
	iv := strings.ToLower(strings.TrimSpace(interval))
	switch iv {
	case "5m", "15m", "1h", "1d", "1wk", "1mo":
	case "":
		switch r {
		case "1d":
			iv = "15m"
		case "5d":
			iv = "1h"
		case "2y", "5y":
			iv = "1wk"
		default:
			iv = "1d"
		}
	default:
		iv = "1d"
	}
	return r, iv
}

func tencentBarCountForHistory(rangeStr string, days int) int {
	if days > 0 {
		return min(365, max(2, days+5))
	}
	switch rangeStr {
	case "1d":
		return 3
	case "5d":
		return 7
	case "10d":
		return 12
	case "1mo":
		return 25
	case "3mo":
		return 70
	case "6mo":
		return 130
	case "1y":
		return 255
	case "2y", "5y":
		return 365
	default:
		return 25
	}
}

func isTencentKLineEligible(symbol string) bool {
	u := strings.ToUpper(strings.TrimSpace(symbol))
	return strings.HasSuffix(u, ".SS") || strings.HasSuffix(u, ".SZ") || strings.HasSuffix(u, ".HK") || u == "^HSI" || u == "^HSTECH" || u == "^HSCE"
}

func (s *Service) GetHistories(ctx context.Context, queries []string, rangeStr string, interval string, days int) ([]HistoryResult, []string) {
	targets, resolveErrs := s.resolveAndDedupeQueries(ctx, queries, 15)
	type item struct {
		idx int
		res HistoryResult
		err string
	}
	results := make([]item, len(targets))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, target := range targets {
		wg.Add(1)
		go func(idx int, tgt resolvedMarketTarget) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			h, err := s.getHistoryResolved(ctx, tgt.symbol, tgt.class, rangeStr, interval, days)
			if err != nil {
				results[idx] = item{idx: idx, err: fmt.Sprintf("%s: %v", tgt.raw, err)}
				return
			}
			results[idx] = item{idx: idx, res: h}
		}(i, target)
	}
	wg.Wait()
	var out []HistoryResult
	errs := append([]string(nil), resolveErrs...)
	for _, r := range results {
		if r.err != "" {
			errs = append(errs, r.err)
		} else if r.res.Symbol != "" {
			out = append(out, r.res)
		}
	}
	return out, errs
}

func (s *Service) GetHistory(ctx context.Context, query string, rangeStr string, interval string) (HistoryResult, error) {
	return s.GetHistoryWithDays(ctx, query, rangeStr, interval, 0)
}

func (s *Service) GetHistoryWithDays(ctx context.Context, query string, rangeStr string, interval string, days int) (HistoryResult, error) {
	symbol, class, err := s.resolveInputSymbol(ctx, query)
	if err != nil {
		return HistoryResult{}, err
	}
	return s.getHistoryResolved(ctx, symbol, class, rangeStr, interval, days)
}

func (s *Service) getHistoryResolved(ctx context.Context, symbol, class string, rangeStr string, interval string, days int) (HistoryResult, error) {
	if days < 0 {
		days = 0
	}
	if days > 365 {
		days = 365
	}
	r, iv := normalizeRangeAndInterval(rangeStr, interval)
	if days > 0 {
		r = fmt.Sprintf("%dd", days)
		if strings.TrimSpace(interval) == "" {
			iv = "1d"
		}
	}
	cacheKey := fmt.Sprintf("hist:%s:%s:%s:%d", symbol, r, iv, days)
	if cached, ok := s.cache.Get(cacheKey); ok {
		return cached.(HistoryResult), nil
	}

	if isTencentKLineEligible(symbol) && (iv == "1d" || strings.TrimSpace(interval) == "") {
		count := tencentBarCountForHistory(r, days)
		if tcHist, tcErr := s.fetchTencentDailyHistory(ctx, symbol, count); tcErr == nil && len(tcHist.Bars) > 0 {
			tcHist.Range = r
			tcHist.AssetClass = class
			if days > 0 && len(tcHist.Bars) > days {
				tcHist.Bars = tcHist.Bars[len(tcHist.Bars)-days:]
				tcHist.PeriodStart = tcHist.Bars[0].Date
				if tcHist.Bars[0].Close > 0 {
					pct := round4(((tcHist.Bars[len(tcHist.Bars)-1].Close - tcHist.Bars[0].Close) / tcHist.Bars[0].Close) * 100)
					tcHist.PeriodChangePct = &pct
				}
			}
			s.cache.Set(cacheKey, tcHist, 5*time.Minute)
			return tcHist, nil
		}
	}

	var resp yahooChartResp
	var err error
	if days > 0 || r == "10d" {
		calDays := days
		if calDays <= 0 {
			calDays = 10
		}
		nowUnix := s.now().UTC().Unix()
		startUnix := s.now().UTC().AddDate(0, 0, -(calDays + 4)).Unix()
		resp, err = s.fetchYahooChartPeriod(ctx, symbol, startUnix, nowUnix, iv)
	} else {
		resp, err = s.fetchYahooChart(ctx, symbol, r, iv)
	}
	if err != nil {
		if strings.EqualFold(symbol, "^TWII") && (iv == "1d" || strings.TrimSpace(interval) == "") {
			if _, twseBar, twseErr := s.fetchTWSEWeightedIndex(ctx); twseErr == nil && twseBar.Date != "" {
				low, high := twseBar.Low, twseBar.High
				out := HistoryResult{
					Symbol:      "^TWII",
					Name:        "台湾加权指数",
					AssetClass:  "index",
					Currency:    "TWD",
					Range:       r,
					Interval:    "1d",
					Source:      "twse",
					PeriodStart: twseBar.Date,
					PeriodEnd:   twseBar.Date,
					PeriodHigh:  &high,
					PeriodLow:   &low,
					Bars:        []HistoryBar{twseBar},
				}
				s.cache.Set(cacheKey, out, 5*time.Minute)
				return out, nil
			}
		}
		return HistoryResult{}, err
	}
	res := resp.Chart.Result[0]
	if len(res.Timestamp) == 0 || len(res.Indicators.Quote) == 0 {
		return HistoryResult{}, fmt.Errorf("empty history for %s", symbol)
	}
	q := res.Indicators.Quote[0]
	var adj []*float64
	if len(res.Indicators.AdjClose) > 0 {
		adj = res.Indicators.AdjClose[0].AdjClose
	}

	exchLoc := resolveYahooExchangeLocation(res.Meta)
	bars := make([]HistoryBar, 0, len(res.Timestamp))
	intraday := iv == "5m" || iv == "15m" || iv == "1h"
	for i, ts := range res.Timestamp {
		if i >= len(q.Close) || q.Close[i] == nil {
			continue
		}
		closeVal := *q.Close[i]
		if !intraday && i < len(adj) && adj[i] != nil && *adj[i] > 0 {
			closeVal = *adj[i]
		}
		openVal := closeVal
		if i < len(q.Open) && q.Open[i] != nil {
			openVal = *q.Open[i]
		}
		highVal := closeVal
		if i < len(q.High) && q.High[i] != nil {
			highVal = *q.High[i]
		}
		lowVal := closeVal
		if i < len(q.Low) && q.Low[i] != nil {
			lowVal = *q.Low[i]
		}
		var vol int64
		if i < len(q.Volume) && q.Volume[i] != nil {
			vol = *q.Volume[i]
		}
		dateStr := time.Unix(ts, 0).In(exchLoc).Format("2006-01-02")
		if intraday {
			dateStr = time.Unix(ts, 0).UTC().Format("2006-01-02 15:04Z")
		}
		bar := HistoryBar{
			Date:   dateStr,
			Open:   round4(openVal),
			High:   round4(highVal),
			Low:    round4(lowVal),
			Close:  round4(closeVal),
			Volume: vol,
		}
		if !intraday && len(bars) > 0 && bars[len(bars)-1].Date == dateStr {
			bars[len(bars)-1] = bar
		} else {
			bars = append(bars, bar)
		}
	}
	sourceName := "yahoo"
	if strings.EqualFold(symbol, "^TWII") && !intraday {
		loc := exchangeLocationForSymbol("^TWII")
		todayDate := s.now().In(loc).Format("2006-01-02")
		if len(bars) == 0 || bars[len(bars)-1].Date < todayDate {
			if _, twseBar, twseErr := s.fetchTWSEWeightedIndex(ctx); twseErr == nil && twseBar.Date != "" {
				if len(bars) == 0 || twseBar.Date > bars[len(bars)-1].Date {
					bars = append(bars, twseBar)
					sourceName = "yahoo+twse"
				}
			}
		}
	}
	if len(bars) == 0 {
		return HistoryResult{}, fmt.Errorf("no valid OHLC bars for %s", symbol)
	}
	if len(bars) > 60 {
		bars = bars[len(bars)-60:]
	}
	var pHigh, pLow *float64
	for _, bar := range bars {
		if pHigh == nil || bar.High > *pHigh {
			v := bar.High
			pHigh = &v
		}
		if pLow == nil || bar.Low < *pLow {
			v := bar.Low
			pLow = &v
		}
	}
	var prevClose float64
	if len(bars) >= 2 {
		prevClose = bars[len(bars)-2].Close
	} else {
		prevClose = resolveYahooPrevClose(res.Meta, r, res.Timestamp, q.Close)
	}
	volUnit := "股"
	if class == "crypto" {
		volUnit = ""
	}
	out := HistoryResult{
		Symbol:      firstNonEmpty(res.Meta.Symbol, symbol),
		Name:        firstNonEmpty(res.Meta.ShortName, res.Meta.LongName),
		AssetClass:  class,
		Currency:    res.Meta.Currency,
		PrevClose:   prevClose,
		Range:       r,
		Interval:    iv,
		Source:      sourceName,
		VolumeUnit:  volUnit,
		PeriodStart: bars[0].Date,
		PeriodEnd:   bars[len(bars)-1].Date,
		PeriodHigh:  pHigh,
		PeriodLow:   pLow,
		Bars:        bars,
	}
	if bars[0].Close > 0 {
		pct := round4(((bars[len(bars)-1].Close - bars[0].Close) / bars[0].Close) * 100)
		out.PeriodChangePct = &pct
	}
	s.cache.Set(cacheKey, out, 5*time.Minute)
	return out, nil
}

func (s *Service) GetFundamentals(ctx context.Context, query string) (FundamentalsResult, error) {
	symbol, class, err := s.resolveInputSymbol(ctx, query)
	if err != nil {
		return FundamentalsResult{}, err
	}
	cacheKey := "fund:" + symbol
	if cached, ok := s.cache.Get(cacheKey); ok {
		return cached.(FundamentalsResult), nil
	}

	res := FundamentalsResult{Symbol: symbol}
	var sources []string
	var mu sync.Mutex
	var wg sync.WaitGroup

	if class == "us" && s.finnhubAPIKey != "" {
		wg.Add(3)
		go func() {
			defer wg.Done()
			if prof, pErr := s.fetchFinnhubProfile(ctx, symbol); pErr == nil && prof.Name != "" {
				mu.Lock()
				res.Name = prof.Name
				res.Exchange = prof.Exchange
				res.Industry = prof.FinnhubInd
				res.Currency = prof.Currency
				if prof.MarketCapM > 0 {
					v := prof.MarketCapM * 1e6
					res.MarketCap = &v
				}
				sources = append(sources, "finnhub_profile")
				mu.Unlock()
			}
		}()
		go func() {
			defer wg.Done()
			if metrics, mErr := s.fetchFinnhubMetrics(ctx, symbol); mErr == nil && len(metrics) > 0 {
				mu.Lock()
				res.PERatioTTM = metricFloat(metrics, "peBasicExclExtraTTM")
				if res.PERatioTTM == nil {
					res.PERatioTTM = metricFloat(metrics, "peNormalizedAnnual")
				}
				res.PBRatio = metricFloat(metrics, "pbQuarterly")
				res.DividendYieldPct = metricFloat(metrics, "dividendYieldIndicatedAnnual")
				res.Week52High = metricFloat(metrics, "52WeekHigh")
				res.Week52Low = metricFloat(metrics, "52WeekLow")
				res.ROE = metricFloat(metrics, "roeTTM")
				res.GrossMarginTTM = metricFloat(metrics, "grossMarginTTM")
				res.NetMarginTTM = metricFloat(metrics, "netProfitMarginTTM")
				sources = append(sources, "finnhub_metrics")
				mu.Unlock()
			}
		}()
		go func() {
			defer wg.Done()
			if earns, eErr := s.fetchFinnhubEarnings(ctx, symbol); eErr == nil && len(earns) > 0 {
				mu.Lock()
				res.RecentEarnings = earns
				sources = append(sources, "finnhub_earnings")
				mu.Unlock()
			}
		}()
	}

	if class == "us" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if entityName, annual, quarterly, sErr := s.fetchSECCompanyFundamentals(ctx, symbol); sErr == nil && (len(annual) > 0 || len(quarterly) > 0) {
				mu.Lock()
				res.SECCompanyTitle = entityName
				if res.Name == "" {
					res.Name = entityName
				}
				if res.Currency == "" {
					res.Currency = "USD"
				}
				res.AnnualReports = annual
				res.QuarterlyReports = quarterly
				sources = append(sources, "sec_edgar")
				mu.Unlock()
			}
		}()
	} else if class == "cn" || class == "hk" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if q, qErr := s.fetchTencentQuote(ctx, symbol); qErr == nil {
				mu.Lock()
				res.Name = q.Name
				res.Exchange = q.Exchange
				res.Currency = q.Currency
				res.MarketCap = q.MarketCap
				res.PERatioTTM = q.PERatio
				sources = append(sources, "tencent")
				mu.Unlock()
			}
		}()
	}

	wg.Wait()
	if len(sources) == 0 {
		return FundamentalsResult{}, fmt.Errorf("no fundamental data available for %s", symbol)
	}
	res.Sources = sources
	s.cache.Set(cacheKey, res, 30*time.Minute)
	return res, nil
}

func (s *Service) GetMacro(ctx context.Context, seriesOrQuery string, limit int) (MacroSeriesResult, error) {
	if s.fredAPIKey == "" {
		return MacroSeriesResult{}, fmt.Errorf("FRED_API_KEY is not configured")
	}
	seriesID, ok := NormalizeMacroSeries(seriesOrQuery)
	if !ok {
		found, err := s.SearchMacro(ctx, seriesOrQuery, 1)
		if err != nil || len(found) == 0 {
			return MacroSeriesResult{}, fmt.Errorf("cannot resolve FRED macro series for %q", seriesOrQuery)
		}
		seriesID = found[0].SeriesID
	}
	if limit <= 0 || limit > 30 {
		limit = 12
	}
	cacheKey := fmt.Sprintf("fred:%s:%d", seriesID, limit)
	if cached, ok := s.cache.Get(cacheKey); ok {
		return cached.(MacroSeriesResult), nil
	}

	var metaResp struct {
		Seriess []struct {
			ID               string `json:"id"`
			Title            string `json:"title"`
			Frequency        string `json:"frequency"`
			Units            string `json:"units"`
			LastUpdated      string `json:"last_updated"`
			ObservationStart string `json:"observation_start"`
		} `json:"seriess"`
	}
	metaURL := fmt.Sprintf("%s/series?series_id=%s&api_key=%s&file_type=json",
		s.fredBaseURL, url.QueryEscape(seriesID), url.QueryEscape(s.fredAPIKey))
	_ = s.doGetJSON(ctx, metaURL, map[string]string{"User-Agent": s.userAgent}, maxJSONReadBytes, &metaResp)

	obsURL := fmt.Sprintf("%s/series/observations?series_id=%s&api_key=%s&file_type=json&sort_order=desc&limit=%d",
		s.fredBaseURL, url.QueryEscape(seriesID), url.QueryEscape(s.fredAPIKey), limit*2)
	var obsResp struct {
		Observations []struct {
			Date  string `json:"date"`
			Value string `json:"value"`
		} `json:"observations"`
	}
	if err := s.doGetJSON(ctx, obsURL, map[string]string{"User-Agent": s.userAgent}, maxJSONReadBytes, &obsResp); err != nil {
		return MacroSeriesResult{}, err
	}
	var parsed []MacroObservation
	for _, row := range obsResp.Observations {
		if strings.TrimSpace(row.Value) == "." {
			continue
		}
		v, ok := parseFloat(row.Value)
		if !ok {
			continue
		}
		parsed = append(parsed, MacroObservation{Date: row.Date, Value: v})
		if len(parsed) >= limit {
			break
		}
	}
	if len(parsed) == 0 {
		return MacroSeriesResult{}, fmt.Errorf("no valid observations returned for FRED series %s", seriesID)
	}
	out := MacroSeriesResult{
		SeriesID:     seriesID,
		Observations: parsed,
		Latest:       &parsed[0],
		Source:       "fred",
	}
	if len(parsed) >= 2 {
		out.Previous = &parsed[1]
		d := round4(parsed[0].Value - parsed[1].Value)
		out.Delta = &d
	}
	if len(metaResp.Seriess) > 0 {
		m := metaResp.Seriess[0]
		out.Title = m.Title
		out.Frequency = m.Frequency
		out.Units = m.Units
		out.LastUpdated = m.LastUpdated
	}
	s.cache.Set(cacheKey, out, 30*time.Minute)
	return out, nil
}

func (s *Service) SearchMacro(ctx context.Context, query string, limit int) ([]MacroSeriesResult, error) {
	if s.fredAPIKey == "" {
		return nil, fmt.Errorf("FRED_API_KEY is not configured")
	}
	if limit <= 0 || limit > 15 {
		limit = 5
	}
	u := fmt.Sprintf("%s/series/search?search_text=%s&api_key=%s&file_type=json&limit=%d",
		s.fredBaseURL, url.QueryEscape(strings.TrimSpace(query)), url.QueryEscape(s.fredAPIKey), limit)
	var resp struct {
		Seriess []struct {
			ID          string `json:"id"`
			Title       string `json:"title"`
			Frequency   string `json:"frequency"`
			Units       string `json:"units"`
			LastUpdated string `json:"last_updated"`
		} `json:"seriess"`
	}
	if err := s.doGetJSON(ctx, u, map[string]string{"User-Agent": s.userAgent}, maxJSONReadBytes, &resp); err != nil {
		return nil, err
	}
	out := make([]MacroSeriesResult, 0, len(resp.Seriess))
	for _, row := range resp.Seriess {
		out = append(out, MacroSeriesResult{
			SeriesID:    row.ID,
			Title:       row.Title,
			Frequency:   row.Frequency,
			Units:       row.Units,
			LastUpdated: row.LastUpdated,
			Source:      "fred",
		})
	}
	return out, nil
}

func (s *Service) GetFXRates(ctx context.Context, base string, targets []string) (FXRatesResult, error) {
	b := strings.ToUpper(strings.TrimSpace(base))
	if b == "" {
		b = "USD"
	}
	cleanTargets := make([]string, 0, len(targets))
	for _, t := range targets {
		if u := strings.ToUpper(strings.TrimSpace(t)); u != "" && u != b {
			cleanTargets = append(cleanTargets, u)
		}
	}
	if len(cleanTargets) == 0 {
		cleanTargets = []string{"CNY", "HKD", "JPY", "EUR", "GBP"}
	}
	cacheKey := fmt.Sprintf("fx:%s:%s", b, strings.Join(cleanTargets, ","))
	if cached, ok := s.cache.Get(cacheKey); ok {
		return cached.(FXRatesResult), nil
	}
	u := fmt.Sprintf("%s/v1/latest?base=%s&symbols=%s",
		s.frankfurterBaseURL, url.QueryEscape(b), url.QueryEscape(strings.Join(cleanTargets, ",")))
	var resp struct {
		Base  string             `json:"base"`
		Date  string             `json:"date"`
		Rates map[string]float64 `json:"rates"`
	}
	if err := s.doGetJSON(ctx, u, map[string]string{"User-Agent": s.userAgent}, 128<<10, &resp); err != nil {
		return FXRatesResult{}, err
	}
	out := FXRatesResult{
		Base:   firstNonEmpty(resp.Base, b),
		Date:   resp.Date,
		Rates:  resp.Rates,
		Source: "frankfurter_ecb",
	}
	s.cache.Set(cacheKey, out, 15*time.Minute)
	return out, nil
}
