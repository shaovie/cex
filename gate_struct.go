package cex

import (
	"github.com/shopspring/decimal"
)

type GateSpotOrderBook struct {
	Symbol string               `json:"s,omitempty"`
	Time   int64                `json:"t,omitempty"`
	Bids   [][2]decimal.Decimal `json:"bids,omitempty"`
	Asks   [][2]decimal.Decimal `json:"asks,omitempty"`
}

type GateSpotDepth struct {
	Symbol   string      `json:"s"`
	Time     int64       `json:"t"`
	Full     bool        `json:"full"`
	FirstSeq int64       `json:"U"`
	Seq      int64       `json:"u"`
	Bids     [][2]string `json:"b"`
	Asks     [][2]string `json:"a"`
}

type GateContractOrderBookTick struct {
	Price decimal.Decimal `json:"p"`
	Size  decimal.Decimal `json:"s"`
}
type GateContractOrderBook struct {
	Symbol string                      `json:"contract,omitempty"`
	Time   int64                       `json:"t,omitempty"`
	Bids   []GateContractOrderBookTick `json:"bids,omitempty"`
	Asks   []GateContractOrderBookTick `json:"asks,omitempty"`
}
type GateWsSpotPubMsg struct {
	Channel string    `json:"channel,omitempty"`
	Event   string    `json:"event,omitempty"`
	Data    WsRawJSON `json:"result,omitempty"`
}

func (v *GateWsSpotPubMsg) reset() {
	v.Channel = ""
	v.Event = ""
	v.Data = nil
}

type GateSpotBBO struct {
	Symbol   string `json:"s"`
	BidPrice string `json:"b"`
	BidQty   string `json:"B"`
	AskPrice string `json:"a"`
	AskQty   string `json:"A"`
	Time     int64  `json:"t"`
}

type GateWsContractPubMsg struct {
	Channel string    `json:"channel,omitempty"`
	Event   string    `json:"event,omitempty"`
	Data    WsRawJSON `json:"result,omitempty"`
}
type GateSpot24hTicker struct {
	Symbol      string          `json:"currency_pair"`
	Last        decimal.Decimal `json:"last"`
	Volume      decimal.Decimal `json:"base_volume"`
	QuoteVolume decimal.Decimal `json:"quote_volume"`
}
type GateContract24hTicker struct {
	Symbol      string          `json:"contract"`
	Last        decimal.Decimal `json:"last"`
	Volume      decimal.Decimal `json:"volume_24h_base"`
	QuoteVolume decimal.Decimal `json:"volume_24h_quote"`
}
type GateFundingRate struct {
	Name     string          `json:"name"`
	NextTime int64           `json:"funding_next_apply,omitempty"`
	Fr       decimal.Decimal `json:"funding_rate"`
	Offline  bool            `json:"in_delisting,omitempty"` // 下线过渡期
}
