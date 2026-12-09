package cex

import "github.com/shopspring/decimal"

type CaexWsDepthMsg struct {
	Event  string        `json:"event"`
	Topic  string        `json:"topic"`
	Symbol string        `json:"symbol"`
	Data   []CaexWsDepth `json:"data"`
}

type CaexWsDepth struct {
	Symbol  string               `json:"s"`
	Time    int64                `json:"t"`
	Version decimal.Decimal      `json:"v"`
	Bids    [][2]decimal.Decimal `json:"b"`
	Asks    [][2]decimal.Decimal `json:"a"`
}

type CaexWsTradeMsg struct {
	Event  string        `json:"event"`
	Topic  string        `json:"topic"`
	Symbol string        `json:"symbol"`
	Data   []CaexWsTrade `json:"data"`
}

type CaexWsTrade struct {
	Symbol  string          `json:"s"`
	TradeId decimal.Decimal `json:"v"`
	Time    int64           `json:"t"`
	Price   decimal.Decimal `json:"p"`
	Qty     decimal.Decimal `json:"q"`
	IsMaker bool            `json:"m"`
}

type CaexWsTickerMsg struct {
	Event  string         `json:"event"`
	Topic  string         `json:"topic"`
	Symbol string         `json:"symbol"`
	Data   []CaexWsTicker `json:"data"`
}

type CaexWsTicker struct {
	Time        int64           `json:"t"`
	Symbol      string          `json:"s"`
	Last        decimal.Decimal `json:"c"`
	Volume      decimal.Decimal `json:"v"`
	QuoteVolume decimal.Decimal `json:"qv"`
}

type CaexWsHeartbeat struct {
	Ping      int64  `json:"ping,omitempty"`
	Pong      int64  `json:"pong,omitempty"`
	ChannelId string `json:"channelId,omitempty"`
}

type CaexWsPrivateMsg struct {
	EventType       string                 `json:"e"`
	EventTime       int64                  `json:"E"`
	Balances        []CaexWsPrivateBalance `json:"B"`
	ExecutionReport CaexWsExecutionReport  `json:"executionReport"`
	TicketInfo      CaexWsTicketInfo       `json:"ticketInfo"`
}

type CaexWsPrivateBalance struct {
	Asset  string          `json:"a"`
	Free   decimal.Decimal `json:"f"`
	Locked decimal.Decimal `json:"l"`
}

type CaexWsExecutionReport struct {
	EventTime       int64           `json:"E"`
	Symbol          string          `json:"s"`
	ClientOrderId   string          `json:"c"`
	Side            string          `json:"S"`
	OrderType       string          `json:"o"`
	TimeInForce     string          `json:"f"`
	Qty             decimal.Decimal `json:"q"`
	Price           decimal.Decimal `json:"p"`
	Status          string          `json:"X"`
	ExecType        string          `json:"x"`
	OrderId         jsonNumber      `json:"i"`
	LastFilledQty   decimal.Decimal `json:"l"`
	FilledQty       decimal.Decimal `json:"z"`
	FilledAmt       decimal.Decimal `json:"Z"`
	LastFilledPrice decimal.Decimal `json:"L"`
	AvgPrice        decimal.Decimal `json:"V"`
	MatchOrderId    jsonNumber      `json:"d"`
	Commission      decimal.Decimal `json:"n"`
	CommissionAsset string          `json:"N"`
	IsMaker         bool            `json:"m"`
	OrderTime       int64           `json:"O"`
	TradeTime       int64           `json:"T"`
}

type CaexWsTicketInfo struct {
	TradeId       string          `json:"T"`
	OrderType     string          `json:"o"`
	ClientOrderId string          `json:"c"`
	OrderId       jsonNumber      `json:"orderId"`
	AccountId     jsonNumber      `json:"a"`
	Time          int64           `json:"t"`
	Price         decimal.Decimal `json:"p"`
	Qty           decimal.Decimal `json:"q"`
	IsMaker       bool            `json:"m"`
	Side          string          `json:"S"`
}
