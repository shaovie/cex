package cex

type BitfinexWsEvent struct {
	Event    string `json:"event"`
	Channel  string `json:"channel"`
	ChanId   int64  `json:"chanId"`
	Symbol   string `json:"symbol"`
	Pair     string `json:"pair"`
	Prec     string `json:"prec"`
	Freq     string `json:"freq"`
	Len      string `json:"len"`
	SubId    string `json:"subId"`
	Status   string `json:"status"`
	Code     int    `json:"code"`
	Msg      string `json:"msg"`
	Cid      int64  `json:"cid"`
	Version  int    `json:"version"`
	ServerId string `json:"serverId"`
}

func (v *BitfinexWsEvent) reset() {
	v.Event = ""
	v.Channel = ""
	v.ChanId = 0
	v.Symbol = ""
	v.Pair = ""
	v.Prec = ""
	v.Freq = ""
	v.Len = ""
	v.SubId = ""
	v.Status = ""
	v.Code = 0
	v.Msg = ""
	v.Cid = 0
	v.Version = 0
	v.ServerId = ""
}
