package cex

import (
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/shopspring/decimal"
)

type Gate struct {
	Unsupported
	CexOptions
	Http
	name      string
	account   string
	apikey    string
	secretkey string
	debug     bool

	// spot websocket
	spotWsPublicConn               *websocket.Conn
	spotWsPublicConnMtx            sync.Mutex
	spotWsPublicClosed             bool
	spotWsPublicClosedMtx          sync.RWMutex
	spotWsPublicTickerInnerPool    *sync.Pool
	spotWsPublicOrderBookInnerPool *sync.Pool
	// 交易所符号 -> 标准符号缓存(BTC_USDT -> BTCUSDT)
	spotWsPublicSymbolMap map[string]string

	spotWsPrivateConn      *websocket.Conn
	spotWsPrivateConnMtx   sync.Mutex
	spotWsPrivateClosed    bool
	spotWsPrivateClosedMtx sync.RWMutex
	spotWsPrivateSymbolMap map[string]string

	// contract websocket
	wsContractPubCon              *websocket.Conn
	wsContractPubConMtx           sync.Mutex
	wsContractPubChannelClosed    bool
	wsContractPubChannelClosedMtx sync.RWMutex
	wsContractPubTickerPool       *sync.Pool
	wsContractPubOrderBookPool    *sync.Pool

	wsContractPrivCon              *websocket.Conn
	wsContractPrivConMtx           sync.Mutex
	wsContractPrivChannelClosed    bool
	wsContractPrivChannelClosedMtx sync.RWMutex

	wsUnifiedCon              *websocket.Conn
	wsUnifiedConMtx           sync.Mutex
	wsUnifiedChannelClosed    bool
	wsUnifiedChannelClosedMtx sync.RWMutex
}

type GatePrivAuth struct {
	Method string `json:"method"`
	Key    string `json:"KEY"`
	Sign   string `json:"SIGN"`
}
type GateSubscribeArg struct {
	Time    int64         `json:"time"`
	Channel string        `json:"channel"`
	Event   string        `json:"event"`
	Payload []string      `json:"payload,omitempty"`
	Auth    *GatePrivAuth `json:"auth,omitempty"`
}

var (
	gtSpotSymbolMap    map[string]string
	gtSpotSymbolMapMtx sync.RWMutex

	gtContractSymbolMap    map[string]string
	gtContractSymbolMapMtx sync.RWMutex
)

const gtUniEndpoint = "https://api.gateio.ws"
const gtApiDeadline = 1500 * time.Millisecond
const gtSpotDepthLevel = 50

func init() {
	gtSpotSymbolMap = make(map[string]string)
	gtContractSymbolMap = make(map[string]string)
}
func NewGate(account, apikey, secretkey, localIP string) (*Gate, error) {
	client, err := NewClient("gate", localIP)
	if err != nil {
		return nil, err
	}
	cexObj := &Gate{
		Http: Http{
			client: client,
		},
		name:      "gate",
		account:   account,
		apikey:    apikey,
		secretkey: secretkey,
	}
	return cexObj, nil
}
func (gt *Gate) Name() string {
	return gt.name
}
func (gt *Gate) Account() string {
	return gt.account
}
func (gt *Gate) ApiKey() string {
	return gt.apikey
}
func (gt *Gate) Debug(v bool) {
	gt.debug = v
}
func (gt *Gate) Init() error {
	gt.resetBboThrottle()
	gt.spotWsPublicClosed = true
	gt.spotWsPrivateClosed = true

	gt.wsContractPubChannelClosed = true
	gt.wsContractPrivChannelClosed = true
	gt.wsUnifiedChannelClosed = true

	if gt.spotWsPublicTickerInnerPool == nil {
		gt.spotWsPublicTickerInnerPool = &sync.Pool{
			New: func() any {
				return &GateSpot24hTicker{}
			},
		}
	}
	if gt.spotWsPublicOrderBookInnerPool == nil {
		gt.spotWsPublicOrderBookInnerPool = &sync.Pool{
			New: func() any {
				return &GateSpotOrderBook{
					Bids: make([][2]decimal.Decimal, 0, 5),
					Asks: make([][2]decimal.Decimal, 0, 5),
				}
			},
		}
	}
	if gt.spotWsPublicSymbolMap == nil {
		gt.spotWsPublicSymbolMap = make(map[string]string, 128)
	}
	if gt.spotWsPrivateSymbolMap == nil {
		gt.spotWsPrivateSymbolMap = make(map[string]string, 16)
	}
	return nil
}
func (gt *Gate) buildHeaders(method, path, params, body string) map[string]string {
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	headers := map[string]string{
		"Accept":       "application/json",
		"Content-Type": "application/json",
		"SIGN":         gt.sign(method, path, params, body, ts),
		"KEY":          gt.apikey,
		"Timestamp":    ts,
	}
	return headers
}
func (gt *Gate) getSpotSymbol(symbol string) string {
	gtSpotSymbolMapMtx.RLock()
	defer gtSpotSymbolMapMtx.RUnlock()
	return gtSpotSymbolMap[symbol]
}
func (gt *Gate) getContractSymbol(symbol string) string {
	gtContractSymbolMapMtx.RLock()
	defer gtContractSymbolMapMtx.RUnlock()
	return gtContractSymbolMap[symbol]
}

// convSymbol 交易所符号转标准符号(BTC_USDT -> BTCUSDT)
// m为调用方独占的表(每条流各一个goroutine), 因此不加锁; 命中时零分配
func (gt *Gate) convSymbol(m map[string]string, symbol string) string {
	if std, ok := m[symbol]; ok {
		return std
	}
	std := strings.ReplaceAll(symbol, "_", "")
	m[symbol] = std
	return std
}
func (gt *Gate) convSpotObuSymbol(stream string) string {
	if std, ok := gt.spotWsPublicSymbolMap[stream]; ok {
		return std
	}
	symbol := stream
	if len(symbol) > 3 && symbol[:3] == "ob." {
		symbol = symbol[3:]
	}
	if idx := strings.LastIndexByte(symbol, '.'); idx >= 0 {
		symbol = symbol[:idx]
	}
	std := gt.convSymbol(gt.spotWsPublicSymbolMap, symbol)
	gt.spotWsPublicSymbolMap[stream] = std
	return std
}
func (gt *Gate) handleExceptionResp(api string, resp []byte) error {
	if len(resp) == 0 {
		return errors.New(gt.Name() + " " + api + " resp empty")
	}
	ret := struct {
		Label string `json:"label,omitempty"`
		Msg   string `json:"message,omitempty"`
	}{}
	if err := json.Unmarshal(resp, &ret); err != nil {
		return errors.New(gt.Name() + " " + api + " " + err.Error() + " " + string(resp))
	}
	return errors.New(ret.Msg)
}
func (gt *Gate) sign(method, path, params, body, ts string) string {
	h := sha512.New()
	if len(body) > 0 {
		h.Write([]byte(body))
	}
	hashedPayload := hex.EncodeToString(h.Sum(nil))

	msg := fmt.Sprintf("%s\n%s\n%s\n%s\n%s", method, path, params, hashedPayload, ts)
	hm := hmac.New(sha512.New, []byte(gt.secretkey))
	hm.Write([]byte(msg))
	return hex.EncodeToString(hm.Sum(nil))
}
func (gt *Gate) wsSign(channel, event string, ts int64) string {
	msg := fmt.Sprintf("channel=%s&event=%s&time=%d", channel, event, ts)
	hm := hmac.New(sha512.New, []byte(gt.secretkey))
	hm.Write([]byte(msg))
	return hex.EncodeToString(hm.Sum(nil))
}
func (gt *Gate) wsLoginSign(channel, event string, ts int64) string {
	msg := fmt.Sprintf("%s\n%s\n%s\n%d", event, channel, "", ts)
	hm := hmac.New(sha512.New, []byte(gt.secretkey))
	hm.Write([]byte(msg))
	return hex.EncodeToString(hm.Sum(nil))
}
func (gt *Gate) toStdSide(side string) string {
	if side == "buy" {
		return "BUY"
	} else if side == "sell" {
		return "SELL"
	}
	return ""
}
func (gt *Gate) fromStdSide(side string) string {
	if side == "BUY" {
		return "buy"
	} else if side == "SELL" {
		return "sell"
	}
	return ""
}
func (gt *Gate) fromStdOrderType(orderType string) string {
	if orderType == "LIMIT" {
		return "limit"
	} else if orderType == "MARKET" {
		return "market"
	}
	return ""
}
func (gt *Gate) toStdOrderType(orderType string) string {
	if orderType == "limit" {
		return "LIMIT"
	} else if orderType == "market" {
		return "MARKET"
	}
	return ""
}
func (gt *Gate) toStdTimeInForce(timeInForce string) string {
	if timeInForce == "gtc" {
		return "GTC"
	} else if timeInForce == "ioc" {
		return "IOC"
	} else if timeInForce == "fok" {
		return "FOK"
	}
	return ""
}
func (gt *Gate) fromStdTimeInForce(timeInForce string) string {
	if timeInForce == "GTC" {
		return "gtc"
	} else if timeInForce == "IOC" {
		return "ioc"
	} else if timeInForce == "FOK" {
		return "fok"
	}
	return ""
}
func (gt *Gate) toStdOrderStatus(status string) string {
	if status == "open" {
		return "NEW"
	} else if status == "closed" || status == "filled" {
		return "FILLED"
	} else if status == "cancelled" {
		return "CANCELED"
	} else if status == "partially_filled" {
		return "PARTIALLY_FILLED"
	}
	return ""
}
func (gt *Gate) toStdWithdrawStatus(v string) string {
	if v == "REQUEST" || v == "EXTPEND" || v == "MANUAL" || v == "FVERIFY" || v == "REVIEW" {
		return "PENDING"
	} else if v == "REJECT" {
		return "REJECTED"
	} else if v == "DONE" {
		return "COMPLETED"
	} else if v == "CANCEL" {
		return "CANCELED"
	}
	return ""
}
func (gt *Gate) toStdDepositStatus(v string) string {
	if v == "PEND" || v == "REQUEST" || v == "DMOVE" || v == "MANUAL" ||
		v == "VERIFY" || v == "PROCES" || v == "EXTPEND" || v == "SPLITPEND" {
		return "PENDING"
	} else if v == "REJECT" {
		return "REJECTED"
	} else if v == "DONE" {
		return "COMPLETED"
	} else if v == "CANCEL" || v == "CANCELLED" {
		return "CANCELED"
	} else if v == "FAIL" || v == "FAILED" || v == "INVALID" {
		return "FAILED"
	}
	return ""
}
