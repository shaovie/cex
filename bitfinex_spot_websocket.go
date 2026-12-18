package cex

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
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

const (
	bfxWsKindBBO uint8 = 1 << iota
	bfxWsKindTicker
	bfxWsKindDepth
	bfxWsKindTrades
)

type BitfinexWsPubSub struct {
	Key            string
	Channel        string
	StdSymbol      string
	ExchangeSymbol string
	Kind           uint8
	Prec           string
	Freq           string
	Len            string
	SubId          string
	ChanId         int64
	pendingUnsub   bool

	bidPrice decimal.Decimal
	bidQty   decimal.Decimal
	askPrice decimal.Decimal
	askQty   decimal.Decimal
	hasBid   bool
	hasAsk   bool
}

type bfxWsSubSpec struct {
	Key            string
	Channel        string
	StdSymbol      string
	ExchangeSymbol string
	Kind           uint8
	Prec           string
	Freq           string
	Len            string
}

type bfxWsSubscribeMsg struct {
	Event   string `json:"event"`
	Channel string `json:"channel"`
	Symbol  string `json:"symbol"`
	Prec    string `json:"prec,omitempty"`
	Freq    string `json:"freq,omitempty"`
	Len     string `json:"len,omitempty"`
	SubId   string `json:"subId"`
}

type bfxWsUnsubscribeMsg struct {
	Event  string `json:"event"`
	ChanId int64  `json:"chanId"`
}

type bfxWsPingMsg struct {
	Event string `json:"event"`
	Cid   int64  `json:"cid"`
}

type bfxWsAuthMsg struct {
	Event       string `json:"event"`
	ApiKey      string `json:"apiKey"`
	AuthSig     string `json:"authSig"`
	AuthPayload string `json:"authPayload"`
	AuthNonce   string `json:"authNonce"`
}

var bfxWsEventPool sync.Pool

func init() {
	bfxWsEventPool = sync.Pool{
		New: func() any {
			return &BitfinexWsEvent{}
		},
	}
}

func (bfx *Bitfinex) newWsDialer() websocket.Dialer {
	dialer := websocket.Dialer{
		EnableCompression: false,
		HandshakeTimeout:  2 * time.Second,
	}
	if bfx.localIP != "" {
		localAddr := &net.TCPAddr{
			IP:   net.ParseIP(bfx.localIP),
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

func (bfx *Bitfinex) SpotWsPublicOpen() error {
	dialer := bfx.newWsDialer()
	conn, _, err := dialer.Dial(bfxWsPublicEndpoint, nil)
	if err != nil {
		return errors.New(bfx.Name() + " spot.ws.public con failed! " + err.Error())
	}
	bfx.spotWsPublicConn = conn
	bfx.spotWsPublicClosedMtx.Lock()
	bfx.spotWsPublicClosed = false
	bfx.spotWsPublicClosedMtx.Unlock()
	return nil
}

func (bfx *Bitfinex) SpotWsPublicIsClosed() bool {
	bfx.spotWsPublicClosedMtx.RLock()
	defer bfx.spotWsPublicClosedMtx.RUnlock()
	return bfx.spotWsPublicClosed
}

func (bfx *Bitfinex) SpotWsPublicClose() {
	bfx.spotWsPublicClosedMtx.Lock()
	defer bfx.spotWsPublicClosedMtx.Unlock()
	if bfx.spotWsPublicClosed {
		return
	}
	bfx.spotWsPublicClosed = true
	if bfx.spotWsPublicConn != nil {
		_ = bfx.spotWsPublicConn.Close()
	}
}

func (bfx *Bitfinex) writePublicJSON(v any) error {
	payload, err := json.Marshal(v)
	if err != nil {
		return err
	}
	bfx.spotWsPublicConnMtx.Lock()
	defer bfx.spotWsPublicConnMtx.Unlock()
	if bfx.spotWsPublicConn == nil {
		return errors.New("spot ws public conn nil")
	}
	return bfx.spotWsPublicConn.WriteMessage(websocket.TextMessage, payload)
}

func (bfx *Bitfinex) writePrivateJSON(v any) error {
	payload, err := json.Marshal(v)
	if err != nil {
		return err
	}
	bfx.spotWsPrivateConnMtx.Lock()
	defer bfx.spotWsPrivateConnMtx.Unlock()
	if bfx.spotWsPrivateConn == nil {
		return errors.New("spot ws private conn nil")
	}
	return bfx.spotWsPrivateConn.WriteMessage(websocket.TextMessage, payload)
}

func (bfx *Bitfinex) SpotWsPublicSubscribe(channels []string) {
	if bfx.SpotWsPublicIsClosed() {
		return
	}
	specs := bfx.parsePublicSubSpecs(channels)
	if len(specs) == 0 {
		return
	}
	msgs := make([]bfxWsSubscribeMsg, 0, len(specs))
	bfx.spotWsPublicSubMtx.Lock()
	for _, spec := range specs {
		old := bfx.spotWsPublicSubs[spec.Key]
		if old != nil {
			old.Kind |= spec.Kind
			old.pendingUnsub = false
			continue
		}
		subId := gutils.RandomStr(16)
		rec := &BitfinexWsPubSub{
			Key:            spec.Key,
			Channel:        spec.Channel,
			StdSymbol:      spec.StdSymbol,
			ExchangeSymbol: spec.ExchangeSymbol,
			Kind:           spec.Kind,
			Prec:           spec.Prec,
			Freq:           spec.Freq,
			Len:            spec.Len,
			SubId:          subId,
			ChanId:         -1,
		}
		bfx.spotWsPublicSubs[spec.Key] = rec
		bfx.spotWsPublicPending[subId] = rec
		msgs = append(msgs, bfxWsSubscribeMsg{
			Event:   "subscribe",
			Channel: spec.Channel,
			Symbol:  spec.ExchangeSymbol,
			Prec:    spec.Prec,
			Freq:    spec.Freq,
			Len:     spec.Len,
			SubId:   subId,
		})
	}
	bfx.spotWsPublicSubMtx.Unlock()
	for i := range msgs {
		if err := bfx.writePublicJSON(&msgs[i]); err != nil {
			ilog.Warning(bfx.Name() + " spot.ws.public subscribe fail! " + err.Error())
			break
		}
	}
}

func (bfx *Bitfinex) SpotWsPublicUnsubscribe(channels []string) {
	if bfx.SpotWsPublicIsClosed() {
		return
	}
	specs := bfx.parsePublicSubSpecs(channels)
	if len(specs) == 0 {
		return
	}
	unsubs := make([]bfxWsUnsubscribeMsg, 0, len(specs))
	bfx.spotWsPublicSubMtx.Lock()
	for _, spec := range specs {
		rec := bfx.spotWsPublicSubs[spec.Key]
		if rec == nil || rec.Kind&spec.Kind == 0 {
			continue
		}
		rec.Kind &^= spec.Kind
		if rec.Kind != 0 {
			continue
		}
		delete(bfx.spotWsPublicSubs, spec.Key)
		if rec.ChanId >= 0 {
			delete(bfx.spotWsPublicChanSubs, rec.ChanId)
			delete(bfx.spotWsPublicPending, rec.SubId)
			unsubs = append(unsubs, bfxWsUnsubscribeMsg{
				Event:  "unsubscribe",
				ChanId: rec.ChanId,
			})
		} else {
			rec.pendingUnsub = true
		}
	}
	bfx.spotWsPublicSubMtx.Unlock()
	for i := range unsubs {
		if err := bfx.writePublicJSON(&unsubs[i]); err != nil {
			ilog.Warning(bfx.Name() + " spot.ws.public unsubscribe fail! " + err.Error())
			break
		}
	}
}

func (bfx *Bitfinex) parsePublicSubSpecs(channels []string) []bfxWsSubSpec {
	specs := make([]bfxWsSubSpec, 0, 8)
	for _, c := range channels {
		head, symList, ok := strings.Cut(c, "@")
		if !ok || symList == "" {
			continue
		}
		head = strings.ToLower(strings.TrimSpace(head))
		var spec bfxWsSubSpec
		switch {
		case head == "bbo":
			spec.Channel = "book"
			spec.Kind = bfxWsKindBBO
			spec.Prec = "P0"
			spec.Freq = "F0"
			spec.Len = "1"
		case head == "ticker":
			spec.Channel = "ticker"
			spec.Kind = bfxWsKindTicker
		case head == "trades":
			spec.Channel = "trades"
			spec.Kind = bfxWsKindTrades
		case head == "depth" || strings.HasPrefix(head, "depth."):
			n := int64(0)
			if head != "depth" {
				var err error
				n, err = strconv.ParseInt(strings.TrimPrefix(head, "depth."), 10, 64)
				if err != nil {
					continue
				}
			}
			spec.Channel = "book"
			spec.Kind = bfxWsKindDepth
			spec.Prec = "P0"
			spec.Freq = "F0"
			spec.Len = strconv.Itoa(bfxBookLen(n))
		default:
			continue
		}
		for _, v := range strings.Split(symList, ",") {
			std := strings.ToUpper(strings.TrimSpace(v))
			if std == "" {
				continue
			}
			exch := bfx.getSpotSymbol(std)
			if exch == "" {
				continue
			}
			item := spec
			item.StdSymbol = std
			item.ExchangeSymbol = exch
			item.Key = spec.Channel + "|" + exch
			if spec.Channel == "book" {
				item.Key += "|" + spec.Prec + "|" + spec.Freq + "|" + spec.Len
			}
			specs = append(specs, item)
		}
	}
	return specs
}

func (bfx *Bitfinex) SpotWsPublicTickerPoolPut(v any) {
	wsPublicTickerPool.Put(v)
}

func (bfx *Bitfinex) SpotWsPublicDepthPoolPut(v any) {
	wsPublicDepthPool.Put(v)
}

func (bfx *Bitfinex) SpotWsPublicBBOPoolPut(v any) {
	wsPublicBBOPool.Put(v)
}

func (bfx *Bitfinex) SpotWsPublicTradePoolPut(v any) {
	wsPublicTradePool.Put(v)
}

func (bfx *Bitfinex) writeWsPing() error {
	payload, _ := json.Marshal(bfxWsPingMsg{Event: "ping", Cid: 1})
	bfx.spotWsPublicConnMtx.Lock()
	defer bfx.spotWsPublicConnMtx.Unlock()
	if bfx.spotWsPublicConn == nil {
		return errors.New("spot ws public conn nil")
	}
	return bfx.spotWsPublicConn.WriteMessage(websocket.TextMessage, payload)
}

func (bfx *Bitfinex) SpotWsPublicLoop(ch chan<- any) {
	defer bfx.SpotWsPublicClose()
	defer close(ch)

	bfx.spotWsPublicConn.SetReadDeadline(time.Now().Add(bfxWsPongWait))
	bfx.spotWsPublicConn.SetPongHandler(func(string) error {
		bfx.spotWsPublicConn.SetReadDeadline(time.Now().Add(bfxWsPongWait))
		return nil
	})
	pingExit := make(chan struct{})
	defer close(pingExit)
	go func(exitChan <-chan struct{}) {
		ticker := time.NewTicker(bfxWsPingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-exitChan:
				return
			case <-ticker.C:
				if bfx.SpotWsPublicIsClosed() {
					return
				}
				if err := bfx.writeWsPing(); err != nil {
					ilog.Warning(bfx.Name() + " spot.ws.public ping fail! " + err.Error())
					bfx.SpotWsPublicClose()
					return
				}
			}
		}
	}(pingExit)

	for {
		_, recv, err := bfx.spotWsPublicConn.ReadMessage()
		if err != nil {
			if !bfx.SpotWsPublicIsClosed() {
				ilog.Warning(bfx.Name() + " spot.ws.public channel read: " + err.Error())
			}
			break
		}
		if len(recv) == 0 {
			continue
		}
		if recv[0] == '{' {
			ev := bfxWsEventPool.Get().(*BitfinexWsEvent)
			ev.reset()
			if err = easyjson.Unmarshal(recv, ev); err != nil {
				ilog.Error(bfx.Name() + " spot.ws.public invalid msg:" + string(recv))
				bfxWsEventPool.Put(ev)
				continue
			}
			bfx.handlePublicEvent(ev)
			bfxWsEventPool.Put(ev)
			continue
		}
		if recv[0] == '[' {
			bfx.handlePublicFrame(recv, ch)
		}
	}
}

func (bfx *Bitfinex) handlePublicEvent(ev *BitfinexWsEvent) {
	switch ev.Event {
	case "subscribed":
		var needUnsub bool
		bfx.spotWsPublicSubMtx.Lock()
		rec := bfx.spotWsPublicPending[ev.SubId]
		if rec != nil {
			delete(bfx.spotWsPublicPending, ev.SubId)
			rec.ChanId = ev.ChanId
			needUnsub = rec.pendingUnsub
			if !needUnsub {
				bfx.spotWsPublicChanSubs[ev.ChanId] = rec
			} else if bfx.spotWsPublicSubs[rec.Key] == rec {
				delete(bfx.spotWsPublicSubs, rec.Key)
			}
		}
		bfx.spotWsPublicSubMtx.Unlock()
		if rec != nil && needUnsub {
			_ = bfx.writePublicJSON(&bfxWsUnsubscribeMsg{
				Event:  "unsubscribe",
				ChanId: ev.ChanId,
			})
		}
	case "unsubscribed":
		bfx.spotWsPublicSubMtx.Lock()
		rec := bfx.spotWsPublicChanSubs[ev.ChanId]
		delete(bfx.spotWsPublicChanSubs, ev.ChanId)
		if rec != nil && bfx.spotWsPublicSubs[rec.Key] == rec {
			delete(bfx.spotWsPublicSubs, rec.Key)
		}
		bfx.spotWsPublicSubMtx.Unlock()
	case "error":
		ilog.Error(bfx.Name() + " spot.ws.public recv err! code=" +
			strconv.Itoa(ev.Code) + " msg=" + ev.Msg)
		if ev.SubId != "" {
			bfx.spotWsPublicSubMtx.Lock()
			rec := bfx.spotWsPublicPending[ev.SubId]
			if rec != nil {
				delete(bfx.spotWsPublicPending, ev.SubId)
				if bfx.spotWsPublicSubs[rec.Key] == rec {
					delete(bfx.spotWsPublicSubs, rec.Key)
				}
			}
			bfx.spotWsPublicSubMtx.Unlock()
		}
	case "ping":
		if err := bfx.writePublicJSON(&bfxWsPingMsg{Event: "pong", Cid: ev.Cid}); err != nil {
			ilog.Warning(bfx.Name() + " spot.ws.public pong fail! " + err.Error())
		}
	case "pong":
		_ = bfx.spotWsPublicConn.SetReadDeadline(time.Now().Add(bfxWsPongWait))
	case "info", "conf":
	default:
		if bfx.debug {
			ilog.Rinfo(bfx.Name() + " spot.ws.public event: " + ev.Event)
		}
	}
}

func (bfx *Bitfinex) getPublicSub(chanId int64) (*BitfinexWsPubSub, uint8) {
	bfx.spotWsPublicSubMtx.RLock()
	defer bfx.spotWsPublicSubMtx.RUnlock()
	rec := bfx.spotWsPublicChanSubs[chanId]
	if rec == nil {
		return nil, 0
	}
	return rec, rec.Kind
}

func (bfx *Bitfinex) handlePublicFrame(recv []byte, ch chan<- any) {
	dec := jsontext.NewDecoder(bytes.NewReader(recv))
	tok, err := dec.ReadToken()
	if err != nil || tok.Kind() != jsontext.KindBeginArray {
		return
	}
	chanVal, err := dec.ReadValue()
	if err != nil {
		return
	}
	chanId, err := strconv.ParseInt(string(bytes.TrimSpace(chanVal)), 10, 64)
	if err != nil {
		return
	}
	second, err := dec.ReadValue()
	if err != nil {
		return
	}
	if second.Kind() == jsontext.KindString {
		var typ string
		if json.Unmarshal(second, &typ) != nil {
			return
		}
		if typ == "hb" {
			_ = bfx.spotWsPublicConn.SetReadDeadline(time.Now().Add(bfxWsPongWait))
			return
		}
		if typ == "cs" {
			return
		}
		payload, err := dec.ReadValue()
		if err != nil {
			return
		}
		if typ == "te" {
			if sub, kind := bfx.getPublicSub(chanId); sub != nil && kind&bfxWsKindTrades != 0 {
				bfx.handlePublicTrade(payload, sub.StdSymbol, ch)
			}
		}
		return
	}
	if second.Kind() != jsontext.KindBeginArray {
		return
	}
	sub, kind := bfx.getPublicSub(chanId)
	if sub == nil {
		return
	}
	switch sub.Channel {
	case "ticker":
		if kind&bfxWsKindTicker != 0 {
			bfx.handlePublicTicker(second, sub, ch)
		}
	case "book":
		if bfxIsNestedJSONArray(second) {
			bfx.handlePublicBookSnapshot(second, sub, kind, ch)
		} else {
			bfx.handlePublicBookUpdate(second, sub, kind, ch)
		}
	case "trades":
		if kind&bfxWsKindTrades != 0 {
			bfx.handlePublicTradeSnapshot(second, sub.StdSymbol, ch)
		}
	}
}

func bfxIsNestedJSONArray(v jsontext.Value) bool {
	v = bytes.TrimSpace(v)
	if len(v) < 2 || v[0] != '[' {
		return false
	}
	i := 1
	for i < len(v) && (v[i] == ' ' || v[i] == '\n' || v[i] == '\r' || v[i] == '\t') {
		i++
	}
	return i < len(v) && v[i] == '['
}

func (bfx *Bitfinex) handlePublicTicker(payload jsontext.Value, sub *BitfinexWsPubSub,
	ch chan<- any) {
	var arr [11]jsonNumber
	if err := json.Unmarshal(payload, &arr); err != nil {
		return
	}
	last, e1 := decimal.NewFromString(arr[6].String())
	volume, e2 := decimal.NewFromString(arr[7].String())
	if e1 != nil || e2 != nil {
		return
	}
	tk := wsPublicTickerPool.Get().(*Pub24hTicker)
	tk.Cex = bfx.Name()
	tk.Symbol = sub.StdSymbol
	tk.LastPrice = last
	tk.Volume = volume
	tk.QuoteVolume = decimal.Zero
	ch <- tk
}

func (bfx *Bitfinex) handlePublicBookSnapshot(payload jsontext.Value, sub *BitfinexWsPubSub,
	kind uint8, ch chan<- any) {
	var rows [][3]jsonNumber
	if err := json.Unmarshal(payload, &rows); err != nil || len(rows) == 0 {
		return
	}
	if kind&bfxWsKindBBO != 0 {
		sub.hasBid, sub.hasAsk = false, false
		sub.bidPrice, sub.bidQty = decimal.Zero, decimal.Zero
		sub.askPrice, sub.askQty = decimal.Zero, decimal.Zero
		for _, row := range rows {
			price, e1 := decimal.NewFromString(row[0].String())
			count, e2 := strconv.ParseInt(row[1].String(), 10, 64)
			amount, e3 := decimal.NewFromString(row[2].String())
			if e1 != nil || e2 != nil || e3 != nil || !price.IsPositive() || count <= 0 || amount.IsZero() {
				continue
			}
			qty := amount.Abs()
			if amount.IsPositive() {
				if !sub.hasBid || price.GreaterThan(sub.bidPrice) {
					sub.bidPrice = price
					sub.bidQty = qty
					sub.hasBid = true
				}
			} else {
				if !sub.hasAsk || price.LessThan(sub.askPrice) {
					sub.askPrice = price
					sub.askQty = qty
					sub.hasAsk = true
				}
			}
		}
		bfx.emitPublicBBO(sub, ch)
	}
	if kind&bfxWsKindDepth != 0 {
		ret := wsPublicDepthPool.Get().(*Depth)
		ret.Snap = true
		ret.Symbol = sub.StdSymbol
		ret.Time = 0
		ret.FirstSeq = 0
		ret.Seq = 0
		ret.PrevSeq = 0
		ret.Bids = ret.Bids[:0]
		ret.Asks = ret.Asks[:0]
		for _, row := range rows {
			price := row[0].String()
			count, e2 := strconv.ParseInt(row[1].String(), 10, 64)
			amount := row[2].String()
			if price == "" || amount == "" || e2 != nil || count <= 0 || amount == "0" {
				continue
			}
			qty := strings.TrimPrefix(amount, "-")
			if qty == "" || qty == "0" {
				continue
			}
			if strings.HasPrefix(amount, "-") {
				ret.Asks = append(ret.Asks, DepthLevel{Price: price, Qty: qty})
			} else {
				ret.Bids = append(ret.Bids, DepthLevel{Price: price, Qty: qty})
			}
		}
		if len(ret.Bids)+len(ret.Asks) == 0 {
			wsPublicDepthPool.Put(ret)
			return
		}
		ch <- ret
	}
}

func (bfx *Bitfinex) handlePublicBookUpdate(payload jsontext.Value, sub *BitfinexWsPubSub,
	kind uint8, ch chan<- any) {
	var row [3]jsonNumber
	if err := json.Unmarshal(payload, &row); err != nil {
		return
	}
	priceS := row[0].String()
	count, e1 := strconv.ParseInt(row[1].String(), 10, 64)
	amountS := row[2].String()
	if priceS == "" || amountS == "" || e1 != nil {
		return
	}
	isAsk := strings.HasPrefix(amountS, "-")
	qtyS := strings.TrimPrefix(amountS, "-")
	if count <= 0 {
		qtyS = "0"
	}
	if kind&bfxWsKindBBO != 0 {
		if count <= 0 {
			if isAsk {
				sub.hasAsk = false
				sub.askPrice, sub.askQty = decimal.Zero, decimal.Zero
			} else {
				sub.hasBid = false
				sub.bidPrice, sub.bidQty = decimal.Zero, decimal.Zero
			}
		} else {
			price, e2 := decimal.NewFromString(priceS)
			qty, e3 := decimal.NewFromString(qtyS)
			if e2 == nil && e3 == nil && price.IsPositive() && qty.IsPositive() {
				if isAsk {
					sub.askPrice = price
					sub.askQty = qty
					sub.hasAsk = true
				} else {
					sub.bidPrice = price
					sub.bidQty = qty
					sub.hasBid = true
				}
			}
		}
		bfx.emitPublicBBO(sub, ch)
	}
	if kind&bfxWsKindDepth != 0 {
		ret := wsPublicDepthPool.Get().(*Depth)
		ret.Snap = false
		ret.Symbol = sub.StdSymbol
		ret.Time = 0
		ret.FirstSeq = 0
		ret.Seq = 0
		ret.PrevSeq = 0
		ret.Bids = ret.Bids[:0]
		ret.Asks = ret.Asks[:0]
		level := DepthLevel{Price: priceS, Qty: qtyS}
		if isAsk {
			ret.Asks = append(ret.Asks, level)
		} else {
			ret.Bids = append(ret.Bids, level)
		}
		ch <- ret
	}
}

func (bfx *Bitfinex) emitPublicBBO(sub *BitfinexWsPubSub, ch chan<- any) {
	if !sub.hasBid || !sub.hasAsk || !bfx.spotWsBboAllow(sub.StdSymbol) {
		return
	}
	bbo := wsPublicBBOPool.Get().(*BestBidAsk)
	bbo.Symbol = sub.StdSymbol
	bbo.Time = 0
	bbo.BidPrice = sub.bidPrice
	bbo.BidQty = sub.bidQty
	bbo.AskPrice = sub.askPrice
	bbo.AskQty = sub.askQty
	ch <- bbo
}

func (bfx *Bitfinex) handlePublicTradeSnapshot(payload jsontext.Value, symbol string,
	ch chan<- any) {
	var rows [][4]jsonNumber
	if err := json.Unmarshal(payload, &rows); err != nil {
		return
	}
	for _, row := range rows {
		bfx.emitPublicTrade(row, symbol, ch)
	}
}

func (bfx *Bitfinex) handlePublicTrade(payload jsontext.Value, symbol string,
	ch chan<- any) {
	var row [4]jsonNumber
	if err := json.Unmarshal(payload, &row); err != nil {
		return
	}
	bfx.emitPublicTrade(row, symbol, ch)
}

func (bfx *Bitfinex) emitPublicTrade(row [4]jsonNumber, symbol string, ch chan<- any) {
	mts, e1 := strconv.ParseInt(row[1].String(), 10, 64)
	amount, e2 := decimal.NewFromString(row[2].String())
	price, e3 := decimal.NewFromString(row[3].String())
	if e1 != nil || e2 != nil || e3 != nil || !price.IsPositive() || amount.IsZero() {
		return
	}
	tr := wsPublicTradePool.Get().(*PublicTrade)
	tr.Symbol = symbol
	tr.Time = mts
	tr.Price = price
	tr.Qty = amount.Abs()
	ch <- tr
}

// = priv channel

func (bfx *Bitfinex) SpotWsPrivateSupported() bool {
	return true
}

func (bfx *Bitfinex) SpotWsPrivateOpen() error {
	dialer := bfx.newWsDialer()
	conn, _, err := dialer.Dial(bfxWsPrivateEndpoint, nil)
	if err != nil {
		return errors.New(bfx.Name() + " spot.ws.priv con failed! " + err.Error())
	}
	bfx.spotWsPrivateConn = conn
	bfx.spotWsPrivateClosedMtx.Lock()
	bfx.spotWsPrivateClosed = false
	bfx.spotWsPrivateClosedMtx.Unlock()

	nonce := bfx.nextNonce()
	payload := "AUTH" + nonce
	req := bfxWsAuthMsg{
		Event:       "auth",
		ApiKey:      bfx.apikey,
		AuthSig:     bfxSign(bfx.secretkey, payload),
		AuthPayload: payload,
		AuthNonce:   nonce,
	}
	if err = bfx.writePrivateJSON(&req); err != nil {
		bfx.SpotWsPrivateClose()
		return errors.New(bfx.Name() + " spot.ws.priv auth send fail! " + err.Error())
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		_, recv, e := conn.ReadMessage()
		if e != nil {
			bfx.SpotWsPrivateClose()
			return errors.New(bfx.Name() + " spot.ws.priv auth recv fail! " + e.Error())
		}
		if len(recv) == 0 || recv[0] != '{' {
			continue
		}
		ev := &BitfinexWsEvent{}
		if e = easyjson.Unmarshal(recv, ev); e != nil {
			continue
		}
		switch ev.Event {
		case "ping":
			if e = bfx.writePrivateJSON(&bfxWsPingMsg{Event: "pong", Cid: ev.Cid}); e != nil {
				bfx.SpotWsPrivateClose()
				return errors.New(bfx.Name() + " spot.ws.priv pong fail! " + e.Error())
			}
		case "info":
			continue
		case "error":
			bfx.SpotWsPrivateClose()
			return errors.New(bfx.Name() + " spot.ws.priv auth fail! " + ev.Msg)
		case "auth":
			if ev.Status != "OK" {
				bfx.SpotWsPrivateClose()
				return errors.New(bfx.Name() + " spot.ws.priv auth fail! " + ev.Msg)
			}
			_ = conn.SetReadDeadline(time.Time{})
			return nil
		}
	}
}

func (bfx *Bitfinex) SpotWsPrivateSubscribe(channels []string) {
	// Bitfinex 认证后账号频道 chanId=0 会自动推送逐单和钱包变化
}

func (bfx *Bitfinex) SpotWsPrivateIsClosed() bool {
	bfx.spotWsPrivateClosedMtx.RLock()
	defer bfx.spotWsPrivateClosedMtx.RUnlock()
	return bfx.spotWsPrivateClosed
}

func (bfx *Bitfinex) SpotWsPrivateClose() {
	bfx.spotWsPrivateClosedMtx.Lock()
	defer bfx.spotWsPrivateClosedMtx.Unlock()
	if bfx.spotWsPrivateClosed {
		return
	}
	bfx.spotWsPrivateClosed = true
	if bfx.spotWsPrivateConn != nil {
		_ = bfx.spotWsPrivateConn.Close()
	}
}

func (bfx *Bitfinex) writePrivatePing() error {
	payload, _ := json.Marshal(bfxWsPingMsg{Event: "ping", Cid: 1})
	bfx.spotWsPrivateConnMtx.Lock()
	defer bfx.spotWsPrivateConnMtx.Unlock()
	if bfx.spotWsPrivateConn == nil {
		return errors.New("spot ws private conn nil")
	}
	return bfx.spotWsPrivateConn.WriteMessage(websocket.TextMessage, payload)
}

func (bfx *Bitfinex) SpotWsPrivateLoop(ch chan<- any) {
	defer bfx.SpotWsPrivateClose()
	defer close(ch)

	bfx.spotWsPrivateConn.SetReadDeadline(time.Now().Add(bfxWsPongWait))
	bfx.spotWsPrivateConn.SetPongHandler(func(string) error {
		bfx.spotWsPrivateConn.SetReadDeadline(time.Now().Add(bfxWsPongWait))
		return nil
	})
	pingExit := make(chan struct{})
	defer close(pingExit)
	go func(exitChan <-chan struct{}) {
		ticker := time.NewTicker(bfxWsPingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-exitChan:
				return
			case <-ticker.C:
				if bfx.SpotWsPrivateIsClosed() {
					return
				}
				if err := bfx.writePrivatePing(); err != nil {
					ilog.Warning(bfx.Name() + " spot.ws.priv ping fail! " + err.Error())
					bfx.SpotWsPrivateClose()
					return
				}
			}
		}
	}(pingExit)

	for {
		_, recv, err := bfx.spotWsPrivateConn.ReadMessage()
		if err != nil {
			if !bfx.SpotWsPrivateIsClosed() {
				ilog.Warning(bfx.Name() + " spot.ws.priv channel read: " + err.Error())
			}
			break
		}
		if bfx.debug {
			ilog.Rinfo(bfx.Name() + " spot priv ws: " + string(recv))
		}
		if len(recv) == 0 {
			continue
		}
		if recv[0] == '{' {
			ev := &BitfinexWsEvent{}
			if easyjson.Unmarshal(recv, ev) == nil {
				switch ev.Event {
				case "error":
					ilog.Error(bfx.Name() + " spot.ws.priv recv err! code=" +
						strconv.Itoa(ev.Code) + " msg=" + ev.Msg)
				case "ping":
					if e := bfx.writePrivateJSON(&bfxWsPingMsg{Event: "pong", Cid: ev.Cid}); e != nil {
						ilog.Warning(bfx.Name() + " spot.ws.priv pong fail! " + e.Error())
					}
				case "pong":
					_ = bfx.spotWsPrivateConn.SetReadDeadline(time.Now().Add(bfxWsPongWait))
				}
			}
			continue
		}
		if recv[0] == '[' {
			bfx.handlePrivateFrame(recv, ch)
		}
	}
}

func (bfx *Bitfinex) handlePrivateFrame(recv []byte, ch chan<- any) {
	dec := jsontext.NewDecoder(bytes.NewReader(recv))
	tok, err := dec.ReadToken()
	if err != nil || tok.Kind() != jsontext.KindBeginArray {
		return
	}
	chanVal, err := dec.ReadValue()
	if err != nil {
		return
	}
	chanId, err := strconv.ParseInt(string(bytes.TrimSpace(chanVal)), 10, 64)
	if err != nil || chanId != 0 {
		return
	}
	second, err := dec.ReadValue()
	if err != nil || second.Kind() != jsontext.KindString {
		return
	}
	var typ string
	if json.Unmarshal(second, &typ) != nil {
		return
	}
	if typ == "hb" {
		_ = bfx.spotWsPrivateConn.SetReadDeadline(time.Now().Add(bfxWsPongWait))
		return
	}
	payload, err := dec.ReadValue()
	if err != nil {
		return
	}
	switch typ {
	case "os", "on", "ou", "oc":
		bfx.handlePrivateOrders(payload, ch)
	case "ws":
		bfx.handlePrivateWallets(payload, true, ch)
	case "wu":
		bfx.handlePrivateWallets(payload, false, ch)
	}
}

func (bfx *Bitfinex) handlePrivateOrders(payload jsontext.Value, ch chan<- any) {
	var parts []jsontext.Value
	if err := json.Unmarshal(payload, &parts); err != nil || len(parts) == 0 {
		return
	}
	if parts[0].Kind() == jsontext.KindBeginArray {
		for _, v := range parts {
			var row []jsontext.Value
			if err := json.Unmarshal(v, &row); err != nil {
				continue
			}
			bfx.emitPrivateOrder(row, ch)
		}
		return
	}
	bfx.emitPrivateOrder(parts, ch)
}

func (bfx *Bitfinex) emitPrivateOrder(row []jsontext.Value, ch chan<- any) {
	so := bfx.parseOrderRow(row, bfx.spotWsPrivateSymbolMap, "")
	if so != nil {
		ch <- so
	}
}

func (bfx *Bitfinex) handlePrivateWallets(payload jsontext.Value, skipZero bool,
	ch chan<- any) {
	var parts []jsontext.Value
	if err := json.Unmarshal(payload, &parts); err != nil || len(parts) == 0 {
		return
	}
	if parts[0].Kind() == jsontext.KindBeginArray {
		for _, v := range parts {
			var row []jsontext.Value
			if err := json.Unmarshal(v, &row); err != nil {
				continue
			}
			bfx.emitPrivateWallet(row, skipZero, ch)
		}
		return
	}
	bfx.emitPrivateWallet(parts, skipZero, ch)
}

func (bfx *Bitfinex) emitPrivateWallet(row []jsontext.Value, skipZero bool, ch chan<- any) {
	if len(row) < 5 || strings.ToLower(bfxValString(row[0])) != "exchange" {
		return
	}
	symbol := bfxCurrencyToStd(bfxValString(row[1]))
	if symbol == "" {
		return
	}
	balance := bfxValDecimal(row[2])
	avail := bfxValDecimal(row[4])
	if bfxValString(row[4]) == "" {
		avail = balance
	}
	if skipZero && balance.IsZero() && avail.IsZero() {
		return
	}
	locked := balance.Sub(avail)
	if locked.IsNegative() {
		locked = decimal.Zero
	}
	ch <- &SpotAsset{
		Symbol: symbol,
		Total:  balance,
		Avail:  avail,
		Locked: locked,
	}
}
