package transaction

import (
	"bytes"
	"crypto/ed25519"
	"math/big"
	"testing"

	"github.com/xssnick/tonutils-go/ton/wallet"

	"github.com/evaafi/evaa-go-sdk/config"
)

func TestWallet_route(t *testing.T) {
	w, err := wallet.FromPrivateKey(nil, ed25519.NewKeyFromSeed(bytes.Repeat([]byte{1}, ed25519.SeedSize)), wallet.V4R2)
	if err != nil {
		t.Fatal(err)
	}
	classic := NewWallet(config.GetMainMainnetConfig(), w, nil)
	pythPool := NewWallet(config.GetPythTobMainnetConfig(), w, nil)
	usdtWallet, err := classic.JettonWalletAddress(usdtID)
	if err != nil {
		t.Fatal(err)
	}
	amount := big.NewInt(1_000_000_000)
	pyth := &PythParameters{TargetFeeds: []string{config.FeedGRAM, config.FeedUSDT}}

	for name, tc := range map[string]struct {
		wallet    *Wallet
		asset     *big.Int
		options   Options
		fee       int64
		jettonFee int64
		pyth      *PythParameters
		wantDst   string
		wantValue int64
	}{
		"supply gram":        {classic, gramID, Options{}, config.FeeSupply, config.FeeJettonFWD, nil, config.MasterMainnet, 1_250_000_000},
		"supply jetton":      {classic, usdtID, Options{}, config.FeeSupply, config.FeeJettonFWD, nil, usdtWallet.String(), 300_000_000},
		"forward amount":     {classic, usdtID, Options{ForwardAmount: big.NewInt(1e9)}, config.FeeSupply, config.FeeJettonFWD, nil, usdtWallet.String(), 1_050_000_000},
		"liquidation jetton": {classic, usdtID, Options{}, config.FeeLiquidation, config.FeeLiquidationJetton - config.FeeLiquidationJettonFWD, nil, usdtWallet.String(), config.FeeLiquidationJetton},
		"pyth proxy":         {pythPool, gramID, Options{}, config.FeeSupplyWithdraw, config.FeeJettonFWD, pyth, config.PythOracleMainnet, 1_000_000_000 + 480_000_000 + 50_000_000 + 192_000_002},
		"pyth without price": {pythPool, gramID, Options{}, config.FeeSupplyWithdraw, config.FeeJettonFWD, nil, config.PythTobMainnet, 1_480_000_000},
	} {
		dst, value, err := tc.wallet.route(tc.asset, amount, &tc.options, tc.fee, tc.jettonFee, tc.pyth)
		if err != nil {
			t.Fatalf("%s: %s", name, err)
		}
		if dst.String() != tc.wantDst || value.Int64() != tc.wantValue {
			t.Errorf("%s: want %d to %s, got %s to %s", name, tc.wantValue, tc.wantDst, value, dst)
		}
	}

	if _, _, err = classic.route(config.CATI.Sha256Hash(), amount, &Options{}, 0, 0, nil); err != ErrUnknownAsset {
		t.Errorf("err want %v, got %v", ErrUnknownAsset, err)
	}
}
