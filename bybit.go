package cex

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

type Bybit struct {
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

	spotWsPrivateConn      *websocket.Conn
	spotWsPrivateConnMtx   sync.Mutex
	spotWsPrivateClosed    bool
	spotWsPrivateClosedMtx sync.RWMutex

	// futures websocket
	futuresWsPublicConn      *websocket.Conn
	futuresWsPublicConnMtx   sync.Mutex
	futuresWsPublicClosed    bool
	futuresWsPublicClosedMtx sync.RWMutex

	futuresWsPrivateConn      *websocket.Conn
	futuresWsPrivateConnMtx   sync.Mutex
	futuresWsPrivateClosed    bool
	futuresWsPrivateClosedMtx sync.RWMutex
}

type BbSubscribeArg struct {
	Id   string   `json:"req_id,omitempty"`
	Op   string   `json:"op"`
	Args []string `json:"args,omitempty"`
}

var (
	bbWsPubMsgPool  sync.Pool
	bbWsPrivMsgPool sync.Pool
)

const bbUniEndpoint = "https://api.bybit.com"
const bbApiDeadline = 1200 * time.Millisecond

func init() {
	bbWsPubMsgPool = sync.Pool{
		New: func() any {
			return &BybitWsPubMsg{}
		},
	}
	bbWsPrivMsgPool = sync.Pool{
		New: func() any {
			return &BybitWsPrivMsg{}
		},
	}
}

func NewBybit(account, apikey, secretkey, localIP string) (*Bybit, error) {
	client, err := NewClient("bybit", localIP)
	if err != nil {
		return nil, err
	}
	cexObj := &Bybit{
		Http: Http{
			client: client,
		},
		name:      "bybit",
		account:   account,
		apikey:    apikey,
		secretkey: secretkey,
		localIP:   localIP,
	}
	return cexObj, nil
}
func (bb *Bybit) Name() string {
	return bb.name
}
func (bb *Bybit) Account() string {
	return bb.account
}
func (bb *Bybit) ApiKey() string {
	return bb.apikey
}
func (bb *Bybit) Debug(v bool) {
	bb.debug = v
}
func (bb *Bybit) Init() error {
	bb.resetBboThrottle()
	bb.spotWsPublicClosed = true
	bb.spotWsPrivateClosed = true
	bb.futuresWsPublicClosed = true
	bb.futuresWsPrivateClosed = true
	return nil
}
func (bb *Bybit) buildHeaders(query, body string) map[string]string {
	ts := strconv.FormatInt(time.Now().UnixMilli(), 10)
	params := ts + bb.apikey + "3000" + query + body
	return map[string]string{
		"X-BAPI-SIGN":        bb.sign(params),
		"X-BAPI-API-KEY":     bb.apikey,
		"X-BAPI-TIMESTAMP":   ts,
		"X-BAPI-RECV-WINDOW": "3000",
	}
}
func (bb *Bybit) sign(params string) string {
	h := hmac.New(sha256.New, []byte(bb.secretkey))
	h.Write([]byte(params))
	return hex.EncodeToString(h.Sum(nil))
}
func (bb *Bybit) wsSign(expires int64) string {
	return bb.sign(fmt.Sprintf("GET/realtime%d", expires))
}
func (bb *Bybit) newWsDialer() websocket.Dialer {
	dialer := websocket.Dialer{
		EnableCompression: false, // 不压缩，性能会更好
		HandshakeTimeout:  2 * time.Second,
	}
	if bb.localIP != "" {
		localAddr := &net.TCPAddr{
			IP:   net.ParseIP(bb.localIP),
			Port: 0,
		}
		dialer.NetDialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			d := net.Dialer{
				LocalAddr: localAddr,
				Timeout:   2 * time.Second,
			}
			return d.DialContext(ctx, network, addr)
		}
	}
	return dialer
}
func (bb *Bybit) toStdSide(side string) string {
	switch side {
	case "Buy":
		return "BUY"
	case "Sell":
		return "SELL"
	}
	return ""
}
func (bb *Bybit) fromStdSide(side string) string {
	switch side {
	case "BUY":
		return "Buy"
	case "SELL":
		return "Sell"
	}
	return ""
}
func (bb *Bybit) toStdOrderType(orderType string) string {
	switch orderType {
	case "Limit":
		return "LIMIT"
	case "Market":
		return "MARKET"
	}
	return ""
}
func (bb *Bybit) fromStdOrderType(orderType string) string {
	switch orderType {
	case "LIMIT":
		return "Limit"
	case "MARKET":
		return "Market"
	}
	return ""
}
func (bb *Bybit) fromStdTimeInForce(timeInForce string) string {
	switch timeInForce {
	case "", "GTC":
		return "GTC"
	case "IOC":
		return "IOC"
	case "FOK":
		return "FOK"
	case "GTX", "PostOnly":
		return "PostOnly"
	}
	return ""
}
func (bb *Bybit) toStdOrderStatus(status string) string {
	switch status {
	case "New", "Untriggered", "Triggered", "Created":
		return "NEW"
	case "PartiallyFilled":
		return "PARTIALLY_FILLED"
	case "Filled":
		return "FILLED"
	case "Cancelled", "PartiallyFilledCanceled", "Deactivated":
		return "CANCELED"
	case "Rejected":
		return "REJECTED"
	}
	return ""
}
func (bb *Bybit) fromStdCategory(v string) string {
	if v == "CM" {
		return "inverse"
	}
	return "linear"
}
func (bb *Bybit) toStdWithdrawStatus(v string) string {
	switch v {
	case "SecurityCheck", "Pending", "BlockchainConfirmed":
		return "PENDING"
	case "success":
		return "COMPLETED"
	case "Reject", "Fail":
		return "FAILED"
	case "CancelByUser":
		return "CANCELED"
	}
	return ""
}
