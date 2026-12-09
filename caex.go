package cex

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

type Caex struct {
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
	spotWsPublicConn         *websocket.Conn
	spotWsPublicConnMtx      sync.Mutex
	spotWsPublicClosed       bool
	spotWsPublicClosedMtx    sync.RWMutex
	spotWsPublicBBOSymbols   map[string]bool
	spotWsPublicDepthSymbols map[string]bool

	spotWsPrivateConn         *websocket.Conn
	spotWsPrivateConnMtx      sync.Mutex
	spotWsPrivateClosed       bool
	spotWsPrivateClosedMtx    sync.RWMutex
	spotWsPrivateListenKey    string
	spotWsPrivatePongTime     int64
	spotWsPrivateExpectedPong int64
	spotWsPrivatePingInterval int64
}

const caexEndpoint = "https://api.caex.com.vn"
const caexWsPublicEndpoint = "wss://stream.caex.com.vn/quote/ws/v1"
const caexWsPrivateEndpoint = "wss://stream.caex.com.vn/api/v1/ws/"
const caexApiDeadline = 2500 * time.Millisecond
const caexRecvWindow = "5000"

func NewCaex(account, apikey, secretkey, localIP string) (*Caex, error) {
	client, err := NewClient("caex", localIP)
	if err != nil {
		return nil, err
	}
	cexObj := &Caex{
		Http: Http{
			client: client,
		},
		name:      "caex",
		account:   account,
		apikey:    apikey,
		secretkey: secretkey,
		localIP:   localIP,
	}
	return cexObj, nil
}
func (ca *Caex) Name() string {
	return ca.name
}
func (ca *Caex) Account() string {
	return ca.account
}
func (ca *Caex) ApiKey() string {
	return ca.apikey
}
func (ca *Caex) Debug(v bool) {
	ca.debug = v
}
func (ca *Caex) Init() error {
	ca.resetBboThrottle()
	ca.spotWsPublicClosed = true
	ca.spotWsPublicBBOSymbols = make(map[string]bool, 16)
	ca.spotWsPublicDepthSymbols = make(map[string]bool, 16)
	ca.spotWsPrivateClosed = true
	return nil
}

// caexEncodeParams 保持参数顺序做application/x-www-form-urlencoded编码
func caexEncodeParams(params string) string {
	if params == "" {
		return ""
	}
	arr := strings.Split(params, "&")
	for i := range arr {
		k, v, ok := strings.Cut(arr[i], "=")
		if !ok {
			arr[i] = url.QueryEscape(k)
		} else {
			arr[i] = url.QueryEscape(k) + "=" + url.QueryEscape(v)
		}
	}
	return strings.Join(arr, "&")
}
func (ca *Caex) signParams(params string, signEncoded bool) string {
	if params != "" {
		params += "&"
	}
	params += "recvWindow=" + caexRecvWindow +
		"&timestamp=" + strconv.FormatInt(time.Now().UnixMilli(), 10)
	signText := params
	if signEncoded {
		signText = caexEncodeParams(params)
	}
	h := hmac.New(sha256.New, []byte(ca.secretkey))
	h.Write([]byte(signText))
	return caexEncodeParams(params) + "&signature=" + hex.EncodeToString(h.Sum(nil))
}
func (ca *Caex) buildHeaders(contentType string) map[string]string {
	return map[string]string{
		"X-APIKEY":     ca.apikey,
		"Content-Type": contentType,
		"Accept":       "application/json",
	}
}
func (ca *Caex) getSigned(path, params string) (int, []byte, error) {
	query := ca.signParams(params, false)
	return ca.Get(caexEndpoint+path+"?"+query, caexApiDeadline,
		ca.buildHeaders("application/x-www-form-urlencoded"))
}
func (ca *Caex) postSigned(path, params string) (int, []byte, error) {
	body := ca.signParams(params, false)
	return ca.Post(caexEndpoint+path, []byte(body), caexApiDeadline,
		ca.buildHeaders("application/x-www-form-urlencoded"))
}
func (ca *Caex) putSigned(path, params string) (int, []byte, error) {
	body := ca.signParams(params, false)
	return ca.PutWithBody(caexEndpoint+path, []byte(body), caexApiDeadline,
		ca.buildHeaders("application/x-www-form-urlencoded"))
}
func (ca *Caex) deleteSigned(path, params string, signEncoded bool) (int, []byte, error) {
	query := ca.signParams(params, signEncoded)
	return ca.Delete(caexEndpoint+path+"?"+query, caexApiDeadline,
		ca.buildHeaders("application/x-www-form-urlencoded"))
}
func (ca *Caex) handleExceptionResp(api string, resp []byte) error {
	if len(resp) == 0 {
		return errors.New(ca.Name() + " " + api + " resp empty")
	}
	ret := struct {
		Code    jsonNumber `json:"code"`
		Msg     string     `json:"msg"`
		Message string     `json:"message"`
	}{}
	if err := json.Unmarshal(resp, &ret); err != nil {
		return errors.New(ca.Name() + " " + api + " " + err.Error() + " " + string(resp))
	}
	msg := ret.Msg
	if msg == "" {
		msg = ret.Message
	}
	return errors.New(ca.Name() + " " + api + " fail! " + ret.Code.String() + " " + msg)
}
func caexCodeOK(code string) bool {
	return code == "" || code == "0" || code == "0000"
}
func (ca *Caex) toStdSide(side string) string {
	if side == "BUY" || side == "SELL" {
		return side
	}
	return ""
}
func (ca *Caex) fromStdSide(side string) string {
	if side == "BUY" || side == "SELL" {
		return side
	}
	return ""
}
func (ca *Caex) toStdOrderType(orderType string) string {
	if orderType == "LIMIT" || orderType == "LIMIT_MAKER" {
		return "LIMIT"
	} else if orderType == "MARKET" || orderType == "MARKET_OF_BASE" ||
		orderType == "MARKET_OF_QUOTE" {
		return "MARKET"
	}
	return ""
}
func (ca *Caex) fromStdOrderType(orderType string) string {
	if orderType == "LIMIT" || orderType == "MARKET" {
		return orderType
	}
	return ""
}
func (ca *Caex) toStdTimeInForce(timeInForce string) string {
	if timeInForce == "GTC" || timeInForce == "IOC" || timeInForce == "FOK" {
		return timeInForce
	}
	return ""
}
func (ca *Caex) fromStdTimeInForce(timeInForce string) string {
	return ca.toStdTimeInForce(timeInForce)
}
func (ca *Caex) toStdOrderStatus(status string) string {
	if status == "NEW" || status == "PENDING_NEW" || status == "PENDING_CANCEL" {
		return "NEW"
	} else if status == "PARTIALLY_FILLED" {
		return status
	} else if status == "FILLED" {
		return status
	} else if status == "CANCELED" || status == "PARTIALLY_CANCELED" {
		return "CANCELED"
	} else if status == "REJECTED" || status == "EXPIRED" {
		return status
	}
	return ""
}
func (ca *Caex) toStdWithdrawStatus(status string) string {
	if status == "successful" {
		return "COMPLETED"
	} else if status == "under_review" || status == "withdrawing" || status == "canceling" {
		return "PENDING"
	} else if status == "failed" {
		return "FAILED"
	} else if status == "canceled" {
		return "CANCELED"
	}
	return ""
}
func (ca *Caex) toStdDepositStatus(status int) string {
	if status == 4 {
		return "COMPLETED"
	} else if status == 3 || status == 6 || status == 7 || status == 9 {
		return "FAILED"
	} else if status == 1 || status == 5 || status == 8 || status == 12 {
		return "PENDING"
	}
	return ""
}
