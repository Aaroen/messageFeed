package market

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"
)

const (
	defaultYahooBaseURL        = "https://query1.finance.yahoo.com"
	defaultYahooSearchURL      = "https://query2.finance.yahoo.com"
	defaultTencentBaseURL      = "https://qt.gtimg.cn"
	defaultTencentKLineURL     = "https://web.ifzq.gtimg.cn"
	defaultFinnhubBaseURL      = "https://finnhub.io/api/v1"
	defaultFREDBaseURL         = "https://api.stlouisfed.org/fred"
	defaultSECBrowseURL        = "https://www.sec.gov"
	defaultSECDataURL          = "https://data.sec.gov"
	defaultCoinbaseBaseURL     = "https://api.coinbase.com"
	defaultCoinbaseExchangeURL = "https://api.exchange.coinbase.com"
	defaultTWSEBaseURL         = "https://openapi.twse.com.tw"
	defaultFrankfurterBaseURL  = "https://api.frankfurter.dev"
	defaultHyperliquidBaseURL  = "https://api.hyperliquid.xyz"
	defaultBrowserUA           = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	maxJSONReadBytes           = 4 << 20
	maxSECCompanyFactsBytes    = 16 << 20
)

func (s *Service) sanitizeErr(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	for _, secret := range []string{s.finnhubAPIKey, s.fredAPIKey} {
		if trimmed := strings.TrimSpace(secret); trimmed != "" {
			msg = strings.ReplaceAll(msg, trimmed, "[REDACTED]")
		}
	}
	return fmt.Errorf("%s", msg)
}

func (s *Service) doGetBytes(ctx context.Context, targetURL string, headers map[string]string, limitBytes int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, s.sanitizeErr(err)
	}
	for k, v := range headers {
		if strings.TrimSpace(v) != "" {
			req.Header.Set(k, v)
		}
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, s.sanitizeErr(err)
	}
	defer resp.Body.Close()

	if limitBytes <= 0 {
		limitBytes = maxJSONReadBytes
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limitBytes))
	if err != nil {
		return nil, s.sanitizeErr(err)
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, fmt.Errorf("upstream rate limited (HTTP 429)")
	}
	if resp.StatusCode >= http.StatusBadRequest {
		return nil, fmt.Errorf("upstream HTTP %d", resp.StatusCode)
	}
	return raw, nil
}

func (s *Service) doGetJSON(ctx context.Context, targetURL string, headers map[string]string, limitBytes int64, dst any) error {
	raw, err := s.doGetBytes(ctx, targetURL, headers, limitBytes)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("decode json response: %w", err)
	}
	return nil
}

func (s *Service) doPostJSON(ctx context.Context, targetURL string, payload []byte, headers map[string]string, limitBytes int64, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(payload))
	if err != nil {
		return s.sanitizeErr(err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		if strings.TrimSpace(v) != "" {
			req.Header.Set(k, v)
		}
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return s.sanitizeErr(err)
	}
	defer resp.Body.Close()
	if limitBytes <= 0 {
		limitBytes = maxJSONReadBytes
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limitBytes))
	if err != nil {
		return s.sanitizeErr(err)
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return fmt.Errorf("upstream rate limited (HTTP 429)")
	}
	if resp.StatusCode >= http.StatusBadRequest {
		return fmt.Errorf("upstream HTTP %d", resp.StatusCode)
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("decode json response: %w", err)
	}
	return nil
}

type hyperliquidAssetCtx struct {
	MarkPx       *string `json:"markPx"`
	MidPx        *string `json:"midPx"`
	OraclePx     *string `json:"oraclePx"`
	PrevDayPx    *string `json:"prevDayPx"`
	DayNtlVlm    *string `json:"dayNtlVlm"`
	OpenInterest *string `json:"openInterest"`
	Funding      *string `json:"funding"`
}

func (s *Service) fetchHyperliquidPerpSnapshot(ctx context.Context, dex string) (map[string]hyperliquidAssetCtx, error) {
	cacheKey := "hl:metaAndAssetCtxs:" + dex
	if cached, ok := s.cache.Get(cacheKey); ok {
		return cached.(map[string]hyperliquidAssetCtx), nil
	}
	payload, err := json.Marshal(map[string]string{"type": "metaAndAssetCtxs", "dex": dex})
	if err != nil {
		return nil, err
	}
	var raw []json.RawMessage
	if err := s.doPostJSON(ctx, s.hyperliquidBaseURL+"/info", payload, map[string]string{"User-Agent": s.userAgent}, maxJSONReadBytes, &raw); err != nil {
		return nil, err
	}
	if len(raw) != 2 {
		return nil, fmt.Errorf("unexpected hyperliquid metaAndAssetCtxs payload for dex %s", dex)
	}
	var meta struct {
		Universe []struct {
			Name string `json:"name"`
		} `json:"universe"`
	}
	var ctxs []hyperliquidAssetCtx
	if err := json.Unmarshal(raw[0], &meta); err != nil {
		return nil, fmt.Errorf("decode hyperliquid meta: %w", err)
	}
	if err := json.Unmarshal(raw[1], &ctxs); err != nil {
		return nil, fmt.Errorf("decode hyperliquid asset ctxs: %w", err)
	}
	if len(meta.Universe) != len(ctxs) {
		return nil, fmt.Errorf("hyperliquid universe/ctx length mismatch for dex %s", dex)
	}
	out := make(map[string]hyperliquidAssetCtx, len(meta.Universe))
	for i, asset := range meta.Universe {
		name := strings.ToLower(strings.TrimSpace(asset.Name))
		if name != "" {
			out[name] = ctxs[i]
		}
	}
	s.cache.Set(cacheKey, out, 20*time.Second)
	return out, nil
}

func (s *Service) fetchHyperliquidPerpQuote(ctx context.Context, symbol string) (Quote, error) {
	symbol = strings.TrimSpace(symbol)
	parts := strings.SplitN(symbol, ":", 2)
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
		return Quote{}, fmt.Errorf("invalid hyperliquid perp symbol: %s", symbol)
	}
	dex := strings.ToLower(strings.TrimSpace(parts[0]))
	snapshot, err := s.fetchHyperliquidPerpSnapshot(ctx, dex)
	if err != nil {
		return Quote{}, err
	}
	canonical := symbol
	ctxData, ok := snapshot[strings.ToLower(symbol)]
	if !ok {
		return Quote{}, fmt.Errorf("contract %s not found on hyperliquid dex %s", symbol, dex)
	}
	midPx, ok := parseOptionalFloat(ctxData.MidPx)
	if !ok || midPx <= 0 {
		return Quote{}, fmt.Errorf("contract %s has no active orderbook liquidity", canonical)
	}
	dayNtlVlm, ok := parseOptionalFloat(ctxData.DayNtlVlm)
	if !ok || dayNtlVlm <= 0 {
		return Quote{}, fmt.Errorf("contract %s has no active orderbook liquidity", canonical)
	}
	markPx, markOK := parseOptionalFloat(ctxData.MarkPx)
	if !markOK || markPx <= 0 {
		markPx = midPx
	}
	prevDayPx, _ := parseOptionalFloat(ctxData.PrevDayPx)
	var change, changePct float64
	if prevDayPx > 0 {
		change = markPx - prevDayPx
		changePct = (change / prevDayPx) * 100
	}
	var fundingRate, openInterest, oraclePrice *float64
	if v, ok := parseOptionalFloat(ctxData.Funding); ok {
		fundingRate = &v
	}
	if v, ok := parseOptionalFloat(ctxData.OpenInterest); ok {
		openInterest = &v
	}
	if v, ok := parseOptionalFloat(ctxData.OraclePx); ok {
		oraclePrice = &v
	}
	return Quote{
		Symbol:       canonical,
		Name:         perpFriendlyName(canonical),
		AssetClass:   "perp",
		Exchange:     "Hyperliquid (" + dex + ")",
		Currency:     "USD",
		Price:        markPx,
		PrevClose:    prevDayPx,
		Change:       round4(change),
		ChangePct:    round4(changePct),
		Turnover:     dayNtlVlm,
		FundingRate:  fundingRate,
		OpenInterest: openInterest,
		OraclePrice:  oraclePrice,
		MarketState:  "PERP_24_7",
		AsOf:         s.now().UTC().Format(time.RFC3339),
		Source:       "hyperliquid:" + dex,
		IsDelayed:    false,
		Note:         "加密永续 24/7 报价，非官方现货；休市期间盘口可能偏薄，传统市场开盘后存在跳空回补风险",
	}, nil
}

func parseOptionalFloat(raw *string) (float64, bool) {
	if raw == nil {
		return 0, false
	}
	return parseFloat(*raw)
}

func toTencentCode(symbol string) (string, string, string) {
	u := strings.ToUpper(strings.TrimSpace(symbol))
	switch u {
	case "^HSI":
		return "hkHSI", "HKD", "HKEX"
	case "^HSTECH", "HSTECH.HK":
		return "hkHSTECH", "HKD", "HKEX"
	case "^HSCE", "HSCEI", "^HSCEI", "HSCE.HK":
		return "hkHSCEI", "HKD", "HKEX"
	}
	switch {
	case strings.HasSuffix(u, ".SS"):
		return "sh" + strings.TrimSuffix(u, ".SS"), "CNY", "SSE"
	case strings.HasSuffix(u, ".SZ"):
		return "sz" + strings.TrimSuffix(u, ".SZ"), "CNY", "SZSE"
	case strings.HasSuffix(u, ".HK"):
		code := strings.TrimSuffix(u, ".HK")
		for len(code) < 5 {
			code = "0" + code
		}
		return "hk" + code, "HKD", "HKEX"
	default:
		return "", "", ""
	}
}

func (s *Service) fetchTencentQuote(ctx context.Context, symbol string) (Quote, error) {
	tcCode, currency, exchange := toTencentCode(symbol)
	if tcCode == "" {
		return Quote{}, fmt.Errorf("unsupported tencent symbol: %s", symbol)
	}
	targetURL := fmt.Sprintf("%s/q=%s", s.tencentBaseURL, url.QueryEscape(tcCode))
	raw, err := s.doGetBytes(ctx, targetURL, map[string]string{"User-Agent": defaultBrowserUA}, 512<<10)
	if err != nil {
		return Quote{}, err
	}
	decoded, err := io.ReadAll(transform.NewReader(bytes.NewReader(raw), simplifiedchinese.GBK.NewDecoder()))
	if err == nil {
		raw = decoded
	}
	text := string(raw)
	start := strings.IndexByte(text, '"')
	end := strings.LastIndexByte(text, '"')
	if start < 0 || end <= start {
		return Quote{}, fmt.Errorf("tencent quote not found for %s", symbol)
	}
	parts := strings.Split(text[start+1:end], "~")
	if len(parts) < 35 {
		return Quote{}, fmt.Errorf("unexpected tencent payload fields (%d) for %s", len(parts), symbol)
	}
	price, ok := parseFloat(parts[3])
	if !ok || price <= 0 {
		return Quote{}, fmt.Errorf("tencent returned invalid price for %s", symbol)
	}
	prevClose, _ := parseFloat(parts[4])
	openPrice, _ := parseFloat(parts[5])
	change, _ := parseFloat(parts[31])
	changePct, _ := parseFloat(parts[32])
	if change == 0 && prevClose > 0 {
		change = price - prevClose
		changePct = (change / prevClose) * 100
	}
	high, _ := parseFloat(parts[33])
	low, _ := parseFloat(parts[34])
	volFloat, _ := parseFloat(parts[6])
	turnover, _ := parseFloat(parts[37])
	if strings.HasPrefix(tcCode, "sh") || strings.HasPrefix(tcCode, "sz") {
		volFloat *= 100 // lots to shares
		turnover *= 10000
	}

	var pePtr, mcapPtr *float64
	if len(parts) > 39 {
		if pe, ok := parseFloat(parts[39]); ok && pe > 0 {
			pePtr = &pe
		}
	}
	if len(parts) > 45 {
		if mcapYi, ok := parseFloat(parts[45]); ok && mcapYi > 0 {
			mcap := mcapYi * 1e8
			mcapPtr = &mcap
		}
	}

	asOf := parseTencentTimestamp(parts[30])
	assetClass := ClassifySymbol(symbol)
	marketState := ""
	note := ""
	if high == 0 && low == 0 && change == 0 {
		marketState = "PRE_OPEN"
		note = "盘前竞价阶段，尚未产出当日成交高低点"
	} else if tParsed, pErr := time.Parse(time.RFC3339, asOf); pErr == nil {
		shLoc, _ := time.LoadLocation("Asia/Shanghai")
		if shLoc == nil {
			shLoc = time.FixedZone("CST", 8*3600)
		}
		local := tParsed.In(shLoc)
		if local.Hour() == 9 && local.Minute() < 30 && high == 0 && low == 0 {
			marketState = "PRE_OPEN"
			note = "盘前竞价阶段，尚未产出当日成交高低点"
		}
	}
	return Quote{
		Symbol:      symbol,
		Name:        strings.TrimSpace(parts[1]),
		AssetClass:  assetClass,
		Exchange:    exchange,
		Currency:    currency,
		Price:       price,
		PrevClose:   prevClose,
		Open:        openPrice,
		High:        high,
		Low:         low,
		Change:      round4(change),
		ChangePct:   round4(changePct),
		Volume:      int64(volFloat),
		Turnover:    turnover,
		MarketCap:   mcapPtr,
		PERatio:     pePtr,
		MarketState: marketState,
		AsOf:        asOf,
		Source:      "tencent",
		IsDelayed:   false,
		Note:        note,
	}, nil
}

func parseTencentTimestamp(raw string) string {
	trimmed := strings.TrimSpace(raw)
	sh, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		sh = time.FixedZone("CST", 8*3600)
	}
	for _, layout := range []string{"20061215150405", "2006/01/02 15:04:05", "2006-01-02 15:04:05"} {
		if layout == "20061215150405" {
			layout = "20060102150405"
		}
		if t, parseErr := time.ParseInLocation(layout, trimmed, sh); parseErr == nil {
			return t.UTC().Format(time.RFC3339)
		}
	}
	return time.Now().UTC().Format(time.RFC3339)
}

type yahooChartMeta struct {
	Currency                   string   `json:"currency"`
	Symbol                     string   `json:"symbol"`
	ExchangeName               string   `json:"exchangeName"`
	FullExchangeName           string   `json:"fullExchangeName"`
	ShortName                  string   `json:"shortName"`
	LongName                   string   `json:"longName"`
	InstrumentType             string   `json:"instrumentType"`
	RegularMarketPrice         float64  `json:"regularMarketPrice"`
	RegularMarketChange        *float64 `json:"regularMarketChange"`
	RegularMarketChangePercent *float64 `json:"regularMarketChangePercent"`
	ChartPreviousClose         float64  `json:"chartPreviousClose"`
	PreviousClose              float64  `json:"previousClose"`
	RegularMarketPreviousClose float64  `json:"regularMarketPreviousClose"`
	Gmtoffset                  int64    `json:"gmtoffset"`
	ExchangeTimezoneName       string   `json:"exchangeTimezoneName"`
	RegularMarketDayHigh       float64  `json:"regularMarketDayHigh"`
	RegularMarketDayLow        float64  `json:"regularMarketDayLow"`
	RegularMarketVolume        int64    `json:"regularMarketVolume"`
	RegularMarketTime          int64    `json:"regularMarketTime"`
	MarketState                string   `json:"marketState"`
	PostMarketPrice            float64  `json:"postMarketPrice"`
	PostMarketChangePct        float64  `json:"postMarketChangePercent"`
	PreMarketPrice             float64  `json:"preMarketPrice"`
	PreMarketChangePct         float64  `json:"preMarketChangePercent"`
}

type yahooChartResp struct {
	Chart struct {
		Result []struct {
			Meta       yahooChartMeta `json:"meta"`
			Timestamp  []int64        `json:"timestamp"`
			Indicators struct {
				Quote []struct {
					Open   []*float64 `json:"open"`
					High   []*float64 `json:"high"`
					Low    []*float64 `json:"low"`
					Close  []*float64 `json:"close"`
					Volume []*int64   `json:"volume"`
				} `json:"quote"`
				AdjClose []struct {
					AdjClose []*float64 `json:"adjclose"`
				} `json:"adjclose"`
			} `json:"indicators"`
		} `json:"result"`
		Error *struct {
			Code        string `json:"code"`
			Description string `json:"description"`
		} `json:"error"`
	} `json:"chart"`
}

func (s *Service) fetchYahooChart(ctx context.Context, symbol, rangeStr, interval string) (yahooChartResp, error) {
	u := fmt.Sprintf("%s/v8/finance/chart/%s?range=%s&interval=%s",
		s.yahooBaseURL, url.PathEscape(symbol), url.QueryEscape(rangeStr), url.QueryEscape(interval))
	var out yahooChartResp
	if err := s.doGetJSON(ctx, u, map[string]string{"User-Agent": defaultBrowserUA}, maxJSONReadBytes, &out); err != nil {
		return yahooChartResp{}, err
	}
	if out.Chart.Error != nil {
		return yahooChartResp{}, fmt.Errorf("yahoo %s: %s", out.Chart.Error.Code, out.Chart.Error.Description)
	}
	if len(out.Chart.Result) == 0 {
		return yahooChartResp{}, fmt.Errorf("no yahoo chart data for %s", symbol)
	}
	return out, nil
}

func resolveYahooExchangeLocation(m yahooChartMeta) *time.Location {
	if name := strings.TrimSpace(m.ExchangeTimezoneName); name != "" {
		if loc, err := time.LoadLocation(name); err == nil {
			return loc
		}
	}
	if m.Gmtoffset != 0 {
		return time.FixedZone("", int(m.Gmtoffset))
	}
	return time.UTC
}

// resolveYahooPrevClose 按优先级确定真正的上一个交易日收盘价；
// 多日 range（如 5d）严禁回退到 meta.chartPreviousClose，避免把窗口起点收盘价误当昨收。
func resolveYahooPrevClose(m yahooChartMeta, rangeStr string, timestamps []int64, closes []*float64) float64 {
	if m.PreviousClose > 0 {
		return m.PreviousClose
	}
	if m.RegularMarketPreviousClose > 0 {
		return m.RegularMarketPreviousClose
	}
	type validBar struct {
		ts    int64
		close float64
	}
	valid := make([]validBar, 0, len(closes))
	hasTimestamps := false
	for i, closePtr := range closes {
		if closePtr == nil || *closePtr <= 0 {
			continue
		}
		var ts int64
		if i < len(timestamps) {
			ts = timestamps[i]
		}
		if ts > 0 {
			hasTimestamps = true
		}
		valid = append(valid, validBar{ts: ts, close: *closePtr})
	}
	if m.RegularMarketTime > 0 && hasTimestamps {
		loc := resolveYahooExchangeLocation(m)
		marketDate := time.Unix(m.RegularMarketTime, 0).In(loc).Format("2006-01-02")
		for i := len(valid) - 1; i >= 0; i-- {
			if valid[i].ts <= 0 {
				continue
			}
			barDate := time.Unix(valid[i].ts, 0).In(loc).Format("2006-01-02")
			if barDate < marketDate {
				return valid[i].close
			}
		}
	} else if len(valid) >= 2 {
		return valid[len(valid)-2].close
	}
	if strings.EqualFold(strings.TrimSpace(rangeStr), "1d") {
		return m.ChartPreviousClose
	}
	return 0
}

func (s *Service) fetchYahooChartPeriod(ctx context.Context, symbol string, period1, period2 int64, interval string) (yahooChartResp, error) {
	u := fmt.Sprintf("%s/v8/finance/chart/%s?period1=%d&period2=%d&interval=%s",
		s.yahooBaseURL, url.PathEscape(symbol), period1, period2, url.QueryEscape(interval))
	var out yahooChartResp
	if err := s.doGetJSON(ctx, u, map[string]string{"User-Agent": defaultBrowserUA}, maxJSONReadBytes, &out); err != nil {
		return yahooChartResp{}, err
	}
	if out.Chart.Error != nil {
		return yahooChartResp{}, fmt.Errorf("yahoo %s: %s", out.Chart.Error.Code, out.Chart.Error.Description)
	}
	if len(out.Chart.Result) == 0 {
		return yahooChartResp{}, fmt.Errorf("no yahoo chart data for %s", symbol)
	}
	return out, nil
}

func (s *Service) fetchYahooQuote(ctx context.Context, symbol string) (Quote, error) {
	resp, err := s.fetchYahooChart(ctx, symbol, "5d", "1d")
	if err != nil {
		return Quote{}, err
	}
	r := resp.Chart.Result[0]
	m := r.Meta
	if m.RegularMarketPrice <= 0 {
		return Quote{}, fmt.Errorf("yahoo returned empty price for %s", symbol)
	}
	var closes []*float64
	if len(r.Indicators.Quote) > 0 {
		closes = r.Indicators.Quote[0].Close
	}
	prevClose := resolveYahooPrevClose(m, "5d", r.Timestamp, closes)
	// Enforce a single consistent baseline between prevClose, change, and changePct.
	if m.RegularMarketChangePercent != nil && m.RegularMarketPrice > 0 {
		if denom := 1 + (*m.RegularMarketChangePercent / 100); denom > 0 {
			derivedPrev := round4(m.RegularMarketPrice / denom)
			if m.RegularMarketChange != nil {
				exactPrev := round4(m.RegularMarketPrice - *m.RegularMarketChange)
				if exactPrev > 0 && derivedPrev > 0 && math.Abs(exactPrev-derivedPrev)/derivedPrev <= 0.0015 {
					derivedPrev = exactPrev
				}
			}
			if derivedPrev > 0 && (prevClose <= 0 || math.Abs(prevClose-derivedPrev)/derivedPrev > 0.0015) {
				prevClose = derivedPrev
			}
		}
	} else if prevClose <= 0 && m.RegularMarketChange != nil {
		if derived := m.RegularMarketPrice - *m.RegularMarketChange; derived > 0 {
			prevClose = round4(derived)
		}
	}
	var change, changePct float64
	if m.RegularMarketChange != nil && m.RegularMarketChangePercent != nil {
		change = *m.RegularMarketChange
		changePct = *m.RegularMarketChangePercent
		if prevClose > 0 {
			consistentChange := m.RegularMarketPrice - prevClose
			if (change > 0 && changePct < 0) || (change < 0 && changePct > 0) || (math.Abs(consistentChange-change)/math.Max(math.Abs(change), 1) > 0.05) {
				change = consistentChange
			}
		}
	} else if m.RegularMarketChangePercent != nil {
		changePct = *m.RegularMarketChangePercent
		if prevClose > 0 {
			change = m.RegularMarketPrice - prevClose
		}
	} else if prevClose > 0 {
		change = m.RegularMarketPrice - prevClose
		changePct = (change / prevClose) * 100
	}
	name := strings.TrimSpace(m.ShortName)
	if name == "" {
		name = strings.TrimSpace(m.LongName)
	}
	asOf := time.Now().UTC().Format(time.RFC3339)
	if m.RegularMarketTime > 0 {
		asOf = time.Unix(m.RegularMarketTime, 0).UTC().Format(time.RFC3339)
	}
	exch := strings.TrimSpace(m.FullExchangeName)
	if exch == "" {
		exch = strings.TrimSpace(m.ExchangeName)
	}
	q := Quote{
		Symbol:      firstNonEmpty(m.Symbol, symbol),
		Name:        name,
		AssetClass:  ClassifySymbol(symbol),
		Exchange:    exch,
		Currency:    m.Currency,
		Price:       m.RegularMarketPrice,
		PrevClose:   prevClose,
		High:        m.RegularMarketDayHigh,
		Low:         m.RegularMarketDayLow,
		Change:      round4(change),
		ChangePct:   round4(changePct),
		Volume:      m.RegularMarketVolume,
		MarketState: m.MarketState,
		AsOf:        asOf,
		Source:      "yahoo",
		IsDelayed:   m.InstrumentType == "EQUITY" && m.ExchangeName != "NMS" && m.ExchangeName != "NYQ",
	}
	if len(r.Indicators.Quote) > 0 && len(r.Indicators.Quote[0].Open) > 0 {
		opens := r.Indicators.Quote[0].Open
		for i := len(opens) - 1; i >= 0; i-- {
			if opens[i] != nil {
				q.Open = *opens[i]
				break
			}
		}
	}
	if m.PostMarketPrice > 0 {
		p := m.PostMarketPrice
		q.PostPrice = &p
		pct := round4(m.PostMarketChangePct)
		q.PostChangePct = &pct
	}
	if m.PreMarketPrice > 0 {
		p := m.PreMarketPrice
		q.PrePrice = &p
		pct := round4(m.PreMarketChangePct)
		q.PreChangePct = &pct
	}
	return q, nil
}

func (s *Service) fetchFinnhubQuote(ctx context.Context, symbol string) (Quote, error) {
	if s.finnhubAPIKey == "" {
		return Quote{}, fmt.Errorf("finnhub api key not configured")
	}
	u := fmt.Sprintf("%s/quote?symbol=%s", s.finnhubBaseURL, url.QueryEscape(symbol))
	var out struct {
		C  float64 `json:"c"`
		D  float64 `json:"d"`
		DP float64 `json:"dp"`
		H  float64 `json:"h"`
		L  float64 `json:"l"`
		O  float64 `json:"o"`
		PC float64 `json:"pc"`
		T  int64   `json:"t"`
	}
	if err := s.doGetJSON(ctx, u, map[string]string{"X-Finnhub-Token": s.finnhubAPIKey}, 256<<10, &out); err != nil {
		return Quote{}, err
	}
	if out.C <= 0 {
		return Quote{}, fmt.Errorf("finnhub returned empty quote for %s", symbol)
	}
	asOf := time.Now().UTC().Format(time.RFC3339)
	if out.T > 0 {
		asOf = time.Unix(out.T, 0).UTC().Format(time.RFC3339)
	}
	return Quote{
		Symbol:     symbol,
		AssetClass: ClassifySymbol(symbol),
		Currency:   "USD",
		Price:      out.C,
		PrevClose:  out.PC,
		Open:       out.O,
		High:       out.H,
		Low:        out.L,
		Change:     round4(out.D),
		ChangePct:  round4(out.DP),
		AsOf:       asOf,
		Source:     "finnhub",
		IsDelayed:  false,
	}, nil
}

func (s *Service) fetchCoinbaseSpot(ctx context.Context, symbol string) (Quote, error) {
	pair := strings.ToUpper(strings.TrimSpace(symbol))
	if !strings.Contains(pair, "-") {
		pair += "-USD"
	}
	u := fmt.Sprintf("%s/v2/prices/%s/spot", s.coinbaseBaseURL, url.PathEscape(pair))
	var out struct {
		Data struct {
			Amount   string `json:"amount"`
			Base     string `json:"base"`
			Currency string `json:"currency"`
		} `json:"data"`
	}
	if err := s.doGetJSON(ctx, u, map[string]string{"User-Agent": s.userAgent}, 128<<10, &out); err != nil {
		return Quote{}, err
	}
	price, ok := parseFloat(out.Data.Amount)
	if !ok || price <= 0 {
		return Quote{}, fmt.Errorf("coinbase returned invalid price for %s", pair)
	}
	return Quote{
		Symbol:      pair,
		Name:        out.Data.Base,
		AssetClass:  "crypto",
		Exchange:    "Coinbase",
		Currency:    firstNonEmpty(out.Data.Currency, "USD"),
		Price:       price,
		MarketState: "24/7",
		AsOf:        time.Now().UTC().Format(time.RFC3339),
		Source:      "coinbase",
		IsDelayed:   false,
	}, nil
}

type finnhubProfileResp struct {
	Name       string  `json:"name"`
	Exchange   string  `json:"exchange"`
	FinnhubInd string  `json:"finnhubIndustry"`
	Currency   string  `json:"currency"`
	MarketCapM float64 `json:"marketCapitalization"`
	ShareOutM  float64 `json:"shareOutstanding"`
}

func (s *Service) fetchFinnhubProfile(ctx context.Context, symbol string) (finnhubProfileResp, error) {
	if s.finnhubAPIKey == "" {
		return finnhubProfileResp{}, fmt.Errorf("finnhub api key missing")
	}
	u := fmt.Sprintf("%s/stock/profile2?symbol=%s", s.finnhubBaseURL, url.QueryEscape(symbol))
	var out finnhubProfileResp
	if err := s.doGetJSON(ctx, u, map[string]string{"X-Finnhub-Token": s.finnhubAPIKey}, 256<<10, &out); err != nil {
		return finnhubProfileResp{}, err
	}
	return out, nil
}

func (s *Service) fetchFinnhubMetrics(ctx context.Context, symbol string) (map[string]any, error) {
	if s.finnhubAPIKey == "" {
		return nil, fmt.Errorf("finnhub api key missing")
	}
	u := fmt.Sprintf("%s/stock/metric?symbol=%s&metric=all", s.finnhubBaseURL, url.QueryEscape(symbol))
	var out struct {
		Metric map[string]any `json:"metric"`
	}
	if err := s.doGetJSON(ctx, u, map[string]string{"X-Finnhub-Token": s.finnhubAPIKey}, 1<<20, &out); err != nil {
		return nil, err
	}
	return out.Metric, nil
}

func (s *Service) fetchFinnhubEarnings(ctx context.Context, symbol string) ([]EarningsItem, error) {
	if s.finnhubAPIKey == "" {
		return nil, fmt.Errorf("finnhub api key missing")
	}
	now := time.Now().UTC()
	from := now.AddDate(0, -9, 0).Format("2006-01-02")
	to := now.AddDate(0, 4, 0).Format("2006-01-02")
	u := fmt.Sprintf("%s/calendar/earnings?from=%s&to=%s&symbol=%s", s.finnhubBaseURL, from, to, url.QueryEscape(symbol))
	var out struct {
		EarningsCalendar []struct {
			Date        string   `json:"date"`
			Quarter     int      `json:"quarter"`
			Year        int      `json:"year"`
			EPSEstimate *float64 `json:"epsEstimate"`
			EPSActual   *float64 `json:"epsActual"`
			RevEstimate *float64 `json:"revenueEstimate"`
			RevActual   *float64 `json:"revenueActual"`
		} `json:"earningsCalendar"`
	}
	if err := s.doGetJSON(ctx, u, map[string]string{"X-Finnhub-Token": s.finnhubAPIKey}, 512<<10, &out); err != nil {
		return nil, err
	}
	items := make([]EarningsItem, 0, len(out.EarningsCalendar))
	for _, row := range out.EarningsCalendar {
		items = append(items, EarningsItem{
			Date:        row.Date,
			Quarter:     row.Quarter,
			Year:        row.Year,
			EPSEstimate: row.EPSEstimate,
			EPSActual:   row.EPSActual,
			RevEstimate: row.RevEstimate,
			RevActual:   row.RevActual,
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Date > items[j].Date })
	if len(items) > 4 {
		items = items[:4]
	}
	return items, nil
}

func (s *Service) resolveSECCIK(ctx context.Context, ticker string) (string, string, error) {
	upper := strings.ToUpper(strings.TrimSpace(ticker))
	if cached, ok := s.cache.Get("sec:tickers"); ok {
		if m, okMap := cached.(map[string]secTickerInfo); okMap {
			if info, found := m[upper]; found {
				return fmt.Sprintf("%010d", info.CIK), info.Title, nil
			}
			return "", "", fmt.Errorf("ticker %s not found in SEC directory", upper)
		}
	}
	u := fmt.Sprintf("%s/files/company_tickers.json", s.secBrowseURL)
	var raw map[string]secTickerInfo
	if err := s.doGetJSON(ctx, u, map[string]string{"User-Agent": s.userAgent}, maxSECCompanyFactsBytes, &raw); err != nil {
		return "", "", err
	}
	byTicker := make(map[string]secTickerInfo, len(raw))
	for _, entry := range raw {
		t := strings.ToUpper(strings.TrimSpace(entry.Ticker))
		if t != "" {
			byTicker[t] = entry
		}
	}
	s.cache.Set("sec:tickers", byTicker, 12*time.Hour)
	info, found := byTicker[upper]
	if !found {
		return "", "", fmt.Errorf("ticker %s not found in SEC directory", upper)
	}
	return fmt.Sprintf("%010d", info.CIK), info.Title, nil
}

type secTickerInfo struct {
	CIK    int64  `json:"cik_str"`
	Ticker string `json:"ticker"`
	Title  string `json:"title"`
}

type secCompanyFactsResp struct {
	EntityName string `json:"entityName"`
	Facts      struct {
		USGAAP map[string]struct {
			Units map[string][]secFactPoint `json:"units"`
		} `json:"us-gaap"`
	} `json:"facts"`
}

type secFactPoint struct {
	Start string  `json:"start"`
	End   string  `json:"end"`
	Val   float64 `json:"val"`
	FY    int     `json:"fy"`
	FP    string  `json:"fp"`
	Form  string  `json:"form"`
	Filed string  `json:"filed"`
}

func (s *Service) fetchSECCompanyFundamentals(ctx context.Context, symbol string) (string, []FinancialPeriod, []FinancialPeriod, error) {
	cik, title, err := s.resolveSECCIK(ctx, symbol)
	if err != nil {
		return "", nil, nil, err
	}
	cacheKey := "sec:facts:" + cik
	var facts secCompanyFactsResp
	if cached, ok := s.cache.Get(cacheKey); ok {
		facts = cached.(secCompanyFactsResp)
	} else {
		u := fmt.Sprintf("%s/api/xbrl/companyfacts/CIK%s.json", s.secDataURL, cik)
		if err := s.doGetJSON(ctx, u, map[string]string{"User-Agent": s.userAgent}, maxSECCompanyFactsBytes, &facts); err != nil {
			return "", nil, nil, err
		}
		s.cache.Set(cacheKey, facts, 6*time.Hour)
	}
	entityName := firstNonEmpty(facts.EntityName, title)
	annual, quarterly := extractSECFinancialPeriods(facts)
	return entityName, annual, quarterly, nil
}

func extractSECFinancialPeriods(facts secCompanyFactsResp) ([]FinancialPeriod, []FinancialPeriod) {
	revTags := []string{"RevenueFromContractWithCustomerExcludingAssessedTax", "Revenues", "SalesRevenueNet"}
	niTags := []string{"NetIncomeLoss"}
	epsTags := []string{"EarningsPerShareDiluted"}
	ocfTags := []string{"NetCashProvidedByUsedInOperatingActivities"}

	collectMetric := func(tags []string, unit string, annual bool, isSet func(*FinancialPeriod) bool, assign func(*FinancialPeriod, float64), out map[string]*FinancialPeriod) {
		for _, tag := range tags {
			concept, ok := facts.Facts.USGAAP[tag]
			if !ok {
				continue
			}
			points := concept.Units[unit]
			if len(points) == 0 {
				continue
			}
			for _, pt := range points {
				if annual && pt.Form != "10-K" {
					continue
				}
				if !annual && pt.Form != "10-Q" {
					continue
				}
				if pt.End == "" {
					continue
				}
				days := durationDays(pt.Start, pt.End)
				if annual && days > 0 && (days < 300 || days > 390) {
					continue
				}
				if !annual && days > 0 && (days < 60 || days > 110) {
					continue
				}
				key := pt.Form + "|" + pt.End
				row, exists := out[key]
				if !exists {
					row = &FinancialPeriod{
						Form:         pt.Form,
						FiscalYear:   pt.FY,
						FiscalPeriod: pt.FP,
						PeriodEnd:    pt.End,
						Filed:        pt.Filed,
					}
					out[key] = row
				} else if pt.Filed > row.Filed {
					row.Filed = pt.Filed
					if pt.FY > 0 {
						row.FiscalYear = pt.FY
					}
					if pt.FP != "" {
						row.FiscalPeriod = pt.FP
					}
				}
				if !isSet(row) {
					val := pt.Val
					assign(row, val)
				}
			}
		}
	}

	buildSorted := func(annual bool, limit int) []FinancialPeriod {
		m := map[string]*FinancialPeriod{}
		collectMetric(revTags, "USD", annual, func(p *FinancialPeriod) bool { return p.Revenue != nil }, func(p *FinancialPeriod, v float64) { p.Revenue = &v }, m)
		collectMetric(niTags, "USD", annual, func(p *FinancialPeriod) bool { return p.NetIncome != nil }, func(p *FinancialPeriod, v float64) { p.NetIncome = &v }, m)
		collectMetric(epsTags, "USD/shares", annual, func(p *FinancialPeriod) bool { return p.EPSDiluted != nil }, func(p *FinancialPeriod, v float64) { p.EPSDiluted = &v }, m)
		collectMetric(ocfTags, "USD", annual, func(p *FinancialPeriod) bool { return p.OperatingCashFlw != nil }, func(p *FinancialPeriod, v float64) { p.OperatingCashFlw = &v }, m)
		out := make([]FinancialPeriod, 0, len(m))
		for _, p := range m {
			out = append(out, *p)
		}
		sort.Slice(out, func(i, j int) bool { return out[i].PeriodEnd > out[j].PeriodEnd })
		if len(out) > limit {
			out = out[:limit]
		}
		return out
	}

	return buildSorted(true, 4), buildSorted(false, 4)
}

func durationDays(start, end string) int {
	if start == "" || end == "" {
		return 0
	}
	t1, err1 := time.Parse("2006-01-02", start)
	t2, err2 := time.Parse("2006-01-02", end)
	if err1 != nil || err2 != nil {
		return 0
	}
	return int(t2.Sub(t1).Hours() / 24)
}

func parseFloat(raw string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func metricFloat(m map[string]any, key string) *float64 {
	if m == nil {
		return nil
	}
	raw, ok := m[key]
	if !ok || raw == nil {
		return nil
	}
	switch v := raw.(type) {
	case float64:
		c := v
		return &c
	case int64:
		c := float64(v)
		return &c
	default:
		return nil
	}
}

func round4(v float64) float64 {
	return float64(int64(v*10000+0.5)) / 10000
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// fetchTencentDailyHistory 从腾讯 web.ifzq.gtimg.cn 获取 A 股/港股指数与个股日线 K 线。
// 腾讯返回数组顺序为 [date, open, close, high, low, volume]（注意 close 在 high/low 之前）。
func (s *Service) fetchTencentDailyHistory(ctx context.Context, symbol string, count int) (HistoryResult, error) {
	tcCode, currency, _ := toTencentCode(symbol)
	if tcCode == "" {
		return HistoryResult{}, fmt.Errorf("unsupported tencent kline symbol: %s", symbol)
	}
	if count < 2 {
		count = 5
	}
	if count > 365 {
		count = 365
	}
	targetURL := fmt.Sprintf("%s/appstock/app/fqkline/get?param=%s,day,,,%d,qfq",
		s.tencentKLineBaseURL, url.QueryEscape(tcCode), count)
	var resp struct {
		Code int                        `json:"code"`
		Msg  string                     `json:"msg"`
		Data map[string]json.RawMessage `json:"data"`
	}
	if err := s.doGetJSON(ctx, targetURL, map[string]string{"User-Agent": defaultBrowserUA}, maxJSONReadBytes, &resp); err != nil {
		return HistoryResult{}, err
	}
	if resp.Code != 0 {
		return HistoryResult{}, fmt.Errorf("tencent kline error code=%d msg=%s", resp.Code, resp.Msg)
	}
	rawNode, ok := resp.Data[tcCode]
	if !ok || len(rawNode) == 0 {
		return HistoryResult{}, fmt.Errorf("tencent kline missing symbol %s", tcCode)
	}
	var symData struct {
		QFQDay [][]json.RawMessage `json:"qfqday"`
		Day    [][]json.RawMessage `json:"day"`
	}
	if err := json.Unmarshal(rawNode, &symData); err != nil {
		return HistoryResult{}, err
	}
	rows := symData.QFQDay
	if len(rows) == 0 {
		rows = symData.Day
	}
	if len(rows) == 0 {
		return HistoryResult{}, fmt.Errorf("tencent kline empty for %s", tcCode)
	}
	parseCell := func(cell json.RawMessage) string {
		var sVal string
		if err := json.Unmarshal(cell, &sVal); err == nil {
			return strings.TrimSpace(sVal)
		}
		return strings.Trim(strings.TrimSpace(string(cell)), `"`)
	}
	bars := make([]HistoryBar, 0, len(rows))
	var pHigh, pLow *float64
	for _, row := range rows {
		if len(row) < 6 {
			continue
		}
		date := parseCell(row[0])
		openVal, okO := parseFloat(parseCell(row[1]))
		closeVal, okC := parseFloat(parseCell(row[2]))
		highVal, okH := parseFloat(parseCell(row[3]))
		lowVal, okL := parseFloat(parseCell(row[4]))
		volFloat, _ := parseFloat(parseCell(row[5]))
		if date == "" || !okC || closeVal <= 0 {
			continue
		}
		if !okO {
			openVal = closeVal
		}
		if !okH {
			highVal = closeVal
		}
		if !okL {
			lowVal = closeVal
		}
		bars = append(bars, HistoryBar{
			Date:   date,
			Open:   round4(openVal),
			High:   round4(highVal),
			Low:    round4(lowVal),
			Close:  round4(closeVal),
			Volume: int64(volFloat),
		})
		if pHigh == nil || highVal > *pHigh {
			v := round4(highVal)
			pHigh = &v
		}
		if pLow == nil || lowVal < *pLow {
			v := round4(lowVal)
			pLow = &v
		}
	}
	if len(bars) == 0 {
		return HistoryResult{}, fmt.Errorf("tencent kline produced 0 valid bars for %s", tcCode)
	}
	var prevClose float64
	if len(bars) >= 2 {
		prevClose = bars[len(bars)-2].Close
	}
	volUnit := "股"
	switch {
	case strings.HasPrefix(tcCode, "sh") || strings.HasPrefix(tcCode, "sz"):
		volUnit = "手"
	case tcCode == "hkHSI" || tcCode == "hkHSTECH" || tcCode == "hkHSCEI":
		volUnit = "港元成交额"
	}
	out := HistoryResult{
		Symbol:      symbol,
		AssetClass:  ClassifySymbol(symbol),
		Currency:    currency,
		PrevClose:   prevClose,
		Interval:    "1d",
		Source:      "tencent_kline",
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
	return out, nil
}

func (s *Service) fetchCoinbaseStats(ctx context.Context, symbol string) (Quote, error) {
	pair := strings.ToUpper(strings.TrimSpace(symbol))
	if !strings.Contains(pair, "-") {
		pair += "-USD"
	}
	u := fmt.Sprintf("%s/products/%s/stats", s.coinbaseExchangeURL, url.PathEscape(pair))
	var out struct {
		Open   string `json:"open"`
		High   string `json:"high"`
		Low    string `json:"low"`
		Last   string `json:"last"`
		Volume string `json:"volume"`
	}
	if err := s.doGetJSON(ctx, u, map[string]string{"User-Agent": s.userAgent}, 128<<10, &out); err != nil {
		return Quote{}, err
	}
	price, ok := parseFloat(out.Last)
	if !ok || price <= 0 {
		return Quote{}, fmt.Errorf("coinbase stats returned invalid last price for %s", pair)
	}
	openVal, _ := parseFloat(out.Open)
	highVal, _ := parseFloat(out.High)
	lowVal, _ := parseFloat(out.Low)
	volVal, _ := parseFloat(out.Volume)
	var change, changePct float64
	if openVal > 0 {
		change = price - openVal
		changePct = (change / openVal) * 100
	}
	base := strings.SplitN(pair, "-", 2)[0]
	return Quote{
		Symbol:      pair,
		Name:        base,
		AssetClass:  "crypto",
		Exchange:    "Coinbase",
		Currency:    "USD",
		Price:       price,
		PrevClose:   openVal,
		Open:        openVal,
		High:        highVal,
		Low:         lowVal,
		Change:      round4(change),
		ChangePct:   round4(changePct),
		Volume:      int64(volVal),
		MarketState: "24/7",
		AsOf:        s.now().UTC().Format(time.RFC3339),
		Source:      "coinbase_24h",
		IsDelayed:   false,
	}, nil
}

func (s *Service) fetchTWSEWeightedIndex(ctx context.Context) (Quote, HistoryBar, error) {
	u := s.twseBaseURL + "/v1/indicesReport/MI_INDEX"
	var rows []map[string]string
	if err := s.doGetJSON(ctx, u, map[string]string{"User-Agent": s.userAgent}, 2<<20, &rows); err != nil {
		return Quote{}, HistoryBar{}, err
	}
	var target map[string]string
	for _, row := range rows {
		if strings.TrimSpace(row["指數"]) == "發行量加權股價指數" {
			target = row
			break
		}
	}
	if target == nil {
		return Quote{}, HistoryBar{}, fmt.Errorf("twse MI_INDEX missing weighted index row")
	}
	cleanNum := func(raw string) (float64, bool) {
		return parseFloat(strings.ReplaceAll(strings.TrimSpace(raw), ",", ""))
	}
	closeVal, ok := cleanNum(target["收盤指數"])
	if !ok || closeVal <= 0 {
		return Quote{}, HistoryBar{}, fmt.Errorf("twse invalid close value: %q", target["收盤指數"])
	}
	rocDate := strings.TrimSpace(target["日期"])
	if len(rocDate) < 6 {
		return Quote{}, HistoryBar{}, fmt.Errorf("twse invalid date: %q", rocDate)
	}
	rocYear, err := strconv.Atoi(rocDate[:len(rocDate)-4])
	if err != nil {
		return Quote{}, HistoryBar{}, fmt.Errorf("twse invalid roc year: %q", rocDate)
	}
	monthStr := rocDate[len(rocDate)-4 : len(rocDate)-2]
	dayStr := rocDate[len(rocDate)-2:]
	dateStr := fmt.Sprintf("%04d-%s-%s", rocYear+1911, monthStr, dayStr)
	tpeLoc, _ := time.LoadLocation("Asia/Taipei")
	if tpeLoc == nil {
		tpeLoc = time.FixedZone("CST", 8*3600)
	}
	closeTime, err := time.ParseInLocation("2006-01-02 15:04:05", dateStr+" 13:30:00", tpeLoc)
	if err != nil {
		closeTime = s.now().UTC()
	}
	absDiff, _ := cleanNum(target["漲跌點數"])
	signedDiff := absDiff
	if strings.Contains(target["漲跌"], "-") {
		signedDiff = -absDiff
	}
	pct, pctOK := cleanNum(target["漲跌百分比"])
	prevClose := round4(closeVal - signedDiff)
	if !pctOK && prevClose > 0 {
		pct = round4((signedDiff / prevClose) * 100)
	}
	q := Quote{
		Symbol:      "^TWII",
		Name:        "台湾加权指数",
		AssetClass:  "index",
		Exchange:    "TWSE",
		Currency:    "TWD",
		Price:       round4(closeVal),
		PrevClose:   prevClose,
		Change:      round4(signedDiff),
		ChangePct:   round4(pct),
		MarketState: "CLOSED",
		AsOf:        closeTime.UTC().Format(time.RFC3339),
		Source:      "twse",
		IsDelayed:   false,
	}
	bar := HistoryBar{
		Date:  dateStr,
		Open:  round4(closeVal),
		High:  round4(closeVal),
		Low:   round4(closeVal),
		Close: round4(closeVal),
	}
	return q, bar, nil
}
