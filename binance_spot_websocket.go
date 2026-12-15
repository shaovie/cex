package cex

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/mailru/easyjson"
	"github.com/shaovie/gutils/gutils"
	"github.com/shaovie/gutils/ilog"
	"github.com/shopspring/decimal"
)

var (
	bnSpotWsPrivMsgPool           sync.Pool
	bnSpotWsPublicDepthInnerPool  sync.Pool
	bnSpotWsPublicBBOInnerPool    sync.Pool
	bnSpotWsPublicTickerInnerPool sync.Pool
	bnSpotWsPublicTradeInnerPool  sync.Pool
)

func init() {
	bnSpotWsPrivMsgPool = sync.Pool{
		New: func() any {
			return &BnSpotWsPrivMsg{}
		},
	}
	bnSpotWsPublicDepthInnerPool = sync.Pool{
		New: func() any {
			return &BinanceSpotDepth{}
		},
	}
	bnSpotWsPublicBBOInnerPool = sync.Pool{
		New: func() any {
			return &BinanceSpotBBO{}
		},
	}
	bnSpotWsPublicTickerInnerPool = sync.Pool{
		New: func() any {
			return &BinanceSpot24hTicker{}
		},
	}
	bnSpotWsPublicTradeInnerPool = sync.Pool{
		New: func() any {
			return &BinanceSpotPublicTrade{}
		},
	}
}
func (bn *Binance) SpotWsPublicOpen() error {
	url := "wss://stream.binance.com:443/stream"
	var err error
	dialer := websocket.Dialer{
		EnableCompression: false, // 不启用压缩扩展
		HandshakeTimeout:  2 * time.Second,
	}
	if bn.localIP != "" {
		localAddr := &net.TCPAddr{
			IP:   net.ParseIP(bn.localIP),
			Port: 0, // 0 表示随机可用端口
		}
		dialer.NetDialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			d := net.Dialer{
				LocalAddr: localAddr,
				Timeout:   2 * time.Second,
			}
			return d.DialContext(ctx, network, addr)
		}
	}
	bn.spotWsPublicConn, _, err = dialer.Dial(url, nil)
	if err != nil {
		return errors.New(bn.Name() + " spot.ws.public con failed! " + err.Error())
	}
	bn.spotWsPublicClosedMtx.Lock()
	bn.spotWsPublicClosed = false
	bn.spotWsPublicClosedMtx.Unlock()
	return nil
}
func (bn *Binance) SpotWsPublicSubscribe(channels []string) {
	bn.spotWsPublicStream("SUBSCRIBE", channels)
}
func (bn *Binance) SpotWsPublicUnsubscribe(channels []string) {
	bn.spotWsPublicStream("UNSUBSCRIBE", channels)
}
func bnSpotDepthLevel(depth int) int {
	if depth <= 5 {
		return 5
	}
	if depth <= 10 {
		return 10
	}
	return 20
}
func (bn *Binance) convSpotWsSymbol(symbol string) string {
	if std, ok := bn.spotWsPublicSymbolMap[symbol]; ok {
		return std
	}
	std := strings.ToUpper(symbol)
	if bn.spotWsPublicSymbolMap == nil {
		bn.spotWsPublicSymbolMap = make(map[string]string, 128)
	}
	bn.spotWsPublicSymbolMap[symbol] = std
	return std
}
func (bn *Binance) spotWsPublicStream(t string, channels []string) {
	if len(channels) == 0 {
		return
	}
	arg := BnSubscribeArg{Method: t}
	arg.Id = "sub-" + gutils.RandomStr(12)
	if t == "UNSUBSCRIBE" {
		arg.Id = "unsub-" + gutils.RandomStr(12)
	}
	for _, c := range channels {
		arr := strings.Split(c, "@")
		if arr[0] == "depth" || strings.HasPrefix(arr[0], "depth.") {
			if len(arr) < 2 || len(arr[1]) == 0 {
				continue
			}
			level := 5
			if strings.HasPrefix(arr[0], "depth.") {
				n, err := strconv.Atoi(strings.TrimPrefix(arr[0], "depth."))
				if err != nil {
					continue
				}
				level = bnSpotDepthLevel(n)
			}
			symbolArr := strings.SplitSeq(arr[1], ",")
			for sym := range symbolArr {
				stream := strings.ToLower(sym) + "@depth" + strconv.Itoa(level) + "@100ms"
				arg.Params = append(arg.Params, stream)
			}
		} else if arr[0] == "bbo" {
			if len(arr) > 1 && len(arr[1]) > 0 {
				symbolArr := strings.SplitSeq(arr[1], ",")
				for sym := range symbolArr {
					arg.Params = append(arg.Params, strings.ToLower(sym)+"@bookTicker")
				}
			}
		} else if arr[0] == "ticker" {
			if len(arr) > 1 && len(arr[1]) > 0 {
				symbolArr := strings.SplitSeq(arr[1], ",")
				for sym := range symbolArr {
					arg.Params = append(arg.Params, strings.ToLower(sym)+"@miniTicker")
				}
			}
		} else if arr[0] == "trades" {
			if len(arr) > 1 && len(arr[1]) > 0 {
				symbolArr := strings.SplitSeq(arr[1], ",")
				for sym := range symbolArr {
					arg.Params = append(arg.Params, strings.ToLower(sym)+"@aggTrade")
				}
			}
		}
	}
	if len(arg.Params) > 0 {
		req, _ := json.Marshal(&arg)
		bn.spotWsPublicConnMtx.Lock()
		bn.spotWsPublicConn.WriteMessage(websocket.TextMessage, req)
		bn.spotWsPublicConnMtx.Unlock()
	}
}
func (bn *Binance) SpotWsPublicTickerPoolPut(v any) {
	wsPublicTickerPool.Put(v)
}
func (bn *Binance) SpotWsPublicDepthPoolPut(v any) {
	wsPublicDepthPool.Put(v)
}
func (bn *Binance) SpotWsPublicBBOPoolPut(v any) {
	wsPublicBBOPool.Put(v)
}
func (bn *Binance) SpotWsPublicTradePoolPut(v any) {
	wsPublicTradePool.Put(v)
}
func (bn *Binance) SpotWsPublicLoop(ch chan<- any) {
	defer bn.SpotWsPublicClose()
	defer close(ch)

	pingInterval := 26 * time.Second
	pongWait := pingInterval + 2*time.Second
	bn.spotWsPublicConn.SetReadDeadline(time.Now().Add(pongWait))
	bn.spotWsPublicConn.SetPongHandler(func(string) error {
		bn.spotWsPublicConn.SetReadDeadline(time.Now().Add(pongWait))
		return nil
	})
	pingExit := make(chan struct{})
	defer close(pingExit)
	go func(exitChan <-chan struct{}) {
		ticker := time.NewTicker(pingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-exitChan:
				return
			case <-ticker.C:
				if bn.SpotWsPublicIsClosed() {
					return
				}
				bn.spotWsPublicConnMtx.Lock()
				bn.spotWsPublicConn.WriteMessage(websocket.PingMessage, nil)
				bn.spotWsPublicConnMtx.Unlock()
			}
		}
	}(pingExit)

	l := 0
	for {
		_, recv, err := bn.spotWsPublicConn.ReadMessage()
		if err != nil {
			if !bn.SpotWsPublicIsClosed() { // 并非主动断开
				ilog.Warning(bn.Name() + " spot.ws.public read: " + err.Error())
			}
			break
		}
		msg := bnWsPubMsgPool.Get().(*BinanceWsPubMsg)
		msg.reset()
		if err = easyjson.Unmarshal(recv, msg); err != nil {
			ilog.Error(bn.Name() + " spot.ws.public invalid msg:" + string(recv))
			goto END
		}
		if msg.Code != 0 { // 订阅的响应
			ilog.Error(bn.Name() + " spot.ws.public recv subscribe err:" + string(recv))
			goto END
		}
		l = len(msg.Stream)
		if l > 11 && msg.Stream[l-11:l] == "@bookTicker" {
			bn.spotWsHandleBBO(msg.Data, ch)
		} else if strings.Contains(msg.Stream, "@depth") && strings.HasSuffix(msg.Stream, "@100ms") {
			if i := strings.IndexByte(msg.Stream, '@'); i > 0 {
				bn.spotWsHandleDepth(bn.convSpotWsSymbol(msg.Stream[:i]), msg.Data, ch)
			}
		} else if l > 11 && msg.Stream[l-11:l] == "@miniTicker" {
			bn.spotWsHandle24hTickers(msg.Data, ch)
		} else if l > 9 && msg.Stream[l-9:l] == "@aggTrade" {
			bn.spotWsHandlePublicTrade(msg.Data, ch)
		} else {
			if !bytes.Contains(recv, []byte(`"result":null`)) {
				ilog.Error(bn.Name() + " spot.ws.public recv unknown msg: " + string(recv))
			}
		}
	END:
		bnWsPubMsgPool.Put(msg)
	}
}
func (bn *Binance) SpotWsPublicIsClosed() bool {
	bn.spotWsPublicClosedMtx.RLock()
	defer bn.spotWsPublicClosedMtx.RUnlock()
	return bn.spotWsPublicClosed
}
func (bn *Binance) SpotWsPublicClose() {
	bn.spotWsPublicClosedMtx.Lock()
	defer bn.spotWsPublicClosedMtx.Unlock()
	if bn.spotWsPublicClosed {
		return
	}
	bn.spotWsPublicClosed = true
	bn.spotWsPublicConn.Close()
}
func (bn *Binance) spotWsHandleDepth(symbol string, data []byte, ch chan<- any) {
	depth := bnSpotWsPublicDepthInnerPool.Get().(*BinanceSpotDepth)
	defer bnSpotWsPublicDepthInnerPool.Put(depth)
	depth.reset()
	if err := easyjson.Unmarshal(data, depth); err != nil || depth.LastUpdateId == 0 {
		return
	}
	ret := wsPublicDepthPool.Get().(*Depth)
	ret.Snap = true
	ret.Symbol = symbol
	ret.Time = 0
	ret.FirstSeq = 0
	ret.Seq = depth.LastUpdateId
	ret.PrevSeq = 0
	ret.Bids = ret.Bids[:0]
	ret.Asks = ret.Asks[:0]
	for _, v := range depth.Bids {
		ret.Bids = append(ret.Bids, DepthLevel{Price: v[0], Qty: v[1]})
	}
	for _, v := range depth.Asks {
		ret.Asks = append(ret.Asks, DepthLevel{Price: v[0], Qty: v[1]})
	}
	ch <- ret
}
func (bn *Binance) spotWsHandleBBO(data []byte, ch chan<- any) {
	bbo := bnSpotWsPublicBBOInnerPool.Get().(*BinanceSpotBBO)
	defer bnSpotWsPublicBBOInnerPool.Put(bbo)
	if err := easyjson.Unmarshal(data, bbo); err == nil {
		if !bn.spotWsBboAllow(bbo.Symbol) { // n毫秒内的BBO丢弃
			return
		}
		bidPrice, err := decimal.NewFromString(bbo.BidPrice)
		if err != nil {
			return
		}
		bidQty, err := decimal.NewFromString(bbo.BidQty)
		if err != nil {
			return
		}
		askPrice, err := decimal.NewFromString(bbo.AskPrice)
		if err != nil {
			return
		}
		askQty, err := decimal.NewFromString(bbo.AskQty)
		if err != nil {
			return
		}
		obd := wsPublicBBOPool.Get().(*BestBidAsk)
		obd.Symbol = bbo.Symbol
		obd.Time = 0 // 币安不提供
		obd.BidPrice = bidPrice
		obd.BidQty = bidQty
		obd.AskPrice = askPrice
		obd.AskQty = askQty
		ch <- obd
	}
}
func (bn *Binance) spotWsHandle24hTickers(data []byte, ch chan<- any) {
	ticker := bnSpotWsPublicTickerInnerPool.Get().(*BinanceSpot24hTicker)
	defer bnSpotWsPublicTickerInnerPool.Put(ticker)
	if err := json.Unmarshal(data, ticker); err == nil {
		tk := wsPublicTickerPool.Get().(*Pub24hTicker)
		tk.Symbol = ticker.Symbol
		tk.LastPrice = ticker.Last
		tk.Volume = ticker.Volume
		tk.QuoteVolume = ticker.QuoteVolume
		ch <- tk
	}
}
func (bn *Binance) spotWsHandlePublicTrade(data []byte, ch chan<- any) {
	tr := bnSpotWsPublicTradeInnerPool.Get().(*BinanceSpotPublicTrade)
	defer bnSpotWsPublicTradeInnerPool.Put(tr)
	if err := easyjson.Unmarshal(data, tr); err == nil {
		pt := wsPublicTradePool.Get().(*PublicTrade)
		pt.Symbol = tr.Symbol
		pt.Time = tr.Time
		pt.Price = tr.Price
		pt.Qty = tr.Qty
		ch <- pt
	}
}

// = priv channel
func (bn *Binance) SpotWsPrivateSupported() bool {
	return true
}
func (bn *Binance) SpotWsPrivateOpen() error {
	url := "wss://ws-api.binance.com:443/ws-api/v3?returnRateLimits=false"
	var err error
	dialer := websocket.Dialer{
		EnableCompression: true, // 启用压缩扩展
		HandshakeTimeout:  2 * time.Second,
	}
	if bn.localIP != "" {
		localAddr := &net.TCPAddr{
			IP:   net.ParseIP(bn.localIP),
			Port: 0, // 0 表示随机可用端口
		}
		dialer.NetDialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			d := net.Dialer{
				LocalAddr: localAddr,
				Timeout:   2 * time.Second,
			}
			return d.DialContext(ctx, network, addr)
		}
	}
	bn.spotWsPrivateConn, _, err = dialer.Dial(url, nil)
	if err != nil {
		return errors.New(bn.Name() + " spot.ws.priv connect failed! " + err.Error())
	}

	arg := struct {
		Id     string `json:"id"`
		Method string `json:"method"`
		Params struct {
			Apikey    string `json:"apiKey"`
			Sign      string `json:"signature"`
			Timestamp int64  `json:"timestamp"`
		} `json:"params"`
	}{
		Id:     "sub-" + gutils.RandomStr(24),
		Method: "userDataStream.subscribe.signature",
	}
	arg.Params.Apikey = bn.apikey
	arg.Params.Timestamp = time.Now().UnixMilli()
	payload := fmt.Sprintf("apiKey=%s&timestamp=%d", arg.Params.Apikey, arg.Params.Timestamp)
	arg.Params.Sign = bn.sign(payload)
	req, _ := json.Marshal(&arg)
	bn.spotWsPrivateConn.WriteMessage(websocket.TextMessage, req)
	_, recv, err := bn.spotWsPrivateConn.ReadMessage()
	if err != nil {
		bn.SpotWsPrivateClose()
		return errors.New(bn.Name() + " spot.ws.priv subscribe resp fail! " + err.Error())
	}
	resp := struct {
		Status int `json:"status"`
	}{}
	if err = json.Unmarshal(recv, &resp); err != nil || resp.Status != 200 {
		ilog.Error(bn.Name() + " spot.ws.priv userDataStream.subscribe.signature : " + string(recv))
		bn.SpotWsPrivateClose()
		return errors.New(bn.Name() + " spot.ws.priv subscribe userdata fail!")
	}

	bn.spotWsPrivateClosedMtx.Lock()
	bn.spotWsPrivateClosed = false
	bn.spotWsPrivateClosedMtx.Unlock()
	return nil
}
func (bn *Binance) SpotWsPrivateSubscribe(channels []string) {
}
func (bn *Binance) SpotWsPrivateIsClosed() bool {
	bn.spotWsPrivateClosedMtx.RLock()
	defer bn.spotWsPrivateClosedMtx.RUnlock()
	return bn.spotWsPrivateClosed
}
func (bn *Binance) SpotWsPrivateClose() {
	bn.spotWsPrivateClosedMtx.Lock()
	defer bn.spotWsPrivateClosedMtx.Unlock()
	if bn.spotWsPrivateClosed {
		return
	}
	bn.spotWsPrivateClosed = true
	bn.spotWsPrivateConn.Close()
}

type BnSpotWsPrivMsg struct {
	Id     string `json:"id,omitempty"`
	Status int    `json:"status,omitempty"`
	Err    struct {
		Code int    `json:"code,omitempty"`
		Msg  string `json:"msg,omitempty"`
	} `json:"error"`
	Result WsRawJSON `json:"result,omitempty"`

	Data struct {
		Event string `json:"e,omitempty"`
		Time  int64  `json:"E,omitempty"` // msec
	} `json:"event"`
}

func (v *BnSpotWsPrivMsg) reset() {
	v.Id = ""
	v.Status = 0
	v.Err.Code = 0
	v.Err.Msg = ""
	v.Result = nil
	v.Data.Event = ""
	v.Data.Time = 0
}
func (bn *Binance) SpotWsPrivateLoop(ch chan<- any) {
	defer bn.SpotWsPrivateClose()
	defer close(ch)

	pingInterval := 24 * time.Second
	pongWait := pingInterval + 2*time.Second
	bn.spotWsPrivateConn.SetReadDeadline(time.Now().Add(pongWait))
	bn.spotWsPrivateConn.SetPongHandler(func(string) error {
		bn.spotWsPrivateConn.SetReadDeadline(time.Now().Add(pongWait))
		return nil
	})
	pingExit := make(chan struct{})
	defer close(pingExit)
	go func(exitChan <-chan struct{}) {
		ticker := time.NewTicker(pingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-exitChan:
				return
			case <-ticker.C:
				if bn.SpotWsPrivateIsClosed() {
					return
				}
				bn.spotWsPrivateConnMtx.Lock()
				bn.spotWsPrivateConn.WriteMessage(websocket.PingMessage, nil)
				bn.spotWsPrivateConnMtx.Unlock()
			}
		}
	}(pingExit)

	for {
		_, recv, err := bn.spotWsPrivateConn.ReadMessage()
		if err != nil {
			if !bn.SpotWsPrivateIsClosed() {
				ilog.Warning(bn.Name() + " spot.ws.priv channel read: " + err.Error())
			}
			break
		}
		if bn.debug {
			ilog.Rinfo(bn.Name() + " spot.ws.priv " + string(recv))
		}
		msg := bnSpotWsPrivMsgPool.Get().(*BnSpotWsPrivMsg)
		msg.reset()
		if err = json.Unmarshal(recv, msg); err != nil {
			ilog.Error(bn.Name() + " spot.ws.priv recv invalid msg:" + string(recv))
			goto END
		}
		if msg.Status == 0 {
			if msg.Data.Event == "executionReport" { // data
				bn.spotWsHandleOrder(recv, ch)
			} else if msg.Data.Event == "balanceUpdate" { // data
			} else if msg.Data.Event == "outboundAccountPosition" {
				bn.spotWsHandleBalanceUpdate(recv, ch)
			} else if msg.Data.Event == "eventStreamTerminated" { // will be closed
			} else {
				ilog.Error(bn.Name() + " spot.ws.priv recv unknown msg: " + string(recv))
			}
		} else { // ws api
			if len(msg.Id) > 5 && msg.Id[0:5] == "sord-" {
				bn.spotWsHandlePlaceOrderResp(msg.Id, msg.Err.Msg, msg.Result, ch)
			} else if len(msg.Id) > 5 && msg.Id[0:5] == "scle-" {
				bn.spotWsHandleCancelOrderResp(msg.Err.Msg)
			} else if len(msg.Id) == 0 {
				ilog.Error(bn.Name() + " spot.ws.priv recv unknown msg: " + string(recv))
			}
		}
	END:
		bnSpotWsPrivMsgPool.Put(msg)
	}
}
func (bn *Binance) spotWsHandleOrder(data []byte, ch chan<- any) {
	order := struct {
		Data struct {
			ClientId     string          `json:"c,omitempty"` //
			ClientIdOrig string          `json:"C,omitempty"` //
			OrderId      int64           `json:"i,omitempty"` //
			TradeId      int64           `json:"I,omitempty"` //
			Symbol       string          `json:"s,omitempty"` // BTCUSDT
			Side         string          `json:"S,omitempty"`
			OrderType    string          `json:"o,omitempty"`
			TimeInForce  string          `json:"f,omitempty"` // GTC/FOK/IOC
			IceXX        decimal.Decimal `json:"F"`           // 冰山订单数量
			CreateTime   int64           `json:"O,omitempty"` // 订单创建时间 msec
			ExecTime     int64           `json:"T,omitempty"` // 成交时间 msec
			Xt           int64           `json:"t,omitempty"` // 未知
			Qty          decimal.Decimal `json:"q"`           // 原始订单数量
			QtyXX        decimal.Decimal `json:"Q"`           // Quote Order Quantity
			Price        decimal.Decimal `json:"p"`           // 原始订单价格
			TrigerPrice  decimal.Decimal `json:"P"`           // 止盈止损单触发价格
			ExecQty      decimal.Decimal `json:"l"`           // 末次成交数量
			ExecPrice    decimal.Decimal `json:"L"`           // 末次成交价格
			ExecutedQty  decimal.Decimal `json:"z"`           // 订单累计已成交量
			CummQuoteQty decimal.Decimal `json:"Z"`           // 订单累计已成交金额
			FeeQty       decimal.Decimal `json:"n"`           // 手续费数量
			FeeAsset     string          `json:"N,omitempty"` // 手续费类型
			EventType    string          `json:"x,omitempty"` // 本次事件的执行类型
			Status       string          `json:"X,omitempty"` // 订单当前状态
		} `json:"event"`
	}{}
	if err := json.Unmarshal(data, &order); err == nil && order.Data.OrderId > 0 {
		if order.Data.Status == "CANCELED" {
			order.Data.ClientId = order.Data.ClientIdOrig
		}
		ch <- &SpotOrder{
			Symbol:      order.Data.Symbol,
			OrderId:     strconv.FormatInt(order.Data.OrderId, 10),
			ClientId:    order.Data.ClientId,
			Price:       order.Data.Price,
			Qty:         order.Data.Qty,
			FilledQty:   order.Data.ExecutedQty,
			FilledAmt:   order.Data.CummQuoteQty,
			Status:      order.Data.Status,
			Type:        order.Data.OrderType,
			TimeInForce: order.Data.TimeInForce,
			Side:        order.Data.Side,
			FeeQty:      order.Data.FeeQty.Neg(), // 换成负数
			FeeAsset:    order.Data.FeeAsset,
			CTime:       order.Data.CreateTime,
			UTime:       order.Data.ExecTime,
		}
	}
}
func (bn *Binance) spotWsHandleBalanceUpdate(data []byte, ch chan<- any) {
	msg := struct {
		Event struct {
			B []struct {
				Symbol  string          `json:"a"` // symbol
				Balance decimal.Decimal `json:"f"`
				Locked  decimal.Decimal `json:"l"`
			} `json:"B,omitempty"`
		} `json:"event"`
	}{}
	if err := json.Unmarshal(data, &msg); err == nil && len(msg.Event.B) > 0 {
		for _, as := range msg.Event.B {
			ch <- &SpotAsset{
				Symbol: as.Symbol,
				Avail:  as.Balance,
				Locked: as.Locked,
				Total:  as.Balance.Add(as.Locked),
			}
		}
	}
}
func (bn *Binance) spotWsHandlePlaceOrderResp(reqId, errS string,
	data []byte, ch chan<- any) {
	if errS != "" {
		order := &SpotOrder{
			RequestId: reqId,
			Err:       errS,
		}
		ch <- order
		return
	}

	ret := struct {
		Symbol   string `json:"symbol,omitempty"`
		OrderId  int64  `json:"orderId,omitempty"`
		ClientId string `json:"clientOrderId,omitempty"`
	}{}
	if err := json.Unmarshal(data, &ret); err != nil {
		ilog.Error(bn.Name() + " spot.ws.priv handle place order resp: " + err.Error())
		return
	}
	ch <- &SpotOrder{
		RequestId: reqId,
		OrderId:   strconv.FormatInt(ret.OrderId, 10),
		ClientId:  ret.ClientId,
	}
}
func (bn *Binance) spotWsHandleCancelOrderResp(errS string) {
	if errS != "" {
		ilog.Error(bn.Name() + " spot cancel order fail! " + errS)
	}
}

// priv ws api
func (bn *Binance) SpotWsPlaceOrder(symbol, cltId string,
	price, amt, qty decimal.Decimal,
	side, timeInForce, orderType string, postOnly bool) (string, error) {
	if bn.SpotWsPrivateIsClosed() {
		return "", errors.New(bn.Name() + " spot.ws.priv ws closed")
	}
	params := map[string]any{
		"apiKey":     bn.apikey,
		"timestamp":  time.Now().UnixMilli(),
		"recvWindow": 3000,

		"symbol":           symbol,
		"newClientOrderId": cltId,
		"newOrderRespType": "ACK",
		"side":             side,
		"type":             orderType,
	}
	if orderType == "LIMIT" {
		params["quantity"] = qty.String()
		params["price"] = price.String()
		params["timeInForce"] = timeInForce
	} else if orderType == "MARKET" {
		if amt.IsPositive() {
			params["quoteOrderQty"] = amt.String()
		} else if qty.IsPositive() {
			params["quantity"] = qty.String()
		}
	}
	params["signature"] = bn.wsSign(params)
	req := BnWsApiArg{Id: "sord-" + gutils.RandomStr(16), Method: "order.place", Params: params}
	reqJson, _ := json.Marshal(req)
	if bn.debug {
		ilog.Rinfo(bn.Name() + " ws post spot order:" + string(reqJson))
	}

	bn.spotWsPrivateConnMtx.Lock()
	defer bn.spotWsPrivateConnMtx.Unlock()
	if err := bn.spotWsPrivateConn.WriteMessage(websocket.TextMessage, reqJson); err != nil {
		return "", errors.New(bn.Name() + " spot.ws.priv send fail: " + err.Error())
	}
	return req.Id, nil
}
func (bn *Binance) SpotWsCancelOrder(symbol, orderId, cltId string) (string, error) {
	if bn.SpotWsPrivateIsClosed() {
		return "", errors.New(bn.Name() + " spot.ws.priv closed")
	}
	params := map[string]any{
		"apiKey":     bn.apikey,
		"timestamp":  time.Now().UnixMilli(),
		"recvWindow": 3000,

		"symbol": symbol,
	}
	ordId, _ := strconv.ParseInt(orderId, 10, 64)
	if ordId > 0 {
		params["orderId"] = ordId
	} else if cltId != "" {
		params["origClientOrderId"] = cltId
	} else {
		return "", errors.New("orderId or clientId is empty")
	}
	params["signature"] = bn.wsSign(params)
	req := BnWsApiArg{Id: "scle-" + gutils.RandomStr(16), Method: "order.cancel", Params: params}
	reqJson, _ := json.Marshal(req)

	bn.spotWsPrivateConnMtx.Lock()
	defer bn.spotWsPrivateConnMtx.Unlock()
	if err := bn.spotWsPrivateConn.WriteMessage(websocket.TextMessage, reqJson); err != nil {
		return "", errors.New(bn.Name() + " spot.ws.priv send fail: " + err.Error())
	}
	return req.Id, nil
}
