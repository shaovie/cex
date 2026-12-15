package cex

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/shopspring/decimal"
)

func (bn *Binance) SpotSupported() bool {
	return true
}
func (bn *Binance) SpotClientOrderIdLen() int { return 30 } // 没有明确说明
func (bn *Binance) SpotWsPublicDepthMode() SpotDepthMode {
	return SpotDepthWsSnapshot
}
func (bn *Binance) SpotWsPublicDepthFilter(lastSeq int64, depth *Depth) DepthFilterAction {
	if depth == nil || depth.Seq == 0 {
		return DepthSkip
	}
	if depth.Snap {
		return DepthAccept
	}
	return DepthResync
}
func (bn *Binance) SpotServerTime() (int64, error) {
	url := bnSpotEndpoint + "/api/v3/time"
	_, resp, err := bn.Get(url, bnApiDeadline, nil)
	if err != nil {
		return 0, errors.New(bn.Name() + " net error! " + err.Error())
	}
	recv := struct {
		Time int64 `json:"serverTime,omitempty"`
	}{}
	if err = json.Unmarshal(resp, &recv); err != nil {
		return 0, errors.New(bn.Name() + " unmarshal error! " + err.Error())
	}
	return recv.Time, nil
}
func (bn *Binance) SpotLoadAllPairRule() (map[string]*SpotExchangePairRule, error) {
	url := bnSpotEndpoint + "/api/v3/exchangeInfo?permissions=SPOT&symbolStatus=TRADING"
	_, resp, err := bn.GetWithCache(url, bnApiDeadline, nil, spotPairRuleCacheFile(bn.Name()))
	if err != nil {
		return nil, errors.New(bn.Name() + " net error! " + err.Error())
	}

	recv := struct {
		Code    int    `json:"code,omitempty"`
		Msg     string `json:"msg,omitempty"`
		Symbols []struct {
			Symbol  string `json:"symbol,omitempty"`
			Base    string `json:"baseAsset,omitempty"`
			Quote   string `json:"quoteAsset,omitempty"`
			Status  string `json:"status"`
			Filters []struct {
				FilterType string          `json:"filterType"`
				MaxPrice   decimal.Decimal `json:"maxPrice"`
				MinPrice   decimal.Decimal `json:"minPrice"`
				TickSize   decimal.Decimal `json:"tickSize"`

				MaxQty   decimal.Decimal `json:"maxQty"`
				MinQty   decimal.Decimal `json:"minQty"`
				StepSize decimal.Decimal `json:"stepSize"`

				MinNotional decimal.Decimal `json:"minNotional"`
			} `json:"filters,omitempty"`
		} `json:"symbols,omitempty"`
	}{}
	if err = json.Unmarshal(resp, &recv); err != nil {
		return nil, errors.New(bn.Name() + " unmarshal fail! " + err.Error())
	}
	if recv.Code != 0 {
		return nil, errors.New(bn.Name() + ": " + recv.Msg)
	}
	all := make(map[string]*SpotExchangePairRule)
	now := time.Now().Unix()
	for _, pair := range recv.Symbols {
		if pair.Status != "TRADING" {
			continue
		}

		ep := &SpotExchangePairRule{
			Symbol: pair.Symbol,
			Base:   pair.Base,
			Quote:  pair.Quote,
			Status: "online",
			Time:   now,
		}
		for _, flt := range pair.Filters {
			if flt.FilterType == "PRICE_FILTER" {
				ep.MaxPrice = flt.MaxPrice
				ep.MinPrice = flt.MinPrice
				ep.PriceTickSize = flt.TickSize
			} else if flt.FilterType == "LOT_SIZE" {
				ep.MinOrderQty = flt.MinQty
				ep.MaxOrderQty = flt.MaxQty
				ep.QtyStep = flt.StepSize
			} else if flt.FilterType == "NOTIONAL" {
				ep.MinNotional = flt.MinNotional
			}
		}
		all[ep.Symbol] = ep
	}
	return all, nil
}
func (bn *Binance) SpotGetAll24hTicker() (map[string]Pub24hTicker, error) {
	url := bnSpotEndpoint + "/api/v3/ticker/24hr"
	_, resp, err := bn.Get(url, bnApiDeadline, nil)
	if err != nil {
		return nil, errors.New(bn.Name() + " net error! " + err.Error())
	}
	if len(resp) == 0 || resp[0] != '[' {
		return nil, bn.handleExceptionResp("SpotGetAll24hTicker", resp)
	}
	tickers := []struct {
		Symbol      string          `json:"symbol"`
		Last        decimal.Decimal `json:"lastPrice"`
		Volume      decimal.Decimal `json:"volume"`
		QuoteVolume decimal.Decimal `json:"quoteVolume"`
	}{}
	if err = json.Unmarshal(resp, &tickers); err != nil {
		return nil, errors.New(bn.Name() + " Unmarshal err! " + err.Error())
	}
	if len(tickers) == 0 {
		return nil, errors.New(bn.Name() + " resp empty")
	}
	allTk := make(map[string]Pub24hTicker, len(tickers))
	for _, tk := range tickers {
		v := Pub24hTicker{
			Symbol:      tk.Symbol,
			LastPrice:   tk.Last,
			Volume:      tk.Volume,
			QuoteVolume: tk.QuoteVolume,
		}
		allTk[v.Symbol] = v
	}
	return allTk, nil
}
func (bn *Binance) SpotGetBBO(symbol string) (BestBidAsk, error) {
	url := bnSpotEndpoint + "/api/v3/ticker/bookTicker?symbol=" + symbol
	_, resp, err := bn.Get(url, bnApiDeadline, nil)
	if err != nil {
		return BestBidAsk{}, errors.New(bn.Name() + " net error! " + err.Error())
	}
	bbo := struct {
		Symbol   string          `json:"symbol,omitempty"`
		BidPrice decimal.Decimal `json:"bidPrice"`
		BidQty   decimal.Decimal `json:"bidQty"`
		AskPrice decimal.Decimal `json:"askPrice"`
		AskQty   decimal.Decimal `json:"askQty"`
	}{}
	if err = json.Unmarshal(resp, &bbo); err != nil {
		return BestBidAsk{}, errors.New(bn.Name() + " Unmarshal err! " + err.Error())
	}
	return BestBidAsk{
		Symbol:   bbo.Symbol,
		BidPrice: bbo.BidPrice,
		BidQty:   bbo.BidQty,
		AskPrice: bbo.AskPrice,
		AskQty:   bbo.AskQty,
	}, nil
}
func (bn *Binance) SpotGetOrderBook(symbol string, depth int64) (*OrderBookDepth, error) {
	url := bnSpotEndpoint + "/api/v3/depth?symbol=" + symbol
	if depth > 0 {
		url += "&limit=" + strconv.FormatInt(depth, 10)
	}
	_, resp, err := bn.Get(url, bnApiDeadline, nil)
	if err != nil {
		return nil, errors.New(bn.Name() + " net error! " + err.Error())
	}
	recv := struct {
		Code int    `json:"code,omitempty"`
		Msg  string `json:"msg,omitempty"`

		Bids [][2]decimal.Decimal `json:"bids,omitempty"`
		Asks [][2]decimal.Decimal `json:"asks,omitempty"`
	}{}
	if err = json.Unmarshal(resp, &recv); err != nil {
		return nil, errors.New(bn.Name() + " unmarshal error! " + err.Error())
	}
	if recv.Code != 0 {
		return nil, errors.New(bn.Name() + ": " + recv.Msg)
	}
	if len(recv.Bids) == 0 || len(recv.Asks) == 0 {
		return nil, errors.New(bn.Name() + " resp empty")
	}

	obd := &OrderBookDepth{
		Symbol: symbol,
		Level:  int(depth),
		Time:   0, // 币安现货不提供
		Bids:   make([]Ticker, 0, len(recv.Bids)),
		Asks:   make([]Ticker, 0, len(recv.Asks)),
	}
	for _, v := range recv.Bids {
		obd.Bids = append(obd.Bids, Ticker{Price: v[0], Quantity: v[1]})
	}
	for _, v := range recv.Asks {
		obd.Asks = append(obd.Asks, Ticker{Price: v[0], Quantity: v[1]})
	}
	return obd, nil
}
func (bn *Binance) SpotGetDepth(symbol string, depth int64) (*Depth, error) {
	if depth <= 0 {
		depth = 100
	}
	if depth > 5000 {
		depth = 5000
	} else if depth > 1000 {
		depth = 5000
	} else if depth > 500 {
		depth = 1000
	} else if depth > 100 {
		depth = 500
	}
	url := bnSpotEndpoint + "/api/v3/depth?symbol=" + symbol +
		"&limit=" + strconv.FormatInt(depth, 10)
	_, resp, err := bn.Get(url, bnApiDeadline, nil)
	if err != nil {
		return nil, errors.New(bn.Name() + " net error! " + err.Error())
	}
	recv := struct {
		Code         int         `json:"code"`
		Msg          string      `json:"msg"`
		LastUpdateId int64       `json:"lastUpdateId"`
		Bids         [][2]string `json:"bids"`
		Asks         [][2]string `json:"asks"`
	}{}
	if err = json.Unmarshal(resp, &recv); err != nil {
		return nil, errors.New(bn.Name() + " unmarshal error! " + err.Error())
	}
	if recv.Code != 0 {
		return nil, errors.New(bn.Name() + ": " + recv.Msg)
	}
	if recv.LastUpdateId == 0 || len(recv.Bids) == 0 || len(recv.Asks) == 0 {
		return nil, errors.New(bn.Name() + " resp empty!")
	}
	ret := &Depth{
		Snap:   true,
		Symbol: symbol,
		Seq:    recv.LastUpdateId,
		Bids:   make([]DepthLevel, 0, len(recv.Bids)),
		Asks:   make([]DepthLevel, 0, len(recv.Asks)),
	}
	for _, v := range recv.Bids {
		ret.Bids = append(ret.Bids, DepthLevel{Price: v[0], Qty: v[1]})
	}
	for _, v := range recv.Asks {
		ret.Asks = append(ret.Asks, DepthLevel{Price: v[0], Qty: v[1]})
	}
	return ret, nil
}
func (bn *Binance) SpotGetAllAssets() (map[string]*SpotAsset, error) {
	url := bnSpotEndpoint + "/api/v3/account?" + bn.httpQuerySign("")
	_, resp, err := bn.Get(url, bnApiDeadline, map[string]string{"X-MBX-APIKEY": bn.apikey})
	if err != nil {
		return nil, errors.New(bn.Name() + " net error! " + err.Error())
	}
	recv := struct {
		Code     int    `json:"code,omitempty"`
		Msg      string `json:"msg,omitempty"`
		Balances []struct {
			Symbol string          `json:"asset,omitempty"`
			Free   decimal.Decimal `json:"free"`
			Locked decimal.Decimal `json:"locked"`
		} `json:"balances,omitempty"`
	}{}
	if err = json.Unmarshal(resp, &recv); err != nil {
		return nil, errors.New(bn.Name() + " unmarshal error! " + err.Error())
	}
	if recv.Code != 0 || len(recv.Msg) != 0 {
		return nil, errors.New(bn.Name() + ": " + recv.Msg)
	}

	assetsMap := make(map[string]*SpotAsset, len(recv.Balances))
	for _, v := range recv.Balances {
		if v.Free.IsZero() && v.Locked.IsZero() {
			continue
		}
		assetsMap[v.Symbol] = &SpotAsset{
			Symbol: v.Symbol,
			Avail:  v.Free,
			Locked: v.Locked,
			Total:  v.Free.Add(v.Locked),
		}
	}
	return assetsMap, nil
}
func (bn *Binance) SpotPlaceOrder(symbol, cltId string, /*BTCUSDT*/
	price, amt, qty decimal.Decimal,
	side, timeInForce, orderType string, postOnly bool) (string, error) {
	if orderType == "LIMIT" && postOnly { // 只做Maker
		orderType = "LIMIT_MAKER" // 现货的post-only类型, 不能带timeInForce
	}
	params := fmt.Sprintf("&newOrderRespType=ACK&symbol=%s&side=%s&type=%s",
		symbol, side, orderType)
	if cltId != "" {
		params += "&newClientOrderId=" + cltId
	}
	if orderType == "LIMIT" && timeInForce != "" {
		params += "&timeInForce=" + timeInForce
	}
	if orderType == "LIMIT" || orderType == "LIMIT_MAKER" {
		params += "&price=" + price.String()
		params += "&quantity=" + qty.String()
	} else if orderType == "MARKET" {
		if amt.IsPositive() {
			params += "&quoteOrderQty=" + amt.String()
		} else if qty.IsPositive() {
			params += "&quantity=" + qty.String()
		}
	} else {
		return "", errors.New("not support order type:" + orderType)
	}
	url := bnSpotEndpoint + "/api/v3/order?" + bn.httpQuerySign(params)
	headers := map[string]string{"X-MBX-APIKEY": bn.apikey}
	_, resp, err := bn.Post(url, nil, bnApiDeadline, headers)
	if err != nil {
		return "", errors.New(bn.Name() + " net error! " + err.Error())
	}

	ret := struct {
		Code int    `json:"code,omitempty"`
		Msg  string `json:"msg,omitempty"`

		Symbol   string `json:"symbol,omitempty"` // BTCUSDT
		OrderId  int64  `json:"orderId,omitempty"`
		ClientId string `json:"clientOrderId,omitempty"`
		Time     int64  `json:"transactTime,omitempty"`
	}{}
	if err = json.Unmarshal(resp, &ret); err != nil {
		return "", errors.New(bn.Name() + " unmarshal fail! " + err.Error())
	}
	if ret.Code != 0 {
		return "", errors.New(bn.Name() + ": " + ret.Msg)
	}

	return strconv.FormatInt(ret.OrderId, 10), nil
}
func (bn *Binance) SpotCancelOrder(symbol string /*BTCUSDT*/, orderId, cltId string) error {
	params := fmt.Sprintf("&symbol=%s", symbol)
	if orderId != "" {
		params += "&orderId=" + orderId
	} else if cltId != "" {
		params += "&origClientOrderId=" + cltId
	} else {
		return errors.New(bn.Name() + " orderId or cltId empty!")
	}
	url := bnSpotEndpoint + "/api/v3/order?" + bn.httpQuerySign(params)
	headers := map[string]string{"X-MBX-APIKEY": bn.apikey}
	_, resp, err := bn.Delete(url, bnApiDeadline, headers)
	if err != nil {
		return errors.New(bn.Name() + " net error! " + err.Error())
	}

	ret := struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`

		Status string `json:"status"`
	}{}
	if err = json.Unmarshal(resp, &ret); err != nil {
		return errors.New(bn.Name() + " unmarshal fail! " + err.Error())
	}
	if ret.Code != 0 {
		return errors.New(ret.Msg)
	}
	if ret.Status != "CANCELED" {
		return errors.New(bn.Name() + " cancel failed! status now: " + ret.Status)
	}
	return nil
}
func (bn *Binance) SpotGetOrder(symbol, orderId, cltId string) (*SpotOrder, error) {
	params := fmt.Sprintf("&symbol=%s", symbol)
	if orderId != "" {
		params += "&orderId=" + orderId
	} else if cltId != "" {
		params += "&origClientOrderId=" + cltId
	} else {
		return nil, errors.New(bn.Name() + " orderId or cltId empty!")
	}
	url := bnSpotEndpoint + "/api/v3/order?" + bn.httpQuerySign(params)
	headers := map[string]string{"X-MBX-APIKEY": bn.apikey}
	_, resp, err := bn.Get(url, bnApiDeadline, headers)
	if err != nil {
		return nil, errors.New(bn.Name() + " net error! " + err.Error())
	}

	order := struct {
		Code int    `json:"code,omitempty"`
		Msg  string `json:"msg,omitempty"`

		Symbol       string          `json:"symbol,omitempty"` // BTCUSDT
		OrderId      int64           `json:"orderId,omitempty"`
		ClientId     string          `json:"clientOrderId,omitempty"` // BTCUSDT
		Price        decimal.Decimal `json:"price"`
		Quantity     decimal.Decimal `json:"origQty"`             // 用户设置的原始订单数量
		ExecutedQty  decimal.Decimal `json:"executedQty"`         // 交易的订单数量
		CummQuoteQty decimal.Decimal `json:"cummulativeQuoteQty"` // 累计交易的金额
		Status       string          `json:"status,omitempty"`
		Type         string          `json:"type,omitempty"`        // LIMIT/MARKET
		TimeInForce  string          `json:"timeInForce,omitempty"` // GTC/FOK/IOC
		Side         string          `json:"side,omitempty"`
		Time         int64           `json:"time,omitempty"`
		UTime        int64           `json:"updateTime,omitempty"`
	}{}
	if err = json.Unmarshal(resp, &order); err != nil {
		return nil, errors.New(bn.Name() + " unmarshal fail! " + err.Error())
	}
	if order.Code != 0 {
		return nil, errors.New(order.Msg)
	}
	return &SpotOrder{
		Symbol:      order.Symbol,
		OrderId:     strconv.FormatInt(order.OrderId, 10),
		ClientId:    order.ClientId,
		Price:       order.Price,
		Qty:         order.Quantity,
		FilledQty:   order.ExecutedQty,
		FilledAmt:   order.CummQuoteQty,
		Status:      order.Status,
		Type:        order.Type,
		TimeInForce: order.TimeInForce,
		Side:        order.Side,
		CTime:       order.Time,
		UTime:       order.UTime,
	}, nil
}
func (bn *Binance) SpotGetOpenOrders(symbol string) ([]*SpotOrder, error) {
	params := ""
	if symbol != "" {
		params += "&symbol=" + symbol
	}
	url := bnSpotEndpoint + "/api/v3/openOrders?" + bn.httpQuerySign(params)
	_, resp, err := bn.Get(url, bnApiDeadline, map[string]string{"X-MBX-APIKEY": bn.apikey})
	if err != nil {
		return nil, errors.New(bn.Name() + " net error! " + err.Error())
	}
	if len(resp) == 0 || resp[0] != '[' {
		return nil, bn.handleExceptionResp("SpotGetOpenOrders", resp)
	}
	orders := []struct {
		Symbol       string          `json:"symbol,omitempty"` // BTCUSDT
		OrderId      int64           `json:"orderId,omitempty"`
		ClientId     string          `json:"clientOrderId,omitempty"`
		Price        decimal.Decimal `json:"price"`
		Quantity     decimal.Decimal `json:"origQty"`             // 用户设置的原始订单数量
		ExecutedQty  decimal.Decimal `json:"executedQty"`         // 交易的订单数量
		CummQuoteQty decimal.Decimal `json:"cummulativeQuoteQty"` // 累计交易的金额
		Status       string          `json:"status,omitempty"`
		Type         string          `json:"type,omitempty"`        // LIMIT/MARKET
		TimeInForce  string          `json:"timeInForce,omitempty"` // GTC/FOK/IOC
		Side         string          `json:"side,omitempty"`
		Time         int64           `json:"time,omitempty"`
		UTime        int64           `json:"updateTime,omitempty"`
	}{}
	if err = json.Unmarshal(resp, &orders); err != nil {
		return nil, errors.New(bn.Name() + " Unmarshal err! " + err.Error())
	}
	dl := make([]*SpotOrder, 0, len(orders))
	for _, order := range orders {
		so := SpotOrder{
			Symbol:      order.Symbol,
			OrderId:     strconv.FormatInt(order.OrderId, 10),
			ClientId:    order.ClientId,
			Price:       order.Price,
			Qty:         order.Quantity,
			FilledQty:   order.ExecutedQty,
			FilledAmt:   order.CummQuoteQty,
			Status:      order.Status,
			Type:        order.Type,
			TimeInForce: order.TimeInForce,
			Side:        order.Side,
			CTime:       order.Time,
			UTime:       order.UTime,
		}
		dl = append(dl, &so)
	}

	return dl, nil
}
func (bn *Binance) SpotGetTradeFee(symbol string) (SpotTradeFee, error) {
	params := "&symbol=" + symbol
	var f SpotTradeFee
	url := bnSpotEndpoint + "/api/v3/account/commission?" + bn.httpQuerySign(params)
	_, resp, err := bn.Get(url, bnApiDeadline, map[string]string{"X-MBX-APIKEY": bn.apikey})
	if err != nil {
		return f, errors.New(bn.Name() + " net error! " + err.Error())
	}
	ret := struct {
		Symbol string `json:"symbol,omitempty"` // BTCUSDT
		F      struct {
			Maker decimal.Decimal `json:"maker"`
			Taker decimal.Decimal `json:"taker"`
		} `json:"standardCommission"`
		D struct {
			Discount      decimal.Decimal `json:"discount"`
			DiscountAsset string          `json:"discountAsset"`
		} `json:"discount"`
	}{}
	if err = json.Unmarshal(resp, &ret); err != nil {
		return f, errors.New(bn.Name() + " Unmarshal err! " + err.Error())
	}

	return SpotTradeFee{
		Maker:    ret.F.Maker,
		Taker:    ret.F.Taker,
		Discount: ret.D.Discount,
	}, nil
}
