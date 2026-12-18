package cex

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

type bfxOrderRequest struct {
	Type   string            `json:"type"`
	Symbol string            `json:"symbol"`
	Amount string            `json:"amount"`
	Price  string            `json:"price"`
	Cid    *int64            `json:"cid,omitempty"`
	Flags  *int              `json:"flags,omitempty"`
	Meta   map[string]string `json:"meta,omitempty"`
}

func (bfx *Bitfinex) SpotSupported() bool {
	return true
}

func (bfx *Bitfinex) SpotClientOrderIdLen() int { return 14 }

func (bfx *Bitfinex) SpotServerTime() (int64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), bfxApiDeadline)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		bfxPubEndpoint+"/platform/status", nil)
	if err != nil {
		return 0, errors.New(bfx.Name() + " create request error! " + err.Error())
	}
	req.Header.Set("Accept", "application/json")
	resp, err := bfx.client.Do(req)
	if err != nil {
		return 0, errors.New(bfx.Name() + " net error! " + err.Error())
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("%s http code %d", bfx.Name(), resp.StatusCode)
	}
	t, err := http.ParseTime(resp.Header.Get("Date"))
	if err != nil {
		return 0, errors.New(bfx.Name() + " parse server time fail! " + err.Error())
	}
	return t.UnixMilli(), nil
}

func (bfx *Bitfinex) SpotLoadAllPairRule() (map[string]*SpotExchangePairRule, error) {
	link := bfxPubEndpoint + "/conf/pub:list:pair:exchange,pub:info:pair," +
		"pub:map:currency:sym,pub:list:currency"
	_, resp, err := bfx.GetWithCache(link, bfxApiDeadline, nil,
		spotPairRuleCacheFile(bfx.Name()))
	if err != nil {
		return nil, errors.New(bfx.Name() + " net error! " + err.Error())
	}
	if e := bfxRespError(resp); e != nil {
		return nil, errors.New(bfx.Name() + " " + e.Error())
	}

	var top []jsontext.Value
	if err = json.Unmarshal(resp, &top); err != nil || len(top) < 4 {
		return nil, errors.New(bfx.Name() + " unmarshal fail! " + bfxErrString(err, string(resp)))
	}
	var pairs []string
	if err = json.Unmarshal(top[0], &pairs); err != nil {
		return nil, errors.New(bfx.Name() + " pairs unmarshal fail! " + err.Error())
	}
	var infoRows [][]jsontext.Value
	if err = json.Unmarshal(top[1], &infoRows); err != nil {
		return nil, errors.New(bfx.Name() + " pair info unmarshal fail! " + err.Error())
	}
	var symRows [][]string
	if err = json.Unmarshal(top[2], &symRows); err != nil {
		return nil, errors.New(bfx.Name() + " currency sym unmarshal fail! " + err.Error())
	}
	var currencies []string
	if err = json.Unmarshal(top[3], &currencies); err != nil {
		return nil, errors.New(bfx.Name() + " currency list unmarshal fail! " + err.Error())
	}
	if len(pairs) == 0 {
		return nil, errors.New(bfx.Name() + " pairs resp empty!")
	}

	bfxUpdateCurrencyMap(symRows)
	currencySet := make(map[string]bool, len(currencies)+len(symRows))
	for _, code := range currencies {
		currencySet[strings.ToUpper(code)] = true
	}
	for _, row := range symRows {
		if len(row) > 0 {
			currencySet[strings.ToUpper(row[0])] = true
		}
	}

	type bfxPairLimit struct {
		min decimal.Decimal
		max decimal.Decimal
	}
	limits := make(map[string]bfxPairLimit, len(infoRows))
	for _, row := range infoRows {
		if len(row) < 2 {
			continue
		}
		pair := strings.ToUpper(bfxValString(row[0]))
		var details []jsontext.Value
		if err = json.Unmarshal(row[1], &details); err != nil || len(details) < 5 {
			continue
		}
		limits[pair] = bfxPairLimit{
			min: bfxValDecimal(details[3]),
			max: bfxValDecimal(details[4]),
		}
	}

	now := time.Now().Unix()
	tick := decimal.New(1, -8)
	maxPrice := decimal.NewFromFloat(999999999999.99)
	defaultMaxQty := decimal.NewFromFloat(999999999999.99)
	all := make(map[string]*SpotExchangePairRule, len(pairs))
	stdMap := make(map[string]string, len(pairs))
	exchMap := make(map[string]string, len(pairs))
	for _, rawPair := range pairs {
		rawPair = strings.ToUpper(rawPair)
		if rawPair == "" || strings.Contains(rawPair, "TEST") {
			continue
		}
		baseCode, quoteCode := "", ""
		if before, after, ok := strings.Cut(rawPair, ":"); ok {
			baseCode, quoteCode = before, after
		} else {
			for i := 2; i < len(rawPair); i++ {
				if currencySet[rawPair[:i]] && currencySet[rawPair[i:]] {
					baseCode, quoteCode = rawPair[:i], rawPair[i:]
					break
				}
			}
		}
		if baseCode == "" || quoteCode == "" {
			continue
		}
		base := bfxCurrencyToStd(baseCode)
		quote := bfxCurrencyToStd(quoteCode)
		if base == "" || quote == "" {
			continue
		}
		symbol := base + quote
		ep := &SpotExchangePairRule{
			Symbol:        symbol,
			Base:          base,
			Quote:         quote,
			Status:        "online",
			MinPrice:      tick,
			MaxPrice:      maxPrice,
			PriceTickSize: tick,
			MinOrderQty:   tick,
			MaxOrderQty:   defaultMaxQty,
			QtyStep:       tick,
			Time:          now,
		}
		if lim, ok := limits[rawPair]; ok {
			if lim.min.IsPositive() {
				ep.MinOrderQty = lim.min
			}
			if lim.max.IsPositive() {
				ep.MaxOrderQty = lim.max
			}
		}
		exchangeSymbol := "t" + rawPair
		all[symbol] = ep
		stdMap[symbol] = exchangeSymbol
		exchMap[exchangeSymbol] = symbol
	}
	bfxSpotSymbolMapMtx.Lock()
	bfxSpotSymbolMap = stdMap
	bfxSpotExchangeSymbolMap = exchMap
	bfxSpotSymbolMapMtx.Unlock()
	return all, nil
}

func bfxErrString(err error, fallback string) string {
	if err != nil {
		return err.Error()
	}
	if len(fallback) > 200 {
		return fallback[:200]
	}
	return fallback
}

func (bfx *Bitfinex) SpotGetAll24hTicker() (map[string]Pub24hTicker, error) {
	link := bfxPubEndpoint + "/tickers?symbols=ALL"
	_, resp, err := bfx.Get(link, bfxApiDeadline, nil)
	if err != nil {
		return nil, errors.New(bfx.Name() + " net error! " + err.Error())
	}
	if e := bfxRespError(resp); e != nil {
		return nil, errors.New(bfx.Name() + " " + e.Error())
	}
	var rows [][]jsontext.Value
	if err = json.Unmarshal(resp, &rows); err != nil {
		return nil, errors.New(bfx.Name() + " unmarshal fail! " + err.Error())
	}
	if len(rows) == 0 {
		return nil, errors.New(bfx.Name() + " resp empty!")
	}
	bfxSpotSymbolMapMtx.RLock()
	hasRuleMap := len(bfxSpotExchangeSymbolMap) > 0
	bfxSpotSymbolMapMtx.RUnlock()
	all := make(map[string]Pub24hTicker, len(rows))
	for _, row := range rows {
		if len(row) < 9 {
			continue
		}
		exchSymbol := bfxValString(row[0])
		if !strings.HasPrefix(exchSymbol, "t") {
			continue
		}
		if hasRuleMap {
			bfxSpotSymbolMapMtx.RLock()
			_, ok := bfxSpotExchangeSymbolMap[exchSymbol]
			bfxSpotSymbolMapMtx.RUnlock()
			if !ok {
				continue
			}
		} else if strings.Contains(exchSymbol, "F0") || strings.Contains(exchSymbol, "TEST") {
			continue
		}
		symbol := bfx.convSymbol(nil, exchSymbol)
		if symbol == "" {
			continue
		}
		all[symbol] = Pub24hTicker{
			Cex:       bfx.Name(),
			Symbol:    symbol,
			LastPrice: bfxValDecimal(row[7]),
			Volume:    bfxValDecimal(row[8]),
		}
	}
	return all, nil
}

func (bfx *Bitfinex) getBookRows(exchangeSymbol string, length int) ([][3]jsonNumber, error) {
	link := bfxPubEndpoint + "/book/" + exchangeSymbol + "/P0?len=" + strconv.Itoa(length)
	_, resp, err := bfx.Get(link, bfxApiDeadline, nil)
	if err != nil {
		return nil, errors.New(bfx.Name() + " net error! " + err.Error())
	}
	if e := bfxRespError(resp); e != nil {
		return nil, errors.New(bfx.Name() + " " + e.Error())
	}
	var rows [][3]jsonNumber
	if err = json.Unmarshal(resp, &rows); err != nil {
		return nil, errors.New(bfx.Name() + " unmarshal fail! " + err.Error())
	}
	if len(rows) == 0 {
		return nil, errors.New(bfx.Name() + " resp empty!")
	}
	return rows, nil
}

func (bfx *Bitfinex) SpotGetBBO(symbol string) (BestBidAsk, error) {
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	exchSymbol := bfx.getSpotSymbol(symbol)
	if exchSymbol == "" {
		return BestBidAsk{}, errors.New(bfx.Name() + " unknown symbol! " + symbol)
	}
	rows, err := bfx.getBookRows(exchSymbol, 1)
	if err != nil {
		return BestBidAsk{}, err
	}
	var ret BestBidAsk
	ret.Symbol = symbol
	for _, row := range rows {
		price, e1 := decimal.NewFromString(row[0].String())
		count, e2 := strconv.ParseInt(row[1].String(), 10, 64)
		amount, e3 := decimal.NewFromString(row[2].String())
		if e1 != nil || e2 != nil || e3 != nil || !price.IsPositive() || count <= 0 || amount.IsZero() {
			continue
		}
		qty := amount.Abs()
		if amount.IsPositive() {
			if !ret.BidPrice.IsPositive() || price.GreaterThan(ret.BidPrice) {
				ret.BidPrice = price
				ret.BidQty = qty
			}
		} else {
			if !ret.AskPrice.IsPositive() || price.LessThan(ret.AskPrice) {
				ret.AskPrice = price
				ret.AskQty = qty
			}
		}
	}
	if !ret.BidPrice.IsPositive() || !ret.AskPrice.IsPositive() {
		return BestBidAsk{}, errors.New(bfx.Name() + " bbo empty!")
	}
	return ret, nil
}

func (bfx *Bitfinex) SpotGetOrderBook(symbol string, depth int64) (*OrderBookDepth, error) {
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	exchSymbol := bfx.getSpotSymbol(symbol)
	if exchSymbol == "" {
		return nil, errors.New(bfx.Name() + " unknown symbol! " + symbol)
	}
	length := 25
	if depth > 0 {
		length = bfxBookLen(depth)
	}
	rows, err := bfx.getBookRows(exchSymbol, length)
	if err != nil {
		return nil, err
	}
	obd := &OrderBookDepth{
		Symbol: symbol,
		Level:  int(depth),
		Bids:   make([]Ticker, 0, len(rows)/2),
		Asks:   make([]Ticker, 0, len(rows)/2),
	}
	for _, row := range rows {
		price, e1 := decimal.NewFromString(row[0].String())
		count, e2 := strconv.ParseInt(row[1].String(), 10, 64)
		amount, e3 := decimal.NewFromString(row[2].String())
		if e1 != nil || e2 != nil || e3 != nil || !price.IsPositive() || count <= 0 || amount.IsZero() {
			continue
		}
		tk := Ticker{Price: price, Quantity: amount.Abs()}
		if amount.IsPositive() {
			obd.Bids = append(obd.Bids, tk)
		} else {
			obd.Asks = append(obd.Asks, tk)
		}
	}
	if len(obd.Bids) == 0 || len(obd.Asks) == 0 {
		return nil, errors.New(bfx.Name() + " resp empty!")
	}
	return obd, nil
}

func (bfx *Bitfinex) SpotGetDepth(symbol string, depth int64) (*Depth, error) {
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	exchSymbol := bfx.getSpotSymbol(symbol)
	if exchSymbol == "" {
		return nil, errors.New(bfx.Name() + " unknown symbol! " + symbol)
	}
	length := 25
	if depth > 0 {
		length = bfxBookLen(depth)
	}
	rows, err := bfx.getBookRows(exchSymbol, length)
	if err != nil {
		return nil, err
	}
	ret := &Depth{
		Snap:   true,
		Symbol: symbol,
		Bids:   make([]DepthLevel, 0, len(rows)/2),
		Asks:   make([]DepthLevel, 0, len(rows)/2),
	}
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
	if len(ret.Bids) == 0 || len(ret.Asks) == 0 {
		return nil, errors.New(bfx.Name() + " resp empty!")
	}
	return ret, nil
}

func (bfx *Bitfinex) SpotWsPublicDepthMode() SpotDepthMode {
	return SpotDepthWsSnapshot
}

func (bfx *Bitfinex) SpotWsPublicDepthFilter(lastSeq int64, depth *Depth) DepthFilterAction {
	if depth == nil {
		return DepthSkip
	}
	return DepthAccept
}

func (bfx *Bitfinex) SpotGetAllAssets() (map[string]*SpotAsset, error) {
	wallets, err := bfx.getWallets()
	if err != nil {
		return nil, err
	}
	assets := make(map[string]*SpotAsset)
	for _, w := range wallets {
		if w.Type != "exchange" {
			continue
		}
		if w.Balance.IsZero() && w.Avail.IsZero() {
			continue
		}
		symbol := bfxCurrencyToStd(w.Currency)
		if symbol == "" {
			continue
		}
		locked := w.Balance.Sub(w.Avail)
		if locked.IsNegative() {
			locked = decimal.Zero
		}
		assets[symbol] = &SpotAsset{
			Symbol: symbol,
			Total:  w.Balance,
			Avail:  w.Avail,
			Locked: locked,
		}
	}
	return assets, nil
}

func (bfx *Bitfinex) makeOrderRequest(symbol, cltId string, price, amt, qty decimal.Decimal,
	side, timeInForce, orderType string, postOnly bool, bbo *BestBidAsk) (bfxOrderRequest, error) {
	var req bfxOrderRequest
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	exchSymbol := bfx.getSpotSymbol(symbol)
	if exchSymbol == "" {
		return req, errors.New(bfx.Name() + " unknown symbol! " + symbol)
	}
	sideU := strings.ToUpper(strings.TrimSpace(side))
	typeS, flags, err := bfxFromStdOrder(sideU, orderType, timeInForce, postOnly)
	if err != nil {
		return req, err
	}
	var baseQty decimal.Decimal
	var priceS string
	switch strings.ToUpper(strings.TrimSpace(orderType)) {
	case "LIMIT":
		if !price.IsPositive() {
			return req, errors.New(bfx.Name() + " limit price invalid!")
		}
		baseQty = qty.Abs()
		if !baseQty.IsPositive() && amt.IsPositive() {
			baseQty = amt.Div(price)
		}
		if !baseQty.IsPositive() {
			return req, errors.New(bfx.Name() + " limit qty invalid!")
		}
		priceS = bfxPreparePrice(price)
	case "MARKET":
		if amt.IsPositive() {
			if bbo == nil {
				v, e := bfx.SpotGetBBO(symbol)
				if e != nil {
					return req, e
				}
				bbo = &v
			}
			p := bbo.BidPrice
			if sideU == "BUY" {
				p = bbo.AskPrice
			}
			if !p.IsPositive() {
				return req, errors.New(bfx.Name() + " market price invalid!")
			}
			baseQty = amt.Div(p)
		} else if qty.IsPositive() {
			baseQty = qty.Abs()
		}
		if !baseQty.IsPositive() {
			return req, errors.New(bfx.Name() + " market qty/amt invalid!")
		}
		priceS = "0"
	default:
		return req, errors.New(bfx.Name() + " not support order type! " + orderType)
	}
	baseQty = baseQty.Round(8)
	if !baseQty.IsPositive() {
		return req, errors.New(bfx.Name() + " qty too small!")
	}
	if sideU == "SELL" {
		baseQty = baseQty.Neg()
	}
	req = bfxOrderRequest{
		Type:   typeS,
		Symbol: exchSymbol,
		Amount: bfxPrepareAmount(baseQty),
		Price:  priceS,
	}
	if baseQty.IsNegative() {
		req.Amount = "-" + bfxPrepareAmount(baseQty)
	}
	if cid, canonical := bfxClientOrderCid(cltId); cid > 0 {
		cidV := cid
		req.Cid = &cidV
		if cltId != "" && !canonical {
			bfx.rememberSpotClientId(cid, cltId)
			req.Meta = map[string]string{"cex_clt_id": cltId}
		}
	}
	if flags != 0 {
		flagV := flags
		req.Flags = &flagV
	}
	return req, nil
}

func (bfx *Bitfinex) SpotPlaceOrder(symbol, cltId string,
	price, amt, qty decimal.Decimal,
	side, timeInForce, orderType string, postOnly bool) (string, error) {
	req, err := bfx.makeOrderRequest(symbol, cltId, price, amt, qty,
		side, timeInForce, orderType, postOnly, nil)
	if err != nil {
		return "", err
	}
	payload, _ := json.Marshal(&req)
	notif, err := bfx.postAuthNotification("w/order/submit", payload)
	if err != nil {
		return "", err
	}
	rows, err := bfxOrderRowsFromData(notif.Data)
	if err != nil || len(rows) == 0 {
		return "", errors.New(bfx.Name() + " submit order resp empty!")
	}
	so := bfx.parseOrderRow(rows[0], nil, strings.ToUpper(strings.TrimSpace(symbol)))
	if so == nil || so.OrderId == "" {
		return "", errors.New(bfx.Name() + " submit order id empty!")
	}
	return so.OrderId, nil
}

func (bfx *Bitfinex) SpotPlaceOrderMultipleSupported() int { return 75 }

func (bfx *Bitfinex) SpotPlaceOrderMultiple(orders []SpotPostOrder) ([]PostOrderResult, error) {
	if len(orders) == 0 {
		return nil, errors.New(bfx.Name() + " orders empty!")
	}
	reqs := make([]bfxOrderRequest, 0, len(orders))
	cidToClt := make(map[int64]string, len(orders))
	bboMap := make(map[string]*BestBidAsk)
	for i := range orders {
		o := &orders[i]
		symbol := strings.ToUpper(strings.TrimSpace(o.Symbol))
		var bbo *BestBidAsk
		if strings.EqualFold(o.Type, "MARKET") && o.Amt.IsPositive() {
			bbo = bboMap[symbol]
			if bbo == nil {
				v, err := bfx.SpotGetBBO(symbol)
				if err != nil {
					return nil, err
				}
				bbo = &v
				bboMap[symbol] = bbo
			}
		}
		req, err := bfx.makeOrderRequest(symbol, o.ClientId, o.Price, o.Amt, o.Qty,
			o.Side, o.TimeInForce, o.Type, o.PostOnly, bbo)
		if err != nil {
			return nil, err
		}
		reqs = append(reqs, req)
		if req.Cid != nil {
			cidToClt[*req.Cid] = o.ClientId
		}
	}

	var res []PostOrderResult
	for start := 0; start < len(reqs); start += 75 {
		end := min(start+75, len(reqs))
		ops := make([][]any, 0, end-start)
		for i := start; i < end; i++ {
			ops = append(ops, []any{"on", reqs[i]})
		}
		payload, _ := json.Marshal(struct {
			Ops [][]any `json:"ops"`
		}{Ops: ops})
		notif, err := bfx.postAuthNotification("w/order/multi", payload)
		if err != nil {
			return res, err
		}
		subs, err := bfxNotificationSubRows(notif.Data)
		if err != nil {
			return res, errors.New(bfx.Name() + " multi order unmarshal fail! " + err.Error())
		}
		before, failMsg := len(res), ""
		for _, sub := range subs {
			if len(sub) < 8 || bfxValString(sub[6]) != "SUCCESS" {
				if failMsg == "" && len(sub) >= 8 {
					failMsg = bfxValString(sub[6]) + " " + bfxValString(sub[7])
				}
				continue
			}
			rows, e := bfxOrderRowsFromData(sub[4])
			if e != nil || len(rows) == 0 {
				continue
			}
			so := bfx.parseOrderRow(rows[0], nil, "")
			if so == nil || so.OrderId == "" {
				continue
			}
			clientId := so.ClientId
			if len(rows[0]) > 2 {
				if orig, ok := cidToClt[bfxValInt64(rows[0][2])]; ok {
					clientId = orig
				}
			}
			res = append(res, PostOrderResult{
				ClientId: clientId,
				OrderId:  so.OrderId,
			})
		}
		if len(res) == before {
			errText := failMsg
			if errText == "" {
				errText = "all fail"
			}
			return res, errors.New(bfx.Name() + " batch order all fail! " + errText)
		}
	}
	return res, nil
}

func (bfx *Bitfinex) SpotCancelOrder(symbol string, orderId, cltId string) error {
	if orderId == "" && cltId != "" {
		o, err := bfx.findActiveSpotOrder(symbol, "", cltId)
		if err != nil {
			return err
		}
		orderId = o.OrderId
	}
	if orderId == "" {
		return errors.New(bfx.Name() + " orderId or cltId empty!")
	}
	id, err := strconv.ParseInt(orderId, 10, 64)
	if err != nil || id <= 0 {
		return errors.New(bfx.Name() + " invalid orderId! " + orderId)
	}
	payload, _ := json.Marshal(struct {
		Id int64 `json:"id"`
	}{Id: id})
	_, err = bfx.postAuthNotification("w/order/cancel", payload)
	return err
}

func (bfx *Bitfinex) SpotAmendOrder(symbol, orderId, cltId string, price, qty decimal.Decimal,
	postOnly bool) (string, error) {
	if orderId == "" && cltId == "" {
		return "", errors.New(bfx.Name() + " orderId or cltId empty!")
	}
	if price.IsZero() && qty.IsZero() {
		return "", errors.New(bfx.Name() + " price and qty both empty!")
	}
	if price.IsNegative() || qty.IsNegative() {
		return "", errors.New(bfx.Name() + " price or qty negative!")
	}
	var target *SpotOrder
	var err error
	if orderId == "" {
		target, err = bfx.findActiveSpotOrder(symbol, "", cltId)
		if err != nil {
			return "", err
		}
		orderId = target.OrderId
	} else if qty.IsPositive() {
		target, err = bfx.findActiveSpotOrder(symbol, orderId, "")
		if err != nil {
			return "", err
		}
	}
	id, err := strconv.ParseInt(orderId, 10, 64)
	if err != nil || id <= 0 {
		return "", errors.New(bfx.Name() + " invalid orderId! " + orderId)
	}
	req := struct {
		Id     int64  `json:"id"`
		Price  string `json:"price,omitempty"`
		Amount string `json:"amount,omitempty"`
		Flags  *int   `json:"flags,omitempty"`
	}{Id: id}
	if price.IsPositive() {
		req.Price = bfxPreparePrice(price)
	}
	if qty.IsPositive() {
		if target == nil {
			return "", errors.New(bfx.Name() + " order not found for amend!")
		}
		amount := qty.Abs().Round(8)
		if target.Side == "SELL" {
			amount = amount.Neg()
		}
		req.Amount = bfxPrepareAmount(amount)
		if amount.IsNegative() {
			req.Amount = "-" + req.Amount
		}
	}
	if postOnly {
		flag := bfxOrderFlagPostOnly
		req.Flags = &flag
	}
	payload, _ := json.Marshal(req)
	notif, err := bfx.postAuthNotification("w/order/update", payload)
	if err != nil {
		return "", err
	}
	rows, err := bfxOrderRowsFromData(notif.Data)
	if err != nil || len(rows) == 0 {
		return strconv.FormatInt(id, 10), nil
	}
	so := bfx.parseOrderRow(rows[0], nil, symbol)
	if so != nil && so.OrderId != "" {
		return so.OrderId, nil
	}
	return strconv.FormatInt(id, 10), nil
}

func (bfx *Bitfinex) SpotCancelOrderMultipleSupported() int { return 75 }

func (bfx *Bitfinex) SpotCancelOrderMultiple(symbol string, orderIds, cltIds []string) error {
	if len(orderIds) == 0 && len(cltIds) == 0 {
		return errors.New(bfx.Name() + " orderIds or cltIds empty!")
	}
	ids := make([]int64, 0, len(orderIds)+len(cltIds))
	seen := make(map[int64]bool, len(orderIds)+len(cltIds))
	for _, v := range orderIds {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id <= 0 {
			return errors.New(bfx.Name() + " invalid orderId! " + v)
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(cltIds) > 0 {
		ref, err := bfx.activeOrdersRef(strings.ToUpper(strings.TrimSpace(symbol)))
		if err != nil {
			return err
		}
		rows, err := bfx.getOrderRowsRaw(ref, []byte("{}"))
		if err != nil {
			return err
		}
		cidMap := make(map[int64]int64, len(rows))
		for _, row := range rows {
			if len(row) < 14 || !bfxIsExchangeOrderType(bfxValString(row[8])) {
				continue
			}
			cid := bfxValInt64(row[2])
			id := bfxValInt64(row[0])
			if cid > 0 && id > 0 {
				cidMap[cid] = id
			}
		}
		for _, cltId := range cltIds {
			cid, _ := bfxClientOrderCid(cltId)
			if id, ok := cidMap[cid]; ok && !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return errors.New(bfx.Name() + " no open order found for cltIds!")
	}
	for start := 0; start < len(ids); start += 75 {
		end := min(start+75, len(ids))
		ops := make([][]any, 0, end-start)
		for _, id := range ids[start:end] {
			ops = append(ops, []any{"oc", struct {
				Id int64 `json:"id"`
			}{Id: id}})
		}
		payload, _ := json.Marshal(struct {
			Ops [][]any `json:"ops"`
		}{Ops: ops})
		notif, err := bfx.postAuthNotification("w/order/multi", payload)
		if err != nil {
			return err
		}
		subs, err := bfxNotificationSubRows(notif.Data)
		if err != nil {
			return errors.New(bfx.Name() + " batch cancel unmarshal fail! " + err.Error())
		}
		success, failMsg := 0, ""
		for _, sub := range subs {
			if len(sub) >= 8 && bfxValString(sub[6]) == "SUCCESS" {
				success++
				continue
			}
			if failMsg == "" && len(sub) >= 8 {
				failMsg = bfxValString(sub[6]) + " " + bfxValString(sub[7])
			}
		}
		if success == 0 {
			if failMsg == "" {
				failMsg = "all fail"
			}
			return errors.New(bfx.Name() + " batch cancel all fail! " + failMsg)
		}
	}
	return nil
}

func (bfx *Bitfinex) activeOrdersRef(symbol string) (string, error) {
	if symbol == "" {
		return "r/orders", nil
	}
	exchSymbol := bfx.getSpotSymbol(symbol)
	if exchSymbol == "" {
		return "", errors.New(bfx.Name() + " unknown symbol! " + symbol)
	}
	return "r/orders/" + exchSymbol, nil
}

func (bfx *Bitfinex) historyOrdersRef(symbol string) (string, error) {
	ref, err := bfx.activeOrdersRef(symbol)
	if err != nil {
		return "", err
	}
	return ref + "/hist", nil
}

func (bfx *Bitfinex) getOrderRowsRaw(ref string, body any) ([][]jsontext.Value, error) {
	resp, err := bfx.postAuth(ref, body)
	if err != nil {
		return nil, err
	}
	var rows [][]jsontext.Value
	if err = json.Unmarshal(resp, &rows); err != nil {
		return nil, errors.New(bfx.Name() + " orders unmarshal fail! " + err.Error())
	}
	return rows, nil
}

func (bfx *Bitfinex) findActiveSpotOrder(symbol, orderId, cltId string) (*SpotOrder, error) {
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	ref, err := bfx.activeOrdersRef(symbol)
	if err != nil {
		return nil, err
	}
	rows, err := bfx.getOrderRowsRaw(ref, []byte("{}"))
	if err != nil {
		return nil, err
	}
	cid := int64(0)
	if cltId != "" {
		cid, _ = bfxClientOrderCid(cltId)
	}
	for _, row := range rows {
		if len(row) < 14 {
			continue
		}
		if !bfxIsExchangeOrderType(bfxValString(row[8])) {
			continue
		}
		if orderId != "" && strconv.FormatInt(bfxValInt64(row[0]), 10) != orderId {
			continue
		}
		if orderId == "" && cltId != "" {
			if bfxValInt64(row[2]) != cid {
				continue
			}
		}
		so := bfx.parseOrderRow(row, nil, symbol)
		if so != nil && cltId != "" {
			so.ClientId = cltId
			if !bfxOrderTerminal(so.Status) {
				bfx.rememberSpotClientId(bfxValInt64(row[2]), cltId)
			}
		}
		return so, nil
	}
	return nil, errors.New(bfx.Name() + " order not found!")
}

func (bfx *Bitfinex) SpotGetOrder(symbol, orderId, cltId string) (*SpotOrder, error) {
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	if orderId == "" && cltId == "" {
		return nil, errors.New(bfx.Name() + " orderId or cltId empty!")
	}
	refActive, err := bfx.activeOrdersRef(symbol)
	if err != nil {
		return nil, err
	}
	refHist, err := bfx.historyOrdersRef(symbol)
	if err != nil {
		return nil, err
	}
	if orderId != "" {
		id, e := strconv.ParseInt(orderId, 10, 64)
		if e != nil || id <= 0 {
			return nil, errors.New(bfx.Name() + " invalid orderId! " + orderId)
		}
		body, _ := json.Marshal(struct {
			Ids []int64 `json:"id"`
		}{Ids: []int64{id}})
		var firstErr error
		gotResp := false
		for _, ref := range []string{refActive, refHist} {
			rows, e := bfx.getOrderRowsRaw(ref, body)
			if e != nil {
				if firstErr == nil {
					firstErr = e
				}
				continue
			}
			gotResp = true
			for _, row := range rows {
				if len(row) < 14 || !bfxIsExchangeOrderType(bfxValString(row[8])) {
					continue
				}
				so := bfx.parseOrderRow(row, nil, symbol)
				if so != nil && so.OrderId == orderId {
					return so, nil
				}
			}
		}
		if !gotResp && firstErr != nil {
			return nil, firstErr
		}
		return nil, errors.New(bfx.Name() + " order not found!")
	}

	cid, _ := bfxClientOrderCid(cltId)
	var firstErr error
	gotResp := false
	for idx, ref := range []string{refActive, refHist} {
		body := []byte("{}")
		if idx == 1 {
			body = []byte(`{"limit":2500}`)
		}
		rows, e := bfx.getOrderRowsRaw(ref, body)
		if e != nil {
			if firstErr == nil {
				firstErr = e
			}
			continue
		}
		gotResp = true
		for _, row := range rows {
			if len(row) < 14 || !bfxIsExchangeOrderType(bfxValString(row[8])) {
				continue
			}
			if bfxValInt64(row[2]) != cid {
				continue
			}
			so := bfx.parseOrderRow(row, nil, symbol)
			if so != nil {
				so.ClientId = cltId
				if !bfxOrderTerminal(so.Status) {
					bfx.rememberSpotClientId(cid, cltId)
				}
				return so, nil
			}
		}
	}
	if !gotResp && firstErr != nil {
		return nil, firstErr
	}
	return nil, errors.New(bfx.Name() + " order not found!")
}

func (bfx *Bitfinex) SpotGetOpenOrders(symbol string) ([]*SpotOrder, error) {
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	ref, err := bfx.activeOrdersRef(symbol)
	if err != nil {
		return nil, err
	}
	rows, err := bfx.getOrderRowsRaw(ref, []byte("{}"))
	if err != nil {
		return nil, err
	}
	ret := make([]*SpotOrder, 0, len(rows))
	for _, row := range rows {
		if len(row) < 14 || !bfxIsExchangeOrderType(bfxValString(row[8])) {
			continue
		}
		if so := bfx.parseOrderRow(row, nil, symbol); so != nil {
			ret = append(ret, so)
		}
	}
	return ret, nil
}

func (bfx *Bitfinex) SpotGetFilledOrders(symbol string) ([]*SpotOrder, error) {
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	ref, err := bfx.historyOrdersRef(symbol)
	if err != nil {
		return nil, err
	}
	rows, err := bfx.getOrderRowsRaw(ref, []byte(`{"limit":2500}`))
	if err != nil {
		return nil, err
	}
	ret := make([]*SpotOrder, 0, len(rows))
	for _, row := range rows {
		if len(row) < 14 || !bfxIsExchangeOrderType(bfxValString(row[8])) {
			continue
		}
		if so := bfx.parseOrderRow(row, nil, symbol); so != nil {
			ret = append(ret, so)
		}
	}
	return ret, nil
}

func (bfx *Bitfinex) SpotGetTradeFee(symbol string) (SpotTradeFee, error) {
	resp, err := bfx.postAuth("r/summary", nil)
	if err != nil {
		return SpotTradeFee{}, err
	}
	var top []jsontext.Value
	if err = json.Unmarshal(resp, &top); err != nil || len(top) < 5 {
		return SpotTradeFee{}, errors.New(bfx.Name() + " summary resp invalid! " + bfxErrString(err, string(resp)))
	}
	var feeInfo [][]jsontext.Value
	if err = json.Unmarshal(top[4], &feeInfo); err != nil || len(feeInfo) < 2 ||
		len(feeInfo[0]) < 1 || len(feeInfo[1]) < 3 {
		return SpotTradeFee{}, errors.New(bfx.Name() + " summary fee info invalid!")
	}
	maker := bfxValDecimal(feeInfo[0][0])
	takerCrypto := bfxValDecimal(feeInfo[1][0])
	takerStable := bfxValDecimal(feeInfo[1][1])
	takerFiat := bfxValDecimal(feeInfo[1][2])
	quote := ""
	if rule := SpotGetExPairRule(bfx.Name(), strings.ToUpper(strings.TrimSpace(symbol))); rule != nil {
		quote = strings.ToUpper(rule.Quote)
	}
	if quote == "" {
		u := strings.ToUpper(strings.TrimSpace(symbol))
		switch {
		case strings.HasSuffix(u, "USDT"), strings.HasSuffix(u, "USDC"),
			strings.HasSuffix(u, "DAI"), strings.HasSuffix(u, "TUSD"):
			quote = "USDT"
		case strings.HasSuffix(u, "USD"), strings.HasSuffix(u, "EUR"),
			strings.HasSuffix(u, "GBP"), strings.HasSuffix(u, "JPY"):
			quote = "USD"
		default:
			quote = "CRYPTO"
		}
	}
	taker := takerCrypto
	switch quote {
	case "USDT", "USDC", "DAI", "TUSD", "USDP", "GUSD":
		taker = takerStable
	case "USD", "EUR", "GBP", "JPY", "CHF", "AUD", "CAD", "CNH", "SGD", "HKD", "TWD":
		taker = takerFiat
	}
	return SpotTradeFee{
		Maker:    maker,
		Taker:    taker,
		Discount: decimal.NewFromInt(1),
	}, nil
}

func bfxIsExchangeOrderType(orderType string) bool {
	return strings.HasPrefix(strings.ToUpper(strings.TrimSpace(orderType)), "EXCHANGE ")
}

func bfxNotificationSubRows(data jsontext.Value) ([][]jsontext.Value, error) {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || bytes.Equal(data, []byte("null")) {
		return nil, nil
	}
	var arr []jsontext.Value
	if err := json.Unmarshal(data, &arr); err != nil {
		return nil, err
	}
	ret := make([][]jsontext.Value, 0, len(arr))
	for _, v := range arr {
		var sub []jsontext.Value
		if err := json.Unmarshal(v, &sub); err != nil {
			continue
		}
		if len(sub) > 0 && sub[0].Kind() == jsontext.KindBeginArray {
			var inner []jsontext.Value
			if err := json.Unmarshal(sub[0], &inner); err == nil {
				sub = inner
			}
		}
		ret = append(ret, sub)
	}
	return ret, nil
}

func (bfx *Bitfinex) parseOrderRow(row []jsontext.Value, symbolCache map[string]string,
	forceSymbol string) *SpotOrder {
	if len(row) < 20 {
		return nil
	}
	id := bfxValInt64(row[0])
	if id <= 0 {
		return nil
	}
	symbol := forceSymbol
	exchSymbol := bfxValString(row[3])
	if symbol == "" {
		symbol = bfx.convSymbol(symbolCache, exchSymbol)
	} else if symbolCache != nil && exchSymbol != "" {
		symbolCache[exchSymbol] = symbol
	}
	amount := bfxValDecimal(row[6])
	amountOrig := bfxValDecimal(row[7])
	sideAmt := amountOrig
	if sideAmt.IsZero() {
		sideAmt = amount
	}
	qty := amountOrig.Abs()
	if qty.IsZero() {
		qty = amount.Abs()
	}
	orderTypeRaw := bfxValString(row[8])
	statusRaw := bfxValString(row[13])
	status := bfxToStdOrderStatus(statusRaw)
	price := bfxValDecimal(row[16])
	avgPrice := bfxValDecimal(row[17])
	filledQty := bfxOrderExecutedQty(qty, amount, status)
	filledAmt := decimal.Zero
	if filledQty.IsPositive() {
		if avgPrice.IsPositive() {
			filledAmt = filledQty.Mul(avgPrice)
		} else if price.IsPositive() {
			filledAmt = filledQty.Mul(price)
		}
	}
	cid := bfxValInt64(row[2])
	clientId := ""
	if len(row) > 31 && row[31].Kind() == jsontext.KindBeginObject {
		meta := struct {
			CltId string `json:"cex_clt_id"`
		}{}
		if err := json.Unmarshal(row[31], &meta); err == nil {
			clientId = meta.CltId
		}
	}
	if clientId == "" {
		if local := bfx.getSpotClientId(cid); local != "" {
			clientId = local
		} else if cid > 0 {
			clientId = strconv.FormatInt(cid, 10)
		}
	}
	terminal := bfxOrderTerminal(status)
	if !terminal && cid > 0 && clientId != "" && clientId != strconv.FormatInt(cid, 10) {
		bfx.rememberSpotClientId(cid, clientId)
	}
	if terminal {
		bfx.popSpotClientId(cid)
	}
	return &SpotOrder{
		Symbol:      symbol,
		OrderId:     strconv.FormatInt(id, 10),
		ClientId:    clientId,
		Price:       price,
		Qty:         qty,
		FilledQty:   filledQty,
		FilledAmt:   filledAmt,
		AvgPrice:    avgPrice,
		Status:      status,
		Type:        bfxToStdOrderType(orderTypeRaw),
		TimeInForce: bfxToStdTimeInForce(orderTypeRaw),
		Side:        bfxOrderSideFromAmount(sideAmt),
		CTime:       bfxValInt64(row[4]),
		UTime:       bfxValInt64(row[5]),
	}
}
