package cex

import (
	"github.com/shopspring/decimal"
)

type BigoneSpotBBO struct {
	BookTicker struct {
		Symbol   string `json:"market"`
		BidPrice string `json:"bidPrice"`
		BidQty   string `json:"bidAmount"`
		AskPrice string `json:"askPrice"`
		AskQty   string `json:"askAmount"`
		ChangeId string `json:"changeId"`
	} `json:"bookTicker"`
}

func (v *BigoneSpotBBO) reset() {
	v.BookTicker.Symbol = ""
	v.BookTicker.BidPrice = ""
	v.BookTicker.BidQty = ""
	v.BookTicker.AskPrice = ""
	v.BookTicker.AskQty = ""
	v.BookTicker.ChangeId = ""
}

type BigoneSpotWsPubMsg struct {
	Err struct {
		Code int    `json:"code"`
		Msg  string `json:"message"`
	} `json:"error"`

	DepthSnap   WsRawJSON `json:"depthSnapshot"`
	DepthUpdate WsRawJSON `json:"depthUpdate"`
	BBOSnap     WsRawJSON `json:"bookTickerSnapshot"`
	BBOUpdate   WsRawJSON `json:"bookTickerUpdate"`
	TradeSnap   WsRawJSON `json:"tradesSnapshot"`
	TradeUpdate WsRawJSON `json:"tradeUpdate"`
}

type BigoneSpotWsOrder struct {
	Symbol    string          `json:"market,omitempty"`
	OrderId   string          `json:"id,omitempty"`
	ClientId  string          `json:"clientOrderId,omitempty"`
	Price     decimal.Decimal `json:"price"`
	Qty       decimal.Decimal `json:"amount"`
	FilledQty decimal.Decimal `json:"filledAmount"`
	AvgPrice  decimal.Decimal `json:"avgDealPrice"`
	Status    string          `json:"state,omitempty"`
	Type      string          `json:"type,omitempty"`
	Side      string          `json:"side,omitempty"`
	FeeQty    decimal.Decimal `json:"filledFees"`
	Time      string          `json:"createdAt,omitempty"`
	UTime     string          `json:"updatedAt,omitempty"`
}

type BigoneSpotWsOrderMsg struct {
	Order BigoneSpotWsOrder `json:"order"`
}

type BigoneSpotWsAccountUpdate struct {
	Account struct {
		Symbol  string          `json:"asset"`
		Balance decimal.Decimal `json:"balance"`
		Locked  decimal.Decimal `json:"lockedBalance"`
	} `json:"account"`
}

func (v *BigoneSpotWsPubMsg) reset() {
	v.Err.Code = 0
	v.Err.Msg = ""
	v.DepthSnap = nil
	v.DepthUpdate = nil
	v.BBOSnap = nil
	v.BBOUpdate = nil
	v.TradeSnap = nil
	v.TradeUpdate = nil
}

type BigoneSpotOrderBookItem struct {
	Price decimal.Decimal `json:"price"`
	Qty   string          `json:"amount"`
}
type BigoneSpotOrderBookDepth struct {
	Symbol string                    `json:"market"`
	Bids   []BigoneSpotOrderBookItem `json:"bids"`
	Asks   []BigoneSpotOrderBookItem `json:"asks"`
}
type BigoneSpotOrderBook struct {
	Depth    BigoneSpotOrderBookDepth `json:"depth"`
	ChangeId string                   `json:"changeId,omitempty"`
	PrevId   string                   `json:"prevId,omitempty"`
}
type BigoneSpotWsPrivMsg struct {
	Err struct {
		Code int    `json:"code"`
		Msg  string `json:"message"`
	} `json:"error"`

	OrderUpdate   WsRawJSON `json:"orderUpdate"`
	AccountSnap   WsRawJSON `json:"accountsSnapshot"`
	AccountUpdate WsRawJSON `json:"accountUpdate"`
}

func (v *BigoneSpotWsPrivMsg) reset() {
	v.Err.Code = 0
	v.Err.Msg = ""
	v.OrderUpdate = nil
	v.AccountSnap = nil
	v.AccountUpdate = nil
}
