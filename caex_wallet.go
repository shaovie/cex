package cex

import (
	"encoding/json/v2"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

func (ca *Caex) getChainTypeList(symbol string) ([]string, error) {
	params := "coinId=" + symbol
	_, resp, err := ca.getSigned("/api/v1/account/chainType", params)
	if err != nil {
		return nil, errors.New(ca.Name() + " net error! " + err.Error())
	}
	if len(resp) == 0 || resp[0] != '[' {
		return nil, ca.handleExceptionResp("getChainTypeList", resp)
	}
	ret := []struct {
		Code          jsonNumber `json:"code"`
		Msg           string     `json:"msg"`
		CoinId        string     `json:"coinId"`
		CoinName      string     `json:"coinName"`
		ChainTypeList []string   `json:"chainTypeList"`
	}{}
	if err = json.Unmarshal(resp, &ret); err != nil {
		return nil, errors.New(ca.Name() + " unmarshal fail! " + err.Error())
	}
	if len(ret) == 0 {
		return nil, ca.handleExceptionResp("getChainTypeList", resp)
	}
	return ret[0].ChainTypeList, nil
}
func (ca *Caex) GetDepositAddress(symbol, network string) ([]DepositAddress, error) {
	chains := []string{network}
	if network == "" {
		var err error
		chains, err = ca.getChainTypeList(symbol)
		if err != nil {
			return nil, err
		}
	}
	daL := make([]DepositAddress, 0, len(chains))
	for _, chain := range chains {
		params := "coin=" + symbol + "&chainType=" + chain
		_, resp, err := ca.getSigned("/api/v1/account/deposit/address", params)
		if err != nil {
			return nil, errors.New(ca.Name() + " net error! " + err.Error())
		}
		ret := struct {
			Code       jsonNumber `json:"code"`
			Msg        string     `json:"msg"`
			CanDeposit bool       `json:"canDeposit"`
			Address    string     `json:"address"`
			AddressExt string     `json:"addressExt"`
		}{}
		if err = json.Unmarshal(resp, &ret); err != nil {
			return nil, errors.New(ca.Name() + " unmarshal fail! " + err.Error())
		}
		if ret.Address == "" {
			return nil, ca.handleExceptionResp("GetDepositAddress", resp)
		}
		daL = append(daL, DepositAddress{
			Network: chain,
			Addr:    ret.Address,
			Memo:    ret.AddressExt,
		})
	}
	return daL, nil
}
func (ca *Caex) GetDepositHistory(symbol string) ([]DepositResult, error) {
	params := "limit=100"
	_, resp, err := ca.getSigned("/api/v1/account/depositOrders", params)
	if err != nil {
		return nil, errors.New(ca.Name() + " net error! " + err.Error())
	}
	if len(resp) == 0 || resp[0] != '[' {
		return nil, ca.handleExceptionResp("GetDepositHistory", resp)
	}
	ret := []struct {
		Time       string          `json:"time"`
		Id         string          `json:"depositOrderId"`
		Coin       string          `json:"coin"`
		CoinName   string          `json:"coinName"`
		Quantity   decimal.Decimal `json:"quantity"`
		Status     int             `json:"status"`
		StatusCode string          `json:"statusCode"`
		TxId       string          `json:"txId"`
	}{}
	if err = json.Unmarshal(resp, &ret); err != nil {
		return nil, errors.New(ca.Name() + " unmarshal fail! " + err.Error())
	}
	res := make([]DepositResult, 0, len(ret))
	for _, v := range ret {
		if symbol != "" && !strings.EqualFold(v.Coin, symbol) {
			continue
		}
		status := v.Status
		if status == 0 {
			status, _ = strconv.Atoi(v.StatusCode)
		}
		ctime, _ := strconv.ParseInt(v.Time, 10, 64)
		res = append(res, DepositResult{
			DId:    v.Id,
			Symbol: v.Coin,
			Status: ca.toStdDepositStatus(status),
			Txid:   v.TxId,
			Qty:    v.Quantity,
			CTime:  ctime,
		})
	}
	return res, nil
}
func (ca *Caex) Withdrawal(symbol, addr, memo, chain string, qty decimal.Decimal) (*WithdrawReturn, error) {
	if chain == "" {
		return nil, errors.New(ca.Name() + " withdrawal chain empty!")
	}
	clientId := "WC" + strconv.FormatInt(time.Now().UnixNano(), 10)
	params := "coin=" + symbol +
		"&address=" + addr +
		"&quantity=" + qty.String() +
		"&platform=" + chain +
		"&clientOrderId=" + clientId +
		"&chainType=" + chain
	if memo != "" {
		params += "&memo=" + memo
	}
	_, resp, err := ca.postSigned("/api/v1/account/withdraw", params)
	if err != nil {
		return nil, errors.New(ca.Name() + " net error! " + err.Error())
	}
	ret := struct {
		Code          jsonNumber `json:"code"`
		Msg           string     `json:"msg"`
		Success       bool       `json:"success"`
		Id            string     `json:"id"`
		OrderId       string     `json:"orderId"`
		ClientOrderId string     `json:"clientOrderId"`
	}{}
	if err = json.Unmarshal(resp, &ret); err != nil {
		return nil, errors.New(ca.Name() + " unmarshal fail! " + err.Error())
	}
	if !ret.Success {
		return nil, ca.handleExceptionResp("Withdrawal", resp)
	}
	wid := ret.Id
	if wid == "" {
		wid = ret.OrderId
	}
	if ret.OrderId != "" {
		wid = ret.OrderId
	}
	return &WithdrawReturn{
		WId:    wid,
		Symbol: symbol,
	}, nil
}
func (ca *Caex) GetWithdrawalHistory(symbol string) ([]WithdrawResult, error) {
	params := "limit=100"
	if symbol != "" {
		params += "&coin=" + symbol
	}
	_, resp, err := ca.getSigned("/api/v1/account/withdrawOrders", params)
	if err != nil {
		return nil, errors.New(ca.Name() + " net error! " + err.Error())
	}
	if len(resp) == 0 || resp[0] != '[' {
		return nil, ca.handleExceptionResp("GetWithdrawalHistory", resp)
	}
	ret := []struct {
		Time           string          `json:"time"`
		Id             string          `json:"id"`
		Coin           string          `json:"coin"`
		CoinId         string          `json:"coinId"`
		Quantity       decimal.Decimal `json:"quantity"`
		ArriveQuantity decimal.Decimal `json:"arriveQuantity"`
		Status         string          `json:"status"`
		TxId           string          `json:"txId"`
		Fee            decimal.Decimal `json:"fee"`
	}{}
	if err = json.Unmarshal(resp, &ret); err != nil {
		return nil, errors.New(ca.Name() + " unmarshal fail! " + err.Error())
	}
	res := make([]WithdrawResult, 0, len(ret))
	for _, v := range ret {
		coin := v.Coin
		if coin == "" {
			coin = v.CoinId
		}
		ctime, _ := strconv.ParseInt(v.Time, 10, 64)
		qty := v.ArriveQuantity
		if qty.IsZero() {
			qty = v.Quantity
		}
		res = append(res, WithdrawResult{
			WId:      v.Id,
			Symbol:   coin,
			Status:   ca.toStdWithdrawStatus(v.Status),
			Txid:     v.TxId,
			Qty:      qty,
			Fee:      v.Fee,
			CTime:    ctime,
			DoneTime: ctime,
		})
	}
	return res, nil
}
func (ca *Caex) GetWalletAllAssetInfo() (map[string]*WalletAssetInfo, error) {
	_, resp, err := ca.Get(caexEndpoint+"/api/v1/coinInfo", caexApiDeadline, nil)
	if err != nil {
		return nil, errors.New(ca.Name() + " net error! " + err.Error())
	}
	if len(resp) == 0 || resp[0] != '[' {
		return nil, ca.handleExceptionResp("GetWalletAllAssetInfo", resp)
	}
	type chainInfo struct {
		Network          string          `json:"network"`
		NetWork          string          `json:"netWork"`
		ChainType        string          `json:"chainType"`
		DepositEnable    bool            `json:"depositEnable"`
		DepositDisabled  bool            `json:"depositDisabled"`
		WithdrawEnable   bool            `json:"withdrawEnable"`
		WithdrawDisabled bool            `json:"withdrawDisabled"`
		WithdrawFee      decimal.Decimal `json:"withdrawFee"`
		WithdrawMin      decimal.Decimal `json:"withdrawMin"`
		DepositMin       decimal.Decimal `json:"depositMin"`
		WithdrawMultiple decimal.Decimal `json:"withdrawIntegerMultiple"`
	}
	ret := []struct {
		Coin        string      `json:"coin"`
		CoinId      string      `json:"coinId"`
		Chains      []chainInfo `json:"chains"`
		NetworkList []chainInfo `json:"networkList"`
	}{}
	if err = json.Unmarshal(resp, &ret); err != nil {
		return nil, errors.New(ca.Name() + " unmarshal fail! " + err.Error())
	}
	all := make(map[string]*WalletAssetInfo, len(ret))
	for _, v := range ret {
		coin := v.Coin
		if coin == "" {
			coin = v.CoinId
		}
		chains := v.Chains
		if len(chains) == 0 {
			chains = v.NetworkList
		}
		if coin == "" || len(chains) == 0 {
			continue
		}
		info := &WalletAssetInfo{
			Symbol:            coin,
			IsTransferEnabled: true,
			BindNetworks:      make(map[string]*WalletAssetBindNetworkInfo, len(chains)),
		}
		for _, chain := range chains {
			network := chain.Network
			if network == "" {
				network = chain.NetWork
			}
			if network == "" {
				network = chain.ChainType
			}
			info.BindNetworks[network] = &WalletAssetBindNetworkInfo{
				IsDepositEnabled:        chain.DepositEnable && !chain.DepositDisabled,
				IsWithdrawalEnabled:     chain.WithdrawEnable && !chain.WithdrawDisabled,
				WithdrawFee:             chain.WithdrawFee,
				MinWithdrawalAmount:     chain.WithdrawMin,
				MinDepositAmount:        chain.DepositMin,
				WithdrawIntegerMultiple: chain.WithdrawMultiple,
			}
		}
		all[coin] = info
	}
	return all, nil
}

type caexAccountType struct {
	AccountId    jsonNumber `json:"accountId"`
	AccountLabel string     `json:"accountLabel"`
	AccountType  int        `json:"accountType"`
	AccountIndex int        `json:"accountIndex"`
}

func (ca *Caex) getAccountTypeList() ([]caexAccountType, error) {
	_, resp, err := ca.getSigned("/api/v1/account/type", "")
	if err != nil {
		return nil, errors.New(ca.Name() + " net error! " + err.Error())
	}
	if len(resp) == 0 || resp[0] != '[' {
		return nil, ca.handleExceptionResp("getAccountTypeList", resp)
	}
	ret := []caexAccountType{}
	if err = json.Unmarshal(resp, &ret); err != nil {
		return nil, errors.New(ca.Name() + " unmarshal fail! " + err.Error())
	}
	if len(ret) == 0 {
		return nil, ca.handleExceptionResp("getAccountTypeList", resp)
	}
	return ret, nil
}
func (ca *Caex) resolveAccountId(typ string) (string, error) {
	if _, err := strconv.ParseInt(typ, 10, 64); err == nil {
		return typ, nil
	}
	ret, err := ca.getAccountTypeList()
	if err != nil {
		return "", err
	}
	match := func(label string) bool {
		label = strings.ToUpper(label)
		if typ == "SPOT" || typ == "UNIFIED" || typ == "MARGIN" {
			return strings.Contains(label, "SPOT") || strings.Contains(label, "TRADING") ||
				strings.Contains(label, "MAIN")
		}
		if typ == "UM_FUTURE" || typ == "CM_FUTURE" || typ == "FUTURES" {
			return strings.Contains(label, "FUTURE") || strings.Contains(label, "CONTRACT") ||
				strings.Contains(label, "DERIVATIVE")
		}
		if typ == "FUNDING" {
			return strings.Contains(label, "FUNDING") || strings.Contains(label, "EARN")
		}
		return false
	}
	for _, v := range ret {
		if match(v.AccountLabel) && v.AccountId.String() != "" {
			return v.AccountId.String(), nil
		}
	}
	return "", errors.New(ca.Name() + " account type not found! " + typ)
}
func (ca *Caex) Transfer(symbol, from, to, typ, subAccount string, qty decimal.Decimal) error {
	if !qty.IsPositive() {
		return errors.New(ca.Name() + " transfer qty <= 0. =" + qty.String())
	}
	var fromAccountId, toAccountId string
	var err error
	if typ == "MASTER_TO_SUB" {
		if subAccount == "" {
			return errors.New(ca.Name() + " transfer subAccount empty!")
		}
		fromAccountId, err = ca.resolveAccountId(from)
		toAccountId = subAccount
	} else if typ == "SUB_TO_MASTER" {
		if subAccount == "" {
			return errors.New(ca.Name() + " transfer subAccount empty!")
		}
		fromAccountId = subAccount
		toAccountId, err = ca.resolveAccountId(to)
	} else if typ == "NORMAL" {
		fromAccountId, err = ca.resolveAccountId(from)
		if err == nil {
			toAccountId, err = ca.resolveAccountId(to)
		}
	} else {
		return errors.New(ca.Name() + " transfer not support type! " + typ)
	}
	if err != nil {
		return err
	}
	clientId := "WC" + strconv.FormatInt(time.Now().UnixNano(), 10)
	params := "fromAccountId=" + fromAccountId +
		"&toAccountId=" + toAccountId +
		"&coin=" + symbol +
		"&quantity=" + qty.String() +
		"&clientOrderId=" + clientId
	_, resp, err := ca.postSigned("/api/v1/account/assetTransfer", params)
	if err != nil {
		return errors.New(ca.Name() + " net error! " + err.Error())
	}
	ret := struct {
		Code    jsonNumber `json:"code"`
		Msg     string     `json:"msg"`
		Success bool       `json:"success"`
		OrderId string     `json:"orderId"`
	}{}
	if err = json.Unmarshal(resp, &ret); err != nil {
		return errors.New(ca.Name() + " unmarshal fail! " + err.Error())
	}
	if !ret.Success || ret.OrderId == "" {
		return ca.handleExceptionResp("Transfer", resp)
	}
	return nil
}
