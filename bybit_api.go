package cex

import (
	"encoding/json/v2"
	"errors"
)

type BybitApiLimit struct {
	Uids    string `json:"uids"`
	BizType string `json:"bizType"`
	Rate    int    `json:"rate"`
}

type BybitApiLimitResult struct {
	Uids    string `json:"uids"`
	BizType string `json:"bizType"`
	Rate    int    `json:"rate"`
	Success bool   `json:"success"`
	Msg     string `json:"msg"`
}

func (bb *Bybit) SetApiLimit(list []BybitApiLimit) ([]BybitApiLimitResult, error) {
	body, err := json.Marshal(struct {
		List []BybitApiLimit `json:"list"`
	}{List: list})
	if err != nil {
		return nil, errors.New(bb.Name() + " marshal error! " + err.Error())
	}
	_, resp, err := bb.Post(bbUniEndpoint+"/v5/apilimit/set", body, bbApiDeadline,
		bb.buildHeaders("", string(body)))
	if err != nil {
		return nil, errors.New(bb.Name() + " net error! " + err.Error())
	}
	recv := struct {
		Code   int    `json:"retCode"`
		Msg    string `json:"retMsg"`
		Result struct {
			List []BybitApiLimitResult `json:"result"`
		} `json:"result"`
	}{}
	if err = json.Unmarshal(resp, &recv); err != nil {
		return nil, errors.New(bb.Name() + " unmarshal error! " + err.Error())
	}
	if recv.Code != 0 {
		return nil, errors.New(bb.Name() + ": " + recv.Msg)
	}
	return recv.Result.List, nil
}
