package cex

import (
	"encoding/json/v2"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

type CaexSpotOrder struct {
	AccountId    jsonNumber      `json:"accountId"`
	Symbol       string          `json:"symbol"`
	SymbolName   string          `json:"symbolName"`
	ClientId     string          `json:"clientOrderId"`
	OrderId      jsonNumber      `json:"orderId"`
	Price        decimal.Decimal `json:"price"`
	Qty          decimal.Decimal `json:"origQty"`
	FilledQty    decimal.Decimal `json:"executedQty"`
	FilledAmt    decimal.Decimal `json:"cumulativeQuoteQty"`
	AvgPrice     decimal.Decimal `json:"avgPrice"`
	Status       string          `json:"status"`
	TimeInForce  string          `json:"timeInForce"`
	Type         string          `json:"type"`
	Side         string          `json:"side"`
	Time         string          `json:"time"`
	UpdateTime   string          `json:"updateTime"`
	ReqAmount    jsonNumber      `json:"reqAmount"`
	TaxFee       decimal.Decimal `json:"taxFee"`
	TaxFeeRate   string          `json:"taxFeeRate"`
	OrdCxlReason string          `json:"ordCxlReason"`
	StpMode      string          `json:"stpMode"`
	FeeCoin      string          `json:"feeCoin"`
	FeeAmount    decimal.Decimal `json:"feeAmount"`
	SumFeeAmount decimal.Decimal `json:"sumFeeAmount"`
	IsWorking    bool            `json:"isWorking"`
}

func (ca *Caex) SpotSupported() bool {
	return true
}
func (ca *Caex) SpotClientOrderIdLen() int { return 32 } // 没有明确说明
func (ca *Caex) SpotServerTime() (int64, error) {
	_, resp, err := ca.Get(caexEndpoint+"/api/v1/time", caexApiDeadline, nil)
	if err != nil {
		return 0, errors.New(ca.Name() + " net error! " + err.Error())
	}
	ret := struct {
		Code       jsonNumber `json:"code"`
		Msg        string     `json:"msg"`
		ServerTime int64      `json:"serverTime"`
	}{}
	if err = json.Unmarshal(resp, &ret); err != nil {
		return 0, errors.New(ca.Name() + " unmarshal error! " + err.Error())
	}
	if ret.ServerTime == 0 {
		return 0, ca.handleExceptionResp("SpotServerTime", resp)
	}
	return ret.ServerTime, nil
}
func (ca *Caex) SpotLoadAllPairRule() (map[string]*SpotExchangePairRule, error) {
	link := caexEndpoint + "/api/v1/exchangeInfo"
	_, resp, err := ca.GetWithCache(link, caexApiDeadline, nil, spotPairRuleCacheFile(ca.Name()))
	if err != nil {
		return nil, errors.New(ca.Name() + " net error! " + err.Error())
	}
	ret := struct {
		Code    jsonNumber `json:"code"`
		Msg     string     `json:"msg"`
		Symbols []struct {
			Symbol  string `json:"symbol"`
			Base    string `json:"baseAsset"`
			Quote   string `json:"quoteAsset"`
			Status  string `json:"status"`
			Filters []struct {
				FilterType  string          `json:"filterType"`
				TickSize    decimal.Decimal `json:"tickSize"`
				MinPrice    decimal.Decimal `json:"minPrice"`
				MaxPrice    decimal.Decimal `json:"maxPrice"`
				StepSize    decimal.Decimal `json:"stepSize"`
				MinQty      decimal.Decimal `json:"minQty"`
				MaxQty      decimal.Decimal `json:"maxQty"`
				MinNotional decimal.Decimal `json:"minNotional"`
				Notional    decimal.Decimal `json:"notional"`
			} `json:"filters"`
		} `json:"symbols"`
	}{}
	if err = json.Unmarshal(resp, &ret); err != nil {
		return nil, errors.New(ca.Name() + " unmarshal fail! " + err.Error())
	}
	if len(ret.Symbols) == 0 {
		return nil, ca.handleExceptionResp("SpotLoadAllPairRule", resp)
	}
	all := make(map[string]*SpotExchangePairRule, len(ret.Symbols))
	now := time.Now().Unix()
	for _, pair := range ret.Symbols {
		if pair.Status != "" && pair.Status != "TRADING" &&
			pair.Status != "ONLINE" && pair.Status != "1" {
			continue
		}
		ep := &SpotExchangePairRule{
			Symbol:      strings.ToUpper(pair.Symbol),
			Base:        strings.ToUpper(pair.Base),
			Quote:       strings.ToUpper(pair.Quote),
			Status:      "online",
			MaxOrderQty: decimal.NewFromFloat(999999999999.99),
			MaxPrice:    decimal.NewFromFloat(999999999999.99),
			Time:        now,
		}
		for _, flt := range pair.Filters {
			if flt.FilterType == "PRICE_FILTER" {
				ep.PriceTickSize = flt.TickSize
				ep.MinPrice = flt.MinPrice
				ep.MaxPrice = flt.MaxPrice
			} else if flt.FilterType == "LOT_SIZE" {
				ep.QtyStep = flt.StepSize
				ep.MinOrderQty = flt.MinQty
				ep.MaxOrderQty = flt.MaxQty
			} else if flt.FilterType == "NOTIONAL" || flt.FilterType == "MIN_NOTIONAL" {
				if flt.MinNotional.IsPositive() {
					ep.MinNotional = flt.MinNotional
				} else {
					ep.MinNotional = flt.Notional
				}
			}
		}
		if !ep.PriceTickSize.IsPositive() || !ep.QtyStep.IsPositive() {
			continue
		}
		if !ep.MinPrice.IsPositive() {
			ep.MinPrice = ep.PriceTickSize
		}
		if !ep.MaxPrice.IsPositive() {
			ep.MaxPrice = decimal.NewFromFloat(999999999999.99)
		}
		all[ep.Symbol] = ep
	}
	return all, nil
}
func (ca *Caex) SpotGetAll24hTicker() (map[string]Pub24hTicker, error) {
	_, resp, err := ca.Get(caexEndpoint+"/quote/v1/ticker/24hr", caexApiDeadline, nil)
	if err != nil {
		return nil, errors.New(ca.Name() + " net error! " + err.Error())
	}
	if len(resp) == 0 || resp[0] != '[' {
		return nil, ca.handleExceptionResp("SpotGetAll24hTicker", resp)
	}
	ret := []struct {
		Time        int64           `json:"t"`
		Symbol      string          `json:"s"`
		Last        decimal.Decimal `json:"c"`
		Volume      decimal.Decimal `json:"v"`
		QuoteVolume decimal.Decimal `json:"qv"`
	}{}
	if err = json.Unmarshal(resp, &ret); err != nil {
		return nil, errors.New(ca.Name() + " unmarshal error! " + err.Error())
	}
	all := make(map[string]Pub24hTicker, len(ret))
	for _, v := range ret {
		if v.Symbol == "" {
			continue
		}
		symbol := strings.ToUpper(v.Symbol)
		all[symbol] = Pub24hTicker{
			Cex:         ca.Name(),
			Symbol:      symbol,
			LastPrice:   v.Last,
			Volume:      v.Volume,
			QuoteVolume: v.QuoteVolume,
		}
	}
	return all, nil
}
func (ca *Caex) SpotGetBBO(symbol string) (BestBidAsk, error) {
	link := caexEndpoint + "/quote/v1/ticker/bookTicker?symbol=" + symbol
	_, resp, err := ca.Get(link, caexApiDeadline, nil)
	if err != nil {
		return BestBidAsk{}, errors.New(ca.Name() + " net error! " + err.Error())
	}
	ret := struct {
		Code   jsonNumber      `json:"code"`
		Msg    string          `json:"msg"`
		Symbol string          `json:"s"`
		Bid    decimal.Decimal `json:"b"`
		BidQty decimal.Decimal `json:"bq"`
		Ask    decimal.Decimal `json:"a"`
		AskQty decimal.Decimal `json:"aq"`
		Time   int64           `json:"t"`
	}{}
	if err = json.Unmarshal(resp, &ret); err != nil {
		return BestBidAsk{}, errors.New(ca.Name() + " unmarshal error! " + err.Error())
	}
	if ret.Symbol == "" {
		return BestBidAsk{}, ca.handleExceptionResp("SpotGetBBO", resp)
	}
	if !ret.Bid.IsPositive() || !ret.Ask.IsPositive() || ret.Ask.Compare(ret.Bid) <= 0 {
		return BestBidAsk{}, errors.New(ca.Name() + " invalid BBO!")
	}
	return BestBidAsk{
		Symbol:   strings.ToUpper(ret.Symbol),
		Time:     ret.Time,
		BidPrice: ret.Bid,
		BidQty:   ret.BidQty,
		AskPrice: ret.Ask,
		AskQty:   ret.AskQty,
	}, nil
}
func (ca *Caex) SpotGetOrderBook(symbol string, depth int64) (*OrderBookDepth, error) {
	if depth <= 0 {
		depth = 20
	}
	link := caexEndpoint + "/quote/v1/depth?symbol=" + symbol +
		"&limit=" + strconv.FormatInt(depth, 10)
	_, resp, err := ca.Get(link, caexApiDeadline, nil)
	if err != nil {
		return nil, errors.New(ca.Name() + " net error! " + err.Error())
	}
	ret := struct {
		Code jsonNumber           `json:"code"`
		Msg  string               `json:"msg"`
		Time int64                `json:"t"`
		Bids [][2]decimal.Decimal `json:"b"`
		Asks [][2]decimal.Decimal `json:"a"`
	}{}
	if err = json.Unmarshal(resp, &ret); err != nil {
		return nil, errors.New(ca.Name() + " unmarshal error! " + err.Error())
	}
	if len(ret.Bids) == 0 && len(ret.Asks) == 0 {
		return nil, ca.handleExceptionResp("SpotGetOrderBook", resp)
	}
	obd := &OrderBookDepth{
		Symbol: strings.ToUpper(symbol),
		Level:  int(depth),
		Time:   ret.Time,
		Bids:   make([]Ticker, 0, len(ret.Bids)),
		Asks:   make([]Ticker, 0, len(ret.Asks)),
	}
	for _, v := range ret.Bids {
		obd.Bids = append(obd.Bids, Ticker{Price: v[0], Quantity: v[1]})
	}
	for _, v := range ret.Asks {
		obd.Asks = append(obd.Asks, Ticker{Price: v[0], Quantity: v[1]})
	}
	return obd, nil
}
func (ca *Caex) SpotGetAllAssets() (map[string]*SpotAsset, error) {
	_, resp, err := ca.getSigned("/api/v1/account", "")
	if err != nil {
		return nil, errors.New(ca.Name() + " net error! " + err.Error())
	}
	ret := struct {
		Code     jsonNumber `json:"code"`
		Msg      string     `json:"msg"`
		Balances []struct {
			Symbol string          `json:"asset"`
			Total  decimal.Decimal `json:"total"`
			Free   decimal.Decimal `json:"free"`
			Locked decimal.Decimal `json:"locked"`
		} `json:"balances"`
	}{}
	if err = json.Unmarshal(resp, &ret); err != nil {
		return nil, errors.New(ca.Name() + " unmarshal error! " + err.Error())
	}
	if len(ret.Balances) == 0 {
		return nil, ca.handleExceptionResp("SpotGetAllAssets", resp)
	}
	assets := make(map[string]*SpotAsset, len(ret.Balances))
	for _, v := range ret.Balances {
		if v.Total.IsZero() && v.Free.IsZero() && v.Locked.IsZero() {
			continue
		}
		assets[v.Symbol] = &SpotAsset{
			Symbol: v.Symbol,
			Total:  v.Total,
			Avail:  v.Free,
			Locked: v.Locked,
		}
	}
	return assets, nil
}
func (ca *Caex) SpotPlaceOrder(symbol, cltId string, /*BTCUSDT*/
	price, amt, qty decimal.Decimal,
	side, timeInForce, orderType string, postOnly bool) (string, error) {
	sideS := ca.fromStdSide(side)
	typeS := ca.fromStdOrderType(orderType)
	if sideS == "" || typeS == "" {
		return "", errors.New(ca.Name() + " not support side or order type!")
	}
	if typeS == "LIMIT" && postOnly {
		typeS = "LIMIT_MAKER"
	}
	params := "symbol=" + symbol + "&side=" + sideS + "&type=" + typeS
	if cltId != "" {
		params += "&newClientOrderId=" + cltId
	}
	if typeS == "LIMIT" || typeS == "LIMIT_MAKER" {
		if !price.IsPositive() || !qty.IsPositive() {
			return "", errors.New(ca.Name() + " limit order price/qty invalid!")
		}
		params += "&quantity=" + qty.String() + "&price=" + price.String()
	} else if side == "BUY" && amt.IsPositive() {
		params += "&amount=" + amt.String()
	} else if qty.IsPositive() {
		params += "&quantity=" + qty.String()
	} else {
		return "", errors.New(ca.Name() + " market order amount/qty empty!")
	}
	if timeInForce != "" {
		tif := ca.fromStdTimeInForce(timeInForce)
		if tif == "" {
			return "", errors.New(ca.Name() + " not support timeInForce! " + timeInForce)
		}
		params += "&timeInForce=" + tif
	}
	_, resp, err := ca.postSigned("/api/v1.1/spot/order", params)
	if err != nil {
		return "", errors.New(ca.Name() + " net error! " + err.Error())
	}
	ret := CaexSpotOrder{}
	if err = json.Unmarshal(resp, &ret); err != nil {
		return "", errors.New(ca.Name() + " unmarshal fail! " + err.Error())
	}
	if ret.OrderId.String() == "" {
		return "", ca.handleExceptionResp("SpotPlaceOrder", resp)
	}
	return ret.OrderId.String(), nil
}
func (ca *Caex) SpotCancelOrder(symbol string /*BTCUSDT*/, orderId, cltId string) error {
	params := "type=LIMIT"
	if orderId != "" {
		params += "&orderId=" + orderId
	} else if cltId != "" {
		params += "&clientOrderId=" + cltId
	} else {
		return errors.New(ca.Name() + " orderId or cltId empty!")
	}
	_, resp, err := ca.deleteSigned("/api/v1.1/spot/order", params, false)
	if err != nil {
		return errors.New(ca.Name() + " net error! " + err.Error())
	}
	ret := CaexSpotOrder{}
	if err = json.Unmarshal(resp, &ret); err != nil {
		return errors.New(ca.Name() + " unmarshal fail! " + err.Error())
	}
	if ret.OrderId.String() == "" {
		return ca.handleExceptionResp("SpotCancelOrder", resp)
	}
	return nil
}
func (ca *Caex) SpotGetOrder(symbol, orderId, cltId string) (*SpotOrder, error) {
	params := ""
	if orderId != "" {
		params = "orderId=" + orderId
	} else if cltId != "" {
		params = "clientOrderId=" + cltId
	} else {
		return nil, errors.New(ca.Name() + " orderId or cltId empty!")
	}
	_, resp, err := ca.getSigned("/api/v1.1/spot/order", params)
	if err != nil {
		return nil, errors.New(ca.Name() + " net error! " + err.Error())
	}
	ret := CaexSpotOrder{}
	if err = json.Unmarshal(resp, &ret); err != nil {
		return nil, errors.New(ca.Name() + " unmarshal fail! " + err.Error())
	}
	if ret.OrderId.String() == "" {
		return nil, ca.handleExceptionResp("SpotGetOrder", resp)
	}
	return ca.toStdOrder(&ret), nil
}
func (ca *Caex) SpotGetOpenOrders(symbol string) ([]*SpotOrder, error) {
	params := ""
	if symbol != "" {
		params = "symbol=" + symbol
	}
	return ca.spotGetOrderList("/api/v1/spot/openOrders", params, symbol)
}
func (ca *Caex) SpotGetFilledOrders(symbol string) ([]*SpotOrder, error) {
	return ca.spotGetOrderList("/api/v1/spot/tradeOrders", "", symbol)
}
func (ca *Caex) spotGetOrderList(path, params, symbol string) ([]*SpotOrder, error) {
	_, resp, err := ca.getSigned(path, params)
	if err != nil {
		return nil, errors.New(ca.Name() + " net error! " + err.Error())
	}
	if len(resp) == 0 || resp[0] != '[' {
		return nil, ca.handleExceptionResp("SpotGetOpenOrders", resp)
	}
	ret := []CaexSpotOrder{}
	if err = json.Unmarshal(resp, &ret); err != nil {
		return nil, errors.New(ca.Name() + " unmarshal fail! " + err.Error())
	}
	dl := make([]*SpotOrder, 0, len(ret))
	for i := range ret {
		if symbol != "" && !strings.EqualFold(ret[i].Symbol, symbol) {
			continue
		}
		dl = append(dl, ca.toStdOrder(&ret[i]))
	}
	return dl, nil
}
func (ca *Caex) SpotPlaceOrderMultipleSupported() bool { return true }

type caexBatchOrder struct {
	Symbol           string `json:"symbol"`
	Side             string `json:"side"`
	Type             string `json:"type"`
	Price            string `json:"price,omitempty"`
	Quantity         string `json:"quantity,omitempty"`
	TimeInForce      string `json:"timeInForce,omitempty"`
	NewClientOrderId string `json:"newClientOrderId,omitempty"`
}

func (ca *Caex) SpotPlaceOrderMultiple(orders []SpotPostOrder) ([]PostOrderResult, error) {
	if len(orders) == 0 {
		return nil, errors.New(ca.Name() + " orders empty!")
	}
	var res []PostOrderResult
	for i := 0; i < len(orders); i += 20 {
		end := i + 20
		if end > len(orders) {
			end = len(orders)
		}
		batchRes, err := ca.spotPlaceOrderBatch(orders[i:end])
		res = append(res, batchRes...)
		if err != nil {
			return res, err
		}
	}
	return res, nil
}
func (ca *Caex) spotPlaceOrderBatch(orders []SpotPostOrder) ([]PostOrderResult, error) {
	req := make([]caexBatchOrder, 0, len(orders))
	for i := range orders {
		side := ca.fromStdSide(orders[i].Side)
		typ := ca.fromStdOrderType(orders[i].Type)
		if side == "" || typ == "" {
			return nil, errors.New(ca.Name() + " batch order side/type invalid!")
		}
		if typ == "MARKET" && side == "BUY" {
			return nil, errors.New(ca.Name() + " batch MARKET BUY not support!")
		}
		if orders[i].PostOnly && typ == "LIMIT" {
			typ = "LIMIT_MAKER"
		}
		if !orders[i].Qty.IsPositive() {
			return nil, errors.New(ca.Name() + " batch order qty empty!")
		}
		item := caexBatchOrder{
			Symbol:           orders[i].Symbol,
			Side:             side,
			Type:             typ,
			Quantity:         orders[i].Qty.String(),
			NewClientOrderId: orders[i].ClientId,
		}
		if typ == "LIMIT" || typ == "LIMIT_MAKER" {
			item.Price = orders[i].Price.String()
		}
		if orders[i].TimeInForce != "" {
			item.TimeInForce = ca.fromStdTimeInForce(orders[i].TimeInForce)
			if item.TimeInForce == "" {
				return nil, errors.New(ca.Name() + " batch order timeInForce invalid!")
			}
		}
		req = append(req, item)
	}
	payload, _ := json.Marshal(req)
	path := "/api/v1/spot/batchOrders"
	query := ca.signParams("", false)
	_, resp, err := ca.Post(caexEndpoint+path+"?"+query, payload, caexApiDeadline,
		ca.buildHeaders("application/json"))
	if err != nil {
		return nil, errors.New(ca.Name() + " net error! " + err.Error())
	}
	ret := struct {
		Code   jsonNumber `json:"code"`
		Msg    string     `json:"msg"`
		Result []struct {
			Code  string        `json:"code"`
			Msg   string        `json:"msg"`
			Order CaexSpotOrder `json:"order"`
		} `json:"result"`
	}{}
	if err = json.Unmarshal(resp, &ret); err != nil {
		return nil, errors.New(ca.Name() + " unmarshal fail! " + err.Error())
	}
	if !caexCodeOK(ret.Code.String()) {
		return nil, ca.handleExceptionResp("SpotPlaceOrderMultiple", resp)
	}
	var res []PostOrderResult
	failMsg := ""
	for i := range ret.Result {
		if ret.Result[i].Code == "0000" && ret.Result[i].Order.OrderId.String() != "" {
			res = append(res, PostOrderResult{
				ClientId: ret.Result[i].Order.ClientId,
				OrderId:  ret.Result[i].Order.OrderId.String(),
			})
		} else if failMsg == "" {
			failMsg = ret.Result[i].Msg
		}
	}
	if len(res) == 0 {
		return nil, errors.New(ca.Name() + " batch order all fail! " + failMsg)
	}
	return res, nil
}
func (ca *Caex) SpotCancelOrderMultipleSupported() bool { return true }
func (ca *Caex) SpotCancelOrderMultiple(symbol string /*BTCUSDT*/, orderIds, cltIds []string) error {
	if len(orderIds) == 0 && len(cltIds) == 0 {
		return errors.New(ca.Name() + " orderIds or cltIds empty!")
	}
	for _, cltId := range cltIds {
		if err := ca.SpotCancelOrder(symbol, "", cltId); err != nil {
			return err
		}
	}
	for i := 0; i < len(orderIds); i += 100 {
		end := i + 100
		if end > len(orderIds) {
			end = len(orderIds)
		}
		if err := ca.spotCancelOrderBatch(orderIds[i:end]); err != nil {
			return err
		}
	}
	return nil
}
func (ca *Caex) spotCancelOrderBatch(orderIds []string) error {
	params := "ids=" + strings.Join(orderIds, ",")
	_, resp, err := ca.deleteSigned("/api/v1/spot/cancelOrderByIds", params, true)
	if err != nil {
		return errors.New(ca.Name() + " net error! " + err.Error())
	}
	ret := struct {
		Code   jsonNumber `json:"code"`
		Msg    string     `json:"msg"`
		Result []struct {
			OrderId string `json:"orderId"`
			Code    string `json:"code"`
		} `json:"result"`
	}{}
	if err = json.Unmarshal(resp, &ret); err != nil {
		return errors.New(ca.Name() + " unmarshal fail! " + err.Error())
	}
	if !caexCodeOK(ret.Code.String()) {
		return ca.handleExceptionResp("SpotCancelOrderMultiple", resp)
	}
	if len(ret.Result) > 0 {
		return errors.New(ca.Name() + " cancel order fail! orderId=" +
			ret.Result[0].OrderId + " code=" + ret.Result[0].Code)
	}
	return nil
}
func (ca *Caex) toStdOrder(v *CaexSpotOrder) *SpotOrder {
	ctime, _ := strconv.ParseInt(v.Time, 10, 64)
	utime, _ := strconv.ParseInt(v.UpdateTime, 10, 64)
	return &SpotOrder{
		Symbol:      strings.ToUpper(v.Symbol),
		OrderId:     v.OrderId.String(),
		ClientId:    v.ClientId,
		Price:       v.Price,
		Qty:         v.Qty,
		FilledQty:   v.FilledQty,
		FilledAmt:   v.FilledAmt,
		AvgPrice:    v.AvgPrice,
		Status:      ca.toStdOrderStatus(v.Status),
		Type:        ca.toStdOrderType(v.Type),
		TimeInForce: ca.toStdTimeInForce(v.TimeInForce),
		Side:        ca.toStdSide(v.Side),
		FeeAsset:    SpotSymbolQuote(ca.Name(), strings.ToUpper(v.Symbol)),
		FeeQty:      v.TaxFee,
		CTime:       ctime,
		UTime:       utime,
	}
}
