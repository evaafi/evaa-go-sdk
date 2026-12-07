package transaction

import (
	"context"
	"fmt"
	"math/big"

	"github.com/xssnick/tonutils-go/address"
	"github.com/xssnick/tonutils-go/tlb"
	"github.com/xssnick/tonutils-go/ton/wallet"
	"github.com/xssnick/tonutils-go/tvm/cell"

	"github.com/evaafi/evaa-go-sdk/config"
	"github.com/evaafi/evaa-go-sdk/price"
)

type Wallet struct {
	config  *config.Config
	wallet  *wallet.Wallet
	builder Builder
}

func NewWallet(config *config.Config, wallet *wallet.Wallet, builder Builder) *Wallet {
	return &Wallet{config: config, wallet: wallet, builder: builder}
}

func (w *Wallet) SendSupply(ctx context.Context, data *SupplyParameters, wait bool) error {
	message, err := w.builder.CreateSupplyBody(data, w.wallet.WalletAddress())
	if err != nil {
		return fmt.Errorf("failed to create message, err: %w", err)
	}
	return w.send(ctx, data.Asset, data.Amount, &data.Options, config.FeeSupply, config.FeeJettonFWD, nil, message, wait)
}

func (w *Wallet) SendSupplyWithdraw(ctx context.Context, data *SupplyWithdrawParameters, wait bool) error {
	message, err := w.builder.CreateSupplyWithdrawBody(data, w.wallet.WalletAddress())
	if err != nil {
		return fmt.Errorf("failed to create message, err: %w", err)
	}
	// operations of pyth pools without prices forward more value with jettons
	fee := int64(config.FeeSupplyWithdraw)
	if w.config.Pyth != nil && data.Pyth == nil {
		fee += config.FeeJettonFWD
	}
	// the value attached to a supply of the native asset, jettons are transferred by the message itself
	amount := new(big.Int)
	for _, v := range []*big.Int{data.SupplyAmount, data.TonForRepayRemainings} {
		if v != nil {
			amount.Add(amount, v)
		}
	}
	return w.send(ctx, data.SupplyAsset, amount, &data.Options, fee, config.FeeJettonFWD, data.Pyth, message, wait)
}

func (w *Wallet) SendWithdraw(ctx context.Context, data *WithdrawParameters, wait bool) error {
	return w.SendSupplyWithdraw(ctx, data.supplyWithdraw(), wait)
}

func (w *Wallet) SendLiquidation(ctx context.Context, data *LiquidationParameters, wait bool) error {
	message, err := w.builder.CreateLiquidationBody(data, w.wallet.WalletAddress())
	if err != nil {
		return fmt.Errorf("failed to create message, err: %w", err)
	}
	return w.send(ctx, data.LoanAsset, data.LiquidationAmount, &data.Options, config.FeeLiquidation,
		config.FeeLiquidationJetton-config.FeeLiquidationJettonFWD, data.Pyth, message, wait)
}

func (w *Wallet) send(ctx context.Context, assetID, amount *big.Int, options *Options, fee, jettonFee int64, pyth *PythParameters, message *cell.Cell, wait bool) error {
	dst, value, err := w.route(assetID, amount, options, fee, jettonFee, pyth)
	if err != nil {
		return err
	}
	return w.wallet.Send(ctx, wallet.SimpleMessage(dst, tlb.FromNanoTON(value), message), wait)
}

// route returns the destination and the value of the message sending the amount of the asset with the fee for the master.
// The native asset is sent to the master or to the pyth contract proxying the operation,
// jettons are sent through the jetton wallet, which takes jettonFee.
func (w *Wallet) route(assetID, amount *big.Int, options *Options, fee, jettonFee int64, pyth *PythParameters) (*address.Address, *big.Int, error) {
	if !isGram(assetID) {
		jettonWallet, err := w.JettonWalletAddress(assetID)
		return jettonWallet, new(big.Int).Add(forwardValue(options, fee), big.NewInt(jettonFee)), err
	}
	value := new(big.Int).Add(amount, big.NewInt(fee))
	if w.config.Pyth == nil || pyth == nil {
		return w.config.MasterAddress, value, nil
	}
	value.Add(value, big.NewInt(config.FeeJettonFWD))
	return w.config.Pyth.Address, value.Add(value, price.PythUpdateFee(len(pyth.TargetFeeds))), nil
}

// JettonWalletAddress returns the address of the jetton wallet holding the pool asset
func (w *Wallet) JettonWalletAddress(assetID *big.Int) (*address.Address, error) {
	asset, ok := w.config.Assets[assetID.String()]
	if !ok {
		return nil, ErrUnknownAsset
	}
	jettonWallet, err := asset.GetJettonWalletAddress(w.wallet.WalletAddress())
	if err != nil {
		return nil, fmt.Errorf("failed to get jetton wallet address, err: %w", err)
	}
	return jettonWallet, nil
}
