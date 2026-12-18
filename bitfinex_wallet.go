package cex

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"strconv"
	"strings"

	"github.com/shopspring/decimal"
)

type bfxWallet struct {
	Type     string
	Currency string
	Balance  decimal.Decimal
	Avail    decimal.Decimal
}

func (bfx *Bitfinex) getWallets() ([]bfxWallet, error) {
	resp, err := bfx.postAuth("r/wallets", nil)
	if err != nil {
		return nil, err
	}
	var rows [][]jsontext.Value
	if err = json.Unmarshal(resp, &rows); err != nil {
		return nil, errors.New(bfx.Name() + " wallets unmarshal fail! " + err.Error())
	}
	wallets := make([]bfxWallet, 0, len(rows))
	for _, row := range rows {
		if len(row) < 5 {
			continue
		}
		balance := bfxValDecimal(row[2])
		avail := bfxValDecimal(row[4])
		if bfxValString(row[4]) == "" {
			avail = balance
		}
		wallets = append(wallets, bfxWallet{
			Type:     strings.ToLower(bfxValString(row[0])),
			Currency: strings.ToUpper(bfxValString(row[1])),
			Balance:  balance,
			Avail:    avail,
		})
	}
	return wallets, nil
}

func (bfx *Bitfinex) FundingGetAllAssets() (map[string]*FundingAsset, error) {
	wallets, err := bfx.getWallets()
	if err != nil {
		return nil, err
	}
	ret := make(map[string]*FundingAsset)
	for _, w := range wallets {
		if w.Type != "funding" || w.Balance.IsZero() {
			continue
		}
		symbol := bfxCurrencyToStd(w.Currency)
		locked := w.Balance.Sub(w.Avail)
		if locked.IsNegative() {
			locked = decimal.Zero
		}
		ret[symbol] = &FundingAsset{
			Symbol: symbol,
			Total:  w.Balance,
			Avail:  w.Avail,
			Locked: locked,
		}
	}
	return ret, nil
}

func (bfx *Bitfinex) FundingGetAsset(symbol string) (FundingAsset, error) {
	var ret FundingAsset
	wallets, err := bfx.getWallets()
	if err != nil {
		return ret, err
	}
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	wantCode := bfxStdToCurrency(symbol)
	for _, w := range wallets {
		if w.Type != "funding" {
			continue
		}
		if w.Currency != wantCode && bfxCurrencyToStd(w.Currency) != symbol {
			continue
		}
		locked := w.Balance.Sub(w.Avail)
		if locked.IsNegative() {
			locked = decimal.Zero
		}
		ret = FundingAsset{
			Symbol: symbol,
			Total:  w.Balance,
			Avail:  w.Avail,
			Locked: locked,
		}
		return ret, nil
	}
	return ret, nil
}

func bfxWalletName(v string) (string, bool) {
	switch strings.ToUpper(strings.TrimSpace(v)) {
	case "", "SPOT", "EXCHANGE":
		return "exchange", true
	case "FUNDING":
		return "funding", true
	case "MARGIN":
		return "margin", true
	}
	return "", false
}

func (bfx *Bitfinex) Transfer(symbol, from, to, typ, subAccount string, qty decimal.Decimal) error {
	if !qty.IsPositive() {
		return errors.New(bfx.Name() + " transfer qty <= 0! " + qty.String())
	}
	fromS, ok := bfxWalletName(from)
	if !ok {
		return errors.New(bfx.Name() + " transfer unsupported from wallet! " + from)
	}
	toS, ok := bfxWalletName(to)
	if !ok {
		return errors.New(bfx.Name() + " transfer unsupported to wallet! " + to)
	}
	typ = strings.ToUpper(strings.TrimSpace(typ))
	switch typ {
	case "", "NORMAL":
	case "MASTER_TO_SUB", "SUB_TO_MASTER":
		if subAccount == "" {
			return errors.New(bfx.Name() + " transfer subAccount empty!")
		}
	default:
		return errors.New(bfx.Name() + " transfer unsupported type! " + typ)
	}
	req := struct {
		From      string `json:"from"`
		To        string `json:"to"`
		Currency  string `json:"currency"`
		Amount    string `json:"amount"`
		EmailDst  string `json:"email_dst,omitempty"`
		UserIdDst *int64 `json:"user_id_dst,omitempty"`
	}{
		From:     fromS,
		To:       toS,
		Currency: bfxStdToCurrency(symbol),
		Amount:   qty.String(),
	}
	if subAccount != "" {
		if id, err := strconv.ParseInt(subAccount, 10, 64); err == nil && id > 0 {
			req.UserIdDst = &id
		} else {
			req.EmailDst = subAccount
		}
	}
	payload, _ := json.Marshal(req)
	_, err := bfx.postAuthNotification("w/transfer", payload)
	return err
}

func (bfx *Bitfinex) getTxMethods() (map[string][]string, error) {
	link := bfxPubEndpoint + "/conf/pub:map:tx:method"
	_, resp, err := bfx.Get(link, bfxApiDeadline, nil)
	if err != nil {
		return nil, errors.New(bfx.Name() + " net error! " + err.Error())
	}
	if e := bfxRespError(resp); e != nil {
		return nil, errors.New(bfx.Name() + " " + e.Error())
	}
	var top []jsontext.Value
	if err = json.Unmarshal(resp, &top); err != nil || len(top) == 0 {
		return nil, errors.New(bfx.Name() + " tx methods unmarshal fail! " + bfxErrString(err, string(resp)))
	}
	var rows [][]jsontext.Value
	if err = json.Unmarshal(top[0], &rows); err != nil {
		return nil, errors.New(bfx.Name() + " tx methods unmarshal fail! " + err.Error())
	}
	methods := make(map[string][]string, len(rows))
	for _, row := range rows {
		if len(row) < 2 {
			continue
		}
		method := strings.ToUpper(bfxValString(row[0]))
		var codes []string
		if err = json.Unmarshal(row[1], &codes); err != nil {
			continue
		}
		if method != "" {
			methods[method] = codes
		}
	}
	return methods, nil
}

func bfxNormalizeNetwork(v string) string {
	v = strings.ToUpper(strings.TrimSpace(v))
	repl := strings.NewReplacer("-", "", "_", "", " ", "")
	return repl.Replace(v)
}

func bfxNetworkAlias(symbol, network string) string {
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	network = bfxNormalizeNetwork(network)
	switch symbol {
	case "USDT":
		switch network {
		case "ERC20", "ETH", "ETHEREUM", "ER20":
			return "TETHERUSE"
		case "TRC20", "TRON", "TRX":
			return "TETHERUSX"
		case "SOL", "SOLANA":
			return "TETHERUSDTSOL"
		case "AVAX", "AVALANCHE", "AVAXC":
			return "TETHERUSDTAVAX"
		case "DOT", "POLKADOT":
			return "TETHERUSDTDOT"
		case "EOS":
			return "TETHERUSS"
		case "NEAR":
			return "TETHERUSDTNEAR"
		case "XTZ", "TEZOS":
			return "TETHERUSDTXTZ"
		case "KAVA":
			return "TETHERUSDTKAVA"
		case "CELO":
			return "TETHERUSDTCELO"
		case "TON", "TONCOIN":
			return "TETHERUSDTTON"
		case "APT", "APTOS":
			return "TETHERUSDTAPT"
		case "KAIA":
			return "TETHERUSDTKAIA"
		case "LIQUID", "L":
			return "TETHERUSL"
		case "OMNI":
			return "TETHERUSO"
		}
	case "USDC":
		if network == "ERC20" || network == "ETH" || network == "ETHEREUM" || network == "ER20" {
			return "UDC"
		}
	case "BTC":
		if network == "BTC" || network == "BITCOIN" || network == "NATIVE" {
			return "BITCOIN"
		}
	case "ETH":
		if network == "ETH" || network == "ETHEREUM" || network == "ERC20" || network == "ER20" {
			return "ETHEREUM"
		}
	case "LTC":
		if network == "LTC" || network == "LITECOIN" {
			return "LITECOIN"
		}
	case "XRP":
		if network == "XRP" || network == "RIPPLE" {
			return "RIPPLE"
		}
	case "XMR":
		if network == "XMR" || network == "MONERO" {
			return "MONERO"
		}
	case "ZEC":
		if network == "ZEC" || network == "ZCASH" {
			return "ZCASH"
		}
	case "IOTA":
		if network == "IOTA" {
			return "IOTA"
		}
	case "DASH":
		if network == "DASH" {
			return "DASH"
		}
	}
	return ""
}

func (bfx *Bitfinex) resolveTxMethod(symbol, network string) (string, error) {
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	code := bfxStdToCurrency(symbol)
	methods, err := bfx.getTxMethods()
	if err != nil {
		return "", err
	}
	candidates := make([]string, 0, 4)
	for method, codes := range methods {
		for _, c := range codes {
			if strings.EqualFold(c, code) || strings.EqualFold(bfxCurrencyToStd(c), symbol) {
				candidates = append(candidates, method)
				break
			}
		}
	}
	if len(candidates) == 0 {
		return "", errors.New(bfx.Name() + " unsupported withdrawal currency! " + symbol)
	}
	network = strings.TrimSpace(network)
	if network != "" {
		netUpper := strings.ToUpper(network)
		for _, method := range candidates {
			if method == netUpper || strings.EqualFold(method, network) {
				return method, nil
			}
		}
		if alias := bfxNetworkAlias(symbol, network); alias != "" {
			for _, method := range candidates {
				if method == alias {
					return method, nil
				}
			}
		}
		if len(candidates) == 1 &&
			(strings.EqualFold(network, symbol) || strings.EqualFold(network, code)) {
			return candidates[0], nil
		}
		return "", errors.New(bfx.Name() + " unsupported transfer method! " + symbol + "/" + network)
	}
	if len(candidates) == 1 {
		return candidates[0], nil
	}
	return "", errors.New(bfx.Name() + " transfer method required! " + symbol)
}

func (bfx *Bitfinex) Withdrawal(symbol, addr, memo, chain string,
	qty decimal.Decimal) (*WithdrawReturn, error) {
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	if !qty.IsPositive() {
		return nil, errors.New(bfx.Name() + " withdrawal qty <= 0! " + qty.String())
	}
	if strings.TrimSpace(addr) == "" {
		return nil, errors.New(bfx.Name() + " withdrawal address empty!")
	}
	method, err := bfx.resolveTxMethod(symbol, chain)
	if err != nil {
		return nil, err
	}
	req := struct {
		Wallet    string `json:"wallet"`
		Method    string `json:"method"`
		Amount    string `json:"amount"`
		Address   string `json:"address"`
		PaymentId string `json:"payment_id,omitempty"`
	}{
		Wallet:    "exchange",
		Method:    strings.ToLower(method),
		Amount:    qty.String(),
		Address:   addr,
		PaymentId: memo,
	}
	payload, _ := json.Marshal(req)
	notif, err := bfx.postAuthNotification("w/withdraw", payload)
	if err != nil {
		return nil, err
	}
	var row []jsontext.Value
	if err = json.Unmarshal(notif.Data, &row); err != nil || len(row) == 0 {
		return nil, errors.New(bfx.Name() + " withdrawal resp invalid!")
	}
	id := bfxValInt64(row[0])
	if id <= 0 {
		return nil, errors.New(bfx.Name() + " withdrawal id empty!")
	}
	return &WithdrawReturn{
		WId:    strconv.FormatInt(id, 10),
		Symbol: symbol,
	}, nil
}

type bfxMovement struct {
	Id       string
	Currency string
	Status   string
	Amount   decimal.Decimal
	Fee      decimal.Decimal
	Txid     string
	Note     string
	CTime    int64
	UTime    int64
}

func (bfx *Bitfinex) getMovements(symbol string) ([]bfxMovement, error) {
	ref := "r/movements/hist"
	if symbol != "" {
		ref = "r/movements/" + bfxStdToCurrency(symbol) + "/hist"
	}
	resp, err := bfx.postAuth(ref, []byte(`{"limit":1000}`))
	if err != nil {
		return nil, err
	}
	var rows [][]jsontext.Value
	if err = json.Unmarshal(resp, &rows); err != nil {
		return nil, errors.New(bfx.Name() + " movements unmarshal fail! " + err.Error())
	}
	ret := make([]bfxMovement, 0, len(rows))
	for _, row := range rows {
		if len(row) < 14 {
			continue
		}
		m := bfxMovement{
			Id:       bfxValString(row[0]),
			Currency: strings.ToUpper(bfxValString(row[1])),
			CTime:    bfxValInt64(row[5]) / 1000,
			UTime:    bfxValInt64(row[6]) / 1000,
			Status:   bfxValString(row[9]),
			Amount:   bfxValDecimal(row[12]),
			Fee:      bfxValDecimal(row[13]).Abs(),
		}
		if len(row) > 20 {
			m.Txid = bfxValString(row[20])
		}
		if len(row) > 21 {
			m.Note = bfxValString(row[21])
		}
		ret = append(ret, m)
	}
	return ret, nil
}

func (bfx *Bitfinex) GetWithdrawalHistory(symbol string) ([]WithdrawResult, error) {
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	movements, err := bfx.getMovements(symbol)
	if err != nil {
		return nil, err
	}
	ret := make([]WithdrawResult, 0, len(movements))
	for _, m := range movements {
		if !m.Amount.IsNegative() {
			continue
		}
		status := bfxToStdMovementStatus(m.Status)
		doneTime := int64(0)
		switch status {
		case "COMPLETED", "CANCELED", "FAILED", "REJECTED":
			doneTime = m.UTime
		}
		info := ""
		if status == "FAILED" || status == "REJECTED" {
			info = m.Note
		}
		ret = append(ret, WithdrawResult{
			WId:      m.Id,
			Symbol:   bfxCurrencyToStd(m.Currency),
			Status:   status,
			Txid:     m.Txid,
			Info:     info,
			Qty:      m.Amount.Abs(),
			Fee:      m.Fee,
			CTime:    m.CTime,
			DoneTime: doneTime,
		})
	}
	return ret, nil
}

func (bfx *Bitfinex) GetDepositHistory(symbol string) ([]DepositResult, error) {
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	movements, err := bfx.getMovements(symbol)
	if err != nil {
		return nil, err
	}
	ret := make([]DepositResult, 0, len(movements))
	for _, m := range movements {
		if !m.Amount.IsPositive() {
			continue
		}
		status := bfxToStdMovementStatus(m.Status)
		doneTime := int64(0)
		switch status {
		case "COMPLETED", "CANCELED", "FAILED", "REJECTED":
			doneTime = m.UTime
		}
		ret = append(ret, DepositResult{
			DId:      m.Id,
			Symbol:   bfxCurrencyToStd(m.Currency),
			Status:   status,
			Txid:     m.Txid,
			Qty:      m.Amount.Abs(),
			Fee:      m.Fee,
			CTime:    m.CTime,
			DoneTime: doneTime,
		})
	}
	return ret, nil
}

func (bfx *Bitfinex) GetDepositAddress(symbol, network string) ([]DepositAddress, error) {
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	method, err := bfx.resolveTxMethod(symbol, network)
	if err != nil {
		return nil, err
	}
	payload, _ := json.Marshal(struct {
		Wallet  string `json:"wallet"`
		Method  string `json:"method"`
		OpRenew int    `json:"op_renew"`
	}{
		Wallet: "exchange",
		Method: strings.ToLower(method),
	})
	notif, err := bfx.postAuthNotification("w/deposit/address", payload)
	if err != nil {
		return nil, err
	}
	var row []jsontext.Value
	if err = json.Unmarshal(notif.Data, &row); err != nil || len(row) < 6 {
		return nil, errors.New(bfx.Name() + " deposit address resp invalid!")
	}
	address := bfxValString(row[4])
	poolAddress := bfxValString(row[5])
	ret := DepositAddress{
		Network: strings.ToUpper(bfxValString(row[1])),
		Addr:    address,
	}
	if poolAddress != "" {
		ret.Addr = poolAddress
		ret.Memo = address
	}
	if ret.Addr == "" {
		return nil, errors.New(bfx.Name() + " deposit address empty!")
	}
	return []DepositAddress{ret}, nil
}

func (bfx *Bitfinex) GetWalletAllAssetInfo() (map[string]*WalletAssetInfo, error) {
	link := bfxPubEndpoint + "/conf/pub:map:tx:method,pub:info:tx:status," +
		"pub:map:currency:tx:fee,pub:map:currency:sym"
	_, resp, err := bfx.Get(link, bfxApiDeadline, nil)
	if err != nil {
		return nil, errors.New(bfx.Name() + " net error! " + err.Error())
	}
	if e := bfxRespError(resp); e != nil {
		return nil, errors.New(bfx.Name() + " " + e.Error())
	}
	var top []jsontext.Value
	if err = json.Unmarshal(resp, &top); err != nil || len(top) < 4 {
		return nil, errors.New(bfx.Name() + " wallet config unmarshal fail! " + bfxErrString(err, string(resp)))
	}
	var methodRows [][]jsontext.Value
	if err = json.Unmarshal(top[0], &methodRows); err != nil {
		return nil, errors.New(bfx.Name() + " tx method unmarshal fail! " + err.Error())
	}
	var statusRows [][]jsontext.Value
	if err = json.Unmarshal(top[1], &statusRows); err != nil {
		return nil, errors.New(bfx.Name() + " tx status unmarshal fail! " + err.Error())
	}
	var feeRows [][]jsontext.Value
	if err = json.Unmarshal(top[2], &feeRows); err != nil {
		return nil, errors.New(bfx.Name() + " tx fee unmarshal fail! " + err.Error())
	}
	var symRows [][]string
	if err = json.Unmarshal(top[3], &symRows); err != nil {
		return nil, errors.New(bfx.Name() + " currency sym unmarshal fail! " + err.Error())
	}
	bfxUpdateCurrencyMap(symRows)

	type txStatus struct {
		dep bool
		wd  bool
	}
	statusMap := make(map[string]txStatus, len(statusRows))
	for _, row := range statusRows {
		if len(row) < 3 {
			continue
		}
		method := strings.ToUpper(bfxValString(row[0]))
		statusMap[method] = txStatus{
			dep: bfxValInt64(row[1]) == 1,
			wd:  bfxValInt64(row[2]) == 1,
		}
	}
	feeMap := make(map[string]decimal.Decimal, len(feeRows))
	for _, row := range feeRows {
		if len(row) < 2 {
			continue
		}
		code := strings.ToUpper(bfxValString(row[0]))
		var vals []jsonNumber
		if err = json.Unmarshal(row[1], &vals); err == nil && len(vals) >= 2 {
			if fee, e := decimal.NewFromString(vals[1].String()); e == nil {
				feeMap[code] = fee
			}
		}
	}

	ret := make(map[string]*WalletAssetInfo)
	for _, row := range methodRows {
		if len(row) < 2 {
			continue
		}
		method := strings.ToUpper(bfxValString(row[0]))
		var codes []string
		if err = json.Unmarshal(row[1], &codes); err != nil {
			continue
		}
		st := statusMap[method]
		for _, code := range codes {
			code = strings.ToUpper(code)
			symbol := bfxCurrencyToStd(code)
			if symbol == "" {
				continue
			}
			wai := ret[symbol]
			if wai == nil {
				wai = &WalletAssetInfo{
					Symbol:            symbol,
					IsTransferEnabled: true,
					TransferScale:     8,
					BindNetworks:      make(map[string]*WalletAssetBindNetworkInfo),
				}
				ret[symbol] = wai
			}
			wai.BindNetworks[method] = &WalletAssetBindNetworkInfo{
				IsDepositEnabled:        st.dep,
				IsWithdrawalEnabled:     st.wd,
				WithdrawScale:           8,
				WithdrawIntegerMultiple: decimal.New(1, -8),
				WithdrawFee:             feeMap[code],
			}
		}
	}
	return ret, nil
}
