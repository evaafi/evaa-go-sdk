package transaction

import (
	"errors"
	"fmt"
	"math/big"

	"github.com/xssnick/tonutils-go/address"
	"github.com/xssnick/tonutils-go/tvm/cell"

	"github.com/evaafi/evaa-go-sdk/config"
)

var (
	ErrUnknownAsset        = errors.New("unknown asset")
	ErrInvalidSubaccountID = fmt.Errorf("subaccount id must be between %d and %d", -config.MaxSubaccountID, config.MaxSubaccountID)
)

type Builder interface {
	CreateSupplyBody(data *SupplyParameters, myAddress *address.Address) (*cell.Cell, error)
	CreateSupplyWithdrawBody(data *SupplyWithdrawParameters, myAddress *address.Address) (*cell.Cell, error)
	CreateWithdrawBody(data *WithdrawParameters, myAddress *address.Address) (*cell.Cell, error)
	CreateLiquidationBody(data *LiquidationParameters, myAddress *address.Address) (*cell.Cell, error)
}

type builder struct {
	config *config.Config
}

func NewBuilder(config *config.Config) Builder {
	return &builder{config: config}
}

// Options are the parameters shared by all the operations
type Options struct {
	QueryID         uint64
	IncludeUserCode bool
	// Payload is forwarded with the assets sent by the operation
	Payload      *cell.Cell
	SubaccountID int
	// CustomPayloadSaturation makes the contract add the missing value to forward the payload
	CustomPayloadSaturation bool
	// ResponseAddress receives the excess of a jetton transfer, the sender by default
	ResponseAddress *address.Address
	// ForwardAmount is the value forwarded to the master with jettons
	ForwardAmount *big.Int
}

func (o *Options) payload() *cell.Cell {
	if o.Payload == nil {
		return cell.BeginCell().EndCell()
	}
	return o.Payload
}

type SupplyParameters struct {
	Options
	Asset  *big.Int
	Amount *big.Int
	// ReturnRepayRemainings makes the contract return the part of the amount exceeding the repaid debt
	ReturnRepayRemainings bool
	// CustomPayloadRecipient is the address the payload is forwarded to
	CustomPayloadRecipient *address.Address
}

func (s *builder) CreateSupplyBody(data *SupplyParameters, myAddress *address.Address) (*cell.Cell, error) {
	asset, err := s.asset(data.Asset, &data.Options)
	if err != nil {
		return nil, err
	}
	if err = checkAmount(data.Amount, asset.IsGram()); err != nil {
		return nil, fmt.Errorf("wrong amount value: %w", err)
	}

	body := cell.BeginCell().MustStoreUInt(config.OpcodeSupply, 32)
	if asset.IsGram() {
		body.MustStoreUInt(data.QueryID, 64)
	}
	body.MustStoreInt(flag(data.IncludeUserCode), 2)
	if asset.IsGram() {
		body.MustStoreBigUInt(data.Amount, 64)
	}
	body.MustStoreAddr(myAddress).
		MustStoreRef(data.payload()).
		MustStoreInt(int64(data.SubaccountID), 16).
		MustStoreInt(flag(data.ReturnRepayRemainings), 2).
		MustStoreAddr(data.CustomPayloadRecipient).
		MustStoreInt(flag(data.CustomPayloadSaturation), 2)

	if asset.IsGram() {
		return body.EndCell(), nil
	}
	return s.jettonTransfer(&data.Options, data.Amount, config.FeeSupply, myAddress, body.EndCell()), nil
}

// SupplyWithdrawParameters describes an atomic supply and withdrawal, any of the amounts may be zero
type SupplyWithdrawParameters struct {
	Options
	SupplyAsset    *big.Int
	SupplyAmount   *big.Int
	WithdrawAsset  *big.Int
	WithdrawAmount *big.Int
	// WithdrawRecipient receives the withdrawn asset, the sender by default
	WithdrawRecipient *address.Address
	// TonForRepayRemainings is the value attached to the returned repay remainings
	TonForRepayRemainings *big.Int
	ReturnRepayRemainings bool
	// PriceData of the classic oracles, may be omitted when the operation requires no prices
	PriceData *cell.Cell
	// Pyth price data of pyth pools, may be omitted when the operation requires no prices
	Pyth *PythParameters
}

func (s *builder) CreateSupplyWithdrawBody(data *SupplyWithdrawParameters, myAddress *address.Address) (*cell.Cell, error) {
	asset, err := s.asset(data.SupplyAsset, &data.Options)
	if err != nil {
		return nil, err
	}
	if data.SupplyAmount == nil {
		data.SupplyAmount = new(big.Int)
	}
	if err = checkAmount(data.SupplyAmount, asset.IsGram()); err != nil {
		return nil, fmt.Errorf("wrong supplyAmount value: %w", err)
	}
	if data.WithdrawAsset == nil {
		return nil, ErrUnknownAsset
	}
	if data.WithdrawAmount == nil {
		data.WithdrawAmount = new(big.Int)
	}
	if err = checkAmount(data.WithdrawAmount, true); err != nil {
		return nil, fmt.Errorf("wrong withdrawAmount value: %w", err)
	}
	if data.TonForRepayRemainings == nil {
		data.TonForRepayRemainings = new(big.Int)
	}
	if err = checkAmount(data.TonForRepayRemainings, true); err != nil {
		return nil, fmt.Errorf("wrong tonForRepayRemainings value: %w", err)
	}
	withdrawRecipient := data.WithdrawRecipient
	if withdrawRecipient == nil {
		withdrawRecipient = myAddress
	}

	supplyData := cell.BeginCell()
	if asset.IsGram() {
		supplyData.MustStoreBigUInt(data.SupplyAmount, 64)
	}
	withdrawData := cell.BeginCell().
		MustStoreBigUInt(data.WithdrawAmount, 64).
		MustStoreBigUInt(data.WithdrawAsset, 256).
		MustStoreAddr(withdrawRecipient)
	generalData := cell.BeginCell().MustStoreInt(flag(data.IncludeUserCode), 2)
	if s.config.Pyth != nil {
		generalData.MustStoreDict(data.Pyth.refTokens())
	} else {
		generalData.MustStoreMaybeRef(data.PriceData)
	}
	generalData.MustStoreBigUInt(data.TonForRepayRemainings, 64).
		MustStoreRef(data.payload()).
		MustStoreInt(int64(data.SubaccountID), 16).
		MustStoreInt(flag(data.ReturnRepayRemainings), 2).
		MustStoreInt(flag(data.CustomPayloadSaturation), 2)
	operation := cell.BeginCell().
		MustStoreRef(supplyData.EndCell()).
		MustStoreRef(withdrawData.EndCell()).
		MustStoreRef(generalData.EndCell())

	if s.config.Pyth != nil && data.Pyth != nil {
		opcode := uint64(config.OpcodeSupplyWithdraw)
		if !asset.IsGram() {
			opcode = config.OpcodeSupplyWithdrawJetton
		}
		return s.pythOperation(&data.Options, data.Pyth, opcode, asset, data.SupplyAmount, config.FeeSupplyWithdraw, myAddress, operation.EndCell())
	}

	opcode, forwardAmount := uint64(config.OpcodeSupplyWithdraw), int64(config.FeeSupplyWithdraw)
	if s.config.Pyth != nil {
		opcode, forwardAmount = config.OpcodeSupplyWithdrawNoPrices, config.FeeSupplyWithdraw+config.FeeJettonFWD
	} else if data.PriceData == nil {
		opcode = config.OpcodeSupplyWithdrawNoPrices
	}
	body := cell.BeginCell().MustStoreUInt(opcode, 32)
	if asset.IsGram() {
		return body.MustStoreUInt(data.QueryID, 64).MustStoreBuilder(operation).EndCell(), nil
	}
	return s.jettonTransfer(&data.Options, data.SupplyAmount, forwardAmount, myAddress, body.MustStoreBuilder(operation).EndCell()), nil
}

type WithdrawParameters struct {
	Options
	Asset  *big.Int
	Amount *big.Int
	// Recipient receives the withdrawn asset, the sender by default
	Recipient             *address.Address
	ReturnRepayRemainings bool
	// PriceData of the classic oracles, may be omitted when the operation requires no prices
	PriceData *cell.Cell
	// Pyth price data of pyth pools, may be omitted when the operation requires no prices
	Pyth *PythParameters
}

// CreateWithdrawBody creates a supply-withdraw message which supplies nothing
func (s *builder) CreateWithdrawBody(data *WithdrawParameters, myAddress *address.Address) (*cell.Cell, error) {
	return s.CreateSupplyWithdrawBody(data.supplyWithdraw(), myAddress)
}

func (w *WithdrawParameters) supplyWithdraw() *SupplyWithdrawParameters {
	return &SupplyWithdrawParameters{
		Options:               w.Options,
		SupplyAsset:           config.GRAM.Sha256Hash(),
		WithdrawAsset:         w.Asset,
		WithdrawAmount:        w.Amount,
		WithdrawRecipient:     w.Recipient,
		ReturnRepayRemainings: w.ReturnRepayRemainings,
		PriceData:             w.PriceData,
		Pyth:                  w.Pyth,
	}
}

type LiquidationBaseData struct {
	BorrowerAddress     *address.Address
	LoanAsset           *big.Int
	CollateralAsset     *big.Int
	MinCollateralAmount *big.Int
	LiquidationAmount   *big.Int
}

type LiquidationParameters struct {
	Options
	*LiquidationBaseData
	// CustomPayloadRecipient is the address the payload is forwarded to
	CustomPayloadRecipient *address.Address
	// PriceData of the classic oracles
	PriceData *cell.Cell
	// Pyth price data of pyth pools
	Pyth *PythParameters
}

func NewLiquidationParameters(liquidationBaseData *LiquidationBaseData, priceData *cell.Cell) *LiquidationParameters {
	return &LiquidationParameters{LiquidationBaseData: liquidationBaseData, PriceData: priceData}
}
func (l *LiquidationParameters) SetQueryID(q uint64) *LiquidationParameters {
	l.QueryID = q
	return l
}
func (l *LiquidationParameters) SetIncludeUserCode(b bool) *LiquidationParameters {
	l.IncludeUserCode = b
	return l
}
func (l *LiquidationParameters) SetResponseAddress(responseAddress *address.Address) *LiquidationParameters {
	l.ResponseAddress = responseAddress
	return l
}
func (l *LiquidationParameters) SetForwardAmount(forwardAmount *big.Int) *LiquidationParameters {
	l.ForwardAmount = forwardAmount
	return l
}
func (l *LiquidationParameters) SetSubaccountID(subaccountID int) *LiquidationParameters {
	l.SubaccountID = subaccountID
	return l
}
func (l *LiquidationParameters) SetPayload(payload *cell.Cell, recipient *address.Address, saturation bool) *LiquidationParameters {
	l.Payload, l.CustomPayloadRecipient, l.CustomPayloadSaturation = payload, recipient, saturation
	return l
}
func (l *LiquidationParameters) SetPyth(pyth *PythParameters) *LiquidationParameters {
	l.Pyth = pyth
	return l
}

func (s *builder) CreateLiquidationBody(data *LiquidationParameters, myAddress *address.Address) (*cell.Cell, error) {
	if data.LiquidationBaseData == nil {
		return nil, errors.New("wrong liquidationBaseData value")
	}
	asset, err := s.asset(data.LoanAsset, &data.Options)
	if err != nil {
		return nil, err
	}
	if data.CollateralAsset == nil {
		return nil, ErrUnknownAsset
	}
	if err = checkAmount(data.MinCollateralAmount, true); err != nil {
		return nil, fmt.Errorf("wrong minCollateralAmount value: %w", err)
	}
	if err = checkAmount(data.LiquidationAmount, asset.IsGram()); err != nil {
		return nil, fmt.Errorf("wrong liquidationAmount value: %w", err)
	}
	if pyth := s.config.Pyth != nil; pyth && data.Pyth == nil || !pyth && data.PriceData == nil {
		return nil, errors.New("wrong priceData value")
	}

	liquidationAmount := new(big.Int)
	if asset.IsGram() {
		liquidationAmount = data.LiquidationAmount
	}
	operation := cell.BeginCell().
		MustStoreAddr(data.BorrowerAddress).
		MustStoreBigUInt(data.CollateralAsset, 256).
		MustStoreBigUInt(data.MinCollateralAmount, 64).
		MustStoreInt(flag(data.IncludeUserCode), 2).
		MustStoreBigUInt(liquidationAmount, 64)
	inner := cell.BeginCell().
		MustStoreRef(data.payload()).
		MustStoreInt(int64(data.SubaccountID), 16).
		MustStoreAddr(data.CustomPayloadRecipient).
		MustStoreInt(flag(data.CustomPayloadSaturation), 2).
		EndCell()

	if s.config.Pyth != nil {
		operation.MustStoreDict(data.Pyth.refTokens()).MustStoreRef(inner)
		return s.pythOperation(&data.Options, data.Pyth, config.OpcodeLiquidate, asset, data.LiquidationAmount, config.FeeLiquidationJettonFWD, myAddress, operation.EndCell())
	}

	operation.MustStoreRef(inner).MustStoreRef(data.PriceData)
	body := cell.BeginCell().MustStoreUInt(config.OpcodeLiquidate, 32)
	if asset.IsGram() {
		return body.MustStoreUInt(data.QueryID, 64).MustStoreBuilder(operation).EndCell(), nil
	}
	return s.jettonTransfer(&data.Options, data.LiquidationAmount, config.FeeLiquidationJettonFWD, myAddress, body.MustStoreBuilder(operation).EndCell()), nil
}

var gram = &config.AssetConfig{Name: config.GRAM, ID: config.GRAM.Sha256Hash(), Decimals: 9}

func isGram(id *big.Int) bool {
	return id != nil && id.Cmp(gram.ID) == 0
}

// asset returns the asset sent by an operation and validates the common options.
// The native asset is accepted even by pools not listing it, since an empty supply of it is a plain withdrawal.
func (s *builder) asset(id *big.Int, options *Options) (*config.AssetConfig, error) {
	if !config.IsValidSubaccountID(options.SubaccountID) {
		return nil, ErrInvalidSubaccountID
	}
	if isGram(id) {
		return gram, nil
	}
	if id == nil {
		return nil, ErrUnknownAsset
	}
	asset, ok := s.config.Assets[id.String()]
	if !ok {
		return nil, ErrUnknownAsset
	}
	return asset, nil
}

// jettonTransfer wraps the message to the master into a transfer of jettons to it
func (s *builder) jettonTransfer(options *Options, amount *big.Int, forwardAmount int64, myAddress *address.Address, message *cell.Cell) *cell.Cell {
	responseAddress := options.ResponseAddress
	if responseAddress == nil {
		responseAddress = myAddress
	}
	return cell.BeginCell().
		MustStoreUInt(config.OpcodeJettonTransfer, 32).
		MustStoreUInt(options.QueryID, 64).
		MustStoreBigCoins(amount).
		MustStoreAddr(s.config.MasterAddress).
		MustStoreAddr(responseAddress).
		MustStoreBoolBit(false).
		MustStoreBigCoins(forwardValue(options, forwardAmount)).
		MustStoreBoolBit(true).
		MustStoreRef(message).
		EndCell()
}

func forwardValue(options *Options, forwardAmount int64) *big.Int {
	if options.ForwardAmount != nil {
		return options.ForwardAmount
	}
	return big.NewInt(forwardAmount)
}

func checkAmount(amount *big.Int, uint64Only bool) error {
	if amount == nil || amount.Sign() < 0 {
		return errors.New("amount must not be negative")
	}
	if uint64Only && !amount.IsUint64() {
		return errors.New("amount overflows 64 bits")
	}
	return nil
}

func flag(b bool) int64 {
	if b {
		return -1
	}
	return 0
}
