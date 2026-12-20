package cex

import (
	"encoding/json/v2"
	"errors"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

type bybitFuturesOrder struct {
	Category     string            `json:"category"`
	Symbol       string            `json:"symbol"`
	OrderId      string            `json:"orderId"`
	OrderLinkId  string            `json:"orderLinkId"`
	Price        string            `json:"price"`
	Qty          string            `json:"qty"`
	OrderType    string            `json:"orderType"`
	TimeInForce  string            `json:"timeInForce"`
	Side         string            `json:"side"`
	CumExecQty   string            `json:"cumExecQty"`
	CumExecValue string            `json:"cumExecValue"`
	AvgPrice     string            `json:"avgPrice"`
	CumExecFee   string            `json:"cumExecFee"`
	ClosedPnl    string            `json:"closedPnl"`
	FeeCurrency  string            `json:"feeCurrency"`
	OrderStatus  string            `json:"orderStatus"`
	CreatedTime  string            `json:"createdTime"`
	UpdatedTime  string            `json:"updatedTime"`
	CumFeeDetail map[string]string `json:"cumFeeDetail"`
}

type bybitFuturesPosition struct {
	Category      string `json:"category"`
	Symbol        string `json:"symbol"`
	Side          string `json:"side"`
	PositionIdx   int    `json:"positionIdx"`
	AvgPrice      string `json:"avgPrice"`
	EntryPrice    string `json:"entryPrice"`
	Leverage      string `json:"leverage"`
	LiqPrice      string `json:"liqPrice"`
	Size          string `json:"size"`
	PositionValue string `json:"positionValue"`
	UnrealisedPnl string `json:"unrealisedPnl"`
	UpdatedTime   string `json:"updatedTime"`
}

func (bb *Bybit) futuresGet(path, query string) ([]byte, error) {
	link := bbUniEndpoint + path
	if query != "" {
		link += "?" + query
	}
	_, resp, err := bb.Get(link, bbApiDeadline, bb.buildHeaders(query, ""))
	if err != nil {
		return nil, errors.New(bb.Name() + " net error! " + err.Error())
	}
	return resp, nil
}

func (bb *Bybit) futuresPost(path string, payload any) ([]byte, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, errors.New(bb.Name() + " marshal error! " + err.Error())
	}
	_, resp, err := bb.Post(bbUniEndpoint+path, body, bbApiDeadline,
		bb.buildHeaders("", string(body)))
	if err != nil {
		return nil, errors.New(bb.Name() + " net error! " + err.Error())
	}
	return resp, nil
}

func (bb *Bybit) getFuturesOrderList(path, query string) ([]bybitFuturesOrder, string, error) {
	resp, err := bb.futuresGet(path, query)
	if err != nil {
		return nil, "", err
	}
	recv := struct {
		Code   int    `json:"retCode"`
		Msg    string `json:"retMsg"`
		Result struct {
			List           []bybitFuturesOrder `json:"list"`
			NextPageCursor string              `json:"nextPageCursor"`
		} `json:"result"`
	}{}
	if err = json.Unmarshal(resp, &recv); err != nil {
		return nil, "", errors.New(bb.Name() + " unmarshal error! " + err.Error())
	}
	if recv.Code != 0 {
		return nil, "", errors.New(bb.Name() + ": " + recv.Msg)
	}
	return recv.Result.List, recv.Result.NextPageCursor, nil
}

func (bb *Bybit) futuresFee(o *bybitFuturesOrder, category string) (string, decimal.Decimal) {
	if len(o.CumFeeDetail) > 0 {
		keys := make([]string, 0, len(o.CumFeeDetail))
		for k, v := range o.CumFeeDetail {
			fee, _ := decimal.NewFromString(v)
			if !fee.IsZero() {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, preferred := range []string{"USDT", "USDC"} {
			if v, ok := o.CumFeeDetail[preferred]; ok {
				fee, _ := decimal.NewFromString(v)
				if !fee.IsZero() {
					return preferred, fee.Abs().Neg()
				}
			}
		}
		if len(keys) > 0 {
			fee, _ := decimal.NewFromString(o.CumFeeDetail[keys[0]])
			return keys[0], fee.Abs().Neg()
		}
	}
	fee, _ := decimal.NewFromString(o.CumExecFee)
	if fee.IsZero() {
		return "", decimal.Zero
	}
	asset := strings.ToUpper(o.FeeCurrency)
	if asset == "" && category == "linear" {
		asset = "USDT"
		if strings.HasSuffix(strings.ToUpper(o.Symbol), "USDC") {
			asset = "USDC"
		}
	}
	return asset, fee.Abs().Neg()
}

func (bb *Bybit) toStdFuturesPosition(o *bybitFuturesPosition) *FuturesPosition {
	side := bb.toStdSide(o.Side)
	mode := 0               // 单向持仓
	if o.PositionIdx == 1 { // 双向持仓
		mode, side = 1, "BUY"
	} else if o.PositionIdx == 2 { // 双向持仓
		mode, side = 1, "SELL"
	}
	entryPriceS := o.AvgPrice // REST
	if entryPriceS == "" {
		entryPriceS = o.EntryPrice // WebSocket
	}
	entryPrice, _ := decimal.NewFromString(entryPriceS)
	liqPrice, _ := decimal.NewFromString(o.LiqPrice)
	positionQty, _ := decimal.NewFromString(o.Size)
	unrealisedPnl, _ := decimal.NewFromString(o.UnrealisedPnl)
	leverage, _ := decimal.NewFromString(o.Leverage)
	utime, _ := strconv.ParseInt(o.UpdatedTime, 10, 64)
	return &FuturesPosition{
		Mode:             mode,
		Symbol:           o.Symbol,
		Side:             side,
		PositionQty:      positionQty.Abs(),
		EntryPrice:       entryPrice,
		LiqPrice:         liqPrice,
		UnRealizedProfit: unrealisedPnl,
		Leverage:         leverage,
		UTime:            utime,
	}
}

func (bb *Bybit) toStdFuturesOrder(o *bybitFuturesOrder, category string) *FuturesOrder {
	if category == "" {
		category = o.Category
	}
	feeAsset, feeQty := bb.futuresFee(o, category)
	price, _ := decimal.NewFromString(o.Price)
	qty, _ := decimal.NewFromString(o.Qty)
	filledQty, _ := decimal.NewFromString(o.CumExecQty)
	filledAmt, _ := decimal.NewFromString(o.CumExecValue)
	avgPrice, _ := decimal.NewFromString(o.AvgPrice)
	realizedProfit, _ := decimal.NewFromString(o.ClosedPnl)
	ctime, _ := strconv.ParseInt(o.CreatedTime, 10, 64)
	utime, _ := strconv.ParseInt(o.UpdatedTime, 10, 64)
	return &FuturesOrder{
		Symbol:         o.Symbol,
		OrderId:        o.OrderId,
		ClientId:       o.OrderLinkId,
		Price:          price,
		Qty:            qty,
		FilledQty:      filledQty,
		FilledAmt:      filledAmt,
		AvgPrice:       avgPrice,
		Status:         bb.toStdOrderStatus(o.OrderStatus),
		Type:           bb.toStdOrderType(o.OrderType),
		Side:           bb.toStdSide(o.Side),
		FeeAsset:       feeAsset,
		FeeQty:         feeQty,
		RealizedProfit: realizedProfit,
		CTime:          ctime,
		UTime:          utime,
	}
}

func (bb *Bybit) futuresOrderParams(symbol, cltId string, price, qty decimal.Decimal,
	side, orderType, timeInForce, positionMode string,
	reduceOnly int, preventSelfTrade bool) (map[string]any, error) {
	if !qty.IsPositive() {
		return nil, errors.New(bb.Name() + " qty must be positive! " + qty.String())
	}
	sideS := bb.fromStdSide(side)
	if sideS == "" {
		return nil, errors.New(bb.Name() + " invalid side! " + side)
	}
	orderTypeS := bb.fromStdOrderType(orderType)
	if orderTypeS == "" {
		return nil, errors.New(bb.Name() + " not support order type! " + orderType)
	}
	positionIdx := -1
	switch positionMode {
	case "", "BOTH":
		positionIdx = 0
	case "LONG":
		positionIdx = 1
	case "SHORT":
		positionIdx = 2
	default:
		return nil, errors.New(bb.Name() + " invalid position mode! " + positionMode)
	}
	params := map[string]any{
		"symbol":      symbol,
		"side":        sideS,
		"orderType":   orderTypeS,
		"orderFilter": "Order",
		"qty":         qty.String(),
		"positionIdx": positionIdx,
	}
	if cltId != "" {
		params["orderLinkId"] = cltId
	}
	if orderType == "LIMIT" {
		if !price.IsPositive() {
			return nil, errors.New(bb.Name() + " limit price invalid! " + price.String())
		}
		tif := bb.fromStdTimeInForce(timeInForce)
		if tif == "" {
			return nil, errors.New(bb.Name() + " invalid timeInForce! " + timeInForce)
		}
		params["price"] = price.String()
		params["timeInForce"] = tif
	}
	if reduceOnly == 1 && positionIdx == 0 {
		params["reduceOnly"] = true
	}
	if preventSelfTrade {
		params["smpType"] = "CancelTaker"
	}
	return params, nil
}

func (bb *Bybit) FuturesSupported(typ string) bool {
	if typ == "UM" || typ == "CM" {
		return true
	}
	return false
}
func (bb *Bybit) FuturesServerTime(typ string) (int64, error) {
	return bb.serverTime()
}
func (bb *Bybit) FuturesSizeToQty(typ, symbol string, size decimal.Decimal) decimal.Decimal {
	return size
}
func (bb *Bybit) FuturesQtyToSize(typ, symbol string, qty decimal.Decimal) decimal.Decimal {
	return qty
}
func (bb *Bybit) FuturesLoadAllPairRule(typ string) (map[string]*FuturesExchangePairRule, error) {
	stdTyp := typ
	category := bb.fromStdCategory(typ)
	type instrumentsResp struct {
		Code   int    `json:"retCode,omitempty"`
		Msg    string `json:"retMsg,omitempty"`
		Result struct {
			Cursor string `json:"nextPageCursor,omitempty"`
			List   []struct {
				Symbol        string `json:"symbol,omitempty"`
				Base          string `json:"baseCoin,omitempty"`
				Quote         string `json:"quoteCoin,omitempty"`
				Status        string `json:"status,omitempty"`
				LotSizeFilter struct {
					MaxQty      decimal.Decimal `json:"maxOrderQty"`
					MinQty      decimal.Decimal `json:"minOrderQty"`
					StepSize    decimal.Decimal `json:"qtyStep"`
					MinNotional decimal.Decimal `json:"minNotionalValue"`
				} `json:"lotSizeFilter"`
				PriceFilter struct {
					TickSize decimal.Decimal `json:"tickSize"`
					MinPrice decimal.Decimal `json:"minPrice"`
					MaxPrice decimal.Decimal `json:"maxPrice"`
				} `json:"priceFilter"`
			} `json:"list,omitempty"`
		} `json:"result"`
	}
	all := make(map[string]*FuturesExchangePairRule)
	now := time.Now().Unix()
	cursor, lastCursor := "", ""
	for {
		q := url.Values{}
		q.Set("category", category)
		q.Set("limit", "1000")
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		link := bbUniEndpoint + "/v5/market/instruments-info?" + q.Encode()
		_, resp, err := bb.Get(link, bbApiDeadline, nil)
		if err != nil {
			return nil, errors.New(bb.Name() + " net error! " + err.Error())
		}
		var recv instrumentsResp
		if err = json.Unmarshal(resp, &recv); err != nil {
			return nil, errors.New(bb.Name() + " unmarshal fail! " + err.Error())
		}
		if recv.Code != 0 {
			return nil, errors.New(bb.Name() + ": " + recv.Msg)
		}
		for _, pair := range recv.Result.List {
			if pair.Status != "Trading" {
				continue
			}

			ep := &FuturesExchangePairRule{
				Typ:           stdTyp,
				Symbol:        pair.Symbol,
				Base:          pair.Base,
				Quote:         pair.Quote,
				PriceTickSize: pair.PriceFilter.TickSize,
				MaxOrderQty:   pair.LotSizeFilter.MaxQty,
				MinOrderQty:   pair.LotSizeFilter.MinQty,
				MinPrice:      pair.PriceFilter.MinPrice,
				MaxPrice:      pair.PriceFilter.MaxPrice,
				QtyStep:       pair.LotSizeFilter.StepSize,
				MinNotional:   pair.LotSizeFilter.MinNotional,
				Time:          now,
			}
			all[ep.Symbol] = ep
		}
		cursor = recv.Result.Cursor
		if cursor == "" || cursor == lastCursor { // 无下一页, 或游标未推进
			break
		}
		lastCursor = cursor
	}
	return all, nil
}
func (bb *Bybit) FuturesGetBBO(typ, symbol string) (BestBidAsk, error) {
	category := bb.fromStdCategory(typ)
	q := url.Values{}
	q.Set("category", category)
	q.Set("symbol", symbol)
	link := bbUniEndpoint + "/v5/market/tickers?" + q.Encode()
	_, resp, err := bb.Get(link, bbApiDeadline, nil)
	if err != nil {
		return BestBidAsk{}, errors.New(bb.Name() + " net error! " + err.Error())
	}
	ret := struct {
		Code   int    `json:"retCode,omitempty"`
		Msg    string `json:"retMsg,omitempty"`
		Time   int64  `json:"time,omitempty"`
		Result struct {
			List []struct {
				BidPrice decimal.Decimal `json:"bid1Price"`
				BidQty   decimal.Decimal `json:"bid1Size"`
				AskPrice decimal.Decimal `json:"ask1Price"`
				AskQty   decimal.Decimal `json:"ask1Size"`
			} `json:"list,omitempty"`
		} `json:"result"`
	}{}
	if err = json.Unmarshal(resp, &ret); err != nil {
		return BestBidAsk{}, errors.New(bb.Name() + " Unmarshal err! " + err.Error())
	}
	if ret.Code != 0 {
		return BestBidAsk{}, errors.New(bb.Name() + ": " + ret.Msg)
	}
	if len(ret.Result.List) == 0 {
		return BestBidAsk{}, errors.New(bb.Name() + " resp empty")
	}
	bbo := &(ret.Result.List[0])
	return BestBidAsk{
		Symbol:   symbol,
		Time:     ret.Time,
		BidPrice: bbo.BidPrice,
		BidQty:   bbo.BidQty,
		AskPrice: bbo.AskPrice,
		AskQty:   bbo.AskQty,
	}, nil
}

func (bb *Bybit) FuturesGetOrderBook(typ, symbol string, depth int64) (*OrderBookDepth, error) {
	category := bb.fromStdCategory(typ)
	link := bbUniEndpoint + "/v5/market/orderbook?category=" + category + "&symbol=" + symbol
	if depth > 0 {
		link += "&limit=" + strconv.FormatInt(depth, 10)
	}
	_, resp, err := bb.Get(link, bbApiDeadline, nil)
	if err != nil {
		return nil, errors.New(bb.Name() + " net error! " + err.Error())
	}
	ret := struct {
		Code   int    `json:"retCode,omitempty"`
		Msg    string `json:"retMsg,omitempty"`
		Result struct {
			Symbol string               `json:"s,omitempty"`
			Bids   [][2]decimal.Decimal `json:"b,omitempty"`
			Asks   [][2]decimal.Decimal `json:"a,omitempty"`
			Time   int64                `json:"ts,omitempty"`
		} `json:"result"`
	}{}
	if err = json.Unmarshal(resp, &ret); err != nil {
		return nil, errors.New(bb.Name() + " Unmarshal err! " + err.Error())
	}
	if ret.Code != 0 {
		return nil, errors.New(bb.Name() + ": " + ret.Msg)
	}
	if len(ret.Result.Bids) == 0 || len(ret.Result.Asks) == 0 {
		return nil, errors.New(bb.Name() + " resp empty")
	}

	obd := &OrderBookDepth{
		Symbol: symbol,
		Level:  int(depth),
		Time:   ret.Result.Time,
		Bids:   make([]Ticker, 0, len(ret.Result.Bids)),
		Asks:   make([]Ticker, 0, len(ret.Result.Asks)),
	}
	if ret.Result.Symbol != "" {
		obd.Symbol = ret.Result.Symbol
	}
	for _, v := range ret.Result.Bids {
		obd.Bids = append(obd.Bids, Ticker{Price: v[0], Quantity: v[1]})
	}
	for _, v := range ret.Result.Asks {
		obd.Asks = append(obd.Asks, Ticker{Price: v[0], Quantity: v[1]})
	}
	return obd, nil
}
func (bb *Bybit) FuturesGetAllAssets(typ string) (map[string]*FuturesAsset, error) {
	q := url.Values{}
	q.Set("accountType", "UNIFIED")
	if typ == "UM" {
		q.Set("coin", "USDT")
	}
	resp, err := bb.futuresGet("/v5/account/wallet-balance", q.Encode())
	if err != nil {
		return nil, err
	}
	recv := struct {
		Code   int    `json:"retCode"`
		Msg    string `json:"retMsg"`
		Result struct {
			List []struct {
				TotalAvailableBalance decimal.Decimal `json:"totalAvailableBalance"`
				Coin                  []struct {
					Symbol  string          `json:"coin"`
					Balance decimal.Decimal `json:"walletBalance"`
				} `json:"coin"`
			} `json:"list"`
		} `json:"result"`
	}{}
	if err = json.Unmarshal(resp, &recv); err != nil {
		return nil, errors.New(bb.Name() + " unmarshal error! " + err.Error())
	}
	if recv.Code != 0 {
		return nil, errors.New(bb.Name() + ": " + recv.Msg)
	}
	if len(recv.Result.List) == 0 {
		return nil, errors.New(bb.Name() + " resp empty")
	}

	assetsMap := make(map[string]*FuturesAsset)
	for _, v := range recv.Result.List {
		if len(v.Coin) == 0 {
			continue
		}
		for _, as := range v.Coin {
			if as.Symbol == "" {
				continue
			}
			avail := as.Balance
			if typ == "UM" {
				avail = v.TotalAvailableBalance
			}
			assetsMap[as.Symbol] = &FuturesAsset{
				Symbol:            as.Symbol,
				Avail:             avail,
				Total:             as.Balance,
				MaxWithdrawAmount: decimal.NewFromInt(-999999999),
			}
		}
	}
	return assetsMap, nil
}
func (bb *Bybit) FuturesPlaceOrder(typ, symbol, cltId string, /*BTCUSDT*/
	price, qty decimal.Decimal, side, orderType, timeInForce, positionMode string,
	tradeMode /*全仓:0/逐仓:1*/, reduceOnly int, preventSelfTrade bool) (string, error) {
	if tradeMode != 0 && tradeMode != 1 {
		return "", errors.New(bb.Name() + " invalid trade mode! " + strconv.Itoa(tradeMode))
	}
	params, err := bb.futuresOrderParams(symbol, cltId, price, qty, side, orderType,
		timeInForce, positionMode, reduceOnly, preventSelfTrade)
	if err != nil {
		return "", err
	}
	params["category"] = bb.fromStdCategory(typ)
	resp, err := bb.futuresPost("/v5/order/create", params)
	if err != nil {
		return "", err
	}
	recv := struct {
		Code   int    `json:"retCode"`
		Msg    string `json:"retMsg"`
		Result struct {
			OrderId string `json:"orderId"`
		} `json:"result"`
	}{}
	if err = json.Unmarshal(resp, &recv); err != nil {
		return "", errors.New(bb.Name() + " Unmarshal err! " + err.Error())
	}
	if recv.Code != 0 {
		return "", errors.New(bb.Name() + ": " + recv.Msg)
	}
	if recv.Result.OrderId == "" {
		return "", errors.New(bb.Name() + " orderId empty!")
	}
	return recv.Result.OrderId, nil
}

func (bb *Bybit) FuturesPlaceOrderMultipleSupported() bool {
	return true
}

// FuturesPlaceOrderMultiple 批量下单: linear/inverse每批最多20单, 支持部分成功
func (bb *Bybit) FuturesPlaceOrderMultiple(typ string, orders []FuturesPostOrder,
	preventSelfTrade bool) ([]PostOrderResult, error) {
	if len(orders) == 0 {
		return nil, errors.New(bb.Name() + " orders empty!")
	}
	category := bb.fromStdCategory(typ)
	reqs := make([]map[string]any, 0, len(orders))
	for i := range orders {
		o := &orders[i]
		params, err := bb.futuresOrderParams(o.Symbol, o.ClientId, o.Price, o.Qty,
			o.Side, o.Type, o.TimeInForce, o.PositionMode, o.ReduceOnly, preventSelfTrade)
		if err != nil {
			return nil, err
		}
		reqs = append(reqs, params)
	}

	var res []PostOrderResult
	for start := 0; start < len(reqs); start += 20 {
		end := min(start+20, len(reqs))
		resp, err := bb.futuresPost("/v5/order/create-batch", struct {
			Category string           `json:"category"`
			Request  []map[string]any `json:"request"`
		}{
			Category: category,
			Request:  reqs[start:end],
		})
		if err != nil {
			return res, err
		}
		recv := struct {
			Code   int    `json:"retCode"`
			Msg    string `json:"retMsg"`
			Result struct {
				List []struct {
					OrderId     string `json:"orderId"`
					OrderLinkId string `json:"orderLinkId"`
				} `json:"list"`
			} `json:"result"`
			RetExtInfo struct {
				List []struct {
					Code int    `json:"code"`
					Msg  string `json:"msg"`
				} `json:"list"`
			} `json:"retExtInfo"`
		}{}
		if err = json.Unmarshal(resp, &recv); err != nil {
			return res, errors.New(bb.Name() + " batch order unmarshal fail! " + err.Error())
		}
		if recv.Code != 0 {
			return res, errors.New(bb.Name() + ": " + recv.Msg)
		}
		success, failMsg := 0, ""
		for i, v := range recv.Result.List {
			if v.OrderId == "" {
				if failMsg == "" && i < len(recv.RetExtInfo.List) &&
					recv.RetExtInfo.List[i].Msg != "" {
					failMsg = recv.RetExtInfo.List[i].Msg
				}
				continue
			}
			clientId := v.OrderLinkId
			if clientId == "" && start+i < len(orders) {
				clientId = orders[start+i].ClientId
			}
			res = append(res, PostOrderResult{
				ClientId: clientId,
				OrderId:  v.OrderId,
			})
			success++
		}
		if success == 0 {
			if failMsg == "" && len(recv.RetExtInfo.List) > 0 {
				failMsg = recv.RetExtInfo.List[0].Msg
			}
			if failMsg == "" {
				failMsg = "all fail"
			}
			return res, errors.New(bb.Name() + " batch order all fail! " + failMsg)
		}
	}
	return res, nil
}

func (bb *Bybit) FuturesGetOrder(typ, symbol, orderId, cltId string) (*FuturesOrder, error) {
	category := bb.fromStdCategory(typ)
	q := url.Values{}
	q.Set("category", category)
	q.Set("symbol", symbol)
	if orderId != "" {
		q.Set("orderId", orderId)
	} else if cltId != "" {
		q.Set("orderLinkId", cltId)
	} else {
		return nil, errors.New(bb.Name() + " orderId or cltId empty!")
	}
	query := q.Encode()
	var firstErr error
	for _, path := range []string{"/v5/order/realtime", "/v5/order/history"} {
		list, _, err := bb.getFuturesOrderList(path, query)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if len(list) > 0 {
			return bb.toStdFuturesOrder(&list[0], category), nil
		}
	}
	if firstErr != nil {
		return nil, firstErr
	}
	return nil, errors.New(bb.Name() + " order not found!")
}
func (bb *Bybit) FuturesGetOpenOrders(typ, symbol string) ([]*FuturesOrder, error) {
	category := bb.fromStdCategory(typ)
	q := url.Values{}
	q.Set("category", category)
	q.Set("limit", "50")
	if symbol != "" {
		q.Set("symbol", symbol)
	} else if category == "linear" {
		q.Set("settleCoin", "USDT")
	}
	oL := make([]*FuturesOrder, 0, 32)
	cursor := ""
	for {
		if cursor == "" {
			q.Del("cursor")
		} else {
			q.Set("cursor", cursor)
		}
		list, next, err := bb.getFuturesOrderList("/v5/order/realtime", q.Encode())
		if err != nil {
			return nil, err
		}
		for i := range list {
			oL = append(oL, bb.toStdFuturesOrder(&list[i], category))
		}
		if next == "" || next == cursor {
			break
		}
		cursor = next
	}
	return oL, nil
}

// FuturesGetFilledOrders 查已结束订单(全成/已撤/拒绝/失效), 返回最近一页
func (bb *Bybit) FuturesGetFilledOrders(typ, symbol string) ([]*FuturesOrder, error) {
	category := bb.fromStdCategory(typ)
	q := url.Values{}
	q.Set("category", category)
	q.Set("limit", "50")
	q.Set("orderStatus", "Filled,Cancelled,Rejected,Deactivated")
	if symbol != "" {
		q.Set("symbol", symbol)
	}
	list, _, err := bb.getFuturesOrderList("/v5/order/history", q.Encode())
	if err != nil {
		return nil, err
	}
	ret := make([]*FuturesOrder, 0, len(list))
	for i := range list {
		ret = append(ret, bb.toStdFuturesOrder(&list[i], category))
	}
	return ret, nil
}
func (bb *Bybit) FuturesCancelOrder(typ, symbol, orderId, cltId string) error {
	typ = bb.fromStdCategory(typ)
	params := map[string]any{
		"category":    typ,
		"symbol":      symbol,
		"orderFilter": "Order",
	}
	if orderId != "" {
		params["orderId"] = orderId
	} else if cltId != "" {
		params["orderLinkId"] = cltId
	} else {
		return errors.New(bb.Name() + " orderId or cltId empty!")
	}
	resp, err := bb.futuresPost("/v5/order/cancel", params)
	if err != nil {
		return err
	}
	recv := struct {
		Code   int    `json:"retCode"`
		Msg    string `json:"retMsg"`
		Result struct {
			OrderId string `json:"orderId"`
		} `json:"result"`
	}{}
	if err = json.Unmarshal(resp, &recv); err != nil {
		return errors.New(bb.Name() + " Unmarshal err! " + err.Error())
	}
	if recv.Code != 0 {
		return errors.New(bb.Name() + ": " + recv.Msg)
	}
	return nil
}

func (bb *Bybit) FuturesCancelOrderMultipleSupported() bool {
	return true
}

// FuturesCancelOrderMultiple 批量撤单: linear/inverse每批最多20单, 支持部分成功
func (bb *Bybit) FuturesCancelOrderMultiple(typ, symbol string, orderIds, cltIds []string) error {
	if len(orderIds) == 0 && len(cltIds) == 0 {
		return errors.New(bb.Name() + " orderIds or cltIds empty!")
	}
	category := bb.fromStdCategory(typ)
	reqs := make([]map[string]any, 0, len(orderIds)+len(cltIds))
	for _, id := range orderIds {
		if id == "" {
			continue
		}
		reqs = append(reqs, map[string]any{
			"symbol":  symbol,
			"orderId": id,
		})
	}
	for _, cltId := range cltIds {
		if cltId == "" {
			continue
		}
		reqs = append(reqs, map[string]any{
			"symbol":      symbol,
			"orderLinkId": cltId,
		})
	}
	if len(reqs) == 0 {
		return errors.New(bb.Name() + " orderIds or cltIds empty!")
	}
	for start := 0; start < len(reqs); start += 20 {
		end := min(start+20, len(reqs))
		resp, err := bb.futuresPost("/v5/order/cancel-batch", struct {
			Category string           `json:"category"`
			Request  []map[string]any `json:"request"`
		}{
			Category: category,
			Request:  reqs[start:end],
		})
		if err != nil {
			return err
		}
		recv := struct {
			Code   int    `json:"retCode"`
			Msg    string `json:"retMsg"`
			Result struct {
				List []struct {
					OrderId     string `json:"orderId"`
					OrderLinkId string `json:"orderLinkId"`
				} `json:"list"`
			} `json:"result"`
			RetExtInfo struct {
				List []struct {
					Code int    `json:"code"`
					Msg  string `json:"msg"`
				} `json:"list"`
			} `json:"retExtInfo"`
		}{}
		if err = json.Unmarshal(resp, &recv); err != nil {
			return errors.New(bb.Name() + " batch cancel unmarshal fail! " + err.Error())
		}
		if recv.Code != 0 {
			return errors.New(bb.Name() + ": " + recv.Msg)
		}
		success, failMsg := 0, ""
		if len(recv.RetExtInfo.List) > 0 {
			for _, v := range recv.RetExtInfo.List {
				if v.Code == 0 {
					success++
				} else if failMsg == "" {
					failMsg = strconv.Itoa(v.Code) + " " + v.Msg
				}
			}
		} else {
			for _, v := range recv.Result.List {
				if v.OrderId != "" {
					success++
				}
			}
		}
		if success == 0 {
			if failMsg == "" {
				failMsg = "all fail"
			}
			return errors.New(bb.Name() + " batch cancel all fail! " + failMsg)
		}
	}
	return nil
}

func (bb *Bybit) FuturesSwitchTradeMode(typ, symbol string, mode, leverage int) error {
	if mode != 0 && mode != 1 {
		return errors.New(bb.Name() + " invalid trade mode! " + strconv.Itoa(mode))
	}
	if leverage < 1 {
		return errors.New(bb.Name() + " invalid leverage! " + strconv.Itoa(leverage))
	}
	category := bb.fromStdCategory(typ)
	leverageS := strconv.Itoa(leverage)
	params := map[string]any{
		"category":     category,
		"symbol":       symbol,
		"buyLeverage":  leverageS,
		"sellLeverage": leverageS,
	}
	// Bybit统一账户的保证金模式由账户设置控制，这里设置交易对杠杆
	resp, err := bb.futuresPost("/v5/position/set-leverage", params)
	if err != nil {
		return err
	}
	recv := struct {
		Code int    `json:"retCode"`
		Msg  string `json:"retMsg"`
	}{}
	if err = json.Unmarshal(resp, &recv); err != nil {
		return errors.New(bb.Name() + " Unmarshal err! " + err.Error())
	}
	if recv.Code != 0 {
		return errors.New(bb.Name() + ": " + recv.Msg)
	}
	return nil
}

func (bb *Bybit) FuturesSwitchPositionMode(typ string, mode int) error {
	bybitMode := 0
	if mode == 1 {
		bybitMode = 3
	} else if mode != 0 {
		return errors.New(bb.Name() + " invalid position mode! " + strconv.Itoa(mode))
	}
	category := bb.fromStdCategory(typ)
	if category != "linear" {
		return errors.New(bb.Name() + " switch position mode needs symbol!")
	}
	params := map[string]any{
		"category": category,
		"coin":     "USDT",
		"mode":     bybitMode,
	}
	resp, err := bb.futuresPost("/v5/position/switch-mode", params)
	if err != nil {
		return err
	}
	recv := struct {
		Code int    `json:"retCode"`
		Msg  string `json:"retMsg"`
	}{}
	if err = json.Unmarshal(resp, &recv); err != nil {
		return errors.New(bb.Name() + " Unmarshal err! " + err.Error())
	}
	if recv.Code != 0 {
		return errors.New(bb.Name() + ": " + recv.Msg)
	}
	return nil
}

func (bb *Bybit) FuturesMaintMargin(typ, symbol string) ([]*FuturesLeverageBracket, error) {
	category := bb.fromStdCategory(typ)
	q := url.Values{}
	q.Set("category", category)
	if symbol != "" {
		q.Set("symbol", symbol)
	}
	type riskLimit struct {
		Id                int64  `json:"id"`
		Symbol            string `json:"symbol"`
		RiskLimitValue    string `json:"riskLimitValue"`
		MaintenanceMargin string `json:"maintenanceMargin"`
		InitialMargin     string `json:"initialMargin"`
		MaxLeverage       string `json:"maxLeverage"`
		MaintenanceDeduct string `json:"mmDeduction"`
	}
	var selected []riskLimit
	firstSymbol := symbol
	cursor := ""
	for {
		if cursor == "" {
			q.Del("cursor")
		} else {
			q.Set("cursor", cursor)
		}
		link := bbUniEndpoint + "/v5/market/risk-limit?" + q.Encode()
		_, resp, err := bb.Get(link, bbApiDeadline, nil)
		if err != nil {
			return nil, errors.New(bb.Name() + " net error! " + err.Error())
		}
		recv := struct {
			Code   int    `json:"retCode"`
			Msg    string `json:"retMsg"`
			Result struct {
				List           []riskLimit `json:"list"`
				NextPageCursor string      `json:"nextPageCursor"`
			} `json:"result"`
		}{}
		if err = json.Unmarshal(resp, &recv); err != nil {
			return nil, errors.New(bb.Name() + " unmarshal fail! " + err.Error())
		}
		if recv.Code != 0 {
			return nil, errors.New(bb.Name() + ": " + recv.Msg)
		}
		for _, v := range recv.Result.List {
			if firstSymbol == "" {
				firstSymbol = v.Symbol
			}
			if v.Symbol == firstSymbol {
				selected = append(selected, v)
			}
		}
		next := recv.Result.NextPageCursor
		if symbol != "" || next == "" || next == cursor {
			break
		}
		cursor = next
	}
	if len(selected) == 0 {
		return nil, errors.New(bb.Name() + " resp empty")
	}
	sort.Slice(selected, func(i, j int) bool {
		ci, _ := decimal.NewFromString(selected[i].RiskLimitValue)
		cj, _ := decimal.NewFromString(selected[j].RiskLimitValue)
		return ci.LessThan(cj)
	})
	ret := make([]*FuturesLeverageBracket, 0, len(selected))
	prevCap := decimal.Zero
	for i := range selected {
		cap, _ := decimal.NewFromString(selected[i].RiskLimitValue)
		maxLeverage, _ := decimal.NewFromString(selected[i].MaxLeverage)
		maintMargin, _ := decimal.NewFromString(selected[i].MaintenanceMargin)
		deduction, _ := decimal.NewFromString(selected[i].MaintenanceDeduct)
		ret = append(ret, &FuturesLeverageBracket{
			Bracket:          selected[i].Id,
			InitialLeverage:  maxLeverage.IntPart(),
			NotionalFloor:    prevCap,
			NotionalCap:      cap,
			MaintMarginRatio: maintMargin,
			Cum:              deduction,
		})
		prevCap = cap
	}
	return ret, nil
}

func (bb *Bybit) getFuturesPositionRecords(category string) ([]bybitFuturesPosition, error) {
	q := url.Values{}
	q.Set("category", category)
	q.Set("limit", "200")
	if category == "linear" {
		q.Set("settleCoin", "USDT")
	}
	var all []bybitFuturesPosition
	cursor := ""
	for {
		if cursor == "" {
			q.Del("cursor")
		} else {
			q.Set("cursor", cursor)
		}
		resp, err := bb.futuresGet("/v5/position/list", q.Encode())
		if err != nil {
			return nil, err
		}
		recv := struct {
			Code   int    `json:"retCode"`
			Msg    string `json:"retMsg"`
			Result struct {
				List           []bybitFuturesPosition `json:"list"`
				NextPageCursor string                 `json:"nextPageCursor"`
			} `json:"result"`
		}{}
		if err = json.Unmarshal(resp, &recv); err != nil {
			return nil, errors.New(bb.Name() + " unmarshal fail! " + err.Error())
		}
		if recv.Code != 0 {
			return nil, errors.New(bb.Name() + ": " + recv.Msg)
		}
		all = append(all, recv.Result.List...)
		next := recv.Result.NextPageCursor
		if next == "" || next == cursor {
			break
		}
		cursor = next
	}
	return all, nil
}

func (bb *Bybit) FuturesGetAllPositionList(typ string) (map[string]*FuturesPosition, error) {
	records, err := bb.getFuturesPositionRecords(bb.fromStdCategory(typ))
	if err != nil {
		return nil, err
	}
	positionM := make(map[string]*FuturesPosition, len(records))
	for i := range records {
		cp := bb.toStdFuturesPosition(&records[i])
		if cp.Symbol == "" {
			continue
		}
		if old := positionM[cp.Symbol]; old == nil || cp.PositionQty.GreaterThan(old.PositionQty) {
			positionM[cp.Symbol] = cp
		}
	}
	return positionM, nil
}

func (bb *Bybit) FuturesGetAllPositions(typ string) (map[string]*FuturesPositions, error) {
	records, err := bb.getFuturesPositionRecords(bb.fromStdCategory(typ))
	if err != nil {
		return nil, err
	}
	positionM := make(map[string]*FuturesPositions, len(records))
	for i := range records {
		cp := bb.toStdFuturesPosition(&records[i])
		if cp.Symbol == "" {
			continue
		}
		fp := positionM[cp.Symbol]
		if fp == nil {
			fp = &FuturesPositions{
				Symbol: cp.Symbol,
			}
			positionM[cp.Symbol] = fp
		}
		fp.Val(cp)
	}
	return positionM, nil
}
