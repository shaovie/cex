package cex

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"hash/fnv"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/shopspring/decimal"
)

type Bitfinex struct {
	Unsupported
	CexOptions
	Http
	name      string
	account   string
	apikey    string
	secretkey string
	localIP   string
	debug     bool

	// spot websocket
	spotWsPublicConn      *websocket.Conn
	spotWsPublicConnMtx   sync.Mutex
	spotWsPublicClosed    bool
	spotWsPublicClosedMtx sync.RWMutex
	spotWsPublicSubMtx    sync.RWMutex
	spotWsPublicSubs      map[string]*BitfinexWsPubSub
	spotWsPublicPending   map[string]*BitfinexWsPubSub
	spotWsPublicChanSubs  map[int64]*BitfinexWsPubSub

	spotWsPrivateConn      *websocket.Conn
	spotWsPrivateConnMtx   sync.Mutex
	spotWsPrivateClosed    bool
	spotWsPrivateClosedMtx sync.RWMutex
	spotWsPrivateSymbolMap map[string]string

	spotClientIdMtx sync.RWMutex
	spotClientIdMap map[int64]string // hash/cid -> 原始 cltId
}

const (
	bfxPubEndpoint       = "https://api-pub.bitfinex.com/v2"
	bfxEndpoint          = "https://api.bitfinex.com/v2"
	bfxWsPublicEndpoint  = "wss://api-pub.bitfinex.com/ws/2"
	bfxWsPrivateEndpoint = "wss://api.bitfinex.com/ws/2"
	bfxApiDeadline       = 2000 * time.Millisecond
	bfxWsPingInterval    = 15 * time.Second
	bfxWsPongWait        = 45 * time.Second
	bfxMaxClientOrderId  = int64((1 << 45) - 1)
	bfxOrderFlagPostOnly = 4096
)

var (
	bfxSpotSymbolMap         map[string]string // 标准符号 -> t... 交易所符号
	bfxSpotExchangeSymbolMap map[string]string // t... 交易所符号 -> 标准符号
	bfxSpotSymbolMapMtx      sync.RWMutex

	bfxCurrencySymMap  map[string]string // 交易所币种代码 -> 标准币种
	bfxCurrencyCodeMap map[string]string // 标准币种 -> 交易所币种代码
	bfxCurrencyMapMtx  sync.RWMutex
	bfxNonceSeq        int64
)

func init() {
	bfxSpotSymbolMap = make(map[string]string)
	bfxSpotExchangeSymbolMap = make(map[string]string)
	bfxCurrencySymMap = make(map[string]string)
	bfxCurrencyCodeMap = make(map[string]string)
	bfxNonceSeq = time.Now().UnixMicro()
}

func NewBitfinex(account, apikey, secretkey, localIP string) (*Bitfinex, error) {
	client, err := NewClient("bitfinex", localIP)
	if err != nil {
		return nil, err
	}
	return &Bitfinex{
		Http:      Http{client: client},
		name:      "bitfinex",
		account:   account,
		apikey:    apikey,
		secretkey: secretkey,
		localIP:   localIP,
	}, nil
}

func (bfx *Bitfinex) Name() string {
	return bfx.name
}

func (bfx *Bitfinex) Account() string {
	return bfx.account
}

func (bfx *Bitfinex) ApiKey() string {
	return bfx.apikey
}

func (bfx *Bitfinex) Debug(v bool) {
	bfx.debug = v
}

func (bfx *Bitfinex) Init() error {
	bfx.resetBboThrottle()
	bfx.spotWsPublicClosed = true
	bfx.spotWsPrivateClosed = true
	bfx.spotWsPublicSubs = make(map[string]*BitfinexWsPubSub)
	bfx.spotWsPublicPending = make(map[string]*BitfinexWsPubSub)
	bfx.spotWsPublicChanSubs = make(map[int64]*BitfinexWsPubSub)
	bfx.spotWsPrivateSymbolMap = make(map[string]string, 16)
	bfx.spotClientIdMtx.Lock()
	bfx.spotClientIdMap = make(map[int64]string, 16)
	bfx.spotClientIdMtx.Unlock()
	return nil
}

func bfxSign(secret, payload string) string {
	h := hmac.New(sha512.New384, []byte(secret))
	h.Write([]byte(payload))
	return hex.EncodeToString(h.Sum(nil))
}

func (bfx *Bitfinex) nextNonce() string {
	return strconv.FormatInt(atomic.AddInt64(&bfxNonceSeq, 1), 10)
}

func (bfx *Bitfinex) buildHeaders(ref string, body []byte) map[string]string {
	nonce := bfx.nextNonce()
	sig := bfxSign(bfx.secretkey, "/api/v2/auth/"+ref+nonce+string(body))
	return map[string]string{
		"Content-Type":  "application/json",
		"Accept":        "application/json",
		"bfx-nonce":     nonce,
		"bfx-signature": sig,
		"bfx-apikey":    bfx.apikey,
	}
}

func bfxRespError(resp []byte) error {
	t := bytes.TrimSpace(resp)
	if len(t) < 8 || t[0] != '[' {
		return nil
	}
	i := 1
	for i < len(t) && (t[i] == ' ' || t[i] == '\n' || t[i] == '\r' || t[i] == '\t') {
		i++
	}
	if !bytes.HasPrefix(t[i:], []byte(`"error"`)) {
		return nil
	}
	var arr []any
	if err := json.Unmarshal(t, &arr); err != nil {
		return errors.New("resp error! " + string(t))
	}
	if len(arr) >= 3 {
		return fmt.Errorf("resp error! code=%v msg=%v", arr[1], arr[2])
	}
	return errors.New("resp error! " + string(t))
}

func (bfx *Bitfinex) postAuth(ref string, payload any) ([]byte, error) {
	var body []byte
	var err error
	if payload == nil {
		body = []byte("{}")
	} else if b, ok := payload.([]byte); ok {
		body = b
	} else {
		body, err = json.Marshal(payload)
		if err != nil {
			return nil, errors.New(bfx.Name() + " marshal fail! " + err.Error())
		}
	}
	if len(body) == 0 {
		body = []byte("{}")
	}
	status, resp, err := bfx.Post(bfxEndpoint+"/auth/"+ref, body, bfxApiDeadline,
		bfx.buildHeaders(ref, body))
	if err != nil {
		return nil, errors.New(bfx.Name() + " net error! " + err.Error())
	}
	if e := bfxRespError(resp); e != nil {
		return nil, errors.New(bfx.Name() + " " + e.Error())
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("%s http code %d", bfx.Name(), status)
	}
	return resp, nil
}

func bfxValString(v jsontext.Value) string {
	v = bytes.TrimSpace(v)
	if len(v) == 0 || bytes.Equal(v, []byte("null")) {
		return ""
	}
	if v[0] == '"' {
		var s string
		if err := json.Unmarshal(v, &s); err == nil {
			return s
		}
		return ""
	}
	return string(v)
}

func bfxValInt64(v jsontext.Value) int64 {
	s := bfxValString(v)
	if s == "" {
		return 0
	}
	i, _ := strconv.ParseInt(s, 10, 64)
	return i
}

func bfxValDecimal(v jsontext.Value) decimal.Decimal {
	s := bfxValString(v)
	if s == "" {
		return decimal.Zero
	}
	d, _ := decimal.NewFromString(s)
	return d
}

type bitfinexNotification struct {
	Typ    string
	Status string
	Code   int64
	Text   string
	Data   jsontext.Value
}

func (bfx *Bitfinex) postAuthNotification(ref string, payload any) (*bitfinexNotification, error) {
	resp, err := bfx.postAuth(ref, payload)
	if err != nil {
		return nil, err
	}
	var arr []jsontext.Value
	if err = json.Unmarshal(resp, &arr); err != nil {
		return nil, errors.New(bfx.Name() + " unmarshal fail! " + err.Error())
	}
	if len(arr) >= 3 && bfxValString(arr[0]) == "error" {
		return nil, fmt.Errorf("%s resp error! code=%d msg=%s",
			bfx.Name(), bfxValInt64(arr[1]), bfxValString(arr[2]))
	}
	if len(arr) < 8 {
		return nil, errors.New(bfx.Name() + " notification too short! " + string(resp))
	}
	ret := &bitfinexNotification{
		Typ:    bfxValString(arr[1]),
		Status: bfxValString(arr[6]),
		Code:   bfxValInt64(arr[5]),
		Text:   bfxValString(arr[7]),
		Data:   arr[4],
	}
	if ret.Status != "SUCCESS" {
		return nil, fmt.Errorf("%s %s fail! code=%d status=%s text=%s",
			bfx.Name(), ret.Typ, ret.Code, ret.Status, ret.Text)
	}
	return ret, nil
}

func bfxOrderRowsFromData(data jsontext.Value) ([][]jsontext.Value, error) {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || bytes.Equal(data, []byte("null")) {
		return nil, nil
	}
	var arr []jsontext.Value
	if err := json.Unmarshal(data, &arr); err != nil {
		return nil, err
	}
	if len(arr) == 0 {
		return nil, nil
	}
	if arr[0].Kind() == jsontext.KindBeginArray {
		out := make([][]jsontext.Value, 0, len(arr))
		for i := range arr {
			var row []jsontext.Value
			if err := json.Unmarshal(arr[i], &row); err != nil {
				return nil, err
			}
			out = append(out, row)
		}
		return out, nil
	}
	return [][]jsontext.Value{arr}, nil
}

func bfxBookLen(depth int64) int {
	if depth <= 1 {
		return 1
	}
	if depth <= 25 {
		return 25
	}
	if depth <= 100 {
		return 100
	}
	return 250
}

func bfxPriceDecimals(v decimal.Decimal) int32 {
	abs := v.Abs()
	one := decimal.NewFromInt(1)
	if !abs.LessThan(one) {
		return int32(5 - len(abs.Truncate(0).String()))
	}
	s := abs.String()
	idx := strings.IndexByte(s, '.')
	if idx < 0 {
		return 0
	}
	frac := s[idx+1:]
	zeros := 0
	for zeros < len(frac) && frac[zeros] == '0' {
		zeros++
	}
	return int32(zeros + 5)
}

// bfxPreparePrice Bitfinex 现货价格最多 5 位有效数字
func bfxPreparePrice(v decimal.Decimal) string {
	if !v.IsPositive() {
		return "0"
	}
	dec := bfxPriceDecimals(v)
	if dec >= 0 {
		return v.Round(dec).String()
	}
	factor := decimal.New(1, -dec)
	return v.Div(factor).Round(0).Mul(factor).String()
}

func bfxPrepareAmount(v decimal.Decimal) string {
	if v.IsZero() {
		return "0"
	}
	return v.Abs().Round(8).String()
}

func bfxClientOrderCid(cltId string) (int64, bool) {
	if cltId == "" {
		return 0, true
	}
	if id, err := strconv.ParseInt(cltId, 10, 64); err == nil &&
		id > 0 && id <= bfxMaxClientOrderId && strconv.FormatInt(id, 10) == cltId {
		return id, true
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(cltId))
	id := int64(h.Sum64() & uint64(bfxMaxClientOrderId))
	if id == 0 {
		id = 1
	}
	return id, false
}

func (bfx *Bitfinex) rememberSpotClientId(cid int64, cltId string) {
	if cid <= 0 || cltId == "" {
		return
	}
	bfx.spotClientIdMtx.Lock()
	if bfx.spotClientIdMap == nil {
		bfx.spotClientIdMap = make(map[int64]string, 16)
	}
	bfx.spotClientIdMap[cid] = cltId
	bfx.spotClientIdMtx.Unlock()
}

func (bfx *Bitfinex) popSpotClientId(cid int64) string {
	if cid <= 0 {
		return ""
	}
	bfx.spotClientIdMtx.Lock()
	cltId := bfx.spotClientIdMap[cid]
	if cltId != "" {
		delete(bfx.spotClientIdMap, cid)
	}
	bfx.spotClientIdMtx.Unlock()
	return cltId
}

func (bfx *Bitfinex) getSpotClientId(cid int64) string {
	if cid <= 0 {
		return ""
	}
	bfx.spotClientIdMtx.RLock()
	cltId := bfx.spotClientIdMap[cid]
	bfx.spotClientIdMtx.RUnlock()
	return cltId
}

func bfxCurrencyToStd(symbol string) string {
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	if symbol == "" {
		return ""
	}
	bfxCurrencyMapMtx.RLock()
	std := bfxCurrencySymMap[symbol]
	bfxCurrencyMapMtx.RUnlock()
	if std != "" {
		return std
	}
	switch symbol {
	case "UST":
		return "USDT"
	case "UDC":
		return "USDC"
	case "IOT":
		return "IOTA"
	case "ALG":
		return "ALGO"
	case "DSH":
		return "DASH"
	case "WBT":
		return "WBTC"
	case "TON":
		return "GRAM"
	}
	return symbol
}

func bfxStdToCurrency(symbol string) string {
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	if symbol == "" {
		return ""
	}
	switch symbol {
	case "USDT":
		return "UST"
	case "USDC":
		return "UDC"
	case "IOTA":
		return "IOT"
	case "ALGO":
		return "ALG"
	case "DASH":
		return "DSH"
	case "WBTC":
		return "WBT"
	case "GRAM":
		return "TON"
	}
	bfxCurrencyMapMtx.RLock()
	code := bfxCurrencyCodeMap[symbol]
	bfxCurrencyMapMtx.RUnlock()
	if code != "" {
		return code
	}
	return symbol
}

func bfxUpdateCurrencyMap(rows [][]string) {
	symMap := make(map[string]string, len(rows))
	codeMap := make(map[string]string, len(rows))
	for _, row := range rows {
		if len(row) < 2 || row[0] == "" || row[1] == "" {
			continue
		}
		code := strings.ToUpper(row[0])
		sym := strings.ToUpper(row[1])
		symMap[code] = sym
		codeMap[sym] = code
	}
	bfxCurrencyMapMtx.Lock()
	bfxCurrencySymMap = symMap
	bfxCurrencyCodeMap = codeMap
	bfxCurrencyMapMtx.Unlock()
}

func (bfx *Bitfinex) getSpotSymbol(symbol string) string {
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	if symbol == "" {
		return ""
	}
	bfxSpotSymbolMapMtx.RLock()
	exch := bfxSpotSymbolMap[symbol]
	bfxSpotSymbolMapMtx.RUnlock()
	if exch != "" {
		return exch
	}
	raw := symbol
	switch {
	case strings.HasSuffix(raw, "USDT"):
		raw = strings.TrimSuffix(raw, "USDT") + "UST"
	case strings.HasSuffix(raw, "USDC"):
		raw = strings.TrimSuffix(raw, "USDC") + "UDC"
	}
	switch {
	case strings.HasPrefix(raw, "IOTA"):
		raw = "IOT" + strings.TrimPrefix(raw, "IOTA")
	case strings.HasPrefix(raw, "ALGO"):
		raw = "ALG" + strings.TrimPrefix(raw, "ALGO")
	case strings.HasPrefix(raw, "DASH"):
		raw = "DSH" + strings.TrimPrefix(raw, "DASH")
	case strings.HasPrefix(raw, "WBTC"):
		raw = "WBT" + strings.TrimPrefix(raw, "WBTC")
	case strings.HasPrefix(raw, "GRAM"):
		raw = "TON" + strings.TrimPrefix(raw, "GRAM")
	}
	return "t" + raw
}

func (bfx *Bitfinex) fromSpotSymbol(symbol string) string {
	if symbol == "" {
		return ""
	}
	bfxSpotSymbolMapMtx.RLock()
	std := bfxSpotExchangeSymbolMap[symbol]
	bfxSpotSymbolMapMtx.RUnlock()
	if std != "" {
		return std
	}
	raw := strings.TrimPrefix(symbol, "t")
	if before, after, ok := strings.Cut(raw, ":"); ok {
		return bfxCurrencyToStd(before) + bfxCurrencyToStd(after)
	}
	for _, quote := range []string{"UST", "UDC", "USD", "EUR", "GBP", "JPY", "XAUT", "BTC", "ETH"} {
		if strings.HasSuffix(raw, quote) && len(raw) > len(quote) {
			return bfxCurrencyToStd(strings.TrimSuffix(raw, quote)) + bfxCurrencyToStd(quote)
		}
	}
	return strings.ToUpper(raw)
}

// convSymbol 交易所符号转标准符号, m为连接内缓存, 可为nil
func (bfx *Bitfinex) convSymbol(m map[string]string, symbol string) string {
	if symbol == "" {
		return ""
	}
	if m != nil {
		if std, ok := m[symbol]; ok {
			return std
		}
	}
	std := bfx.fromSpotSymbol(symbol)
	if m != nil {
		m[symbol] = std
	}
	return std
}

func bfxToStdOrderType(orderType string) string {
	u := strings.ToUpper(orderType)
	if strings.Contains(u, "MARKET") {
		return "MARKET"
	}
	if strings.Contains(u, "LIMIT") || strings.HasSuffix(u, "FOK") || strings.HasSuffix(u, "IOC") {
		return "LIMIT"
	}
	return ""
}

func bfxToStdTimeInForce(orderType string) string {
	u := strings.ToUpper(orderType)
	switch {
	case strings.Contains(u, "FOK"):
		return "FOK"
	case strings.Contains(u, "IOC"):
		return "IOC"
	case strings.Contains(u, "LIMIT"):
		return "GTC"
	}
	return ""
}

func bfxToStdOrderStatus(status string) string {
	u := strings.ToUpper(strings.TrimSpace(status))
	switch {
	case u == "ACTIVE" || u == "NEW":
		return "NEW"
	case strings.HasPrefix(u, "PARTIALLY FILLED"):
		return "PARTIALLY_FILLED"
	case strings.HasPrefix(u, "EXECUTED") || u == "FILLED":
		return "FILLED"
	case strings.HasPrefix(u, "CANCELED") || strings.HasPrefix(u, "CANCELLED") ||
		strings.HasPrefix(u, "RSN_DUST") || strings.HasPrefix(u, "RSN_PAUSE"):
		return "CANCELED"
	case strings.HasPrefix(u, "INSUFFICIENT") || strings.HasPrefix(u, "RSN_") ||
		u == "REJECTED":
		return "REJECTED"
	case u == "EXPIRED":
		return "EXPIRED"
	}
	return ""
}

func bfxToStdMovementStatus(status string) string {
	u := strings.ToUpper(strings.TrimSpace(status))
	switch u {
	case "COMPLETED":
		return "COMPLETED"
	case "CANCELED", "CANCELLED":
		return "CANCELED"
	case "FAILED":
		return "FAILED"
	case "REJECTED":
		return "REJECTED"
	case "PENDING", "PROCESSING", "SUBMITTED", "CONFIRMING", "OPEN":
		return "PENDING"
	}
	return u
}

func bfxFromStdOrder(side, orderType, timeInForce string, postOnly bool) (string, int, error) {
	side = strings.ToUpper(strings.TrimSpace(side))
	if side != "BUY" && side != "SELL" {
		return "", 0, errors.New("bitfinex invalid side! " + side)
	}
	switch strings.ToUpper(strings.TrimSpace(orderType)) {
	case "LIMIT":
		if postOnly {
			tif := strings.ToUpper(strings.TrimSpace(timeInForce))
			if tif != "" && tif != "GTC" {
				return "", 0, errors.New("bitfinex postOnly invalid timeInForce! " + timeInForce)
			}
			return "EXCHANGE LIMIT", bfxOrderFlagPostOnly, nil
		}
		switch strings.ToUpper(strings.TrimSpace(timeInForce)) {
		case "", "GTC":
			return "EXCHANGE LIMIT", 0, nil
		case "IOC":
			return "EXCHANGE IOC", 0, nil
		case "FOK":
			return "EXCHANGE FOK", 0, nil
		default:
			return "", 0, errors.New("bitfinex invalid timeInForce! " + timeInForce)
		}
	case "MARKET":
		return "EXCHANGE MARKET", 0, nil
	default:
		return "", 0, errors.New("bitfinex invalid orderType! " + orderType)
	}
}

func bfxOrderSideFromAmount(amount decimal.Decimal) string {
	if amount.IsPositive() {
		return "BUY"
	}
	if amount.IsNegative() {
		return "SELL"
	}
	return ""
}

func bfxOrderExecutedQty(qty, amount decimal.Decimal, status string) decimal.Decimal {
	if status == "FILLED" {
		return qty
	}
	filled := qty.Sub(amount.Abs())
	if filled.IsNegative() {
		return decimal.Zero
	}
	return filled
}

func bfxOrderTerminal(status string) bool {
	switch status {
	case "FILLED", "CANCELED", "REJECTED", "EXPIRED":
		return true
	}
	return false
}
