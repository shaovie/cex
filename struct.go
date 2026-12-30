package cex

import (
	"sync"

	"github.com/mailru/easyjson/jlexer"
	"github.com/shopspring/decimal"
)

// AI优化，想恢复的话直接把 WsRawJSON改成json.RawMessage，然后重新生成easyjson代码即可
// WsRawJSON 零拷贝取WS报文里的原始JSON值: 直接指向输入缓冲, 不复制.
// json.RawMessage的UnmarshalJSON会append一份拷贝, WS热路径上不需要
type WsRawJSON []byte

// 走easyjson的解码路径
func (m *WsRawJSON) UnmarshalEasyJSON(l *jlexer.Lexer) {
	*m = l.Raw()
}

// 走标准库的解码路径(传进来的同样是输入缓冲的子切片)
func (m *WsRawJSON) UnmarshalJSON(b []byte) error {
	*m = b
	return nil
}

// 编码路径(WS结构体只解码, 这里是为了生成的encoder能编译)
func (m WsRawJSON) MarshalJSON() ([]byte, error) {
	if len(m) == 0 {
		return []byte("null"), nil
	}
	return m, nil
}

var (
	wsPublicTickerPool *sync.Pool
	wsPublicDepthPool  *sync.Pool
	wsPublicBBOPool    *sync.Pool
	wsPublicTradePool  *sync.Pool
)

func init() {
	wsPublicTickerPool = &sync.Pool{
		New: func() any { return &Pub24hTicker{} },
	}
	wsPublicDepthPool = &sync.Pool{
		New: func() any {
			return &Depth{
				Bids: make([]DepthLevel, 0, 20),
				Asks: make([]DepthLevel, 0, 20),
			}
		},
	}
	wsPublicBBOPool = &sync.Pool{
		New: func() any {
			return &BestBidAsk{}
		},
	}
	wsPublicTradePool = &sync.Pool{
		New: func() any {
			return &PublicTrade{}
		},
	}
}

type SpotExchangePairRule struct {
	Symbol        string          // BTCUSDT
	Base          string          // BTC
	Quote         string          // USDT
	Status        string          // online,post_only,offline (只针对某些交易所有意义)
	MinPrice      decimal.Decimal // MUST
	MaxPrice      decimal.Decimal // MUST
	PriceTickSize decimal.Decimal // MUST 价格最小变动单位
	MinOrderQty   decimal.Decimal // MUST
	MaxOrderQty   decimal.Decimal // MUST
	QtyStep       decimal.Decimal // MUST 数量最小变动单位
	MinNotional   decimal.Decimal // MUST
	BaseScale     int32           // for bigone
	Time          int64           // 取到数据的时间 second
}

func (exp *SpotExchangePairRule) AdjustPrice(v decimal.Decimal) decimal.Decimal {
	if !exp.PriceTickSize.IsPositive() {
		return decimal.Zero
	}
	if v.LessThan(exp.MinPrice) || v.GreaterThan(exp.MaxPrice) {
		return decimal.Decimal{}
	}
	return v.Div(exp.PriceTickSize).Floor().Mul(exp.PriceTickSize)
}
func (exp *SpotExchangePairRule) AdjustQty(price, v decimal.Decimal) decimal.Decimal {
	if v.LessThan(exp.MinOrderQty) || v.GreaterThan(exp.MaxOrderQty) {
		return decimal.Decimal{}
	}
	var ret decimal.Decimal
	switch {
	case exp.QtyStep.IsZero():
		ret = v.Truncate(0)
	case exp.QtyStep.IsNegative():
		return decimal.Zero
	default:
		ret = v.Div(exp.QtyStep).Floor().Mul(exp.QtyStep)
	}
	if price.IsPositive() && exp.MinNotional.IsPositive() &&
		price.Mul(ret).LessThan(exp.MinNotional) {
		return decimal.Zero
	}
	return ret
}

type FuturesExchangePairRule struct {
	Typ                string // UM / CM
	Symbol             string // BTCUSDT
	Base               string
	Quote              string
	ContractSize       decimal.Decimal // 合约面值 for CM
	ContractMultiplier decimal.Decimal // 合约乘数，每个合约代表多少单位的标的资产
	MinPrice           decimal.Decimal
	MaxPrice           decimal.Decimal
	PriceTickSize      decimal.Decimal // 价格最小变动单位
	MinOrderQty        decimal.Decimal // 标的资产数量，不是张数
	MaxOrderQty        decimal.Decimal // 标的资产数量，不是张数
	QtyStep            decimal.Decimal // 合约数量最小单位(不是张数)
	MinNotional        decimal.Decimal // MUST for UM
	Time               int64           // 取到数据的时间 second
}

func (exp *FuturesExchangePairRule) AdjustPrice(v decimal.Decimal) decimal.Decimal {
	if v.LessThan(exp.MinPrice) || v.GreaterThan(exp.MaxPrice) {
		return decimal.Zero
	}
	return v.Div(exp.PriceTickSize).Floor().Mul(exp.PriceTickSize)
}
func (exp *FuturesExchangePairRule) AdjustQty(price, v decimal.Decimal) decimal.Decimal {
	if exp.Typ == "CM" { // 币本位是张数
		return v
	}
	if v.LessThan(exp.MinOrderQty) || v.GreaterThan(exp.MaxOrderQty) {
		return decimal.Zero
	}
	ret := v.Div(exp.QtyStep).Floor().Mul(exp.QtyStep)
	if price.IsPositive() && exp.MinNotional.IsPositive() &&
		price.Mul(ret).LessThan(exp.MinNotional) {
		return decimal.Zero
	}
	return ret
}

type SpotAsset struct {
	Symbol string          // BTC
	Total  decimal.Decimal // 总共
	Avail  decimal.Decimal // 可用
	Locked decimal.Decimal
}

func (sa *SpotAsset) Val(v *SpotAsset) {
	if v.Symbol != "" {
		sa.Symbol = v.Symbol
	}
	sa.Avail = v.Avail
	v99 := decimal.NewFromInt(-999999999)
	if !v.Total.Equal(v99) {
		sa.Total = v.Total
	}
	if !v.Locked.Equal(v99) {
		sa.Locked = v.Locked
	}
}

type FuturesAsset struct {
	Symbol            string          // BTC
	Total             decimal.Decimal // 账户余额/钱包余额
	Avail             decimal.Decimal // 可用下单余额
	MaxWithdrawAmount decimal.Decimal // for binance's rest api
}

func (fa *FuturesAsset) Val(v *FuturesAsset) {
	if v.Symbol != "" {
		fa.Symbol = v.Symbol
	}
	v99 := decimal.NewFromInt(-999999999)
	if !v.Total.Equal(v99) {
		fa.Total = v.Total
	}
	if !v.Avail.Equal(v99) {
		fa.Avail = v.Avail
	}
	if !v.MaxWithdrawAmount.Equal(v99) {
		fa.MaxWithdrawAmount = v.MaxWithdrawAmount
	}
}

type UnifiedAsset struct {
	Symbol string          // BTC
	Total  decimal.Decimal // 总共
	Avail  decimal.Decimal // 可用
	Locked decimal.Decimal
}

func (sa *UnifiedAsset) Val(v *UnifiedAsset) {
	if v.Symbol != "" {
		sa.Symbol = v.Symbol
	}
	if !v.Avail.Equal(decimal.NewFromInt(999999999)) {
		sa.Avail = v.Avail
	}
	if !v.Total.Equal(decimal.NewFromInt(999999999)) {
		sa.Total = v.Total
	}
	if !v.Locked.Equal(decimal.NewFromInt(999999999)) {
		sa.Locked = v.Locked
	}
}

type PublicTrade struct {
	Symbol string // BTCUSDT
	Time   int64  // msec
	Price  decimal.Decimal
	Qty    decimal.Decimal
}

type SpotTradeFee struct {
	Maker    decimal.Decimal `json:"maker,omitempty"`    // 挂单方
	Taker    decimal.Decimal `json:"taker,omitempty"`    // 吃单方
	Discount decimal.Decimal `json:"discount,omitempty"` // 折扣
}

type SpotPostOrder struct {
	PostOnly    bool
	Symbol      string // BTCUSDT
	ClientId    string
	Side        string
	Type        string
	TimeInForce string
	Price       decimal.Decimal
	Qty         decimal.Decimal
	Amt         decimal.Decimal
}
type FuturesPostOrder struct {
	Symbol           string // BTCUSDT
	ClientId         string
	Side             string
	Type             string // LIMIT/MARKET
	TimeInForce      string
	Price            decimal.Decimal
	Qty              decimal.Decimal
	PositionMode     string // BOTH/LONG/SHORT
	ReduceOnly       int    // 1: reduceOnly=true
	PreventSelfTrade bool
}

// PostOrderResult 批量下单结果(顺序不保证)
type PostOrderResult struct {
	ClientId string // 自定义订单ID
	OrderId  string // 交易所订单ID
}
type SpotOrder struct {
	RequestId string // for ws 不要超过28, 在SpotWsPlaceOrder成功后返回
	Err       string // for ws
	// 如果ws api下单失败，会只返回以上部分

	Symbol   string // BTCUSDT
	OrderId  string
	ClientId string
	// 如果ws api下单成功，会只返回以上部分

	Price decimal.Decimal
	Qty   decimal.Decimal // 用户设置的原始订单数量

	FilledQty decimal.Decimal // 交易的订单数量
	FilledAmt decimal.Decimal // 累计交易的金额
	AvgPrice  decimal.Decimal // 可选，只有部分交易所有

	Status      string          // NEW/PARTIALLY_FILLED/FILLED/CANCELED/REJECTED/EXPIRED
	Type        string          // LIMIT/MARKET
	TimeInForce string          // GTC/FOK/IOC
	Side        string          // BUY/SELL
	FeeAsset    string          // 交易费资产类型, 比如GT,BNB,USDT
	FeeQty      decimal.Decimal // 手续费数量(消耗为负值)
	CTime       int64           // msec
	UTime       int64           // msec
}

type Ticker struct {
	Price    decimal.Decimal
	Quantity decimal.Decimal
}
type OrderBookDepth struct {
	Symbol string // BTCUSDT
	Level  int    // 保存传入的参数，必须
	Time   int64  // msec  0  表示交易所不提供
	Bids   []Ticker
	Asks   []Ticker
}
type DepthLevel struct {
	Price string
	Qty   string
}

// SpotDepthMode 告诉应用层 depth 初始快照的来源
type SpotDepthMode int

const (
	// SpotDepthUnknown 不支持depth或交易所行为未定义
	SpotDepthUnknown SpotDepthMode = iota
	// SpotDepthWsSnapshot WSS会推送Snap=true快照, 应用收到快照后设置lastSeq并应用后续增量
	SpotDepthWsSnapshot
	// SpotDepthRestSnapshot WSS只推送增量, 应用订阅后调用SpotGetDepth获取快照
	SpotDepthRestSnapshot
)

// DepthFilterAction 表示一条Depth消息相对当前lastSeq应如何处理
type DepthFilterAction uint8

const (
	// DepthAccept 消息连续, 应用到本地订单簿; 快照和增量应用后都设置lastSeq=depth.Seq
	DepthAccept DepthFilterAction = iota
	// DepthSkip 重复或过期消息, 直接丢弃, lastSeq保持不变
	DepthSkip
	// DepthResync 序号断档或无法校验, 停止应用增量并重新获取快照
	DepthResync
)

type Depth struct {
	Snap     bool // true: snap, false: update
	Symbol   string
	Time     int64 // msec, 0 unknown
	FirstSeq int64 // update first sequence; only used by range-sequence mode, 0 unknown
	Seq      int64 // snapshot last or update last sequence, 0 unknown
	PrevSeq  int64 // previous sequence; only used by prev-sequence mode, 0 unknown
	Bids     []DepthLevel
	Asks     []DepthLevel
}
type BestBidAsk struct {
	Symbol   string // BTCUSDT
	Time     int64  // msec  0  表示交易所不提供
	BidPrice decimal.Decimal
	BidQty   decimal.Decimal
	AskPrice decimal.Decimal
	AskQty   decimal.Decimal
}
type Pub24hTicker struct {
	Cex         string          // for internel
	Symbol      string          // BTCUSDT
	LastPrice   decimal.Decimal // 最近成交价
	Volume      decimal.Decimal
	BaseVolume  decimal.Decimal // futures-CM 24小时成交额(标的数量)
	QuoteVolume decimal.Decimal // futures-UM 24小时成交额
}

type FuturesOrder struct {
	RequestId string // for ws
	Err       string // for ws

	OrderId   string
	ClientId  string
	Symbol    string          // BTCUSDT
	Side      string          // BUY/SELL
	Type      string          // LIMIT/MARKET
	Price     decimal.Decimal // 下单价
	Qty       decimal.Decimal // 下单数量 (不是size)
	Status    string          // NEW/PARTIALLY_FILLED/FILLED/CANCELED/REJECTED
	FilledQty decimal.Decimal // 累计成交数量
	FilledAmt decimal.Decimal // 累计交易的金额  在CM中为标的数量
	AvgPrice  decimal.Decimal // 仅在CM中有效

	FeeAsset       string          // 交易费资产类型
	FeeQty         decimal.Decimal // 手续费金额 一般是指usdt金额
	RealizedProfit decimal.Decimal // 该交易实现盈亏 （可选，不是所有交易所都支持）
	CTime          int64
	UTime          int64
}
type FuturesPosition struct {
	Mode        int             // 0单仓,1双仓
	Symbol      string          // BTCUSDT
	Side        string          // SELL/BUY
	PositionQty decimal.Decimal // 持仓数量  正数, 在CM中为张数
	EntryPrice  decimal.Decimal // 开仓均价

	// 以上必须
	LiqPrice         decimal.Decimal // 强平价格
	UnRealizedProfit decimal.Decimal // 未结盈亏
	Leverage         decimal.Decimal // 杠杆  币安推送不带个值
	UTime            int64           // mill second
}

func (cp *FuturesPosition) Val(v *FuturesPosition) {
	if v.Symbol != "" {
		cp.Symbol = v.Symbol
	}
	if v.Side != "" {
		cp.Side = v.Side
	}
	cp.PositionQty = v.PositionQty
	cp.EntryPrice = v.EntryPrice
	cp.UnRealizedProfit = v.UnRealizedProfit
	if !v.LiqPrice.IsNegative() {
		cp.LiqPrice = v.LiqPrice
	}
	if v.Leverage.IsPositive() {
		cp.Leverage = v.Leverage
	}
	if v.UTime > 0 {
		cp.UTime = v.UTime
	}
}

// 为了支持双仓而增加的结构
type FuturesPositionsData struct {
	UTime      int64           // mill second
	Adl        int             // 自动减仓等级
	Side       string          // SELL/BUY
	Qty        decimal.Decimal // 持仓数量  正数, 在CM中为张数
	EntryPrice decimal.Decimal // 开仓均价

	// 以上必须
	LiqPrice         decimal.Decimal // 强平价格
	UnRealizedProfit decimal.Decimal // 未结盈亏
}

type FuturesPositions struct {
	Mode     int             // 0单仓,1双仓
	Symbol   string          // BTCUSDT
	Leverage decimal.Decimal // 杠杆  币安推送不带个值

	Both FuturesPositionsData // 单仓
	Buy  FuturesPositionsData // 双仓-BUY
	Sell FuturesPositionsData // 双仓-SELL
}

func (fp *FuturesPositions) Val(v *FuturesPosition) {
	fp.Mode = v.Mode
	if v.Symbol != "" {
		fp.Symbol = v.Symbol
	}
	if v.Leverage.IsPositive() {
		fp.Leverage = v.Leverage
	}

	if fp.Mode == 0 { // BOTH
		fp.Both.Side = v.Side
		fp.Both.Qty = v.PositionQty
		fp.Both.EntryPrice = v.EntryPrice
		fp.Both.UnRealizedProfit = v.UnRealizedProfit
		if !v.LiqPrice.IsNegative() {
			fp.Both.LiqPrice = v.LiqPrice
		}
		if v.UTime > 0 {
			fp.Both.UTime = v.UTime
		}
		return
	}
	if v.Side == "BUY" {
		fp.Buy.Side = v.Side
		fp.Buy.Qty = v.PositionQty
		fp.Buy.EntryPrice = v.EntryPrice
		fp.Buy.UnRealizedProfit = v.UnRealizedProfit
		if !v.LiqPrice.IsNegative() {
			fp.Buy.LiqPrice = v.LiqPrice
		}
		if v.UTime > 0 {
			fp.Buy.UTime = v.UTime
		}
	} else if v.Side == "SELL" {
		fp.Sell.Side = v.Side
		fp.Sell.Qty = v.PositionQty
		fp.Sell.EntryPrice = v.EntryPrice
		fp.Sell.UnRealizedProfit = v.UnRealizedProfit
		if !v.LiqPrice.IsNegative() {
			fp.Sell.LiqPrice = v.LiqPrice
		}
		if v.UTime > 0 {
			fp.Sell.UTime = v.UTime
		}
	}
}

type FundingRate struct {
	Symbol   string          // BTCUSDT
	Val      decimal.Decimal // 下次资金费率
	NextTime int64           // 下次结算时间second
	UTime    int64           // second
}
type FundingRateHistory struct {
	FundingRate decimal.Decimal // 结算资金费率
	MarkPrice   decimal.Decimal // 资金费对应标记价格
	Time        int64           // 结算时间second
}
type FundingRateMarkPrice struct {
	MarkPrice   decimal.Decimal
	FundingRate decimal.Decimal // 下次资金费率
	NextTime    int64           // 下次结算时间 msec
}
type KLine struct {
	OpenTime    int64 // sec
	OpenPrice   decimal.Decimal
	HighPrice   decimal.Decimal
	ClosePrice  decimal.Decimal
	LowPrice    decimal.Decimal
	Volume      decimal.Decimal // 成交量
	QuoteVolume decimal.Decimal // 成交金额
}

type WithdrawReturn struct {
	WId    string // withdrawal ID
	Symbol string // USDT
	Txid   string
}
type WithdrawResult struct {
	WId      string // withdrawal ID
	Symbol   string // USDT
	Status   string // PENDING/COMPLETED/FAILED/REJECTED/CANCELED
	Txid     string
	Info     string          // 失败原因
	Qty      decimal.Decimal // 到账数量
	Fee      decimal.Decimal //
	CTime    int64           // second 发起时间
	DoneTime int64           // second 完成时间
}
type DepositResult struct {
	DId      string // deposit ID
	Symbol   string // USDT
	Status   string // PENDING/COMPLETED/FAILED/REJECTED/CANCELED
	Txid     string
	Qty      decimal.Decimal // 到账数量
	Fee      decimal.Decimal //
	CTime    int64           // 发起时间
	DoneTime int64           // second 完成时间
}
type FuturesLeverageBracket struct {
	Bracket          int64           // 层级
	InitialLeverage  int64           // 该层允许的最高初始杠杆倍数
	NotionalCap      decimal.Decimal // 该层对应的名义价值上限  For UM
	NotionalFloor    decimal.Decimal // 该层对应的名义价值下限  For UM
	QtyCap           decimal.Decimal // 该层对应的数量上限 For CM
	QtyFloor         decimal.Decimal // 该层对应的数量下限  For CM
	MaintMarginRatio decimal.Decimal // 该层对应的维持保证金率
	Cum              decimal.Decimal // 速算数
}
type FuturesProfitLossHistory struct {
	Income decimal.Decimal
	Asset  string //
	Typ    string // FUNDING_FEE
	Time   int64  // msec
}

type MarginCrossAccountUserAsset struct {
	Symbol   string          `json:"asset"`
	Borrowed decimal.Decimal `json:"borrowed"` // 正数
	Free     decimal.Decimal `json:"free"`     // 可用余额
	Interest decimal.Decimal `json:"interest"` // 利息
	Locked   decimal.Decimal `json:"locked"`   // 冻结（持仓）
	NetAsset decimal.Decimal `json:"netAsset"` // 负的表示有借款 = Free - (Borrowed + Interest) + Locked
}
type MarginCrossAccountInfo struct {
	Type                       string // accountType:MARGIN_1 全仓Classic模式账户, MARGIN_2 全仓Pro模式账户
	Created                    bool   // true 表示已开户, false 表示未开户
	BorrowEnabled              bool   //
	TradeEnabled               bool
	TransferInEnabled          bool
	TransferOutEnabled         bool
	MarginLevel                decimal.Decimal //
	TotalCollateralValueInUSDT decimal.Decimal
	UserAssets                 map[string]*MarginCrossAccountUserAsset
}
type MarginMaxBorrowable struct {
	Amount      decimal.Decimal
	BorrowLimit decimal.Decimal
}
type MarginOrder struct {
	Symbol   string // BTCUSDT
	OrderId  string
	ClientId string
	// 如果ws api下单成功，会只返回以上部分

	Price decimal.Decimal
	Qty   decimal.Decimal // 用户设置的原始订单数量

	FilledQty decimal.Decimal // 交易的订单数量
	FilledAmt decimal.Decimal // 累计交易的金额
	AvgPrice  decimal.Decimal // 可选，只有部分交易所有

	Status      string // NEW/PARTIALLY_FILLED/FILLED/CANCELED/REJECTED/EXPIRED
	Type        string // LIMIT/MARKET
	TimeInForce string // GTC/FOK/IOC
	Side        string // BUY/SELL
	//FeeAsset    string          // 交易费资产类型, 比如GT,BNB,USDT
	//FeeQty      decimal.Decimal // 手续费数量(消耗为负值)
	CTime int64 // msec
	UTime int64 // msec
}
type MarginTrade struct {
	Symbol   string
	OrderId  string
	Fee      decimal.Decimal
	FeeAsset string
	Time     int64 // msec
}
type MarginAssetInfo struct {
	Symbol         string // BTC
	IsBorrowable   bool
	IsMortgageable bool // 抵押
	UserMinBorrow  decimal.Decimal
	DelistTime     int64 // sec
}

// 资金账户资产
type FundingAsset struct {
	Symbol string          // BTC
	Total  decimal.Decimal // 总共
	Avail  decimal.Decimal // 可用
	Locked decimal.Decimal
}

type DepositAddress struct {
	Addr    string
	Network string
	Memo    string
}
type WithdrawalAddress struct {
	Symbol  string // BTC
	Addr    string
	Network string
	Memo    string
}

type WalletAssetInfo struct {
	Symbol            string // BTC
	IsTransferEnabled bool   // 仅限于BigOne使用
	TransferScale     int32  // 划转精度 仅限于BigOne使用
	BindNetworks      map[string]*WalletAssetBindNetworkInfo
}
type WalletAssetBindNetworkInfo struct {
	IsWithdrawalEnabled     bool
	IsDepositEnabled        bool
	WithdrawScale           int32 // 提现精度 仅限于BigOne使用
	WithdrawIntegerMultiple decimal.Decimal
	WithdrawFee             decimal.Decimal // 提现Fee
	MinWithdrawalAmount     decimal.Decimal
	MinDepositAmount        decimal.Decimal
}
