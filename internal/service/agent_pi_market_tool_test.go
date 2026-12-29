package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"messagefeed/internal/market"
)

func TestExecuteInternalMarketTools(t *testing.T) {
	finnhubSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/quote":
			_ = json.NewEncoder(w).Encode(map[string]any{"c": 182.5, "d": 3.5, "dp": 1.955, "h": 184.0, "l": 179.0, "o": 180.0, "pc": 179.0, "t": 1797600000})
		case "/stock/metric":
			_ = json.NewEncoder(w).Encode(map[string]any{"metric": map[string]any{"peBasicExclExtraTTM": 45.2}})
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
						"currency": "USD", "symbol": "NVDA", "exchangeName": "NMS", "fullExchangeName": "NasdaqGS",
						"shortName": "NVIDIA", "regularMarketPrice": 182.5, "previousClose": 179.0,
						"regularMarketDayHigh": 184.0, "regularMarketDayLow": 179.0, "regularMarketTime": 1797600000,
						"marketState": "REGULAR",
					},
					"timestamp": []int64{1797500000, 1797600000},
					"indicators": map[string]any{
						"quote": []map[string]any{{"open": []float64{178, 180}, "high": []float64{180, 184}, "low": []float64{177, 179}, "close": []float64{179, 182.5}, "volume": []int64{1000, 2000}}},
					},
				}},
			},
		})
	}))
	defer yahooSrv.Close()

	fredSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/series") {
			_ = json.NewEncoder(w).Encode(map[string]any{"seriess": []map[string]any{{"id": "DFF", "title": "Federal Funds Effective Rate", "frequency": "Daily", "units": "Percent"}}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"observations": []map[string]any{{"date": "2026-12-17", "value": "3.64"}, {"date": "2026-12-16", "value": "3.64"}}})
	}))
	defer fredSrv.Close()

	fxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"base": "USD", "date": "2026-12-18", "rates": map[string]float64{"CNY": 6.7051}})
	}))
	defer fxSrv.Close()

	mkt := market.NewService(market.Options{
		FinnhubAPIKey:      "fh-test",
		FREDAPIKey:         "fred-test",
		AllowLoopback:      true,
		FinnhubBaseURL:     finnhubSrv.URL,
		YahooBaseURL:       yahooSrv.URL,
		YahooSearchURL:     yahooSrv.URL,
		SECBrowseURL:       yahooSrv.URL,
		SECDataURL:         yahooSrv.URL,
		FREDBaseURL:        fredSrv.URL,
		FrankfurterBaseURL: fxSrv.URL,
		Now:                func() time.Time { return time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC) },
	})

	svc := NewAgentConversationService(newFakeAgentConversationRepository(), WithAgentConversationMarketService(mkt))

	qRes, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID: 1, Tool: PiToolMarketQuote, Arguments: json.RawMessage(`{"symbols":["NVDA"]}`),
	})
	if err != nil || !qRes.OK || !strings.Contains(qRes.Content, "182.5") || !strings.Contains(qRes.Content, "来源 ") {
		t.Fatalf("market_quote failed: res=%+v err=%v", qRes, err)
	}

	hRes, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID: 1, Tool: PiToolMarketHistory, Arguments: json.RawMessage(`{"symbol":"NVDA","range":"5d"}`),
	})
	if err != nil || !hRes.OK || !strings.Contains(hRes.Content, "NVDA") {
		t.Fatalf("market_history failed: res=%+v err=%v", hRes, err)
	}

	fRes, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID: 1, Tool: PiToolMarketFundamentals, Arguments: json.RawMessage(`{"symbol":"NVDA"}`),
	})
	if err != nil || !fRes.OK || !strings.Contains(fRes.Content, "45.2") {
		t.Fatalf("market_fundamentals failed: res=%+v err=%v", fRes, err)
	}

	mRes, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID: 1, Tool: PiToolMarketMacro, Arguments: json.RawMessage(`{"series_id":"DFF"}`),
	})
	if err != nil || !mRes.OK || !strings.Contains(mRes.Content, "3.64") {
		t.Fatalf("market_macro series failed: res=%+v err=%v", mRes, err)
	}

	fxRes, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID: 1, Tool: PiToolMarketMacro, Arguments: json.RawMessage(`{"action":"fx","base":"USD","targets":["CNY"]}`),
	})
	if err != nil || !fxRes.OK || !strings.Contains(fxRes.Content, "6.7051") {
		t.Fatalf("market_macro fx failed: res=%+v err=%v", fxRes, err)
	}
}

func TestExecuteMarketQuotePerpFormatting(t *testing.T) {
	hlSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/info" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`[
			{"universe":[{"name":"xyz:SP500"}]},
			[{"markPx":"7320.6","midPx":"7320.65","oraclePx":"7318.8","prevDayPx":"7291.3","dayNtlVlm":"131116360.06","openInterest":"62872.226","funding":"0.00000625"}]
		]`))
	}))
	defer hlSrv.Close()

	mkt := market.NewService(market.Options{
		AllowLoopback:      true,
		HyperliquidBaseURL: hlSrv.URL,
		Now:                func() time.Time { return time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC) },
	})
	svc := NewAgentConversationService(newFakeAgentConversationRepository(), WithAgentConversationMarketService(mkt))

	res, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID: 1, Tool: PiToolMarketQuote, Arguments: json.RawMessage(`{"symbols":["标普永续"]}`),
	})
	if err != nil || !res.OK {
		t.Fatalf("perp quote tool failed: res=%+v err=%v", res, err)
	}
	for _, want := range []string{"7320.6", "24h 涨跌", "24h 成交额 131116360.06", "1h 资金费率 0.000625%", "状态 PERP_24_7", "hyperliquid:xyz", "加密永续 24/7 报价"} {
		if !strings.Contains(res.Content, want) {
			t.Fatalf("perp quote content missing %q: %s", want, res.Content)
		}
	}
	if strings.Contains(res.Content, "最高") || strings.Contains(res.Content, "最低") {
		t.Fatalf("perp quote should not contain high/low: %s", res.Content)
	}
}
