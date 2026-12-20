package cex

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"github.com/mailru/easyjson"
	"github.com/shaovie/gutils/ilog"
	"github.com/shopspring/decimal"
)

type bbFuturesTickerState struct {
	lastPrice   decimal.Decimal
	volume      decimal.Decimal
	quoteVolume decimal.Decimal
}

// = futures public channel

func (bb *Bybit) FuturesWsPublicOpen(typ string) error {
	category := bb.fromStdCategory(typ)
	dialer := bb.newWsDialer()
	conn, _, err := dialer.Dial("wss://stream.bybit.com/v5/public/"+category, nil)
	if err != nil {
		return errors.New(bb.Name() + " futures.ws.public con failed! " + err.Error())
	}
	bb.futuresWsPublicConn = conn
	bb.futuresWsPublicClosedMtx.Lock()
	bb.futuresWsPublicClosed = false
	bb.futuresWsPublicClosedMtx.Unlock()
	return nil
}

func (bb *Bybit) futuresWsPublicEvent(op string, channels []string) {
	if len(channels) == 0 {
		return
	}
	arg := BbSubscribeArg{Op: op}
	for _, c := range channels {
		head, symList, ok := strings.Cut(c, "@")
		if !ok || symList == "" {
			continue
		}
		head = strings.ToLower(head)
		for _, sym := range strings.Split(symList, ",") {
			sym = strings.ToUpper(sym)
			if sym == "" {
				continue
			}
			switch head {
			case "bbo":
				arg.Args = append(arg.Args, "orderbook.1."+sym)
			case "ticker":
				arg.Args = append(arg.Args, "tickers."+sym)
			}
		}
	}
	if len(arg.Args) == 0 {
		return
	}
	req, _ := json.Marshal(&arg)
	bb.futuresWsPublicConnMtx.Lock()
	defer bb.futuresWsPublicConnMtx.Unlock()
	if bb.futuresWsPublicConn == nil {
		return
	}
	if err := bb.futuresWsPublicConn.WriteMessage(websocket.TextMessage, req); err != nil {
		ilog.Warning(bb.Name() + " futures.ws.public subscribe net error! " + err.Error())
	}
}

func (bb *Bybit) FuturesWsPublicSubscribe(channels []string) {
	if !bb.FuturesWsPublicIsClosed() {
		bb.futuresWsPublicEvent("subscribe", channels)
	}
}

func (bb *Bybit) FuturesWsPublicUnsubscribe(channels []string) {
	if !bb.FuturesWsPublicIsClosed() {
		bb.futuresWsPublicEvent("unsubscribe", channels)
	}
}

func (bb *Bybit) FuturesWsPublicTickerPoolPut(v any) {
	wsPublicTickerPool.Put(v)
}

func (bb *Bybit) FuturesWsPublicBBOPoolPut(v any) {
	wsPublicBBOPool.Put(v)
}

func (bb *Bybit) FuturesWsPublicLoop(ch chan<- any) {
	defer bb.FuturesWsPublicClose()
	defer close(ch)

	pingInterval := 20 * time.Second
	pongWait := pingInterval + 5*time.Second
	bb.futuresWsPublicConn.SetReadDeadline(time.Now().Add(pongWait))
	bb.futuresWsPublicConn.SetPongHandler(func(string) error {
		bb.futuresWsPublicConn.SetReadDeadline(time.Now().Add(pongWait))
		return nil
	})
	pingExit := make(chan struct{})
	defer close(pingExit)
	go func(exitChan <-chan struct{}) {
		ticker := time.NewTicker(pingInterval)
		defer ticker.Stop()
		ping := `{"op":"ping"}`
		for {
			select {
			case <-exitChan:
				return
			case <-ticker.C:
				if bb.FuturesWsPublicIsClosed() {
					return
				}
				bb.futuresWsPublicConnMtx.Lock()
				err := bb.futuresWsPublicConn.WriteMessage(websocket.TextMessage, []byte(ping))
				bb.futuresWsPublicConnMtx.Unlock()
				if err != nil {
					ilog.Warning(bb.Name() + " futures.ws.public ping fail! " + err.Error())
					bb.FuturesWsPublicClose()
					return
				}
			}
		}
	}(pingExit)

	tickerStates := make(map[string]bbFuturesTickerState, 16)
	for {
		_, recv, err := bb.futuresWsPublicConn.ReadMessage()
		if err != nil {
			if !bb.FuturesWsPublicIsClosed() {
				ilog.Warning(bb.Name() + " futures.ws.public channel read: " + err.Error())
			}
			break
		}
		msg := bbWsPubMsgPool.Get().(*BybitWsPubMsg)
		msg.reset()
		if err = easyjson.Unmarshal(recv, msg); err != nil {
			ilog.Error(bb.Name() + " futures.ws.public invalid msg:" + string(recv))
			bbWsPubMsgPool.Put(msg)
			continue
		}
		if strings.HasPrefix(msg.Topic, "orderbook.1.") {
			bb.futuresWsHandleBBO(msg, ch)
		} else if strings.HasPrefix(msg.Topic, "tickers.") {
			bb.futuresWsHandleTicker(msg, tickerStates, ch)
		} else if msg.Op == "ping" || msg.Op == "pong" {
			bb.futuresWsPublicConn.SetReadDeadline(time.Now().Add(pongWait))
		} else if (msg.Op == "subscribe" || msg.Op == "unsubscribe") &&
			bytes.Contains(recv, []byte("false")) {
			ilog.Error(bb.Name() + " futures.ws.public recv subscribe err:" + string(recv))
		}
		bbWsPubMsgPool.Put(msg)
	}
}

func (bb *Bybit) FuturesWsPublicIsClosed() bool {
	bb.futuresWsPublicClosedMtx.RLock()
	defer bb.futuresWsPublicClosedMtx.RUnlock()
	return bb.futuresWsPublicClosed
}

func (bb *Bybit) FuturesWsPublicClose() {
	bb.futuresWsPublicClosedMtx.Lock()
	defer bb.futuresWsPublicClosedMtx.Unlock()
	if bb.futuresWsPublicClosed {
		return
	}
	bb.futuresWsPublicClosed = true
	if bb.futuresWsPublicConn != nil {
		_ = bb.futuresWsPublicConn.Close()
	}
}

func (bb *Bybit) futuresWsHandleBBO(msg *BybitWsPubMsg, ch chan<- any) {
	bbo := bbSpotWsPublicBBOInnerPool.Get().(*BybitSpotBBO)
	defer bbSpotWsPublicBBOInnerPool.Put(bbo)
	bbo.Symbol = ""
	bbo.Bids = bbo.Bids[:0]
	bbo.Asks = bbo.Asks[:0]
	if err := easyjson.Unmarshal(msg.Data, bbo); err != nil ||
		len(bbo.Bids) != 1 || len(bbo.Asks) != 1 {
		return
	}
	if !bb.futuresWsBboAllow(bbo.Symbol) {
		return
	}
	bidPrice, e1 := decimal.NewFromString(bbo.Bids[0][0])
	bidQty, e2 := decimal.NewFromString(bbo.Bids[0][1])
	askPrice, e3 := decimal.NewFromString(bbo.Asks[0][0])
	askQty, e4 := decimal.NewFromString(bbo.Asks[0][1])
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil ||
		!bidPrice.IsPositive() || !askPrice.IsPositive() {
		return
	}
	out := wsPublicBBOPool.Get().(*BestBidAsk)
	out.Symbol = bbo.Symbol
	out.Time = msg.Time
	out.BidPrice = bidPrice
	out.BidQty = bidQty
	out.AskPrice = askPrice
	out.AskQty = askQty
	ch <- out
}

func (bb *Bybit) futuresWsHandleTicker(msg *BybitWsPubMsg,
	states map[string]bbFuturesTickerState, ch chan<- any) {
	ticker := bbSpotWsPublicTickerInnerPool.Get().(*BybitSpot24hTicker)
	*ticker = BybitSpot24hTicker{}
	defer bbSpotWsPublicTickerInnerPool.Put(ticker)
	if err := easyjson.Unmarshal(msg.Data, ticker); err != nil || ticker.Symbol == "" {
		return
	}
	st, ok := states[ticker.Symbol]
	if msg.Type == "snapshot" || !ok {
		st = bbFuturesTickerState{
			lastPrice:   ticker.Last,
			volume:      ticker.Volume,
			quoteVolume: ticker.QuoteVolume,
		}
	} else {
		if !ticker.Last.IsZero() {
			st.lastPrice = ticker.Last
		}
		if !ticker.Volume.IsZero() {
			st.volume = ticker.Volume
		}
		if !ticker.QuoteVolume.IsZero() {
			st.quoteVolume = ticker.QuoteVolume
		}
	}
	states[ticker.Symbol] = st
	out := wsPublicTickerPool.Get().(*Pub24hTicker)
	out.Cex = bb.Name()
	out.Symbol = ticker.Symbol
	out.LastPrice = st.lastPrice
	out.Volume = st.volume
	out.BaseVolume = decimal.Zero
	out.QuoteVolume = st.quoteVolume
	ch <- out
}

// = futures private channel

func (bb *Bybit) FuturesWsPrivateSupported(typ string) bool {
	return true
}

func (bb *Bybit) FuturesWsPrivateOpen(typ string) error {
	dialer := bb.newWsDialer()
	conn, _, err := dialer.Dial("wss://stream.bybit.com/v5/private", nil)
	if err != nil {
		return errors.New(bb.Name() + " futures.ws.priv con failed! " + err.Error())
	}
	bb.futuresWsPrivateConn = conn
	bb.futuresWsPrivateClosedMtx.Lock()
	bb.futuresWsPrivateClosed = false
	bb.futuresWsPrivateClosedMtx.Unlock()

	expires := time.Now().UnixMilli() + 5000
	authMessage := map[string]any{
		"op":   "auth",
		"args": []any{bb.apikey, expires, bb.wsSign(expires)},
	}
	req, _ := json.Marshal(authMessage)
	if err = bb.futuresWsPrivateConn.WriteMessage(websocket.TextMessage, req); err != nil {
		bb.FuturesWsPrivateClose()
		return errors.New(bb.Name() + " futures.ws.priv auth send err:" + err.Error())
	}
	_ = bb.futuresWsPrivateConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, msg, err := bb.futuresWsPrivateConn.ReadMessage()
	if err != nil {
		bb.FuturesWsPrivateClose()
		return errors.New(bb.Name() + " futures.ws.priv recv auth resp err:" + err.Error())
	}
	resp := struct {
		Success bool   `json:"success"`
		RetMsg  string `json:"ret_msg"`
		Op      string `json:"op"`
	}{}
	if err = json.Unmarshal(msg, &resp); err != nil {
		bb.FuturesWsPrivateClose()
		return errors.New(bb.Name() + " futures.ws.priv auth resp err:" + err.Error())
	}
	if resp.Op != "auth" || !resp.Success {
		bb.FuturesWsPrivateClose()
		return errors.New(bb.Name() + " futures.ws.priv auth fail:" + string(msg))
	}
	return nil
}

func (bb *Bybit) FuturesWsPrivateSubscribe(channels []string) {
	if bb.FuturesWsPrivateIsClosed() {
		return
	}
	arg := BbSubscribeArg{Op: "subscribe"}
	for _, c := range channels {
		switch c {
		case "orders":
			arg.Args = append(arg.Args, "order")
		case "positions":
			arg.Args = append(arg.Args, "position")
		case "balance":
			arg.Args = append(arg.Args, "wallet")
		}
	}
	if len(arg.Args) == 0 {
		return
	}
	req, _ := json.Marshal(&arg)
	bb.futuresWsPrivateConnMtx.Lock()
	defer bb.futuresWsPrivateConnMtx.Unlock()
	if bb.futuresWsPrivateConn == nil {
		return
	}
	if err := bb.futuresWsPrivateConn.WriteMessage(websocket.TextMessage, req); err != nil {
		ilog.Warning(bb.Name() + " futures.ws.priv subscribe net error! " + err.Error())
	}
}

func (bb *Bybit) FuturesWsPrivateIsClosed() bool {
	bb.futuresWsPrivateClosedMtx.RLock()
	defer bb.futuresWsPrivateClosedMtx.RUnlock()
	return bb.futuresWsPrivateClosed
}

func (bb *Bybit) FuturesWsPrivateClose() {
	bb.futuresWsPrivateClosedMtx.Lock()
	defer bb.futuresWsPrivateClosedMtx.Unlock()
	if bb.futuresWsPrivateClosed {
		return
	}
	bb.futuresWsPrivateClosed = true
	if bb.futuresWsPrivateConn != nil {
		_ = bb.futuresWsPrivateConn.Close()
	}
}

func (bb *Bybit) FuturesWsPrivateLoop(ch chan<- any) {
	defer bb.FuturesWsPrivateClose()
	defer close(ch)

	pingInterval := 20 * time.Second
	pongWait := pingInterval + 5*time.Second
	bb.futuresWsPrivateConn.SetReadDeadline(time.Now().Add(pongWait))
	bb.futuresWsPrivateConn.SetPongHandler(func(string) error {
		bb.futuresWsPrivateConn.SetReadDeadline(time.Now().Add(pongWait))
		return nil
	})
	pingExit := make(chan struct{})
	defer close(pingExit)
	go func(exitChan <-chan struct{}) {
		ticker := time.NewTicker(pingInterval)
		defer ticker.Stop()
		ping := `{"op":"ping"}`
		for {
			select {
			case <-exitChan:
				return
			case <-ticker.C:
				if bb.FuturesWsPrivateIsClosed() {
					return
				}
				bb.futuresWsPrivateConnMtx.Lock()
				err := bb.futuresWsPrivateConn.WriteMessage(websocket.TextMessage, []byte(ping))
				bb.futuresWsPrivateConnMtx.Unlock()
				if err != nil {
					ilog.Warning(bb.Name() + " futures.ws.priv ping fail! " + err.Error())
					bb.FuturesWsPrivateClose()
					return
				}
			}
		}
	}(pingExit)

	for {
		_, recv, err := bb.futuresWsPrivateConn.ReadMessage()
		if err != nil {
			if !bb.FuturesWsPrivateIsClosed() {
				ilog.Warning(bb.Name() + " futures.ws.priv channel read: " + err.Error())
			}
			break
		}
		if bb.debug {
			ilog.Rinfo(bb.Name() + " futures priv ws: " + string(recv))
		}
		msg := bbWsPrivMsgPool.Get().(*BybitWsPrivMsg)
		msg.reset()
		if err = json.Unmarshal(recv, msg); err != nil {
			ilog.Error(bb.Name() + " futures.ws.priv recv invalid msg:" + string(recv))
			bbWsPrivMsgPool.Put(msg)
			continue
		}
		if msg.Op == "ping" || msg.Op == "pong" {
			bb.futuresWsPrivateConn.SetReadDeadline(time.Now().Add(pongWait))
		} else if msg.Topic == "wallet" {
			bb.futuresWsHandleWallet(msg.Data, ch)
		} else if msg.Topic == "order" {
			bb.futuresWsHandleOrder(msg.Data, ch)
		} else if msg.Topic == "position" {
			bb.futuresWsHandlePosition(msg.Data, ch)
		} else if (msg.Op == "subscribe" || msg.Op == "unsubscribe") &&
			bytes.Contains(recv, []byte("false")) {
			ilog.Error(bb.Name() + " futures.ws.priv recv subscribe err:" + string(recv))
		}
		bbWsPrivMsgPool.Put(msg)
	}
}

func (bb *Bybit) futuresWsHandleOrder(data []byte, ch chan<- any) {
	var orders []bybitFuturesOrder
	if err := json.Unmarshal(data, &orders); err != nil || len(orders) == 0 {
		return
	}
	for i := range orders {
		if orders[i].OrderId == "" {
			continue
		}
		if orders[i].Category != "" && orders[i].Category != "linear" &&
			orders[i].Category != "inverse" {
			continue
		}
		ch <- bb.toStdFuturesOrder(&orders[i], orders[i].Category)
	}
}

func (bb *Bybit) futuresWsHandlePosition(data []byte, ch chan<- any) {
	var positions []bybitFuturesPosition
	if err := json.Unmarshal(data, &positions); err != nil || len(positions) == 0 {
		return
	}
	for i := range positions {
		if positions[i].Symbol == "" {
			continue
		}
		if positions[i].Category != "" && positions[i].Category != "linear" &&
			positions[i].Category != "inverse" {
			continue
		}
		ch <- bb.toStdFuturesPosition(&positions[i])
	}
}

func (bb *Bybit) futuresWsHandleWallet(data []byte, ch chan<- any) {
	wallets := []struct {
		TotalAvailableBalance decimal.Decimal `json:"totalAvailableBalance"`
		Coin                  []struct {
			Symbol  string          `json:"coin"`
			Balance decimal.Decimal `json:"walletBalance"`
		} `json:"coin"`
	}{}
	if err := json.Unmarshal(data, &wallets); err != nil {
		return
	}
	for i := range wallets {
		for j := range wallets[i].Coin {
			coin := &wallets[i].Coin[j]
			if coin.Symbol == "" {
				continue
			}
			avail := coin.Balance
			if coin.Symbol == "USDT" || coin.Symbol == "USDC" {
				avail = wallets[i].TotalAvailableBalance
			}
			ch <- &FuturesAsset{
				Symbol:            coin.Symbol,
				Total:             coin.Balance,
				Avail:             avail,
				MaxWithdrawAmount: decimal.NewFromInt(-999999999),
			}
		}
	}
}
