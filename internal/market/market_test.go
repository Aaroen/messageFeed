package market

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"
)

func TestNormalizeSymbolAndMacroAliases(t *testing.T) {
	cases := []struct {
		in      string
		wantSym string
		wantCls string
	}{
		{"英伟达", "NVDA", "us"},
		{"茅台", "600519.SS", "cn"},
		{"600519", "600519.SS", "cn"},
		{"300750", "300750.SZ", "cn"},
		{"00700", "0700.HK", "hk"},
		{"腾讯", "0700.HK", "hk"},
		{"标普500", "^GSPC", "index"},
		{"黄金", "GC=F", "commodity"},
		{"比特币", "BTC-USD", "crypto"},
		{"USDCNY", "USDCNY=X", "fx"},
		{"xyz:sp500", "xyz:SP500", "perp"},
		{"标普永续", "xyz:SP500", "perp"},
		{"黄金永续", "xyz:GOLD", "perp"},
		{"PAXG", "PAXG-USD", "crypto"},
		{"黄金代币", "PAXG-USD", "crypto"},
	}
	for _, tc := range cases {
		sym, cls, ok := NormalizeSymbol(tc.in)
		if !ok || sym != tc.wantSym || cls != tc.wantCls {
			t.Fatalf("NormalizeSymbol(%q) = (%q, %q, %v), want (%q, %q, true)", tc.in, sym, cls, ok, tc.wantSym, tc.wantCls)
		}
	}

	if id, ok := NormalizeMacroSeries("美国CPI"); !ok || id != "CPIAUCSL" {
		t.Fatalf("NormalizeMacroSeries(美国CPI) = (%q, %v), want (CPIAUCSL, true)", id, ok)
	}
	if id, ok := NormalizeMacroSeries("联邦基金利率"); !ok || id != "DFF" {
		t.Fatalf("NormalizeMacroSeries(联邦基金利率) = (%q, %v), want (DFF, true)", id, ok)
	}
}

func TestMarketServiceQuotesHistoryFundamentalsMacroFX(t *testing.T) {
	var quoteCalls atomic.Int32

	tencentSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := strings.TrimPrefix(r.URL.Path, "/q=")
		if q != "sh600519" {
			http.NotFound(w, r)
			return
		}
		fields := make([]string, 47)
		fields[0] = "1"
		fields[1] = "贵州茅台"
		fields[2] = "600519"
		fields[3] = "1516.44"
		fields[4] = "1486.40"
		fields[5] = "1490.00"
		fields[6] = "33470"
		fields[30] = "20261218150000"
		fields[31] = "30.04"
		fields[32] = "2.02"
		fields[33] = "1522.00"
		fields[34] = "1486.60"
		fields[37] = "504443"
		fields[39] = "23.07"
		fields[45] = "18956.74"
		payload := `v_sh600519="` + strings.Join(fields, "~") + `";`
		gbkBytes, _ := io.ReadAll(transform.NewReader(bytes.NewBufferString(payload), simplifiedchinese.GBK.NewEncoder()))
		_, _ = w.Write(gbkBytes)
	}))
	defer tencentSrv.Close()

	finnhubSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Finnhub-Token") != "fh-test-key" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/quote":
			quoteCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"c": 182.5, "d": 3.5, "dp": 1.955, "h": 184.0, "l": 179.0, "o": 180.0, "pc": 179.0, "t": 1797600000})
		case "/stock/profile2":
			_ = json.NewEncoder(w).Encode(map[string]any{"name": "NVIDIA Corp", "exchange": "NASDAQ", "finnhubIndustry": "Semiconductors", "currency": "USD", "marketCapitalization": 4450000.0})
		case "/stock/metric":
			_ = json.NewEncoder(w).Encode(map[string]any{"metric": map[string]any{"peBasicExclExtraTTM": 48.2, "pbQuarterly": 35.1, "52WeekHigh": 212.0, "52WeekLow": 108.0}})
		case "/calendar/earnings":
			_ = json.NewEncoder(w).Encode(map[string]any{"earningsCalendar": []map[string]any{{"date": "2026-11-20", "quarter": 3, "year": 2027, "epsEstimate": 1.15, "epsActual": 1.24}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer finnhubSrv.Close()

	yahooSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"chart": map[string]any{
				"result": []map[string]any{{
					"meta": map[string]any{
						"currency":                "USD",
						"symbol":                  "NVDA",
						"exchangeName":            "NMS",
						"fullExchangeName":        "NasdaqGS",
						"shortName":               "NVIDIA Corporation",
						"instrumentType":          "EQUITY",
						"regularMarketPrice":      181.0,
						"previousClose":           179.0,
						"regularMarketDayHigh":    184.0,
						"regularMarketDayLow":     179.0,
						"regularMarketVolume":     42000000,
						"regularMarketTime":       1797590000,
						"marketState":             "POST",
						"postMarketPrice":         183.1,
						"postMarketChangePercent": 0.33,
					},
					"timestamp": []int64{1797400000, 1797500000},
					"indicators": map[string]any{
						"quote": []map[string]any{{
							"open":   []float64{175.0, 180.0},
							"high":   []float64{178.0, 184.0},
							"low":    []float64{174.0, 178.5},
							"close":  []float64{179.0, 182.5},
							"volume": []int64{30000000, 42000000},
						}},
						"adjclose": []map[string]any{{
							"adjclose": []float64{179.0, 182.5},
						}},
					},
				}},
			},
		})
	}))
	defer yahooSrv.Close()

	secSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/files/company_tickers.json":
			_ = json.NewEncoder(w).Encode(map[string]any{"0": map[string]any{"cik_str": 1045810, "ticker": "NVDA", "title": "NVIDIA CORP"}})
		case "/api/xbrl/companyfacts/CIK0001045810.json":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"entityName": "NVIDIA CORP",
				"facts": map[string]any{
					"us-gaap": map[string]any{
						"Revenues": map[string]any{
							"units": map[string]any{
								"USD": []map[string]any{
									{"start": "2025-01-27", "end": "2026-01-25", "val": 130497000000, "fy": 2026, "fp": "FY", "form": "10-K", "filed": "2026-02-26"},
								},
							},
						},
						"NetIncomeLoss": map[string]any{
							"units": map[string]any{
								"USD": []map[string]any{
									{"start": "2025-01-27", "end": "2026-01-25", "val": 72880000000, "fy": 2026, "fp": "FY", "form": "10-K", "filed": "2026-02-26"},
								},
							},
						},
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer secSrv.Close()

	fredSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("api_key") != "fred-test-key" {
			http.Error(w, "bad key", http.StatusBadRequest)
			return
		}
		switch r.URL.Path {
		case "/series":
			_ = json.NewEncoder(w).Encode(map[string]any{"seriess": []map[string]any{{"id": "CPIAUCSL", "title": "Consumer Price Index", "frequency": "Monthly", "units": "Index 1982-1984=100"}}})
		case "/series/observations":
			_ = json.NewEncoder(w).Encode(map[string]any{"observations": []map[string]any{
				{"date": "2026-12-01", "value": "."},
				{"date": "2026-11-01", "value": "315.49"},
				{"date": "2026-10-01", "value": "314.80"},
			}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer fredSrv.Close()

	fxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"base": "USD", "date": "2026-12-18", "rates": map[string]float64{"CNY": 6.7051, "HKD": 7.8334}})
	}))
	defer fxSrv.Close()

	svc := NewService(Options{
		FinnhubAPIKey:      "fh-test-key",
		FREDAPIKey:         "fred-test-key",
		AllowLoopback:      true,
		TencentBaseURL:     tencentSrv.URL,
		FinnhubBaseURL:     finnhubSrv.URL,
		YahooBaseURL:       yahooSrv.URL,
		YahooSearchURL:     yahooSrv.URL,
		SECBrowseURL:       secSrv.URL,
		SECDataURL:         secSrv.URL,
		FREDBaseURL:        fredSrv.URL,
		FrankfurterBaseURL: fxSrv.URL,
		Now:                func() time.Time { return time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC) },
	})

	quotes, errs := svc.GetQuotes(context.Background(), []string{"茅台", "英伟达"})
	if len(errs) != 0 || len(quotes) != 2 {
		t.Fatalf("GetQuotes got quotes=%+v errs=%+v", quotes, errs)
	}
	if quotes[0].Name != "贵州茅台" || quotes[0].Price != 1516.44 || quotes[0].Source != "tencent" {
		t.Fatalf("unexpected CN quote: %+v", quotes[0])
	}
	if quotes[1].Symbol != "NVDA" || quotes[1].Price != 182.5 || quotes[1].Source != "finnhub+yahoo" || quotes[1].PostPrice == nil {
		t.Fatalf("unexpected US quote: %+v", quotes[1])
	}

	// Second call must hit cache (quoteCalls stays 1)
	quotes2, errs2 := svc.GetQuotes(context.Background(), []string{"NVDA"})
	if len(errs2) != 0 || len(quotes2) != 1 || quoteCalls.Load() != 1 {
		t.Fatalf("expected TTL cache hit, quoteCalls=%d errs=%v", quoteCalls.Load(), errs2)
	}

	hist, err := svc.GetHistory(context.Background(), "NVDA", "5d", "1d")
	if err != nil || len(hist.Bars) != 2 || hist.PeriodChangePct == nil {
		t.Fatalf("GetHistory = %+v, err=%v", hist, err)
	}

	fund, err := svc.GetFundamentals(context.Background(), "NVDA")
	if err != nil || fund.PERatioTTM == nil || len(fund.AnnualReports) != 1 || len(fund.RecentEarnings) != 1 {
		t.Fatalf("GetFundamentals = %+v, err=%v", fund, err)
	}

	macro, err := svc.GetMacro(context.Background(), "CPI", 5)
	if err != nil || macro.Latest == nil || macro.Latest.Value != 315.49 || macro.Delta == nil {
		t.Fatalf("GetMacro = %+v, err=%v", macro, err)
	}

	fx, err := svc.GetFXRates(context.Background(), "USD", []string{"CNY", "HKD"})
	if err != nil || fx.Rates["CNY"] != 6.7051 {
		t.Fatalf("GetFXRates = %+v, err=%v", fx, err)
	}
}

func float64Ptr(v float64) *float64 {
	return &v
}

func TestResolveYahooPrevClose(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatalf("LoadLocation: %v", err)
	}
	day := func(month time.Month, dayNum, hour int) int64 {
		return time.Date(2026, month, dayNum, hour, 0, 0, 0, loc).Unix()
	}

	t.Run("previous close meta priority", func(t *testing.T) {
		meta := yahooChartMeta{PreviousClose: 123, RegularMarketPreviousClose: 124, ChartPreviousClose: 110}
		if got := resolveYahooPrevClose(meta, "5d", []int64{day(12, 17, 16)}, []*float64{float64Ptr(100)}); got != 123 {
			t.Fatalf("PreviousClose priority got %v, want 123", got)
		}
		meta.PreviousClose = 0
		if got := resolveYahooPrevClose(meta, "5d", []int64{day(12, 17, 16)}, []*float64{float64Ptr(100)}); got != 124 {
			t.Fatalf("RegularMarketPreviousClose priority got %v, want 124", got)
		}
	})

	t.Run("5d index without previousClose uses previous trading day bar", func(t *testing.T) {
		meta := yahooChartMeta{
			RegularMarketTime:    day(12, 18, 16),
			ExchangeTimezoneName: "America/New_York",
			ChartPreviousClose:   50000,
		}
		timestamps := []int64{day(12, 14, 16), day(12, 15, 16), day(12, 16, 16), day(12, 17, 16), day(12, 18, 16)}
		closes := []*float64{float64Ptr(49000), float64Ptr(49500), float64Ptr(50000), float64Ptr(50500), float64Ptr(51000)}
		if got := resolveYahooPrevClose(meta, "5d", timestamps, closes); got != 50500 {
			t.Fatalf("got %v, want previous trading day close 50500", got)
		}
	})

	t.Run("just opened without today bar returns last bar", func(t *testing.T) {
		meta := yahooChartMeta{
			RegularMarketTime:    day(12, 18, 9) + 35*60,
			ExchangeTimezoneName: "America/New_York",
			ChartPreviousClose:   50000,
		}
		timestamps := []int64{day(12, 14, 16), day(12, 15, 16), day(12, 16, 16), day(12, 17, 16)}
		closes := []*float64{float64Ptr(49000), float64Ptr(49500), float64Ptr(50000), float64Ptr(50500)}
		if got := resolveYahooPrevClose(meta, "5d", timestamps, closes); got != 50500 {
			t.Fatalf("got %v, want yesterday close 50500", got)
		}
	})

	t.Run("trailing duplicate today bars and nil bars", func(t *testing.T) {
		meta := yahooChartMeta{
			RegularMarketTime:    day(12, 18, 15),
			ExchangeTimezoneName: "America/New_York",
			ChartPreviousClose:   50000,
		}
		timestamps := []int64{day(12, 16, 16), day(12, 17, 16), day(12, 18, 10), day(12, 18, 15), day(12, 18, 15)}
		closes := []*float64{float64Ptr(500), float64Ptr(505), float64Ptr(510), float64Ptr(511), nil}
		if got := resolveYahooPrevClose(meta, "5d", timestamps, closes); got != 505 {
			t.Fatalf("got %v, want previous day close 505", got)
		}
	})

	t.Run("single bar falls back to chartPreviousClose", func(t *testing.T) {
		meta := yahooChartMeta{
			RegularMarketTime:    day(12, 18, 16),
			ExchangeTimezoneName: "America/New_York",
			ChartPreviousClose:   480,
		}
		if got := resolveYahooPrevClose(meta, "1d", []int64{day(12, 18, 16)}, []*float64{float64Ptr(510)}); got != 480 {
			t.Fatalf("got %v, want chartPreviousClose fallback 480", got)
		}
	})

	t.Run("no timestamps returns second last valid close", func(t *testing.T) {
		meta := yahooChartMeta{ChartPreviousClose: 480}
		closes := []*float64{float64Ptr(100), float64Ptr(101), nil, float64Ptr(102)}
		if got := resolveYahooPrevClose(meta, "5d", nil, closes); got != 101 {
			t.Fatalf("got %v, want second last valid close 101", got)
		}
	})

	t.Run("timezone fallback uses gmtoffset", func(t *testing.T) {
		jst := time.FixedZone("JST", 9*3600)
		marketTime := time.Date(2026, 12, 18, 1, 0, 0, 0, jst).Unix()
		barTime := time.Date(2026, 12, 17, 20, 0, 0, 0, jst).Unix()
		meta := yahooChartMeta{
			RegularMarketTime:    marketTime,
			ExchangeTimezoneName: "Invalid/Zone",
			Gmtoffset:            9 * 3600,
			ChartPreviousClose:   480,
		}
		if got := resolveYahooPrevClose(meta, "5d", []int64{barTime}, []*float64{float64Ptr(505)}); got != 505 {
			t.Fatalf("gmtoffset fallback got %v, want bar close 505", got)
		}
	})
}

func TestHyperliquidPerpQuoteCacheAndPAXG(t *testing.T) {
	var hlCalls atomic.Int32
	hlSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/info" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		hlCalls.Add(1)
		var req map[string]string
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req["type"] != "metaAndAssetCtxs" || req["dex"] != "xyz" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`[
			{"universe":[{"name":"xyz:SP500"},{"name":"xyz:GOLD"},{"name":"xyz:DXY"}]},
			[
				{"markPx":"7320.6","midPx":"7320.65","oraclePx":"7318.8","prevDayPx":"7291.3","dayNtlVlm":"131116360.06","openInterest":"62872.226","funding":"0.00000625"},
				{"markPx":"3658.9","midPx":"3658.85","oraclePx":"3658.9","prevDayPx":"3650.5","dayNtlVlm":"11773983.72","openInterest":"58565.1528","funding":"0.00000625"},
				{"markPx":"97.15","midPx":null,"oraclePx":"97.15","prevDayPx":"97.15","dayNtlVlm":"0.0","openInterest":"0.0","funding":"0.0"}
			]
		]`))
	}))
	defer hlSrv.Close()

	coinbaseSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/prices/PAXG-USD/spot" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"amount": "3635.24", "base": "PAXG", "currency": "USD"}})
	}))
	defer coinbaseSrv.Close()

	yahooSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer yahooSrv.Close()

	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	svc := NewService(Options{
		AllowLoopback:           true,
		HyperliquidBaseURL:      hlSrv.URL,
		CoinbaseBaseURL:         coinbaseSrv.URL,
		YahooBaseURL:            yahooSrv.URL,
		YahooSearchURL:          yahooSrv.URL,
		CoinbaseExchangeBaseURL: "http://127.0.0.1:1",
		Now:                     func() time.Time { return now },
	})

	q, err := svc.fetchHyperliquidPerpQuote(context.Background(), "xyz:SP500")
	if err != nil {
		t.Fatalf("fetchHyperliquidPerpQuote error: %v", err)
	}
	if q.Price != 7320.6 || q.PrevClose != 7291.3 || q.Turnover != 131116360.06 || q.AssetClass != "perp" || q.Exchange != "Hyperliquid (xyz)" || q.MarketState != "PERP_24_7" || q.Source != "hyperliquid:xyz" {
		t.Fatalf("unexpected perp quote: %+v", q)
	}
	if q.FundingRate == nil || *q.FundingRate != 0.00000625 || q.OpenInterest == nil || *q.OpenInterest != 62872.226 || q.OraclePrice == nil || *q.OraclePrice != 7318.8 {
		t.Fatalf("unexpected perp optional fields: %+v", q)
	}
	if q.Name != "标普500永续 (Hyperliquid)" || q.AsOf != "2026-12-20T12:00:00Z" || q.Note == "" {
		t.Fatalf("unexpected perp metadata: %+v", q)
	}
	if _, err := svc.fetchHyperliquidPerpQuote(context.Background(), "xyz:GOLD"); err != nil {
		t.Fatalf("gold perp error: %v", err)
	}
	if hlCalls.Load() != 1 {
		t.Fatalf("expected cached snapshot reused, hlCalls=%d", hlCalls.Load())
	}

	if _, err := svc.fetchHyperliquidPerpQuote(context.Background(), "xyz:DXY"); err == nil || !strings.Contains(err.Error(), "no active orderbook liquidity") {
		t.Fatalf("expected dormant contract error, got %v", err)
	}

	quotes, errs := svc.GetQuotes(context.Background(), []string{"PAXG-USD"})
	if len(errs) != 0 || len(quotes) != 1 || quotes[0].Symbol != "PAXG-USD" || quotes[0].Price != 3635.24 || quotes[0].Source != "coinbase" {
		t.Fatalf("PAXG quote = %+v errs=%v", quotes, errs)
	}

	matches, err := svc.SearchSymbols(context.Background(), "标普永续", 6)
	if err != nil || len(matches) == 0 || matches[0].Symbol != "xyz:SP500" {
		t.Fatalf("SearchSymbols(标普永续) = %+v err=%v", matches, err)
	}
}

func TestAliasesHSTECHEtfsAndIndexConflictProtection(t *testing.T) {
	for _, tc := range []struct {
		input     string
		wantSym   string
		wantClass string
	}{
		{"^HSTECH", "HSTECH.HK", "index"},
		{"HSTECH", "HSTECH.HK", "index"},
		{"恒生科技", "HSTECH.HK", "index"},
		{"510300", "510300.SS", "cn"},
		{"588000", "588000.SS", "cn"},
		{"000300", "000300.SS", "index"},
		{"000905", "000905.SS", "index"},
		{"000688", "000688.SS", "index"},
		{"000001", "000001.SZ", "cn"}, // 平安银行 must NOT be overridden to SSE index
		{"000016", "000016.SZ", "cn"}, // 深康佳A must NOT be overridden to SSE50
		{"上证指数", "000001.SS", "index"},
		{"上证50", "000016.SS", "index"},
	} {
		sym, cls, ok := NormalizeSymbol(tc.input)
		if !ok || sym != tc.wantSym || cls != tc.wantClass {
			t.Fatalf("NormalizeSymbol(%q) = (%q, %q, %v), want (%q, %q, true)", tc.input, sym, cls, ok, tc.wantSym, tc.wantClass)
		}
	}
	if code, _, _ := toTencentCode("^HSTECH"); code != "hkHSTECH" {
		t.Fatalf("toTencentCode(^HSTECH) = %q", code)
	}
	if code, _, _ := toTencentCode("^HSI"); code != "hkHSI" {
		t.Fatalf("toTencentCode(^HSI) = %q", code)
	}
}

func TestYahooQuotePrefersRegularMarketChangePctAndNo5dChartPrevClose(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{
			"chart": {
				"result": [{
					"meta": {
						"symbol": "^TWII",
						"shortName": "TAIEX",
						"currency": "TWD",
						"regularMarketPrice": 23000,
						"regularMarketChange": 230,
						"regularMarketChangePercent": 1.0101,
						"chartPreviousClose": 22000,
						"regularMarketTime": 1798500000
					},
					"timestamp": [1798500000],
					"indicators": {"quote": [{"close": [23000]}]}
				}]
			}
		}`))
	}))
	defer srv.Close()

	svc := NewService(Options{AllowLoopback: true, YahooBaseURL: srv.URL})
	q, err := svc.fetchYahooQuote(context.Background(), "^TWII")
	if err != nil {
		t.Fatalf("fetchYahooQuote: %v", err)
	}
	if q.ChangePct != 1.0101 || q.Change != 230 || q.PrevClose != 22770 {
		t.Fatalf("expected upstream change/pct and derived prev_close=22770 (NOT chartPreviousClose 22000), got %+v", q)
	}
}

func TestTencentDailyKLineHistoryAndBatch10d(t *testing.T) {
	tcKLineSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		param := r.URL.Query().Get("param")
		switch {
		case strings.HasPrefix(param, "sh000300"):
			_, _ = w.Write([]byte(`{"code":0,"msg":"","data":{"sh000300":{"day":[["2026-12-25","3918.15","3902.84","3945.18","3900.68","0"],["2026-12-28","3891.61","3899.96","3906.31","3886.80","0"],["2026-12-29","3905.00","3940.00","3950.00","3900.00","0"]]}}}`))
		case strings.HasPrefix(param, "hkHSTECH"):
			_, _ = w.Write([]byte(`{"code":0,"msg":"","data":{"hkHSTECH":{"day":[["2026-12-28","3608.31","3495.72","3608.31","3482.70","56988401746"],["2026-12-29","3510.00","3560.00","3570.00","3500.00","40000000000"]]}}}`))
		default:
			_, _ = w.Write([]byte(`{"code":1,"msg":"not found","data":{}}`))
		}
	}))
	defer tcKLineSrv.Close()

	svc := NewService(Options{AllowLoopback: true, TencentKLineURL: tcKLineSrv.URL})
	res, errs := svc.GetHistories(context.Background(), []string{"000300.SS", "^HSTECH"}, "10d", "1d", 0)
	if len(errs) != 0 || len(res) != 2 {
		t.Fatalf("GetHistories failed: res=%+v errs=%v", res, errs)
	}
	if res[0].Source != "tencent_kline" || res[0].PrevClose != 3899.96 || res[0].Bars[2].Close != 3940.00 || res[0].Bars[2].High != 3950.00 || res[0].Bars[2].Low != 3900.00 {
		t.Fatalf("unexpected sh000300 O/C/H/L mapping: %+v", res[0])
	}
	if res[1].Source != "tencent_kline" || res[1].PrevClose != 3495.72 || len(res[1].Bars) != 2 {
		t.Fatalf("unexpected hkHSTECH history: %+v", res[1])
	}
}

func TestHKIndicesTencentFirstYahooFallback(t *testing.T) {
	encodeGBK := func(txt string) []byte {
		b, err := io.ReadAll(transform.NewReader(strings.NewReader(txt), simplifiedchinese.GBK.NewEncoder()))
		if err != nil {
			t.Fatalf("encodeGBK: %v", err)
		}
		return b
	}
	var tcFail atomic.Bool
	var tcHits, yhHits atomic.Int32
	tcSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tcHits.Add(1)
		if tcFail.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		q := strings.TrimPrefix(r.URL.Path, "/q=")
		var name, code, price, prev string
		switch q {
		case "hkHSI":
			name, code, price, prev = "恒生指数", "HSI", "22496.09", "22383.55"
		case "hkHSTECH":
			name, code, price, prev = "恒生科技指数", "HSTECH", "3512.56", "3495.72"
		case "hkHSCEI":
			name, code, price, prev = "国企指数", "HSCEI", "7646.54", "7609.85"
		default:
			_, _ = w.Write([]byte(`v_pv_none_match="1";`))
			return
		}
		fields := make([]string, 46)
		fields[1], fields[2], fields[3], fields[4], fields[5] = name, code, price, prev, prev
		fields[6], fields[30], fields[31], fields[32], fields[33], fields[34], fields[37] = "1000", "2026/12/29 16:08:28", "10", "0.50", price, prev, "5000"
		_, _ = w.Write(encodeGBK(`v_` + q + `="` + strings.Join(fields, "~") + `";`))
	}))
	defer tcSrv.Close()

	tcKLineSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		param := r.URL.Query().Get("param")
		for _, code := range []string{"hkHSI", "hkHSTECH", "hkHSCEI"} {
			if strings.HasPrefix(param, code+",") {
				_, _ = w.Write([]byte(`{"code":0,"msg":"","data":{"` + code + `":{"day":[["2026-12-28","100","101","102","99","1000"],["2026-12-29","101","102","103","100","1200"]]}}}`))
				return
			}
		}
		_, _ = w.Write([]byte(`{"code":1,"msg":"not found","data":{}}`))
	}))
	defer tcKLineSrv.Close()

	yhSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		yhHits.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"chart": map[string]any{
				"result": []map[string]any{{
					"meta": map[string]any{
						"currency": "HKD", "symbol": "^HSCE", "exchangeName": "HKG",
						"shortName": "HSCEI", "regularMarketPrice": 7650.0, "previousClose": 7609.85,
						"regularMarketTime": 1798531200, "marketState": "CLOSED",
					},
					"timestamp":  []int64{1798444800, 1798531200},
					"indicators": map[string]any{"quote": []map[string]any{{"close": []float64{7609.85, 7650.0}}}},
				}},
			},
		})
	}))
	defer yhSrv.Close()

	svc := NewService(Options{
		AllowLoopback:   true,
		TencentBaseURL:  tcSrv.URL,
		TencentKLineURL: tcKLineSrv.URL,
		YahooBaseURL:    yhSrv.URL,
	})

	quotes, errs := svc.GetQuotes(context.Background(), []string{"^HSI", "HSTECH.HK", "恒生国企"})
	if len(errs) != 0 || len(quotes) != 3 {
		t.Fatalf("GetQuotes HK indices failed: quotes=%+v errs=%v", quotes, errs)
	}
	wantSyms := []string{"^HSI", "HSTECH.HK", "^HSCE"}
	for i, want := range wantSyms {
		if quotes[i].Symbol != want || quotes[i].Source != "tencent" {
			t.Fatalf("quote[%d] = (%s, %s), want (%s, tencent)", i, quotes[i].Symbol, quotes[i].Source, want)
		}
	}
	if yhHits.Load() != 0 {
		t.Fatalf("expected 0 Yahoo hits when Tencent succeeds, got %d", yhHits.Load())
	}

	hists, hErrs := svc.GetHistories(context.Background(), []string{"^HSI", "HSTECH.HK", "国企指数"}, "5d", "1d", 0)
	if len(hErrs) != 0 || len(hists) != 3 {
		t.Fatalf("GetHistories HK indices failed: hists=%+v errs=%v", hists, hErrs)
	}
	for i, h := range hists {
		if h.Source != "tencent_kline" {
			t.Fatalf("history[%d] source = %s, want tencent_kline", i, h.Source)
		}
	}

	tcFail.Store(true)
	// Use a fresh service so the cached ^HSCE quote from Tencent is not returned.
	fbSvc := NewService(Options{
		AllowLoopback:   true,
		TencentBaseURL:  tcSrv.URL,
		TencentKLineURL: tcKLineSrv.URL,
		YahooBaseURL:    yhSrv.URL,
	})
	fallbackQuotes, fbErrs := fbSvc.GetQuotes(context.Background(), []string{"HSCEI"})
	if len(fbErrs) != 0 || len(fallbackQuotes) != 1 || fallbackQuotes[0].Source != "yahoo" || fallbackQuotes[0].Symbol != "^HSCE" {
		t.Fatalf("expected Yahoo fallback for ^HSCE, got quotes=%+v errs=%v", fallbackQuotes, fbErrs)
	}
	if yhHits.Load() != 1 || tcHits.Load() != 4 {
		t.Fatalf("unexpected hits: tc=%d yh=%d", tcHits.Load(), yhHits.Load())
	}
}

func TestGetQuotesAndHistoriesDeduplicateAfterNormalization(t *testing.T) {
	var tcQuoteHits, tcKLineHits atomic.Int32
	tcSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tcQuoteHits.Add(1)
		q := strings.TrimPrefix(r.URL.Path, "/q=")
		fields := make([]string, 46)
		if q == "hkHSTECH" {
			fields[1], fields[2], fields[3], fields[4], fields[5] = "HSTECH", "HSTECH", "3512.56", "3495.72", "3500"
		} else {
			fields[1], fields[2], fields[3], fields[4], fields[5] = "HSI", "HSI", "22496.09", "22383.55", "22400"
		}
		fields[6], fields[30], fields[31], fields[32], fields[33], fields[34], fields[37] = "100", "2026/12/29 16:08:28", "10", "0.50", fields[3], fields[4], "500"
		_, _ = w.Write([]byte(`v_` + q + `="` + strings.Join(fields, "~") + `";`))
	}))
	defer tcSrv.Close()

	tcKLineSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tcKLineHits.Add(1)
		param := r.URL.Query().Get("param")
		code := "hkHSTECH"
		if strings.HasPrefix(param, "hkHSI,") {
			code = "hkHSI"
		}
		_, _ = w.Write([]byte(`{"code":0,"msg":"","data":{"` + code + `":{"day":[["2026-12-28","100","101","102","99","1000"],["2026-12-29","101","102","103","100","1200"]]}}}`))
	}))
	defer tcKLineSrv.Close()

	svc := NewService(Options{
		AllowLoopback:   true,
		TencentBaseURL:  tcSrv.URL,
		TencentKLineURL: tcKLineSrv.URL,
	})

	quotes, qErrs := svc.GetQuotes(context.Background(), []string{"^HSTECH", "恒生科技", "HSTECH.HK"})
	if len(qErrs) != 0 || len(quotes) != 1 || quotes[0].Symbol != "HSTECH.HK" {
		t.Fatalf("expected 1 deduped HSTECH.HK quote, got quotes=%+v errs=%v", quotes, qErrs)
	}
	if tcQuoteHits.Load() != 1 {
		t.Fatalf("expected 1 upstream quote fetch, got %d", tcQuoteHits.Load())
	}

	hists, hErrs := svc.GetHistories(context.Background(), []string{"^HSTECH", "恒生科技"}, "5d", "1d", 0)
	if len(hErrs) != 0 || len(hists) != 1 || hists[0].Symbol != "HSTECH.HK" {
		t.Fatalf("expected 1 deduped HSTECH.HK history, got hists=%+v errs=%v", hists, hErrs)
	}
	if tcKLineHits.Load() != 1 {
		t.Fatalf("expected 1 upstream history fetch, got %d", tcKLineHits.Load())
	}

	// Preserve first-seen order when mixed with another symbol.
	mixed, mErrs := svc.GetQuotes(context.Background(), []string{"恒指", "^HSTECH", "HSI", "恒生科技"})
	if len(mErrs) != 0 || len(mixed) != 2 || mixed[0].Symbol != "^HSI" || mixed[1].Symbol != "HSTECH.HK" {
		t.Fatalf("expected first-seen order [^HSI, HSTECH.HK], got %+v errs=%v", mixed, mErrs)
	}
	if tcQuoteHits.Load() != 2 {
		t.Fatalf("expected only 1 additional upstream fetch for ^HSI (total 2), got %d", tcQuoteHits.Load())
	}
}

func TestYahooSingleBaselineTWSECoinbase24hAndFreshness(t *testing.T) {
	fixedNow := time.Date(2027, 1, 2, 2, 0, 0, 0, time.UTC)
	var cbHits atomic.Int32
	cbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cbHits.Add(1)
		if r.URL.Path == "/products/BTC-USD/stats" {
			_, _ = w.Write([]byte(`{"open":"50000","high":"52000","low":"49000","last":"51000","volume":"1234.5"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer cbSrv.Close()

	twseSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/indicesReport/MI_INDEX" {
			_, _ = w.Write([]byte(`[{"日期":"1160102","指數":"發行量加權股價指數","收盤指數":"39000.00","漲跌":"+","漲跌點數":"164.73","漲跌百分比":"0.42"}]`))
			return
		}
		http.NotFound(w, r)
	}))
	defer twseSrv.Close()

	yhSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"chart": map[string]any{
				"result": []map[string]any{{
					"meta": map[string]any{
						"currency": "TWD", "symbol": "^TWII", "exchangeName": "TAI",
						"exchangeTimezoneName": "Asia/Taipei", "regularMarketPrice": 38835.27,
						"regularMarketChangePercent": -0.616, "regularMarketTime": time.Date(2026, 12, 31, 5, 30, 0, 0, time.UTC).Unix(),
					},
					"timestamp": []int64{
						time.Date(2026, 12, 30, 5, 30, 0, 0, time.UTC).Unix(),
						time.Date(2026, 12, 31, 1, 0, 0, 0, time.UTC).Unix(),
						time.Date(2026, 12, 31, 5, 30, 0, 0, time.UTC).Unix(),
					},
					"indicators": map[string]any{"quote": []map[string]any{{"close": []float64{39075.91, 38900.0, 38835.27}}}},
				}},
			},
		})
	}))
	defer yhSrv.Close()

	svc := NewService(Options{
		AllowLoopback:           true,
		CoinbaseExchangeBaseURL: cbSrv.URL,
		TWSEBaseURL:             twseSrv.URL,
		YahooBaseURL:            yhSrv.URL,
		Now:                     func() time.Time { return fixedNow },
	})

	// 1. Coinbase 24h stats + cache flag + force_refresh
	q1, errs := svc.GetQuotesWithOptions(context.Background(), []string{"BTC-USD"}, false)
	if len(errs) != 0 || len(q1) != 1 || q1[0].Source != "coinbase_24h" || q1[0].PrevClose != 50000 || q1[0].ChangePct != 2 || q1[0].Cached || q1[0].SnapshotFreshness != "24h实时" {
		t.Fatalf("unexpected BTC coinbase_24h quote: %+v errs=%v", q1, errs)
	}
	q2, _ := svc.GetQuotesWithOptions(context.Background(), []string{"BTC-USD"}, false)
	if !q2[0].Cached || q2[0].CachedAt == "" || cbHits.Load() != 1 {
		t.Fatalf("expected cached quote hit (cbHits=1), got q=%+v hits=%d", q2[0], cbHits.Load())
	}
	q3, _ := svc.GetQuotesWithOptions(context.Background(), []string{"BTC-USD"}, true)
	if q3[0].Cached || cbHits.Load() != 2 {
		t.Fatalf("expected force_refresh to bypass cache (cbHits=2), got q=%+v hits=%d", q3[0], cbHits.Load())
	}

	// 2. ^TWII falls forward to fresher TWSE OpenAPI quote
	twQ, twErrs := svc.GetQuotes(context.Background(), []string{"^TWII"})
	if len(twErrs) != 0 || len(twQ) != 1 || twQ[0].Source != "twse" || twQ[0].Price != 39000 || twQ[0].SnapshotFreshness != "当日收盘" {
		t.Fatalf("expected fresher TWSE ^TWII quote, got %+v errs=%v", twQ, twErrs)
	}

	// 3. ^TWII history deduplicates same-day bars in Asia/Taipei and appends fresher TWSE bar
	hist, err := svc.GetHistory(context.Background(), "^TWII", "5d", "1d")
	if err != nil {
		t.Fatalf("GetHistory ^TWII: %v", err)
	}
	if hist.Source != "yahoo+twse" || len(hist.Bars) != 3 || hist.Bars[2].Date != "2027-01-02" || hist.PrevClose != 38835.27 || hist.VolumeUnit != "股" {
		t.Fatalf("unexpected ^TWII history: %+v", hist)
	}
}
