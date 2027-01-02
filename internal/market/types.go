package market

type Quote struct {
	Symbol            string   `json:"symbol"`
	Name              string   `json:"name,omitempty"`
	AssetClass        string   `json:"asset_class"`
	Exchange          string   `json:"exchange,omitempty"`
	Currency          string   `json:"currency,omitempty"`
	Price             float64  `json:"price"`
	PrevClose         float64  `json:"prev_close,omitempty"`
	Open              float64  `json:"open,omitempty"`
	High              float64  `json:"high,omitempty"`
	Low               float64  `json:"low,omitempty"`
	Change            float64  `json:"change,omitempty"`
	ChangePct         float64  `json:"change_pct,omitempty"`
	Volume            int64    `json:"volume,omitempty"`
	Turnover          float64  `json:"turnover,omitempty"`
	MarketCap         *float64 `json:"market_cap,omitempty"`
	PERatio           *float64 `json:"pe_ratio,omitempty"`
	MarketState       string   `json:"market_state,omitempty"`
	AsOf              string   `json:"as_of"`
	Source            string   `json:"source"`
	IsDelayed         bool     `json:"is_delayed"`
	Cached            bool     `json:"cached,omitempty"`
	CachedAt          string   `json:"cached_at,omitempty"`
	SnapshotFreshness string   `json:"snapshot_freshness,omitempty"`
	PostPrice         *float64 `json:"post_price,omitempty"`
	PostChangePct     *float64 `json:"post_change_pct,omitempty"`
	PrePrice          *float64 `json:"pre_price,omitempty"`
	PreChangePct      *float64 `json:"pre_change_pct,omitempty"`
	FundingRate       *float64 `json:"funding_rate,omitempty"`
	OpenInterest      *float64 `json:"open_interest,omitempty"`
	OraclePrice       *float64 `json:"oracle_price,omitempty"`
	Note              string   `json:"note,omitempty"`
}

type HistoryBar struct {
	Date   string  `json:"date"`
	Open   float64 `json:"open"`
	High   float64 `json:"high"`
	Low    float64 `json:"low"`
	Close  float64 `json:"close"`
	Volume int64   `json:"volume,omitempty"`
}

type HistoryResult struct {
	Symbol          string       `json:"symbol"`
	Name            string       `json:"name,omitempty"`
	AssetClass      string       `json:"asset_class,omitempty"`
	Currency        string       `json:"currency,omitempty"`
	PrevClose       float64      `json:"prev_close,omitempty"`
	Range           string       `json:"range"`
	Interval        string       `json:"interval"`
	Source          string       `json:"source"`
	VolumeUnit      string       `json:"volume_unit,omitempty"`
	PeriodStart     string       `json:"period_start,omitempty"`
	PeriodEnd       string       `json:"period_end,omitempty"`
	PeriodChangePct *float64     `json:"period_change_pct,omitempty"`
	PeriodHigh      *float64     `json:"period_high,omitempty"`
	PeriodLow       *float64     `json:"period_low,omitempty"`
	Bars            []HistoryBar `json:"bars"`
}

type FinancialPeriod struct {
	Form             string   `json:"form"`
	FiscalYear       int      `json:"fiscal_year,omitempty"`
	FiscalPeriod     string   `json:"fiscal_period,omitempty"`
	PeriodEnd        string   `json:"period_end"`
	Filed            string   `json:"filed,omitempty"`
	Revenue          *float64 `json:"revenue,omitempty"`
	NetIncome        *float64 `json:"net_income,omitempty"`
	EPSDiluted       *float64 `json:"eps_diluted,omitempty"`
	OperatingCashFlw *float64 `json:"operating_cash_flow,omitempty"`
}

type EarningsItem struct {
	Date        string   `json:"date"`
	Quarter     int      `json:"quarter,omitempty"`
	Year        int      `json:"year,omitempty"`
	EPSEstimate *float64 `json:"eps_estimate,omitempty"`
	EPSActual   *float64 `json:"eps_actual,omitempty"`
	RevEstimate *float64 `json:"revenue_estimate,omitempty"`
	RevActual   *float64 `json:"revenue_actual,omitempty"`
}

type FundamentalsResult struct {
	Symbol           string            `json:"symbol"`
	Name             string            `json:"name,omitempty"`
	Exchange         string            `json:"exchange,omitempty"`
	Industry         string            `json:"industry,omitempty"`
	Currency         string            `json:"currency,omitempty"`
	MarketCap        *float64          `json:"market_cap,omitempty"`
	PERatioTTM       *float64          `json:"pe_ttm,omitempty"`
	PBRatio          *float64          `json:"pb,omitempty"`
	DividendYieldPct *float64          `json:"dividend_yield_pct,omitempty"`
	Week52High       *float64          `json:"week_52_high,omitempty"`
	Week52Low        *float64          `json:"week_52_low,omitempty"`
	ROE              *float64          `json:"roe_ttm,omitempty"`
	GrossMarginTTM   *float64          `json:"gross_margin_ttm,omitempty"`
	NetMarginTTM     *float64          `json:"net_margin_ttm,omitempty"`
	AnnualReports    []FinancialPeriod `json:"annual_reports,omitempty"`
	QuarterlyReports []FinancialPeriod `json:"quarterly_reports,omitempty"`
	RecentEarnings   []EarningsItem    `json:"recent_earnings,omitempty"`
	Sources          []string          `json:"sources"`
	SECCompanyTitle  string            `json:"sec_company_title,omitempty"`
}

type MacroObservation struct {
	Date  string  `json:"date"`
	Value float64 `json:"value"`
}

type MacroSeriesResult struct {
	SeriesID     string             `json:"series_id"`
	Title        string             `json:"title,omitempty"`
	Frequency    string             `json:"frequency,omitempty"`
	Units        string             `json:"units,omitempty"`
	LastUpdated  string             `json:"last_updated,omitempty"`
	Latest       *MacroObservation  `json:"latest,omitempty"`
	Previous     *MacroObservation  `json:"previous,omitempty"`
	Delta        *float64           `json:"delta,omitempty"`
	Observations []MacroObservation `json:"observations,omitempty"`
	Source       string             `json:"source"`
}

type FXRatesResult struct {
	Base   string             `json:"base"`
	Date   string             `json:"date"`
	Rates  map[string]float64 `json:"rates"`
	Source string             `json:"source"`
}

type SymbolMatch struct {
	Symbol   string `json:"symbol"`
	Name     string `json:"name"`
	Exchange string `json:"exchange,omitempty"`
	Type     string `json:"type,omitempty"`
	Source   string `json:"source"`
}
