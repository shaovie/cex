package cex

import (
	"errors"

	"github.com/shopspring/decimal"
)

type Exchanger interface {
	Init() error

	Name() string
	ApiKey() string
	Account() string
	Debug(v bool)

	//= spot
	// rest api
	SpotSupported() bool
	SpotClientOrderIdLen() int      // 自定义订单ID最大长度, 0表示不支持ClientOrderId
	SpotServerTime() (int64, error) // millisecond
	SpotLoadAllPairRule() (map[string]*SpotExchangePairRule, error)
	SpotGetAll24hTicker() (map[string]Pub24hTicker, error) // bigone 不支持
	// 获取订单簿买1/卖1挂单数据
	SpotGetBBO(symbol string) (BestBidAsk, error)
	// 获取订单簿 depth: 5,10,20,50,100,500,1000,5000 ; 0 使用交易所默认值
	SpotGetOrderBook(symbol string, depth int64) (*OrderBookDepth, error)
	// SpotWsPublicDepthMode 返回depth初始快照来自WSS还是REST
	SpotWsPublicDepthMode() SpotDepthMode
	// SpotWsPublicDepthFilter 根据lastSeq判断消息应Accept/Skip/Resync, 由交易所内部处理不同序号规则
	SpotWsPublicDepthFilter(lastSeq int64, depth *Depth) DepthFilterAction
	// SpotGetDepth 获取应用层维护订单簿所需的初始快照; depth<=0由交易所使用默认值
	SpotGetDepth(symbol string, depth int64) (*Depth, error)
	SpotGetAllAssets() (map[string]*SpotAsset, error)
	IsXStock(symbol /*AAPLxUSD*/ string) bool

	// 市价 amt/qty任选1(优先amt) binance全支持, bigone只qty, gate,okx只amt
	// 限价 只能qty=base qty, 参数涵义参考 struct SpotOrder
	// 市价 price: safetrade必填, 作为max_price保护价(买入上限/卖出下限); 其他交易所忽略
	SpotPlaceOrder(symbol, cltId string, price, amt, qty decimal.Decimal,
		side, timeInForce, orderType string, postOnly bool) (string, error)
	// 批量下单: bigone (支持部分成功)
	SpotPlaceOrderMultipleSupported() int // 0不支持, >0单批最大数量
	// 返回下单成功的结果(顺序不保证), error并不代表全部失败，结果为空才是全部失败
	SpotPlaceOrderMultiple([]SpotPostOrder) ([]PostOrderResult, error)
	// orderId, cltId 二选一
	SpotCancelOrder(symbol string /*BTCUSDT*/, orderId, cltId string) error
	// 修改订单: orderId, cltId 二选一; price/qty为零表示不修改该项; postOnly仅对限价单有效
	SpotAmendOrder(symbol, orderId, cltId string, price, qty decimal.Decimal, postOnly bool) (string, error)
	// 批量撤单 (支持部分成功)
	SpotCancelOrderMultipleSupported() int // 0不支持, >0单批最大数量
	SpotCancelOrderMultiple(symbol string /*BTCUSDT*/, orderIds, cltIds []string) error
	// orderId, cltId 二选一 (kraken 不支持cltId)
	SpotGetOrder(symbol, orderId, cltId string) (*SpotOrder, error)
	SpotGetOpenOrders(symbol string) ([]*SpotOrder, error)
	SpotGetFilledOrders(symbol string) ([]*SpotOrder, error)
	SpotGetTradeFee(symbol string) (SpotTradeFee, error)

	//= ws public
	// cex object 如果closed需要重新连接时，请不要复用，一定要创建新的obj
	SpotWsPublicOpen() error
	// channels: bbo@symbolA,symbolB     // 最优买卖价 只binance,bybit,bbo,okx,gate实现
	//           depth.N@symbolA,symbolB // N是档位，0表示交易所支持最小档数，99999表示全部深度.
	//           ticker@symbolA,symbolB     // bigone不支持
	//           trades@symbolA,symbolB // 仅限bigone,binance
	// 每个交易所支持的参数数量不同
	SpotWsPublicSubscribe(channels []string)
	SpotWsPublicUnsubscribe(channels []string)
	// 设置某交易对BBO推送的最小间隔(毫秒): 间隔内的推送丢弃, 0表示不过滤; 支持运行中修改
	SpotWsPublicSetBBOInterval(symbol string, interval int64)
	SpotWsPublicTickerPoolPut(v any)
	SpotWsPublicDepthPoolPut(v any)
	SpotWsPublicBBOPoolPut(v any)
	SpotWsPublicTradePoolPut(v any)
	// Loop结束时会close(ch)
	SpotWsPublicLoop(ch chan<- any)
	SpotWsPublicClose()
	SpotWsPublicIsClosed() bool

	//= ws private
	// cex object 如果closed需要重新连接时，请不要复用，一定要创建新的obj
	SpotWsPrivateSupported() bool
	SpotWsPrivateOpen() error
	// channels: orders
	//           balance
	SpotWsPrivateSubscribe(channels []string)
	// Loop结束时会close(ch)
	SpotWsPrivateLoop(ch chan<- any)
	// 返回参数1:上次pong的时间(0表示还没收到pong)，参数2:期望的pong时间(0表示还没开始ping), 参3:ping周期
	SpotWsPrivateLastPong() (int64, int64, int64)
	SpotWsPrivateClose()
	SpotWsPrivateIsClosed() bool
	// 市价 amt/qty任选1(优先amt) binance全支持, bigone只qty, gate,okx只amt
	// 限价 只能qty=base qty, 参数涵义参考 struct SpotOrder
	// postOnly = true 只做Maker(仅限OrderType=LIMIT) 只有bigone/okx支持
	SpotWsPlaceOrder(symbol, cltId string, price, amt, qty decimal.Decimal,
		side, timeInForce, orderType string, postOnly bool) (string /*req id*/, error)
	// orderId, cltId 二选一
	SpotWsCancelOrder(symbol, orderId, cltId string) (string, error)

	//= margin
	// 全仓杠杆账户详情
	MarginSupported() bool
	MarginGetCrossAccountInfo() (*MarginCrossAccountInfo, error)
	MarginGetMaxBorrowable(symbol /*BTC*/ string) (MarginMaxBorrowable, error)
	// 市价 amt/qty任选1(优先amt) binance全支持
	// 限价 只能qty=base qty, 参数涵义参考 struct MarginOrder
	// sideEffectType: NO_SIDE_EFFECT,MARGIN_BUY,AUTO_REPAY,AUTO_BORROW_REPAY
	MarginPlaceOrder(symbol, cltId string, price, amt, qty decimal.Decimal,
		side, timeInForce, orderType, sideEffectType string, isIsolated bool) (string, decimal.Decimal, string, error)
	// orderId, cltId 二选一
	MarginCancelOrder(symbol string /*BTCUSDT*/, orderId, cltId string, isIsolated bool) error
	// orderId, cltId 二选一
	MarginGetOrder(symbol, orderId, cltId string, isIsolated bool) (*MarginOrder, error)
	MarginGetTrades(symbol, orderId string, isIsolated bool) ([]*MarginTrade, error)
	// 全仓杠杆账户还款
	MarginRepay(symbol string, qty decimal.Decimal, isIsolated bool) error
	MarginGetAssetInfo(symbol /*BTC*/ string) (MarginAssetInfo, error)

	//= futures, typ=UM,U本位 typ=CM,币本位
	FuturesSupported(typ string) bool
	FuturesServerTime(typ string) (int64, error)
	FuturesLoadAllPairRule(typ string) (map[string]*FuturesExchangePairRule, error)
	// 合约张数/数量切换
	FuturesSizeToQty(typ, symbol string, size decimal.Decimal) decimal.Decimal
	FuturesGetAll24hTicker(typ string) (map[string]Pub24hTicker, error)
	FuturesGetBBO(typ, symbol string) (BestBidAsk, error)
	// 获取订单簿 depth: 5,10,20,50,100,500,1000 ; 0 使用交易所默认值
	FuturesGetOrderBook(typ, symbol string, depth int64) (*OrderBookDepth, error)
	FuturesGetAllFundingRate(typ string) (map[string]FundingRate, error)
	FuturesGetFundingRateHistory(typ, symbol string, startTime, endTime int64) ([]FundingRateHistory, error)
	// for binance
	FuturesGetFundingRateMarkPrice(typ, symbol string) (FundingRateMarkPrice, error)
	FuturesGetAllAssets(typ string) (map[string]*FuturesAsset, error)
	// interval 1m,5m,30m,1h,6h,12h,1d startTime/endTime is second
	// 返回顺序[11:15:00,11:16:00,11:17:00]
	FuturesGetKLine(typ, symbol, interval string, startTime, endTime, lmt int64) ([]KLine, error)
	FuturesGetAllPositionList(typ string) (map[string]*FuturesPosition, error)
	FuturesGetAllPositions(typ string) (map[string]*FuturesPositions, error)
	// 合约张数/数量切换
	FuturesQtyToSize(typ, symbol string, qty decimal.Decimal) decimal.Decimal
	// CM中 qty为合约张数, positionMode=BOTH,LONG/SHORT
	FuturesPlaceOrder(typ, symbol, clientId string,
		price, qty decimal.Decimal, side, orderType, timeInForce, positionMode string,
		tradeMode /*全仓:0/逐仓:1*/, reduceOnly int, preventSelfTrade bool) (string, error)
	// 批量下单: aster (支持部分成功, 一次最多5单)
	FuturesPlaceOrderMultipleSupported() bool
	// 返回下单成功的结果(顺序不保证), error并不代表全部失败，结果为空才是全部失败
	FuturesPlaceOrderMultiple(typ string, orders []FuturesPostOrder,
		preventSelfTrade bool) ([]PostOrderResult, error)
	FuturesGetOrder(typ, symbol, orderId, cltId string) (*FuturesOrder, error)
	// symbol 为空取所有的
	FuturesGetOpenOrders(typ, symbol string) ([]*FuturesOrder, error)
	// 已结束的订单(全成/已撤/过期): aster
	FuturesGetFilledOrders(typ, symbol string) ([]*FuturesOrder, error)
	FuturesCancelOrder(typ string, symbol /*BTCUSDT*/, orderId, cltId string) error
	// 批量撤单: aster (支持部分成功, 一次最多10单)
	FuturesCancelOrderMultipleSupported() bool
	FuturesCancelOrderMultiple(typ, symbol string /*BTCUSDT*/, orderIds, cltIds []string) error
	//  单仓:0/双仓:1 切换
	FuturesSwitchPositionMode(typ string, mode int) error
	//  全仓:0/逐仓:1 切换
	FuturesSwitchTradeMode(typ, symbol string /*BTCUSDT*/, mode, leverage int) error
	// 获取交易对的杠杆分层标准 For binance
	FuturesMaintMargin(typ, symbol string) ([]*FuturesLeverageBracket, error)
	// 获取账户损益资金流水 For binance, plType: FUNDING_FEE
	FuturesGetProfitLossHistory(typ, symbol, plType string, startTime, endTime int64) (
		[]FuturesProfitLossHistory, error)

	// ws
	// channels: bbo@symbolA,symbolB     // 最优买卖价 只binance实现
	//           ticker@symbol,symbol2
	FuturesWsPublicOpen(typ string) error
	FuturesWsPublicSubscribe(channels []string)
	FuturesWsPublicUnsubscribe(channels []string)
	// 设置某交易对BBO推送的最小间隔(毫秒): 间隔内的推送丢弃, 0表示不过滤; 支持运行中修改
	FuturesWsPublicSetBBOInterval(symbol string, interval int64)
	FuturesWsPublicTickerPoolPut(v any)
	FuturesWsPublicBBOPoolPut(v any)
	// Loop结束时会close(ch)
	FuturesWsPublicLoop(ch chan<- any)
	FuturesWsPublicClose()
	FuturesWsPublicIsClosed() bool

	// priv
	FuturesWsPrivateSupported(typ string) bool
	FuturesWsPrivateOpen(typ string) error
	// channels: orders
	//           positions
	//           balance // 只有binance
	FuturesWsPrivateSubscribe(channels []string)
	FuturesWsPrivateLoop(ch chan<- any)
	FuturesWsPrivateClose()
	FuturesWsPrivateIsClosed() bool

	// return reqId,err, CM中 qty为合约张数,
	FuturesWsPlaceOrder(symbol, cltId string, price, qty decimal.Decimal,
		side, orderType, timeInForce, positionMode string,
		tradeMode /*全仓:0/逐仓:1*/, reduceOnly int) (string, error)
	FuturesWsCancelOrder(symbol, orderId, cltId string) (string, error)

	//= 统一账户
	// rest api
	UnifiedGetAssets() (map[string]*UnifiedAsset, error)

	// ws
	UnifiedWsSupported() bool
	UnifiedWsOpen() error
	// channels: balance@symbol1,symbol2,symbol3
	UnifiedWsSubscribe(channels []string)
	UnifiedWsLoop(ch chan<- any)
	UnifiedWsClose()
	UnifiedWsIsClosed() bool

	//= api limit
	// SetApiLimit 调整子账户API限频 For bybit
	SetApiLimit(list []BybitApiLimit) ([]BybitApiLimitResult, error)

	//= wallet
	// chain: TRX/MOB
	// memo is key at Kraken
	Withdrawal(symbol, addr, memo, chain string, qty decimal.Decimal) (*WithdrawReturn, error)
	GetWithdrawalHistory(symbol string) ([]WithdrawResult, error)
	// 充值历史(不翻页, 取交易所默认最近一页)
	GetDepositHistory(symbol string) ([]DepositResult, error)
	// from,to:FUNDING,SPOT,UM_FUTURE,CM_FUTURE,UNIFIED,MARGIN
	// typ: NORMAL, MASTER_TO_SUB, SUB_TO_MASTER, SUB_INTERNAL
	Transfer(symbol, from, to, typ, subAccount string, qty decimal.Decimal) error
	// 资金账户获取资产
	FundingGetAllAssets() (map[string]*FundingAsset, error)
	FundingGetAsset(symbol string) (FundingAsset, error)
	// network is optional
	GetDepositAddress(symbol, network string) ([]DepositAddress, error)
	GetWithdrawalAddress(symbol string) ([]WithdrawalAddress, error)
	// only bigone/binance
	GetWalletAllAssetInfo() (map[string]*WalletAssetInfo, error)
}

var (
	CexList       map[string]string
	CexSXList     map[string]string // 缩写
	CexFeeCoinMap map[string]string
)

// Init 加载交易规则; cexNames为空时使用当前CexList, 传了则只加载这些交易所
// 传入的名称会重建CexList(标签沿用默认值), 外部不需要再手动修改CexList
func Init(opts Options, cexNames ...string) error {
	ruleCacheTTL.Store(int64(opts.RuleCacheTTL))
	if len(cexNames) > 0 {
		m := make(map[string]string, len(cexNames))
		for _, cexName := range cexNames {
			if label := CexList[cexName]; label != "" {
				m[cexName] = label
			} else {
				m[cexName] = cexName
			}
		}
		CexList = m
	}
	ruleInit()
	return nil
}

func init() {
	CexList = make(map[string]string)
	CexList["binance"] = "Binance"
	CexList["gate"] = "Gate"
	CexList["okx"] = "Okx"
	CexList["bigone"] = "BigONE"
	CexList["bybit"] = "Bybit"
	CexList["kraken"] = "Kraken"
	CexList["ktx"] = "Ktx"
	CexList["safetrade"] = "SafeTrade"
	CexList["kucoin"] = "Kucoin"
	CexList["bitget"] = "Bitget"
	CexList["mexc"] = "Mexc"
	CexList["aster"] = "Aster"
	CexList["bnalpha"] = "BnAlpha"
	CexList["caex"] = "Caex"
	CexList["bitfinex"] = "Bitfinex"

	CexSXList = make(map[string]string)
	CexSXList["binance"] = "BN"
	CexSXList["gate"] = "GT"
	CexSXList["okx"] = "OK"
	CexSXList["bybit"] = "BY"
	CexSXList["bigone"] = "BO"
	CexSXList["kraken"] = "KK"
	CexSXList["mexc"] = "MC"
	CexSXList["ktx"] = "KT"
	CexSXList["safetrade"] = "ST"
	CexSXList["kucoin"] = "KC"
	CexSXList["bitget"] = "BG"
	CexSXList["aster"] = "AS"
	CexSXList["bnalpha"] = "BA"
	CexSXList["caex"] = "CA"
	CexSXList["bitfinex"] = "BF"

	CexFeeCoinMap = make(map[string]string)
	CexFeeCoinMap["gate"] = "GT"
	CexFeeCoinMap["binance"] = "BNB"
}
func CexLabel(cexName string) string {
	if v := CexList[cexName]; v != "" {
		return v
	}
	return cexName
}
func NewPublic(cexName string) (Exchanger, error) {
	return New(cexName, "", "", "", "", "")
}
func NewPrivate(cexName, account, apikey, secretkey, passwd string) (Exchanger, error) {
	return New(cexName, account, apikey, secretkey, passwd, "")
}
func NewPrivateWithLocalIP(cexName, account, apikey, secretkey, passwd, localIp string) (Exchanger, error) {
	return New(cexName, account, apikey, secretkey, passwd, localIp)
}
func New(cexName, account, apikey, secretkey, passwd, localIp string) (Exchanger, error) {
	var cexObj Exchanger
	var err error
	if cexName == "binance" {
		cexObj, err = NewBinance(account, apikey, secretkey, localIp)
	} else if cexName == "gate" {
		cexObj, err = NewGate(account, apikey, secretkey, localIp)
	} else if cexName == "okx" {
		cexObj, err = NewOkx(account, apikey, secretkey, passwd, localIp)
	} else if cexName == "bigone" {
		cexObj, err = NewBigone(account, apikey, secretkey, localIp)
	} else if cexName == "bybit" {
		cexObj, err = NewBybit(account, apikey, secretkey, localIp)
	} else if cexName == "ktx" {
		cexObj, err = NewKtx(localIp)
	} else if cexName == "safetrade" {
		cexObj, err = NewSafetrade(account, apikey, secretkey, localIp)
	} else if cexName == "kucoin" {
		cexObj, err = NewKucoin(account, apikey, secretkey, passwd, localIp)
	} else if cexName == "bitget" {
		cexObj, err = NewBitget(account, apikey, secretkey, passwd, localIp)
	} else if cexName == "mexc" {
		cexObj, err = NewMexc(account, apikey, secretkey, localIp)
	} else if cexName == "aster" {
		cexObj, err = NewAster(account, apikey, secretkey, localIp)
	} else if cexName == "bnalpha" {
		cexObj, err = NewBnAlpha(account, apikey, secretkey, localIp)
	} else if cexName == "kraken" {
		cexObj, err = NewKraken(account, apikey, secretkey, localIp)
	} else if cexName == "caex" {
		cexObj, err = NewCaex(account, apikey, secretkey, localIp)
	} else if cexName == "bitfinex" {
		cexObj, err = NewBitfinex(account, apikey, secretkey, localIp)
	} else {
		return nil, errors.New("unknown cex platform : " + cexName)
	}
	if err != nil {
		return nil, errors.New(cexName + " create failed! " + err.Error())
	}
	if err = cexObj.Init(); err != nil {
		return nil, errors.New(cexObj.Name() + " init failed! " + err.Error())
	}
	return cexObj, nil
}
