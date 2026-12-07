package transaction

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"os"
	"testing"

	"github.com/xssnick/tonutils-go/address"
	"github.com/xssnick/tonutils-go/tvm/cell"

	"github.com/evaafi/evaa-go-sdk/config"
)

var (
	user  = address.MustParseAddr("EQBOq441r0EiLi1VXlH_-ez9piPIe_4Kyzk5zNk04jTgfiIH")
	other = address.MustParseAddr("UQBlB6eFlc-to_YqCabuBtSWFyY8uYm7Y6G39ADdiKvzi389")

	payload   = cell.BeginCell().MustStoreUInt(123, 32).EndCell()
	priceData = cell.BeginCell().MustStoreUInt(0xdeadbeef, 32).MustStoreRef(cell.BeginCell().MustStoreUInt(1, 8).EndCell()).EndCell()

	gramID  = config.GRAM.Sha256Hash()
	usdtID  = config.USDT.Sha256Hash()
	jusdtID = config.JUSDT.Sha256Hash()
)

// TestBuilder compares the messages with the ones built by @evaafi/sdk 1.0.2 for the same parameters
func TestBuilder(t *testing.T) {
	var want map[string]string
	raw, err := os.ReadFile("testdata/messages.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}

	update, err := hex.DecodeString(want["pyth_update"])
	if err != nil {
		t.Fatal(err)
	}
	var updateCell *cell.Cell
	for i := len(update) / 127 * 127; i >= 0; i -= 127 {
		chunk := update[i:min(i+127, len(update))]
		b := cell.BeginCell().MustStoreSlice(chunk, 8*uint(len(chunk)))
		if updateCell != nil {
			b.MustStoreRef(updateCell)
		}
		updateCell = b.EndCell()
	}
	pyth := func(refAssets ...*big.Int) *PythParameters {
		return &PythParameters{
			PriceData:      updateCell,
			TargetFeeds:    []string{config.FeedGRAM, config.FeedUSDT},
			RefAssets:      refAssets,
			MinPublishTime: 1_700_000_000,
			MaxPublishTime: 1_700_000_120,
			PublishGap:     DefaultPythPublishGap,
			MaxStaleness:   DefaultPythMaxStaleness,
		}
	}

	classic := NewBuilder(config.GetMainMainnetConfig())
	stable := NewBuilder(config.GetStableMainnetConfig())
	pythPool := NewBuilder(config.GetPythTobMainnetConfig())
	liquidation := func(loan, collateral *big.Int, minCollateral, amount int64) *LiquidationBaseData {
		return &LiquidationBaseData{
			BorrowerAddress:     other,
			LoanAsset:           loan,
			CollateralAsset:     collateral,
			MinCollateralAmount: big.NewInt(minCollateral),
			LiquidationAmount:   big.NewInt(amount),
		}
	}

	messages := map[string]func() (*cell.Cell, error){
		"pyth_update_cell": func() (*cell.Cell, error) { return updateCell, nil },
		"supply_gram": func() (*cell.Cell, error) {
			return classic.CreateSupplyBody(&SupplyParameters{
				Options: Options{QueryID: 7, IncludeUserCode: true},
				Asset:   gramID,
				Amount:  big.NewInt(1_000_000_000),
			}, user)
		},
		"supply_gram_options": func() (*cell.Cell, error) {
			return classic.CreateSupplyBody(&SupplyParameters{
				Options:                Options{QueryID: 8, Payload: payload, SubaccountID: -5, CustomPayloadSaturation: true},
				Asset:                  gramID,
				Amount:                 big.NewInt(2_500_000_000),
				ReturnRepayRemainings:  true,
				CustomPayloadRecipient: other,
			}, user)
		},
		"supply_jetton": func() (*cell.Cell, error) {
			return classic.CreateSupplyBody(&SupplyParameters{
				Options: Options{QueryID: 9, IncludeUserCode: true},
				Asset:   usdtID,
				Amount:  big.NewInt(1_000_000),
			}, user)
		},
		"supply_jetton_options": func() (*cell.Cell, error) {
			return classic.CreateSupplyBody(&SupplyParameters{
				Options:                Options{QueryID: 10, IncludeUserCode: true, Payload: payload, SubaccountID: 12, ResponseAddress: other, ForwardAmount: big.NewInt(300_000_000)},
				Asset:                  usdtID,
				Amount:                 big.NewInt(3_000_000),
				CustomPayloadRecipient: other,
			}, user)
		},
		"sw_gram_prices": func() (*cell.Cell, error) {
			return classic.CreateSupplyWithdrawBody(&SupplyWithdrawParameters{
				Options:               Options{QueryID: 11, IncludeUserCode: true, Payload: payload, SubaccountID: 3, CustomPayloadSaturation: true},
				SupplyAsset:           gramID,
				SupplyAmount:          big.NewInt(1_000_000_000),
				WithdrawAsset:         usdtID,
				WithdrawAmount:        big.NewInt(500_000),
				TonForRepayRemainings: big.NewInt(10_000_000),
				ReturnRepayRemainings: true,
				PriceData:             priceData,
			}, user)
		},
		"sw_gram_no_prices": func() (*cell.Cell, error) {
			return classic.CreateSupplyWithdrawBody(&SupplyWithdrawParameters{
				Options:       Options{QueryID: 11, IncludeUserCode: true},
				SupplyAsset:   gramID,
				SupplyAmount:  big.NewInt(1_000_000_000),
				WithdrawAsset: config.TSTON.Sha256Hash(),
			}, user)
		},
		"sw_jetton_prices": func() (*cell.Cell, error) {
			return classic.CreateSupplyWithdrawBody(&SupplyWithdrawParameters{
				Options:           Options{QueryID: 11, IncludeUserCode: true},
				SupplyAsset:       usdtID,
				SupplyAmount:      big.NewInt(2_000_000),
				WithdrawAsset:     gramID,
				WithdrawAmount:    big.NewInt(700_000_000),
				WithdrawRecipient: other,
				PriceData:         priceData,
			}, user)
		},
		"sw_jetton_no_prices": func() (*cell.Cell, error) {
			return classic.CreateSupplyWithdrawBody(&SupplyWithdrawParameters{
				Options:       Options{QueryID: 11, IncludeUserCode: true, ResponseAddress: other, ForwardAmount: big.NewInt(600_000_000)},
				SupplyAsset:   usdtID,
				SupplyAmount:  big.NewInt(2_000_000),
				WithdrawAsset: config.USDE.Sha256Hash(),
			}, user)
		},
		"withdraw_prices": func() (*cell.Cell, error) {
			return classic.CreateWithdrawBody(&WithdrawParameters{
				Options:   Options{QueryID: 12, IncludeUserCode: true},
				Asset:     usdtID,
				Amount:    big.NewInt(1_500_000),
				PriceData: priceData,
			}, user)
		},
		"withdraw_no_prices": func() (*cell.Cell, error) {
			return classic.CreateWithdrawBody(&WithdrawParameters{
				Options: Options{QueryID: 13, Payload: payload, SubaccountID: 2},
				Asset:   gramID,
				Amount:  big.NewInt(5_000_000_000),
			}, user)
		},
		"withdraw_stable_pool": func() (*cell.Cell, error) {
			return stable.CreateWithdrawBody(&WithdrawParameters{
				Options:   Options{QueryID: 14, IncludeUserCode: true},
				Asset:     config.USDE.Sha256Hash(),
				Amount:    big.NewInt(1_000),
				PriceData: priceData,
			}, user)
		},
		"liquidation_gram": func() (*cell.Cell, error) {
			return classic.CreateLiquidationBody(NewLiquidationParameters(liquidation(gramID, usdtID, 900_000, 400_000_000), priceData).
				SetQueryID(15).SetIncludeUserCode(true), user)
		},
		"liquidation_jetton": func() (*cell.Cell, error) {
			return classic.CreateLiquidationBody(NewLiquidationParameters(liquidation(usdtID, gramID, 550_008_455_532, 2_375_549_479), priceData).
				SetQueryID(15).SetIncludeUserCode(true).SetSubaccountID(-1).SetPayload(payload, other, true), user)
		},
		"pyth_sw_gram": func() (*cell.Cell, error) {
			return pythPool.CreateSupplyWithdrawBody(&SupplyWithdrawParameters{
				Options:        Options{QueryID: 11, IncludeUserCode: true, SubaccountID: 4},
				SupplyAsset:    gramID,
				SupplyAmount:   big.NewInt(1_000_000_000),
				WithdrawAsset:  usdtID,
				WithdrawAmount: big.NewInt(500_000),
				Pyth:           pyth(jusdtID),
			}, user)
		},
		"pyth_sw_jetton": func() (*cell.Cell, error) {
			return pythPool.CreateSupplyWithdrawBody(&SupplyWithdrawParameters{
				Options:        Options{QueryID: 11, IncludeUserCode: true, Payload: payload},
				SupplyAsset:    jusdtID,
				SupplyAmount:   big.NewInt(2_000_000),
				WithdrawAsset:  gramID,
				WithdrawAmount: big.NewInt(100_000_000),
				Pyth:           pyth(jusdtID),
			}, user)
		},
		"pyth_sw_gram_no_prices": func() (*cell.Cell, error) {
			return pythPool.CreateSupplyWithdrawBody(&SupplyWithdrawParameters{
				Options:       Options{QueryID: 11, IncludeUserCode: true},
				SupplyAsset:   gramID,
				SupplyAmount:  big.NewInt(1_000_000_000),
				WithdrawAsset: usdtID,
			}, user)
		},
		"pyth_sw_jetton_no_prices": func() (*cell.Cell, error) {
			return pythPool.CreateSupplyWithdrawBody(&SupplyWithdrawParameters{
				Options:       Options{QueryID: 11, IncludeUserCode: true},
				SupplyAsset:   usdtID,
				SupplyAmount:  big.NewInt(2_000_000),
				WithdrawAsset: gramID,
			}, user)
		},
		"pyth_withdraw": func() (*cell.Cell, error) {
			return pythPool.CreateWithdrawBody(&WithdrawParameters{
				Options: Options{QueryID: 16, IncludeUserCode: true},
				Asset:   usdtID,
				Amount:  big.NewInt(1_500_000),
				Pyth:    pyth(),
			}, user)
		},
		"pyth_liquidation_gram": func() (*cell.Cell, error) {
			return pythPool.CreateLiquidationBody(NewLiquidationParameters(liquidation(gramID, usdtID, 900_000, 400_000_000), nil).
				SetQueryID(15).SetIncludeUserCode(true).SetPyth(pyth(jusdtID)), user)
		},
		"pyth_liquidation_jetton": func() (*cell.Cell, error) {
			return pythPool.CreateLiquidationBody(NewLiquidationParameters(liquidation(usdtID, gramID, 550_008_455_532, 2_375_549_479), nil).
				SetQueryID(15).SetIncludeUserCode(true).SetPayload(nil, other, false).SetPyth(pyth(jusdtID)), user)
		},
	}
	delete(want, "pyth_update")
	if len(messages) != len(want) {
		t.Fatalf("messages want %d, got %d", len(want), len(messages))
	}
	for name, create := range messages {
		t.Run(name, func(t *testing.T) {
			message, err := create()
			if err != nil {
				t.Fatal(err)
			}
			if got := hex.EncodeToString(message.Hash()); got != want[name] {
				t.Errorf("hash want %s, got %s\n%s", want[name], got, message.Dump())
			}
		})
	}
}

func TestBuilder_validation(t *testing.T) {
	b := NewBuilder(config.GetMainMainnetConfig())

	_, err := b.CreateSupplyBody(&SupplyParameters{Options: Options{SubaccountID: -1 << 15}, Asset: gramID, Amount: big.NewInt(1)}, user)
	if !errors.Is(err, ErrInvalidSubaccountID) {
		t.Errorf("subaccount id err want %v, got %v", ErrInvalidSubaccountID, err)
	}
	_, err = b.CreateSupplyBody(&SupplyParameters{Asset: config.CATI.Sha256Hash(), Amount: big.NewInt(1)}, user)
	if !errors.Is(err, ErrUnknownAsset) {
		t.Errorf("asset err want %v, got %v", ErrUnknownAsset, err)
	}
	if _, err = b.CreateSupplyBody(&SupplyParameters{Asset: gramID, Amount: new(big.Int).Lsh(big.NewInt(1), 64)}, user); err == nil {
		t.Error("amount overflow is not rejected")
	}
	if _, err = b.CreateLiquidationBody(NewLiquidationParameters(&LiquidationBaseData{
		BorrowerAddress: other, LoanAsset: gramID, CollateralAsset: usdtID, MinCollateralAmount: big.NewInt(1), LiquidationAmount: big.NewInt(1),
	}, nil), user); err == nil {
		t.Error("liquidation without prices is not rejected")
	}
}
