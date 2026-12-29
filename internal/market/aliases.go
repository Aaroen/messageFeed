package market

import (
	"regexp"
	"strings"
)

var (
	cnCodePattern = regexp.MustCompile(`^\d{6}$`)
	hkCodePattern = regexp.MustCompile(`^\d{4,5}$`)
	fxPairPattern = regexp.MustCompile(`^[A-Z]{6}$`)
)

type aliasTarget struct {
	Symbol string
	Class  string
}

var symbolAliases = map[string]aliasTarget{
	// Global indices
	"SP500":    {Symbol: "^GSPC", Class: "index"},
	"S&P500":   {Symbol: "^GSPC", Class: "index"},
	"SPX":      {Symbol: "^GSPC", Class: "index"},
	"标普500":    {Symbol: "^GSPC", Class: "index"},
	"标普":       {Symbol: "^GSPC", Class: "index"},
	"NASDAQ":   {Symbol: "^IXIC", Class: "index"},
	"IXIC":     {Symbol: "^IXIC", Class: "index"},
	"纳斯达克":     {Symbol: "^IXIC", Class: "index"},
	"纳指":       {Symbol: "^IXIC", Class: "index"},
	"NDX":      {Symbol: "^NDX", Class: "index"},
	"纳斯达克100":  {Symbol: "^NDX", Class: "index"},
	"纳指100":    {Symbol: "^NDX", Class: "index"},
	"DJI":      {Symbol: "^DJI", Class: "index"},
	"DOW":      {Symbol: "^DJI", Class: "index"},
	"道琼斯":      {Symbol: "^DJI", Class: "index"},
	"道指":       {Symbol: "^DJI", Class: "index"},
	"VIX":      {Symbol: "^VIX", Class: "index"},
	"恐慌指数":     {Symbol: "^VIX", Class: "index"},
	"HSI":      {Symbol: "^HSI", Class: "index"},
	"恒生指数":     {Symbol: "^HSI", Class: "index"},
	"恒指":       {Symbol: "^HSI", Class: "index"},
	"HSTECH":   {Symbol: "HSTECH.HK", Class: "index"},
	"^HSTECH":  {Symbol: "HSTECH.HK", Class: "index"},
	"恒生科技":     {Symbol: "HSTECH.HK", Class: "index"},
	"恒科":       {Symbol: "HSTECH.HK", Class: "index"},
	"HSCE":     {Symbol: "^HSCE", Class: "index"},
	"^HSCE":    {Symbol: "^HSCE", Class: "index"},
	"HSCEI":    {Symbol: "^HSCE", Class: "index"},
	"^HSCEI":   {Symbol: "^HSCE", Class: "index"},
	"恒生国企":     {Symbol: "^HSCE", Class: "index"},
	"国企指数":     {Symbol: "^HSCE", Class: "index"},
	"恒生中国企业指数": {Symbol: "^HSCE", Class: "index"},
	"中证500":    {Symbol: "000905.SS", Class: "index"},
	"科创50":     {Symbol: "000688.SS", Class: "index"},
	"上证50":     {Symbol: "000016.SS", Class: "index"},
	"中证1000":   {Symbol: "000852.SS", Class: "index"},
	"上证指数":     {Symbol: "000001.SS", Class: "index"},
	"上证":       {Symbol: "000001.SS", Class: "index"},
	"沪指":       {Symbol: "000001.SS", Class: "index"},
	"深证成指":     {Symbol: "399001.SZ", Class: "index"},
	"深成指":      {Symbol: "399001.SZ", Class: "index"},
	"创业板指":     {Symbol: "399006.SZ", Class: "index"},
	"创业板":      {Symbol: "399006.SZ", Class: "index"},
	"沪深300":    {Symbol: "000300.SS", Class: "index"},
	"日经225":    {Symbol: "^N225", Class: "index"},
	"日经":       {Symbol: "^N225", Class: "index"},
	"N225":     {Symbol: "^N225", Class: "index"},
	"DAX":      {Symbol: "^GDAXI", Class: "index"},
	"德国DAX":    {Symbol: "^GDAXI", Class: "index"},
	"FTSE":     {Symbol: "^FTSE", Class: "index"},
	"富时100":    {Symbol: "^FTSE", Class: "index"},
	"DXY":      {Symbol: "DX-Y.NYB", Class: "index"},
	"美元指数":     {Symbol: "DX-Y.NYB", Class: "index"},
	"US10Y":    {Symbol: "^TNX", Class: "index"},
	"十年期美债":    {Symbol: "^TNX", Class: "index"},
	"10年期美债":   {Symbol: "^TNX", Class: "index"},

	// Commodities
	"GOLD":   {Symbol: "GC=F", Class: "commodity"},
	"XAU":    {Symbol: "GC=F", Class: "commodity"},
	"黄金":     {Symbol: "GC=F", Class: "commodity"},
	"现货黄金":   {Symbol: "GC=F", Class: "commodity"},
	"SILVER": {Symbol: "SI=F", Class: "commodity"},
	"白银":     {Symbol: "SI=F", Class: "commodity"},
	"WTI":    {Symbol: "CL=F", Class: "commodity"},
	"原油":     {Symbol: "CL=F", Class: "commodity"},
	"美原油":    {Symbol: "CL=F", Class: "commodity"},
	"BRENT":  {Symbol: "BZ=F", Class: "commodity"},
	"布伦特原油":  {Symbol: "BZ=F", Class: "commodity"},
	"COPPER": {Symbol: "HG=F", Class: "commodity"},
	"铜":      {Symbol: "HG=F", Class: "commodity"},

	// Crypto
	"BTC":     {Symbol: "BTC-USD", Class: "crypto"},
	"BITCOIN": {Symbol: "BTC-USD", Class: "crypto"},
	"比特币":     {Symbol: "BTC-USD", Class: "crypto"},
	"ETH":     {Symbol: "ETH-USD", Class: "crypto"},
	"以太坊":     {Symbol: "ETH-USD", Class: "crypto"},
	"SOL":     {Symbol: "SOL-USD", Class: "crypto"},
	"SOLANA":  {Symbol: "SOL-USD", Class: "crypto"},

	// Popular US Equities
	"英伟达":    {Symbol: "NVDA", Class: "us"},
	"NVIDIA": {Symbol: "NVDA", Class: "us"},
	"苹果":     {Symbol: "AAPL", Class: "us"},
	"APPLE":  {Symbol: "AAPL", Class: "us"},
	"微软":     {Symbol: "MSFT", Class: "us"},
	"谷歌":     {Symbol: "GOOGL", Class: "us"},
	"GOOGLE": {Symbol: "GOOGL", Class: "us"},
	"亚马逊":    {Symbol: "AMZN", Class: "us"},
	"特斯拉":    {Symbol: "TSLA", Class: "us"},
	"TESLA":  {Symbol: "TSLA", Class: "us"},
	"META":   {Symbol: "META", Class: "us"},
	"台积电":    {Symbol: "TSM", Class: "us"},
	"TSMC":   {Symbol: "TSM", Class: "us"},
	"博通":     {Symbol: "AVGO", Class: "us"},
	"超威":     {Symbol: "AMD", Class: "us"},
	"英特尔":    {Symbol: "INTC", Class: "us"},
	"阿斯麦":    {Symbol: "ASML", Class: "us"},
	"高通":     {Symbol: "QCOM", Class: "us"},
	"美光":     {Symbol: "MU", Class: "us"},
	"ARM":    {Symbol: "ARM", Class: "us"},
	"PLTR":   {Symbol: "PLTR", Class: "us"},
	"拼多多":    {Symbol: "PDD", Class: "us"},
	"阿里巴巴":   {Symbol: "BABA", Class: "us"},
	"阿里":     {Symbol: "BABA", Class: "us"},

	// Popular HK Equities
	"腾讯":    {Symbol: "0700.HK", Class: "hk"},
	"腾讯控股":  {Symbol: "0700.HK", Class: "hk"},
	"美团":    {Symbol: "3690.HK", Class: "hk"},
	"小米":    {Symbol: "1810.HK", Class: "hk"},
	"小米集团":  {Symbol: "1810.HK", Class: "hk"},
	"比亚迪港股": {Symbol: "1211.HK", Class: "hk"},
	"中芯国际":  {Symbol: "0981.HK", Class: "hk"},

	// Hyperliquid HIP-3 xyz perpetuals
	"XYZ:SP500":    {Symbol: "xyz:SP500", Class: "perp"},
	"HL:SP500":     {Symbol: "xyz:SP500", Class: "perp"},
	"SP500PERP":    {Symbol: "xyz:SP500", Class: "perp"},
	"标普永续":         {Symbol: "xyz:SP500", Class: "perp"},
	"标普500永续":      {Symbol: "xyz:SP500", Class: "perp"},
	"XYZ:XYZ100":   {Symbol: "xyz:XYZ100", Class: "perp"},
	"HL:XYZ100":    {Symbol: "xyz:XYZ100", Class: "perp"},
	"HL:NDX":       {Symbol: "xyz:XYZ100", Class: "perp"},
	"NDXPERP":      {Symbol: "xyz:XYZ100", Class: "perp"},
	"纳指永续":         {Symbol: "xyz:XYZ100", Class: "perp"},
	"纳指100永续":      {Symbol: "xyz:XYZ100", Class: "perp"},
	"纳斯达克永续":       {Symbol: "xyz:XYZ100", Class: "perp"},
	"XYZ:GOLD":     {Symbol: "xyz:GOLD", Class: "perp"},
	"HL:GOLD":      {Symbol: "xyz:GOLD", Class: "perp"},
	"GOLDPERP":     {Symbol: "xyz:GOLD", Class: "perp"},
	"黄金永续":         {Symbol: "xyz:GOLD", Class: "perp"},
	"XYZ:SILVER":   {Symbol: "xyz:SILVER", Class: "perp"},
	"HL:SILVER":    {Symbol: "xyz:SILVER", Class: "perp"},
	"白银永续":         {Symbol: "xyz:SILVER", Class: "perp"},
	"XYZ:CL":       {Symbol: "xyz:CL", Class: "perp"},
	"HL:CL":        {Symbol: "xyz:CL", Class: "perp"},
	"WTI永续":        {Symbol: "xyz:CL", Class: "perp"},
	"原油永续":         {Symbol: "xyz:CL", Class: "perp"},
	"WTI原油永续":      {Symbol: "xyz:CL", Class: "perp"},
	"XYZ:BRENTOIL": {Symbol: "xyz:BRENTOIL", Class: "perp"},
	"HL:BRENTOIL":  {Symbol: "xyz:BRENTOIL", Class: "perp"},
	"布伦特永续":        {Symbol: "xyz:BRENTOIL", Class: "perp"},
	"布伦特原油永续":      {Symbol: "xyz:BRENTOIL", Class: "perp"},
	"XYZ:JP225":    {Symbol: "xyz:JP225", Class: "perp"},
	"HL:JP225":     {Symbol: "xyz:JP225", Class: "perp"},
	"日经永续":         {Symbol: "xyz:JP225", Class: "perp"},
	"日经225永续":      {Symbol: "xyz:JP225", Class: "perp"},
	"XYZ:JPY":      {Symbol: "xyz:JPY", Class: "perp"},
	"HL:JPY":       {Symbol: "xyz:JPY", Class: "perp"},
	"XYZ:EUR":      {Symbol: "xyz:EUR", Class: "perp"},
	"HL:EUR":       {Symbol: "xyz:EUR", Class: "perp"},

	// PAXG 黄金代币
	"PAXG":     {Symbol: "PAXG-USD", Class: "crypto"},
	"PAXG-USD": {Symbol: "PAXG-USD", Class: "crypto"},
	"PAXGUSD":  {Symbol: "PAXG-USD", Class: "crypto"},
	"黄金代币":     {Symbol: "PAXG-USD", Class: "crypto"},

	// Popular CN Equities
	"贵州茅台": {Symbol: "600519.SS", Class: "cn"},
	"茅台":   {Symbol: "600519.SS", Class: "cn"},
	"宁德时代": {Symbol: "300750.SZ", Class: "cn"},
	"寒武纪":  {Symbol: "688256.SS", Class: "cn"},
}

var macroAliases = map[string]string{
	"FEDFUNDS":     "DFF",
	"FED_RATE":     "DFF",
	"利率":           "DFF",
	"联邦基金利率":       "DFF",
	"基准利率":         "DFF",
	"DFF":          "DFF",
	"CPI":          "CPIAUCSL",
	"美国CPI":        "CPIAUCSL",
	"CPIAUCSL":     "CPIAUCSL",
	"CORE_CPI":     "CPILFESL",
	"核心CPI":        "CPILFESL",
	"CPILFESL":     "CPILFESL",
	"PCE":          "PCEPILFE",
	"核心PCE":        "PCEPILFE",
	"PCEPILFE":     "PCEPILFE",
	"UNEMPLOYMENT": "UNRATE",
	"失业率":          "UNRATE",
	"UNRATE":       "UNRATE",
	"NONFARM":      "PAYEMS",
	"NFP":          "PAYEMS",
	"非农":           "PAYEMS",
	"非农就业":         "PAYEMS",
	"PAYEMS":       "PAYEMS",
	"DGS10":        "DGS10",
	"10Y_YIELD":    "DGS10",
	"美债10Y":        "DGS10",
	"10年美债收益率":     "DGS10",
	"DGS2":         "DGS2",
	"2年美债收益率":      "DGS2",
	"T10Y2Y":       "T10Y2Y",
	"美债利差":         "T10Y2Y",
	"GDP":          "GDP",
	"美国GDP":        "GDP",
	"M2":           "M2SL",
	"M2SL":         "M2SL",
}

func NormalizeSymbol(input string) (string, string, bool) {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return "", "", false
	}
	upper := strings.ToUpper(strings.ReplaceAll(trimmed, " ", ""))
	if target, ok := symbolAliases[upper]; ok {
		return target.Symbol, target.Class, true
	}
	if target, ok := symbolAliases[trimmed]; ok {
		return target.Symbol, target.Class, true
	}

	if strings.HasPrefix(upper, "SH") && len(upper) == 8 && cnCodePattern.MatchString(upper[2:]) {
		sym := upper[2:] + ".SS"
		return sym, ClassifySymbol(sym), true
	}
	if strings.HasPrefix(upper, "SZ") && len(upper) == 8 && cnCodePattern.MatchString(upper[2:]) {
		sym := upper[2:] + ".SZ"
		return sym, ClassifySymbol(sym), true
	}
	if strings.HasSuffix(upper, ".SH") {
		sym := strings.TrimSuffix(upper, ".SH") + ".SS"
		return sym, ClassifySymbol(sym), true
	}
	if strings.HasSuffix(upper, ".SS") || strings.HasSuffix(upper, ".SZ") || strings.HasSuffix(upper, ".HK") {
		return upper, ClassifySymbol(upper), true
	}
	if strings.HasSuffix(upper, "USDT") && len(upper) > 4 {
		return strings.TrimSuffix(upper, "USDT") + "-USD", "crypto", true
	}
	if cnCodePattern.MatchString(upper) {
		// 仅对无深市个股冲突的上证核心指数裸码直转 .SS；000001(平安银行)/000016(深康佳A) 保持深市默认，需中文别名或显式 .SS/SH 区分。
		switch upper {
		case "000300", "000905", "000688", "000852":
			sym := upper + ".SS"
			return sym, "index", true
		}
		if strings.HasPrefix(upper, "6") || strings.HasPrefix(upper, "9") || strings.HasPrefix(upper, "5") {
			sym := upper + ".SS"
			return sym, ClassifySymbol(sym), true
		}
		sym := upper + ".SZ"
		return sym, ClassifySymbol(sym), true
	}
	if hkCodePattern.MatchString(upper) {
		code := strings.TrimLeft(upper, "0")
		for len(code) < 4 {
			code = "0" + code
		}
		return code + ".HK", "hk", true
	}
	if strings.HasPrefix(upper, "^") || strings.HasSuffix(upper, "=F") || strings.HasSuffix(upper, "=X") || strings.Contains(upper, "-USD") || strings.Contains(upper, ".") {
		return upper, ClassifySymbol(upper), true
	}
	if fxPairPattern.MatchString(upper) && looksLikeFXPair(upper) {
		return upper + "=X", "fx", true
	}
	if strings.HasPrefix(upper, "XYZ:") {
		ticker := strings.TrimPrefix(upper, "XYZ:")
		if ticker == "" {
			return "", "", false
		}
		sym := "xyz:" + strings.ToUpper(ticker)
		return sym, "perp", true
	}
	if isASCIIStockTicker(upper) {
		return upper, "us", true
	}
	return "", "", false
}

func ClassifySymbol(symbol string) string {
	u := strings.ToUpper(strings.TrimSpace(symbol))
	switch {
	case u == "000001.SS" || u == "000016.SS" || u == "000300.SS" || u == "000688.SS" || u == "000852.SS" || u == "000905.SS" || u == "399001.SZ" || u == "399006.SZ" || u == "HSTECH.HK" || strings.HasPrefix(u, "^") || u == "DX-Y.NYB":
		return "index"
	case strings.HasSuffix(u, ".SS") || strings.HasSuffix(u, ".SZ"):
		return "cn"
	case strings.HasSuffix(u, ".HK"):
		return "hk"
	case strings.HasSuffix(u, "-USD") || strings.HasSuffix(u, "-EUR") || strings.HasSuffix(u, "-USDT"):
		return "crypto"
	case strings.HasSuffix(u, "=F"):
		return "commodity"
	case strings.HasSuffix(u, "=X"):
		return "fx"
	case strings.HasPrefix(u, "XYZ:"):
		return "perp"
	default:
		return "us"
	}
}

func NormalizeMacroSeries(input string) (string, bool) {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return "", false
	}
	upper := strings.ToUpper(strings.ReplaceAll(trimmed, " ", ""))
	if id, ok := macroAliases[upper]; ok {
		return id, true
	}
	if id, ok := macroAliases[trimmed]; ok {
		return id, true
	}
	for _, r := range upper {
		if !((r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_') {
			return "", false
		}
	}
	return upper, len(upper) >= 2 && len(upper) <= 32
}

func isASCIIStockTicker(s string) bool {
	if len(s) == 0 || len(s) > 12 {
		return false
	}
	for _, r := range s {
		if !((r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '.') {
			return false
		}
	}
	return true
}

func looksLikeFXPair(upper string) bool {
	currencies := map[string]struct{}{
		"USD": {}, "CNY": {}, "CNH": {}, "HKD": {}, "JPY": {}, "EUR": {}, "GBP": {}, "AUD": {}, "CAD": {}, "CHF": {}, "SGD": {},
	}
	if len(upper) != 6 {
		return false
	}
	_, ok1 := currencies[upper[:3]]
	_, ok2 := currencies[upper[3:]]
	return ok1 && ok2
}
