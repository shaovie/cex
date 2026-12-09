package cex

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"strconv"
	"sync"

	//"net/url"
	"net"
	"strings"
	"time"

	"github.com/emirpasic/gods/v2/maps/treemap"
	"github.com/gorilla/websocket"
	"github.com/mailru/easyjson"
	"github.com/shaovie/gutils/ilog"
	"github.com/shopspring/decimal"
)

const (
	stWsSubBBO   uint8 = 1
	stWsSubDepth uint8 = 2
)

func (sa *Safetrade) stWsSubKind(symbol string) uint8 {
	if v, ok := sa.spotWsPublicSubKinds.Load(symbol); ok {
		return v.(uint8)
	}
	return 0
}
func (sa *Safetrade) clearSpotWsKindState(symbol string, kind uint8) {
	if kind == stWsSubBBO {
		delete(sa.spotWsOrderBookBids, symbol)
		delete(sa.spotWsOrderBookAsks, symbol)
		delete(sa.spotWsOrderBookSeq, symbol)
		delete(sa.spotWsBboSyncing, symbol)
		delete(sa.spotWsBboQueue, symbol)
	}
}

func (sa *Safetrade) SpotWsPublicOpen() error {
	dialer := websocket.Dialer{
		EnableCompression: false, // 不启用压缩扩展
		HandshakeTimeout:  2 * time.Second,
	}
	if sa.localIP != "" {
		localAddr := &net.TCPAddr{
			IP:   net.ParseIP(sa.localIP),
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
	header := http.Header{}
	header.Set("Origin", "https://safe.trade") // 服务端校验Origin
	header.Set("User-Agent", stUserAgent)

	url := "wss://safe.trade/api/v2/websocket/public"
	conn, _, err := dialer.Dial(url, header)
	if err != nil {
		return errors.New(sa.Name() + " spot.ws.public con failed! " + err.Error())
	}
	sa.spotWsPublicConn = conn

	sa.spotWsPublicClosedMtx.Lock()
	sa.spotWsPublicClosed = false
	sa.spotWsPublicClosedMtx.Unlock()
	return nil
}
func (sa *Safetrade) stWsPublicEvent(event string, channels []string) {
	if len(channels) == 0 {
		return
	}
	symbols := make([]string, 0, 4)
	kinds := make([]uint8, 0, 4)
	for _, c := range channels {
		arr := strings.Split(c, "@")
		if len(arr) < 2 || arr[1] == "" {
			continue
		}
		var kind uint8
		if arr[0] == "bbo" {
			kind = stWsSubBBO
		} else if arr[0] == "depth" || strings.HasPrefix(arr[0], "depth.") {
			kind = stWsSubDepth
		} else {
			continue
		}
		for _, symbol := range strings.Split(arr[1], ",") {
			if sa.getSpotSymbol(symbol) == "" {
				continue
			}
			symbols = append(symbols, symbol)
			kinds = append(kinds, kind)
		}
	}
	if len(symbols) == 0 {
		return
	}
	streams := make([]string, 0, 4)
	streamSet := make(map[string]bool, 4)
	sa.spotWsPublicConnMtx.Lock()
	for i := range symbols {
		symbol := symbols[i]
		kind := kinds[i]
		oldKind := sa.stWsSubKind(symbol)
		if event == "subscribe" {
			if oldKind == kind {
				continue
			}
			sa.spotWsPublicSubKinds.Store(symbol, kind)
			if oldKind == 0 {
				stream := sa.getSpotSymbol(symbol) + ".depth"
				if !streamSet[stream] {
					streamSet[stream] = true
					streams = append(streams, stream)
				}
			}
			sa.clearSpotWsKindState(symbol, oldKind)
			sa.clearSpotWsKindState(symbol, kind)
		} else {
			if oldKind != kind {
				continue
			}
			sa.spotWsPublicSubKinds.Delete(symbol)
			stream := sa.getSpotSymbol(symbol) + ".depth"
			if !streamSet[stream] {
				streamSet[stream] = true
				streams = append(streams, stream)
			}
			sa.clearSpotWsKindState(symbol, kind)
		}
	}
	if len(streams) > 0 {
		req, _ := json.Marshal(struct {
			Event   string   `json:"event"`
			Streams []string `json:"streams"`
		}{Event: event, Streams: streams})
		sa.spotWsPublicConn.WriteMessage(websocket.TextMessage, req)
	}
	sa.spotWsPublicConnMtx.Unlock()
}
func (sa *Safetrade) SpotWsPublicSubscribe(channels []string) {
	sa.stWsPublicEvent("subscribe", channels)
}
func (sa *Safetrade) SpotWsPublicUnsubscribe(channels []string) {
	sa.stWsPublicEvent("unsubscribe", channels)
}
func (sa *Safetrade) SpotWsPublicBBOPoolPut(v any) {
	wsPublicBBOPool.Put(v)
}
func (sa *Safetrade) SpotWsPublicDepthPoolPut(v any) {
	wsPublicDepthPool.Put(v)
}
func (sa *Safetrade) SpotWsPublicLoop(ch chan<- any) {
	var syncWg sync.WaitGroup
	defer func() {
		sa.SpotWsPublicClose()
		syncWg.Wait()
		close(ch)
	}()

	pingInterval := 33 * time.Second
	pongWait := pingInterval + 2*time.Second
	sa.spotWsPublicConn.SetReadDeadline(time.Now().Add(pongWait))
	sa.spotWsPublicConn.SetPongHandler(func(string) error {
		sa.spotWsPublicConn.SetReadDeadline(time.Now().Add(pongWait))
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
				if sa.SpotWsPublicIsClosed() {
					return
				}
				sa.spotWsPublicConnMtx.Lock()
				sa.spotWsPublicConn.WriteMessage(websocket.PingMessage, nil)
				sa.spotWsPublicConnMtx.Unlock()
			}
		}
	}(pingExit)

	msg := make(map[string]WsRawJSON, 2) // 循环外分配一次, 之后复用
	for {
		_, recv, err := sa.spotWsPublicConn.ReadMessage()
		if err != nil {
			if !sa.SpotWsPublicIsClosed() {
				ilog.Warning(sa.Name() + " spot.ws.public channel read: " + err.Error())
			}
			break
		}
		for k := range msg { // 清空后复用, 避免每条消息都make一次map
			delete(msg, k)
		}
		if err = json.Unmarshal(recv, &msg); err != nil {
			ilog.Error(sa.Name() + " spot.ws.public recv invalid msg:" + string(recv))
			continue
		}
		for k, v := range msg {
			if strings.HasSuffix(k, ".depth") { // 如 ethbtc.depth
				symbol := strings.ToUpper(strings.TrimSuffix(k, ".depth"))
				kind := sa.stWsSubKind(symbol)
				if kind == stWsSubBBO {
					sa.spotWsHandleBboDepth(symbol, v, ch, &syncWg)
				} else if kind == stWsSubDepth {
					sa.spotWsHandleDepth(symbol, v, ch)
				}
			} else if k == "success" { // 订阅/取消订阅的回执
				if !bytes.Contains(v, []byte("subscribe")) {
					ilog.Error(sa.Name() + " spot.ws.public recv: " + string(v))
				}
			}
		}
	}
}
func (sa *Safetrade) SpotWsPublicIsClosed() bool {
	sa.spotWsPublicClosedMtx.RLock()
	defer sa.spotWsPublicClosedMtx.RUnlock()
	return sa.spotWsPublicClosed
}
func (sa *Safetrade) SpotWsPublicClose() {
	sa.spotWsPublicClosedMtx.Lock()
	defer sa.spotWsPublicClosedMtx.Unlock()
	if sa.spotWsPublicClosed {
		return
	}
	sa.spotWsPublicClosed = true
	if sa.spotWsPublicConn != nil {
		sa.spotWsPublicConn.Close()
	}
}

func (sa *Safetrade) spotWsApplyDepth(bids, asks *treemap.Map[decimal.Decimal, decimal.Decimal],
	recv *SafetradeDepth) {
	for _, v := range recv.Bids { // 数量为0表示该价位已撤销
		if v[1].IsZero() {
			bids.Remove(v[0])
		} else {
			bids.Put(v[0], v[1])
		}
	}
	for _, v := range recv.Asks {
		if v[1].IsZero() {
			asks.Remove(v[0])
		} else {
			asks.Put(v[0], v[1])
		}
	}
}

func stSpotWsDepthLevels(dst []DepthLevel, src [][2]string) []DepthLevel {
	dst = dst[:0]
	for _, v := range src {
		dst = append(dst, DepthLevel{Price: v[0], Qty: v[1]})
	}
	return dst
}
func (sa *Safetrade) spotWsPushDepth(symbol string, snap bool,
	firstSeq, seq, prevSeq int64, bids, asks [][2]string, ch chan<- any) {
	depth := wsPublicDepthPool.Get().(*Depth)
	depth.Snap = snap
	depth.Symbol = symbol
	depth.Time = 0
	depth.FirstSeq = firstSeq
	depth.Seq = seq
	depth.PrevSeq = prevSeq
	depth.Bids = stSpotWsDepthLevels(depth.Bids, bids)
	depth.Asks = stSpotWsDepthLevels(depth.Asks, asks)
	ch <- depth
}

func (sa *Safetrade) spotWsPushBBO(symbol string, bidPrice, bidQty, askPrice, askQty decimal.Decimal,
	ch chan<- any) {
	if !bidPrice.IsPositive() || !askPrice.IsPositive() || askPrice.Compare(bidPrice) <= 0 {
		return
	}
	if !sa.spotWsBboAllow(symbol) { // n毫秒内的BBO丢弃
		return
	}
	obd := wsPublicBBOPool.Get().(*BestBidAsk)
	obd.Symbol = symbol
	obd.Time = 0 // SafeTrade不提供
	obd.BidPrice = bidPrice
	obd.BidQty = bidQty
	obd.AskPrice = askPrice
	obd.AskQty = askQty
	ch <- obd
}

func (sa *Safetrade) spotWsFailBboSync(symbol string) {
	sa.spotWsPublicConnMtx.Lock()
	delete(sa.spotWsOrderBookBids, symbol)
	delete(sa.spotWsOrderBookAsks, symbol)
	delete(sa.spotWsOrderBookSeq, symbol)
	delete(sa.spotWsBboQueue, symbol)
	sa.spotWsBboSyncing[symbol] = false
	sa.spotWsPublicConnMtx.Unlock()
}

// spotWsLoadBboDepth 取一次盘口快照作为本地底仓(depth频道只推增量)
func (sa *Safetrade) spotWsLoadBboDepth(symbol, id string, ch chan<- any, wg *sync.WaitGroup) {
	sa.spotWsPublicConnMtx.Lock() // 每轮快照重新开始时丢弃上一轮缓存
	delete(sa.spotWsBboQueue, symbol)
	sa.spotWsPublicConnMtx.Unlock()
	_, resp, err := sa.Get(stEndpoint+"/trade/public/markets/"+id+"/depth?limit=1000",
		stApiDeadline, stHttpHeaders)
	if err != nil {
		sa.spotWsFailBboSync(symbol)
		return
	}
	recv := struct {
		Asks     [][2]decimal.Decimal `json:"asks"`
		Bids     [][2]decimal.Decimal `json:"bids"`
		Sequence int64                `json:"sequence"`
	}{}
	if json.Unmarshal(resp, &recv) != nil || recv.Sequence == 0 {
		sa.spotWsFailBboSync(symbol)
		return
	}
	bids := treemap.NewWith[decimal.Decimal, decimal.Decimal](func(a, b decimal.Decimal) int {
		return b.Compare(a)
	})
	asks := treemap.NewWith[decimal.Decimal, decimal.Decimal](func(a, b decimal.Decimal) int {
		return a.Compare(b)
	})
	for _, v := range recv.Bids {
		if !v[1].IsZero() {
			bids.Put(v[0], v[1])
		}
	}
	for _, v := range recv.Asks {
		if !v[1].IsZero() {
			asks.Put(v[0], v[1])
		}
	}
	sa.spotWsPublicConnMtx.Lock()
	if sa.stWsSubKind(symbol) != stWsSubBBO {
		delete(sa.spotWsBboSyncing, symbol)
		delete(sa.spotWsBboQueue, symbol)
		sa.spotWsPublicConnMtx.Unlock()
		return
	}
	sa.spotWsOrderBookBids[symbol] = bids
	sa.spotWsOrderBookAsks[symbol] = asks
	queue := sa.spotWsBboQueue[symbol]
	delete(sa.spotWsBboQueue, symbol)
	seq := recv.Sequence
	resync := false
	if !resync {
		for i := range queue {
			if queue[i].Sequence <= seq {
				continue
			}
			if queue[i].Sequence > seq+1 {
				resync = true
				break
			}
			sa.spotWsApplyDepth(bids, asks, &queue[i])
			seq = queue[i].Sequence
		}
	}
	if resync {
		delete(sa.spotWsOrderBookBids, symbol)
		delete(sa.spotWsOrderBookAsks, symbol)
		delete(sa.spotWsOrderBookSeq, symbol)
		sa.spotWsPublicConnMtx.Unlock()
		if sa.SpotWsPublicIsClosed() {
			return
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			sa.spotWsLoadBboDepth(symbol, id, ch, wg)
		}()
		return
	}
	sa.spotWsOrderBookSeq[symbol] = seq
	sa.spotWsBboSyncing[symbol] = false
	var bidPrice, bidQty, askPrice, askQty decimal.Decimal
	if k, v, ok := bids.Min(); ok {
		bidPrice, bidQty = k, v
	}
	if k, v, ok := asks.Min(); ok {
		askPrice, askQty = k, v
	}
	sa.spotWsPublicConnMtx.Unlock()
	sa.spotWsPushBBO(symbol, bidPrice, bidQty, askPrice, askQty, ch)
}
func (sa *Safetrade) spotWsHandleBboDepth(symbol string, data []byte, ch chan<- any, wg *sync.WaitGroup) {
	recv := SafetradeDepth{}
	if err := easyjson.Unmarshal(data, &recv); err != nil {
		ilog.Error(sa.Name() + " spot.ws.public invalid depth msg:" + string(data))
		return
	}
	var bidPrice, bidQty, askPrice, askQty decimal.Decimal
	id := sa.getSpotSymbol(symbol)
	if id == "" {
		return
	}
	sa.spotWsPublicConnMtx.Lock()
	if sa.stWsSubKind(symbol) != stWsSubBBO {
		sa.spotWsPublicConnMtx.Unlock()
		return
	}
	if sa.spotWsBboSyncing[symbol] {
		sa.spotWsBboQueue[symbol] = append(sa.spotWsBboQueue[symbol], recv)
		sa.spotWsPublicConnMtx.Unlock()
		return
	}
	bids := sa.spotWsOrderBookBids[symbol]
	asks := sa.spotWsOrderBookAsks[symbol]
	seq := sa.spotWsOrderBookSeq[symbol]
	if seq == 0 || recv.Sequence > seq+1 || bids == nil || asks == nil {
		sa.spotWsBboSyncing[symbol] = true
		delete(sa.spotWsOrderBookSeq, symbol)
		delete(sa.spotWsBboQueue, symbol)
		sa.spotWsPublicConnMtx.Unlock()
		wg.Add(1)
		go func() {
			defer wg.Done()
			sa.spotWsLoadBboDepth(symbol, id, ch, wg)
		}()
		return
	}
	if recv.Sequence <= seq {
		sa.spotWsPublicConnMtx.Unlock()
		return
	}
	sa.spotWsOrderBookSeq[symbol] = recv.Sequence
	sa.spotWsApplyDepth(bids, asks, &recv)
	if k, v, ok := bids.Min(); ok { // bids降序, Min即最优买价
		bidPrice, bidQty = k, v
	}
	if k, v, ok := asks.Min(); ok { // asks升序, Min即最优卖价
		askPrice, askQty = k, v
	}
	sa.spotWsPublicConnMtx.Unlock()
	sa.spotWsPushBBO(symbol, bidPrice, bidQty, askPrice, askQty, ch)
}

func (sa *Safetrade) spotWsHandleDepth(symbol string, data []byte, ch chan<- any) {
	recv := SafetradeWsDepth{}
	if err := easyjson.Unmarshal(data, &recv); err != nil {
		ilog.Error(sa.Name() + " spot.ws.public invalid depth msg:" + string(data))
		return
	}
	sa.spotWsPushDepth(symbol, false, 0, recv.Sequence, 0,
		recv.Bids, recv.Asks, ch)
}

// = priv channel
func (st *Safetrade) SpotWsPrivateSupported() bool {
	return true
}

// SpotWsPrivateOpen 私有wss: 鉴权走X-Auth-*请求头, 订阅order/balance频道后交易所主动推送
func (st *Safetrade) SpotWsPrivateOpen() error {
	dialer := websocket.Dialer{
		EnableCompression: true, // 启用压缩扩展
		HandshakeTimeout:  2 * time.Second,
	}
	if st.localIP != "" {
		localAddr := &net.TCPAddr{
			IP:   net.ParseIP(st.localIP),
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
	header := http.Header{}
	for k, v := range st.buildHeaders() { // 含X-Auth-Apikey/X-Auth-Nonce/X-Auth-Signature
		header.Set(k, v)
	}
	header.Set("Origin", stWsOrigin) // 服务端校验Origin
	header.Set("User-Agent", stUserAgent)

	conn, _, err := dialer.Dial("wss://safe.trade/api/v2/websocket/private", header)
	if err != nil {
		return errors.New(st.Name() + " spot.ws.priv con failed! " + err.Error())
	}
	st.spotWsPrivateConn = conn

	st.spotWsPrivateClosedMtx.Lock()
	st.spotWsPrivateClosed = false
	st.spotWsPrivateClosedMtx.Unlock()
	return nil
}
func (st *Safetrade) SpotWsPrivateSubscribe(channels []string) {
	streams := make([]string, 0, len(channels))
	for _, c := range channels {
		if c == "orders" {
			streams = append(streams, "order")
		} else if c == "trades" {
			streams = append(streams, "trade")
		} else if c == "balance" {
			streams = append(streams, "balance")
		}
	}
	if len(streams) == 0 {
		return
	}
	req, _ := json.Marshal(struct {
		Event   string   `json:"event"`
		Streams []string `json:"streams"`
	}{Event: "subscribe", Streams: streams})
	st.spotWsPrivateConnMtx.Lock()
	st.spotWsPrivateConn.WriteMessage(websocket.TextMessage, req)
	st.spotWsPrivateConnMtx.Unlock()
}
func (st *Safetrade) SpotWsPrivateIsClosed() bool {
	st.spotWsPrivateClosedMtx.RLock()
	defer st.spotWsPrivateClosedMtx.RUnlock()
	return st.spotWsPrivateClosed
}
func (st *Safetrade) SpotWsPrivateClose() {
	st.spotWsPrivateClosedMtx.Lock()
	defer st.spotWsPrivateClosedMtx.Unlock()
	if st.spotWsPrivateClosed {
		return
	}
	st.spotWsPrivateClosed = true
	if st.spotWsPrivateConn != nil {
		st.spotWsPrivateConn.Close()
	}
}
func (st *Safetrade) SpotWsPrivateLoop(ch chan<- any) {
	defer st.SpotWsPrivateClose()
	defer close(ch)

	pingInterval := 34 * time.Second
	pongWait := pingInterval + 2*time.Second
	st.spotWsPrivateConn.SetReadDeadline(time.Now().Add(pongWait))
	st.spotWsPrivateConn.SetPongHandler(func(string) error {
		st.spotWsPrivateConn.SetReadDeadline(time.Now().Add(pongWait))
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
				if st.SpotWsPrivateIsClosed() {
					return
				}
				st.spotWsPrivateConnMtx.Lock()
				st.spotWsPrivateConn.WriteMessage(websocket.PingMessage, nil)
				st.spotWsPrivateConnMtx.Unlock()
			}
		}
	}(pingExit)

	msg := make(map[string]WsRawJSON, 3) // 循环外分配一次, 之后复用
	for {
		_, recv, err := st.spotWsPrivateConn.ReadMessage()
		if err != nil {
			if !st.SpotWsPrivateIsClosed() {
				ilog.Warning(st.Name() + " spot.ws.priv channel read: " + err.Error())
			}
			break
		}
		for k := range msg { // 清空后复用, 避免每条消息都make一次map
			delete(msg, k)
		}
		if st.debug {
			ilog.Rinfo(st.Name() + " spot.ws.priv recv: " + string(recv))
		}
		if err = json.Unmarshal(recv, &msg); err != nil {
			ilog.Error(st.Name() + " spot.ws.priv recv invalid msg:" + string(recv))
			continue
		}
		for k, v := range msg {
			if k == "order" {
				st.spotWsHandleOrder(v, ch)
			} else if k == "balance" {
				st.spotWsHandleBalance(v, ch)
			} else if k == "trade" { // 私有成交, 标准结构体里没有对应的类型
				ilog.Debug(st.Name() + " spot.ws.priv trade: " + string(v))
			} else if k == "success" { // 订阅/取消订阅的回执
				if !bytes.Contains(v, []byte("subscribe")) {
					ilog.Error(st.Name() + " spot.ws.priv recv: " + string(v))
				}
			} else {
				ilog.Error(st.Name() + " spot.ws.priv recv unknown msg: " + string(recv))
			}
		}
	}
}
func (st *Safetrade) spotWsHandleOrder(data []byte, ch chan<- any) {
	recv := SafetradeWsOrder{}
	if err := easyjson.Unmarshal(data, &recv); err != nil || recv.Id == 0 {
		return
	}
	ordType := recv.OrdType
	if ordType == "" {
		ordType = recv.Type
	}
	ctime, _ := time.Parse(time.RFC3339, recv.CreatedAt)
	utime, _ := time.Parse(time.RFC3339, recv.UpdatedAt)
	status := st.toStdOrderState(recv.State)
	if status == "NEW" && recv.FilledAmount.IsPositive() {
		status = "PARTIALLY_FILLED"
	}
	ch <- &SpotOrder{
		Symbol:    strings.ToUpper(recv.Market),
		OrderId:   strconv.FormatInt(recv.Id, 10),
		Price:     recv.Price,
		Qty:       recv.OriginAmount,
		FilledQty: recv.FilledAmount,
		FilledAmt: recv.FilledAmount.Mul(recv.AvgPrice),
		AvgPrice:  recv.AvgPrice,
		Status:    status,
		Type:      st.toStdOrderType(ordType),
		Side:      st.toStdSide(recv.Side),
		CTime:     ctime.UnixMilli(),
		UTime:     utime.UnixMilli(),
	}
}
func (st *Safetrade) spotWsHandleBalance(data []byte, ch chan<- any) {
	recv := SafetradeWsBalance{}
	if err := easyjson.Unmarshal(data, &recv); err != nil || recv.Currency == "" {
		return
	}
	ch <- &SpotAsset{
		Symbol: strings.ToUpper(recv.Currency),
		Avail:  recv.Balance,
		Locked: recv.Locked,
		Total:  recv.Balance.Add(recv.Locked),
	}
}
