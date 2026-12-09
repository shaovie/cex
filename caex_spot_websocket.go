package cex

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"net"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"github.com/mailru/easyjson"
	"github.com/shaovie/gutils/ilog"
)

func (ca *Caex) newWsDialer() websocket.Dialer {
	dialer := websocket.Dialer{
		EnableCompression: true,
		HandshakeTimeout:  2 * time.Second,
	}
	if ca.localIP != "" {
		localAddr := &net.TCPAddr{
			IP:   net.ParseIP(ca.localIP),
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
func (ca *Caex) SpotWsPublicOpen() error {
	dialer := ca.newWsDialer()
	conn, _, err := dialer.Dial(caexWsPublicEndpoint, nil)
	if err != nil {
		return errors.New(ca.Name() + " spot.ws.public con failed! " + err.Error())
	}
	ca.spotWsPublicConn = conn
	ca.spotWsPublicClosedMtx.Lock()
	ca.spotWsPublicClosed = false
	ca.spotWsPublicClosedMtx.Unlock()
	return nil
}

type caexWsSubArg struct {
	Symbol string `json:"symbol"`
	Topic  string `json:"topic"`
	Event  string `json:"event"`
	Params struct {
		Binary bool `json:"binary"`
	} `json:"params"`
	Id int64 `json:"id"`
}

func (ca *Caex) spotWsPublicEvent(event string, channels []string) {
	if len(channels) == 0 {
		return
	}
	type subItem struct {
		Symbol string
		Topic  string
		Kind   string
	}
	items := make([]subItem, 0, 4)
	for _, c := range channels {
		arr := strings.Split(c, "@")
		if len(arr) < 2 || arr[1] == "" {
			continue
		}
		for _, symbol := range strings.Split(arr[1], ",") {
			symbol = strings.ToUpper(symbol)
			if symbol == "" {
				continue
			}
			if arr[0] == "bbo" || arr[0] == "orderbook5" {
				items = append(items, subItem{symbol, "depth", arr[0]})
			} else if arr[0] == "ticker" {
				items = append(items, subItem{symbol, "realtime", arr[0]})
			} else if arr[0] == "trades" {
				items = append(items, subItem{symbol, "trade", arr[0]})
			}
		}
	}
	if len(items) == 0 {
		return
	}
	ca.spotWsPublicConnMtx.Lock()
	defer ca.spotWsPublicConnMtx.Unlock()
	for i := range items {
		send := true
		if items[i].Topic == "depth" {
			if items[i].Kind == "bbo" {
				wasDepth := ca.spotWsPublicBBOSymbols[items[i].Symbol] ||
					ca.spotWsPublicDepthSymbols[items[i].Symbol]
				if event == "sub" {
					ca.spotWsPublicBBOSymbols[items[i].Symbol] = true
				} else {
					delete(ca.spotWsPublicBBOSymbols, items[i].Symbol)
				}
				nowDepth := ca.spotWsPublicBBOSymbols[items[i].Symbol] ||
					ca.spotWsPublicDepthSymbols[items[i].Symbol]
				send = (event == "sub" && !wasDepth) ||
					(event != "sub" && wasDepth && !nowDepth)
			} else {
				wasDepth := ca.spotWsPublicBBOSymbols[items[i].Symbol] ||
					ca.spotWsPublicDepthSymbols[items[i].Symbol]
				if event == "sub" {
					ca.spotWsPublicDepthSymbols[items[i].Symbol] = true
				} else {
					delete(ca.spotWsPublicDepthSymbols, items[i].Symbol)
				}
				nowDepth := ca.spotWsPublicBBOSymbols[items[i].Symbol] ||
					ca.spotWsPublicDepthSymbols[items[i].Symbol]
				send = (event == "sub" && !wasDepth) ||
					(event != "sub" && wasDepth && !nowDepth)
			}
		}
		if !send {
			continue
		}
		req := caexWsSubArg{
			Symbol: items[i].Symbol,
			Topic:  items[i].Topic,
			Event:  event,
			Id:     time.Now().UnixNano(),
		}
		req.Params.Binary = false
		payload, _ := json.Marshal(req)
		if err := ca.spotWsPublicConn.WriteMessage(websocket.TextMessage, payload); err != nil {
			ilog.Warning(ca.Name() + " spot.ws.public subscribe net error! " + err.Error())
			return
		}
	}
}
func (ca *Caex) SpotWsPublicSubscribe(channels []string) {
	ca.spotWsPublicEvent("sub", channels)
}
func (ca *Caex) SpotWsPublicUnsubscribe(channels []string) {
	ca.spotWsPublicEvent("cancel", channels)
}
func (ca *Caex) SpotWsPublicTickerPoolPut(v any) {
	wsPublicTickerPool.Put(v)
}
func (ca *Caex) SpotWsPublicOrderBook5PoolPut(v any) {
	wsPublicOrderBook5Pool.Put(v)
}
func (ca *Caex) SpotWsPublicBBOPoolPut(v any) {
	wsPublicBBOPool.Put(v)
}
func (ca *Caex) SpotWsPublicTradePoolPut(v any) {
	wsPublicTradePool.Put(v)
}
func (ca *Caex) spotWsPingMessage() []byte {
	payload, _ := json.Marshal(CaexWsHeartbeat{Ping: time.Now().UnixMilli()})
	return payload
}
func (ca *Caex) SpotWsPublicLoop(ch chan<- any) {
	defer ca.SpotWsPublicClose()
	defer close(ch)

	const pingInterval = 10 * time.Second
	const pongWait = 52 * time.Second
	ca.spotWsPublicConn.SetReadDeadline(time.Now().Add(pongWait))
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
				if ca.SpotWsPublicIsClosed() {
					return
				}
				ca.spotWsPublicConnMtx.Lock()
				ca.spotWsPublicConn.WriteMessage(websocket.TextMessage, ca.spotWsPingMessage())
				ca.spotWsPublicConnMtx.Unlock()
			}
		}
	}(pingExit)

	for {
		_, recv, err := ca.spotWsPublicConn.ReadMessage()
		if err != nil {
			if !ca.SpotWsPublicIsClosed() {
				ilog.Warning(ca.Name() + " spot.ws.public channel read: " + err.Error())
			}
			break
		}
		ca.spotWsPublicConn.SetReadDeadline(time.Now().Add(pongWait))
		topic := caexWsTopic(recv)
		if topic == "depth" {
			msg := CaexWsDepthMsg{}
			if err = easyjson.Unmarshal(recv, &msg); err == nil {
				ca.spotWsHandleDepth(&msg, ch)
			} else {
				ilog.Error(ca.Name() + " spot.ws.public invalid depth msg:" + string(recv))
			}
		} else if topic == "trade" {
			msg := CaexWsTradeMsg{}
			if err = easyjson.Unmarshal(recv, &msg); err == nil {
				ca.spotWsHandleTrade(&msg, ch)
			} else {
				ilog.Error(ca.Name() + " spot.ws.public invalid trade msg:" + string(recv))
			}
		} else if topic == "realtime" {
			msg := CaexWsTickerMsg{}
			if err = easyjson.Unmarshal(recv, &msg); err == nil {
				ca.spotWsHandleTicker(&msg, ch)
			} else {
				ilog.Error(ca.Name() + " spot.ws.public invalid ticker msg:" + string(recv))
			}
		} else {
			ack := struct {
				Code    jsonNumber `json:"code"`
				Msg     string     `json:"msg"`
				Message string     `json:"message"`
			}{}
			if json.Unmarshal(recv, &ack) == nil && !caexCodeOK(ack.Code.String()) {
				msg := ack.Msg
				if msg == "" {
					msg = ack.Message
				}
				ilog.Error(ca.Name() + " spot.ws.public recv err: " +
					ack.Code.String() + " " + msg + " " + string(recv))
			} else if ca.debug && !bytes.Contains(recv, []byte(`"pong"`)) {
				ilog.Rinfo(ca.Name() + " spot.ws.public recv: " + string(recv))
			}
		}
	}
}
func (ca *Caex) SpotWsPublicIsClosed() bool {
	ca.spotWsPublicClosedMtx.RLock()
	defer ca.spotWsPublicClosedMtx.RUnlock()
	return ca.spotWsPublicClosed
}
func (ca *Caex) SpotWsPublicClose() {
	ca.spotWsPublicClosedMtx.Lock()
	defer ca.spotWsPublicClosedMtx.Unlock()
	if ca.spotWsPublicClosed {
		return
	}
	ca.spotWsPublicClosed = true
	if ca.spotWsPublicConn != nil {
		ca.spotWsPublicConn.Close()
	}
}
func caexWsTopic(recv []byte) string {
	idx := bytes.Index(recv, []byte(`"topic"`))
	if idx < 0 {
		return ""
	}
	idx += len(`"topic"`)
	for idx < len(recv) && (recv[idx] == ' ' || recv[idx] == ':' || recv[idx] == '\t') {
		idx++
	}
	if idx >= len(recv) || recv[idx] != '"' {
		return ""
	}
	idx++
	end := bytes.IndexByte(recv[idx:], '"')
	if end < 0 {
		return ""
	}
	return string(recv[idx : idx+end])
}
func (ca *Caex) spotWsHandleDepth(msg *CaexWsDepthMsg, ch chan<- any) {
	for i := range msg.Data {
		v := &msg.Data[i]
		symbol := strings.ToUpper(v.Symbol)
		if symbol == "" {
			symbol = strings.ToUpper(msg.Symbol)
		}
		if len(v.Bids) == 0 || len(v.Asks) == 0 {
			continue
		}
		ca.spotWsPublicConnMtx.Lock()
		bboSub := ca.spotWsPublicBBOSymbols[symbol]
		depthSub := ca.spotWsPublicDepthSymbols[symbol]
		ca.spotWsPublicConnMtx.Unlock()
		if bboSub && ca.spotWsBboAllow(symbol) {
			bbo := wsPublicBBOPool.Get().(*BestBidAsk)
			bbo.Symbol = symbol
			bbo.Time = v.Time
			bbo.BidPrice = v.Bids[0][0]
			bbo.BidQty = v.Bids[0][1]
			bbo.AskPrice = v.Asks[0][0]
			bbo.AskQty = v.Asks[0][1]
			ch <- bbo
		}
		if depthSub {
			obd := wsPublicOrderBook5Pool.Get().(*OrderBookDepth)
			obd.Symbol = symbol
			obd.Level = 5
			obd.Time = v.Time
			obd.Bids = obd.Bids[:0]
			obd.Asks = obd.Asks[:0]
			for j := 0; j < len(v.Bids) && j < 5; j++ {
				obd.Bids = append(obd.Bids, Ticker{Price: v.Bids[j][0], Quantity: v.Bids[j][1]})
			}
			for j := 0; j < len(v.Asks) && j < 5; j++ {
				obd.Asks = append(obd.Asks, Ticker{Price: v.Asks[j][0], Quantity: v.Asks[j][1]})
			}
			ch <- obd
		}
	}
}
func (ca *Caex) spotWsHandleTrade(msg *CaexWsTradeMsg, ch chan<- any) {
	for i := range msg.Data {
		symbol := strings.ToUpper(msg.Data[i].Symbol)
		if symbol == "" {
			symbol = strings.ToUpper(msg.Symbol)
		}
		if symbol == "" {
			continue
		}
		tr := wsPublicTradePool.Get().(*PublicTrade)
		tr.Symbol = symbol
		tr.Time = msg.Data[i].Time
		tr.Price = msg.Data[i].Price
		tr.Qty = msg.Data[i].Qty
		ch <- tr
	}
}
func (ca *Caex) spotWsHandleTicker(msg *CaexWsTickerMsg, ch chan<- any) {
	for i := range msg.Data {
		symbol := strings.ToUpper(msg.Data[i].Symbol)
		if symbol == "" {
			symbol = strings.ToUpper(msg.Symbol)
		}
		tk := wsPublicTickerPool.Get().(*Pub24hTicker)
		tk.Cex = ca.Name()
		tk.Symbol = symbol
		tk.LastPrice = msg.Data[i].Last
		tk.Volume = msg.Data[i].Volume
		tk.QuoteVolume = msg.Data[i].QuoteVolume
		ch <- tk
	}
}

// = priv channel
func (ca *Caex) SpotWsPrivateSupported() bool {
	return true
}
func (ca *Caex) getSpotWsPrivateListenKey() (string, error) {
	_, resp, err := ca.postSigned("/api/v1/userDataStream", "")
	if err != nil {
		return "", errors.New(ca.Name() + " spot.ws.priv get listenKey net error! " + err.Error())
	}
	ret := struct {
		Code      jsonNumber `json:"code"`
		Msg       string     `json:"msg"`
		ListenKey string     `json:"listenKey"`
	}{}
	if err = json.Unmarshal(resp, &ret); err != nil {
		return "", errors.New(ca.Name() + " spot.ws.priv listenKey unmarshal fail! " + err.Error())
	}
	if ret.ListenKey == "" {
		return "", ca.handleExceptionResp("getSpotWsPrivateListenKey", resp)
	}
	return ret.ListenKey, nil
}
func (ca *Caex) extendSpotWsPrivateListenKey(listenKey string) error {
	_, resp, err := ca.putSigned("/api/v1/userDataStream", "listenKey="+listenKey)
	if err != nil {
		return errors.New(ca.Name() + " spot.ws.priv extend listenKey net error! " + err.Error())
	}
	ret := struct {
		Code jsonNumber `json:"code"`
		Msg  string     `json:"msg"`
	}{}
	if err = json.Unmarshal(resp, &ret); err != nil {
		return errors.New(ca.Name() + " spot.ws.priv extend listenKey unmarshal fail! " + err.Error())
	}
	if !caexCodeOK(ret.Code.String()) {
		return ca.handleExceptionResp("extendSpotWsPrivateListenKey", resp)
	}
	return nil
}
func (ca *Caex) SpotWsPrivateOpen() error {
	listenKey, err := ca.getSpotWsPrivateListenKey()
	if err != nil {
		return err
	}
	dialer := ca.newWsDialer()
	conn, _, err := dialer.Dial(caexWsPrivateEndpoint+listenKey, nil)
	if err != nil {
		return errors.New(ca.Name() + " spot.ws.priv con failed! " + err.Error())
	}
	ca.spotWsPrivateConn = conn
	ca.spotWsPrivateListenKey = listenKey
	ca.spotWsPrivateClosedMtx.Lock()
	ca.spotWsPrivateClosed = false
	ca.spotWsPrivateClosedMtx.Unlock()
	return nil
}
func (ca *Caex) SpotWsPrivateSubscribe(channels []string) {
	// CAEX user data stream pushes enabled events automatically.
}
func (ca *Caex) SpotWsPrivateIsClosed() bool {
	ca.spotWsPrivateClosedMtx.RLock()
	defer ca.spotWsPrivateClosedMtx.RUnlock()
	return ca.spotWsPrivateClosed
}
func (ca *Caex) SpotWsPrivateClose() {
	ca.spotWsPrivateClosedMtx.Lock()
	defer ca.spotWsPrivateClosedMtx.Unlock()
	if ca.spotWsPrivateClosed {
		return
	}
	ca.spotWsPrivateClosed = true
	if ca.spotWsPrivateConn != nil {
		ca.spotWsPrivateConn.Close()
	}
}
func (ca *Caex) SpotWsPrivateLastPong() (int64, int64, int64) {
	ca.spotWsPrivateConnMtx.Lock()
	defer ca.spotWsPrivateConnMtx.Unlock()
	return ca.spotWsPrivatePongTime, ca.spotWsPrivateExpectedPong, ca.spotWsPrivatePingInterval
}
func (ca *Caex) spotWsPrivatePong(ping int64, channelId string) {
	payload, _ := json.Marshal(CaexWsHeartbeat{Pong: ping, ChannelId: channelId})
	ca.spotWsPrivateConnMtx.Lock()
	ca.spotWsPrivateConn.WriteMessage(websocket.TextMessage, payload)
	ca.spotWsPrivateConnMtx.Unlock()
}
func (ca *Caex) SpotWsPrivateLoop(ch chan<- any) {
	defer ca.SpotWsPrivateClose()
	defer close(ch)

	pingV := int64(10)
	pingInterval := time.Duration(pingV) * time.Second
	pongWait := 52 * time.Second
	ca.spotWsPrivateConnMtx.Lock()
	ca.spotWsPrivatePingInterval = pingV
	ca.spotWsPrivateConnMtx.Unlock()
	ca.spotWsPrivateConn.SetReadDeadline(time.Now().Add(pongWait))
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
				if ca.SpotWsPrivateIsClosed() {
					return
				}
				ca.spotWsPrivateConnMtx.Lock()
				ca.spotWsPrivateConn.WriteMessage(websocket.TextMessage, ca.spotWsPingMessage())
				ca.spotWsPrivateExpectedPong = time.Now().Unix() + pingV
				ca.spotWsPrivateConnMtx.Unlock()
			}
		}
	}(pingExit)

	listenExit := make(chan struct{})
	defer close(listenExit)
	go func(exitChan <-chan struct{}) {
		ticker := time.NewTicker(30 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-exitChan:
				return
			case <-ticker.C:
				if ca.SpotWsPrivateIsClosed() {
					return
				}
				if err := ca.extendSpotWsPrivateListenKey(ca.spotWsPrivateListenKey); err != nil {
					ilog.Warning(ca.Name() + " spot.ws.priv extend listenKey fail: " + err.Error())
				}
			}
		}
	}(listenExit)

	for {
		_, recv, err := ca.spotWsPrivateConn.ReadMessage()
		if err != nil {
			if !ca.SpotWsPrivateIsClosed() {
				ilog.Warning(ca.Name() + " spot.ws.priv channel read: " + err.Error())
			}
			break
		}
		if ca.debug {
			ilog.Rinfo(ca.Name() + " spot priv ws: " + string(recv))
		}
		if bytes.Contains(recv, []byte(`"ping"`)) {
			hb := CaexWsHeartbeat{}
			if err = easyjson.Unmarshal(recv, &hb); err == nil && hb.Ping > 0 {
				ca.spotWsPrivatePong(hb.Ping, hb.ChannelId)
				ca.spotWsPrivateConn.SetReadDeadline(time.Now().Add(pongWait))
				continue
			}
		}
		if bytes.Contains(recv, []byte(`"pong"`)) {
			hb := CaexWsHeartbeat{}
			if err = easyjson.Unmarshal(recv, &hb); err == nil && hb.Pong > 0 {
				ca.spotWsPrivateConn.SetReadDeadline(time.Now().Add(pongWait))
				ca.spotWsPrivateConnMtx.Lock()
				ca.spotWsPrivatePongTime = time.Now().Unix()
				ca.spotWsPrivateConnMtx.Unlock()
				continue
			}
		}
		msgRecv := bytes.TrimSpace(recv)
		if len(msgRecv) >= 2 && msgRecv[0] == '[' && msgRecv[len(msgRecv)-1] == ']' {
			msgRecv = bytes.TrimSpace(msgRecv[1 : len(msgRecv)-1])
		}
		if len(msgRecv) == 0 {
			continue
		}
		msg := CaexWsPrivateMsg{}
		if err = easyjson.Unmarshal(msgRecv, &msg); err != nil {
			ilog.Error(ca.Name() + " spot.ws.priv recv invalid msg:" + string(recv))
			continue
		}
		ca.spotWsHandlePrivate(&msg, ch)
	}
}
func (ca *Caex) spotWsHandlePrivate(msg *CaexWsPrivateMsg, ch chan<- any) {
	for i := range msg.Balances {
		ch <- &SpotAsset{
			Symbol: msg.Balances[i].Asset,
			Avail:  msg.Balances[i].Free,
			Locked: msg.Balances[i].Locked,
			Total:  msg.Balances[i].Free.Add(msg.Balances[i].Locked),
		}
	}
	er := &msg.ExecutionReport
	if er.OrderId.String() == "" {
		return
	}
	ctime := er.OrderTime
	if ctime == 0 {
		ctime = er.EventTime
	}
	utime := er.EventTime
	if er.TradeTime > utime {
		utime = er.TradeTime
	}
	ch <- &SpotOrder{
		Symbol:      strings.ToUpper(er.Symbol),
		OrderId:     er.OrderId.String(),
		ClientId:    er.ClientOrderId,
		Price:       er.Price,
		Qty:         er.Qty,
		FilledQty:   er.FilledQty,
		FilledAmt:   er.FilledAmt,
		AvgPrice:    er.AvgPrice,
		Status:      ca.toStdOrderStatus(er.Status),
		Type:        ca.toStdOrderType(er.OrderType),
		TimeInForce: ca.toStdTimeInForce(er.TimeInForce),
		Side:        ca.toStdSide(er.Side),
		FeeAsset:    er.CommissionAsset,
		FeeQty:      er.Commission,
		CTime:       ctime,
		UTime:       utime,
	}
}
