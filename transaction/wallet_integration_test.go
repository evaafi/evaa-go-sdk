//go:build integration
// +build integration

package transaction_test

import (
	"context"
	"math/big"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/xssnick/tonutils-go/liteclient"
	"github.com/xssnick/tonutils-go/ton"
	"github.com/xssnick/tonutils-go/ton/wallet"

	"github.com/evaafi/evaa-go-sdk/asset"
	"github.com/evaafi/evaa-go-sdk/config"
	"github.com/evaafi/evaa-go-sdk/price"
	"github.com/evaafi/evaa-go-sdk/principal"
	"github.com/evaafi/evaa-go-sdk/transaction"
)

const emptyWalletSeedEnvFatalMsg = "WALLET_SEED not found in environment"
const emptyWalletSeed2EnvFatalMsg = "WALLET_SEED2 not found in environment"

var _seed = os.Getenv("WALLET_SEED")
var _seed2 = os.Getenv("WALLET_SEED2")

func TestWallet_SendWithdraw(t *testing.T) {
	if _seed == "" {
		t.Fatal(emptyWalletSeedEnvFatalMsg)
	}
	seed := strings.Split(_seed, " ")
	ctx := context.Background()

	cfg := config.GetClassicTobTestnetConfig()

	client := liteclient.NewConnectionPool()
	err := client.AddConnectionsFromConfigUrl(ctx, "https://ton.org/testnet-global.config.json")
	if err != nil {
		t.Fatal(err)
	}
	api := ton.NewAPIClient(client)
	masterchainInfo, err := api.CurrentMasterchainInfo(ctx)
	if err != nil {
		t.Fatal(err)
	}

	masterAccount, err := api.WaitForBlock(masterchainInfo.SeqNo).GetAccount(ctx, masterchainInfo, cfg.MasterAddress)
	if err != nil {
		t.Fatal(err)
	}
	assetService := asset.NewParser(cfg)
	if _, err = assetService.SetMaster(masterAccount.Data); err != nil {
		t.Fatal(err)
	}

	w, err := wallet.FromSeed(api, seed, wallet.ConfigV5R1Final{
		NetworkGlobalID: wallet.TestnetGlobalID,
		Workchain:       0,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Log(w.WalletAddress())
	transactionService := transaction.NewWallet(cfg, w, transaction.NewBuilder(cfg))
	principalService := principal.NewService(cfg)
	priceService := price.NewCollector(cfg)
	gram := config.GRAM.Sha256Hash()

	userSCAddress, err := principalService.CalculateUserSCAddress(w.WalletAddress())
	if err != nil {
		t.Fatal(err)
	}
	userSCAccount, err := api.WaitForBlock(masterchainInfo.SeqNo).GetAccount(ctx, masterchainInfo, userSCAddress)
	if err != nil {
		t.Fatal(err)
	}

	if !userSCAccount.IsActive {
		amount := big.NewInt(1_000_000_000)
		t.Log("supply", amount)
		err = transactionService.SendSupply(ctx, &transaction.SupplyParameters{
			Options: transaction.Options{IncludeUserCode: true},
			Asset:   gram,
			Amount:  amount,
		}, true)
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Second)

		masterchainInfo, err = api.CurrentMasterchainInfo(ctx)
		if err != nil {
			t.Fatal(err)
		}
		userSCAccount, err = api.WaitForBlock(masterchainInfo.SeqNo).GetAccount(ctx, masterchainInfo, userSCAddress)
		if err != nil {
			t.Fatal(err)
		}
	}

	userSC := principal.NewUserSC(userSCAddress)
	if _, err = userSC.SetAccData(userSCAccount.Data); err != nil {
		t.Fatal(err)
	}

	// liquidations are checked against spot prices
	spotPrices, err := priceService.GetPricesForLiquidate(ctx, userSC.Principals())
	if err != nil {
		t.Fatal(err)
	}
	if health, liquidationAmount, minCollateralAmount, ok := principalService.CalculateLiquidationData(userSC, assetService, spotPrices); ok {
		t.Log("liq", liquidationAmount, minCollateralAmount)
		liqBody := &transaction.LiquidationBaseData{
			BorrowerAddress:     w.WalletAddress(),
			LoanAsset:           health.GreatestLoanAsset,
			CollateralAsset:     health.GreatestCollateralAsset,
			MinCollateralAmount: minCollateralAmount.Sub(minCollateralAmount, big.NewInt(10)),
			LiquidationAmount:   liquidationAmount,
		}
		if _seed2 == "" {
			t.Fatal(emptyWalletSeed2EnvFatalMsg)
		}
		seed2 := strings.Split(_seed2, " ")
		liqW, err := wallet.FromSeed(api, seed2, wallet.V4R2)
		if err != nil {
			t.Fatal(err)
		}
		err = transaction.NewWallet(cfg, liqW, transaction.NewBuilder(cfg)).SendLiquidation(ctx,
			transaction.NewLiquidationParameters(liqBody, spotPrices.Data()).SetIncludeUserCode(true), true)
		if err != nil {
			t.Fatal(err)
		}
		return
	}

	// withdrawals are checked against TWAP prices, which are not required without a debt
	prices, err := priceService.GetPricesForSupplyWithdraw(ctx, userSC.Principals(), nil, gram, false)
	if err != nil {
		t.Fatal(err)
	}
	amount := principalService.CalculateMaximumWithdrawAmount(userSC, assetService, prices, gram.String())
	t.Log("withdraw", amount)

	err = transactionService.SendWithdraw(ctx, &transaction.WithdrawParameters{
		Options:   transaction.Options{IncludeUserCode: true},
		Asset:     gram,
		Amount:    amount,
		PriceData: prices.Data(),
	}, true)
	if err != nil {
		t.Fatal(err)
	}
}
