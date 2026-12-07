package principal

import (
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"os"
	"testing"

	"github.com/evaafi/evaa-go-sdk/asset"
	"github.com/evaafi/evaa-go-sdk/config"
)

type amount struct{ *big.Int }

func (a *amount) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	var ok bool
	if a.Int, ok = new(big.Int).SetString(s, 10); !ok {
		return fmt.Errorf("invalid amount %q", s)
	}
	return nil
}

type scenarioAsset struct {
	Name                     config.Asset
	Decimals                 amount
	CollateralFactor         amount
	LiquidationThreshold     amount
	LiquidationBonus         amount
	OriginationFee           amount
	Dust                     amount
	LiquidationReserveFactor amount
	HeCategory               int
	HeCollateralFactor       amount
	HeLiquidationThreshold   amount
	SRate                    amount
	BRate                    amount
	TotalSupply              amount
	TotalBorrow              amount
	Balance                  amount
	Price                    amount
	Principal                amount
}

// scenario is a user position with the values calculated for it by @evaafi/sdk 1.0.2. The liquidation amounts
// are not the ones of that SDK: it keeps the reserve by the factor of the loan asset, the contract and this SDK
// by the one of the collateral asset
type scenario struct {
	// HE is the source of high efficiency categories: the pool config or the configs of the assets
	HE     string
	Assets []scenarioAsset
	Want   struct {
		TotalDebt                  amount
		TotalLimit                 amount
		TotalSupply                amount
		ActiveHeCategory           int
		Liquidatable               bool
		HeCategory                 int
		ExceedsStandardBorrowLimit bool
		AvailableToBorrow          amount
		AvailableToBorrowEMode     amount
		EModeCategory              int
		MaxWithdraw                []amount
		BorrowLimits               []amount
		BorrowLimitsEMode          []amount
		Repay                      struct {
			ActiveHeCategory int
			RequiredRepay    amount
			Amounts          map[config.Asset]amount
		}
		Liquidation *struct {
			LoanAsset         config.Asset
			LoanValue         amount
			CollateralAsset   config.Asset
			CollateralValue   amount
			LiquidationAmount amount
			CollateralAmount  amount
		}
		Predict struct {
			Asset        config.Asset
			Change       asset.BalanceChange
			Amount       amount
			HealthFactor float64
		}
	}
}

type scenarioAssets map[string]*scenarioAsset

func (a scenarioAssets) Assets() map[string]*big.Int {
	ids := make(map[string]*big.Int, len(a))
	for id, v := range a {
		ids[id] = v.Name.Sha256Hash()
	}
	return ids
}

func (a scenarioAssets) Config(id string) *asset.Config {
	v := a[id]
	return &asset.Config{
		Decimals:                 v.Decimals.Int,
		CollateralFactor:         v.CollateralFactor.Int,
		LiquidationThreshold:     v.LiquidationThreshold.Int,
		LiquidationBonus:         v.LiquidationBonus.Int,
		OriginationFee:           v.OriginationFee.Int,
		Dust:                     v.Dust.Int,
		LiquidationReserveFactor: v.LiquidationReserveFactor.Int,
		HeCategory:               v.HeCategory,
		HeCollateralFactor:       v.HeCollateralFactor.Int,
		HeLiquidationThreshold:   v.HeLiquidationThreshold.Int,
	}
}

func (a scenarioAssets) Data(id string) *asset.Data {
	v := a[id]
	return &asset.Data{SRate: v.SRate.Int, BRate: v.BRate.Int, TotalSupply: v.TotalSupply.Int, TotalBorrow: v.TotalBorrow.Int, Balance: v.Balance.Int}
}

func (a scenarioAssets) Get(id string) *big.Int {
	return a[id].Price.Int
}

func loadScenarios(t *testing.T) []*scenario {
	raw, err := os.ReadFile("testdata/scenarios.json")
	if err != nil {
		t.Fatal(err)
	}
	var scenarios []*scenario
	if err = json.Unmarshal(raw, &scenarios); err != nil {
		t.Fatal(err)
	}
	return scenarios
}

func equal(t *testing.T, name string, want amount, got *big.Int) {
	t.Helper()
	if got == nil || want.Cmp(got) != 0 {
		t.Errorf("%s want %s, got %s", name, want, got)
	}
}

// user returns the assets of the scenario and its user
func (sc *scenario) user() (scenarioAssets, UserBalancer) {
	assets := scenarioAssets{}
	principals := map[string]*big.Int{}
	for j := range sc.Assets {
		a := &sc.Assets[j]
		assets[a.Name.ID()] = a
		principals[a.Name.ID()] = a.Principal.Int
	}
	return assets, NewUserSC(nil).SetPrincipals(principals)
}

func TestService_scenarios(t *testing.T) {
	for i, sc := range loadScenarios(t) {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			cfg := config.GetMainMainnetConfig()
			if sc.HE != "pool" {
				cfg.HECategories = nil
			}
			service := NewService(cfg)
			assets, user := sc.user()
			want := sc.Want

			health := service.CalculateHealth(user, assets, assets)
			equal(t, "TotalDebt", want.TotalDebt, health.TotalDebt)
			equal(t, "TotalLimit", want.TotalLimit, health.TotalLimit)
			equal(t, "TotalSupply", want.TotalSupply, health.TotalSupply)
			if health.ActiveHeCategory != want.ActiveHeCategory || service.ActiveHeCategory(user, assets, assets) != want.ActiveHeCategory {
				t.Errorf("ActiveHeCategory want %d, got %d", want.ActiveHeCategory, health.ActiveHeCategory)
			}
			if health.IsLiquidatable() != want.Liquidatable {
				t.Errorf("IsLiquidatable want %v, got %v", want.Liquidatable, health.IsLiquidatable())
			}
			if health.Unpriced {
				t.Error("Unpriced want false, got true")
			}
			if got := service.DetermineHeCategory(user, assets, assets); got != want.HeCategory {
				t.Errorf("DetermineHeCategory want %d, got %d", want.HeCategory, got)
			}
			if got := service.ExceedsStandardBorrowLimit(user, assets, assets); got != want.ExceedsStandardBorrowLimit {
				t.Errorf("ExceedsStandardBorrowLimit want %v, got %v", want.ExceedsStandardBorrowLimit, got)
			}

			equal(t, "GetAvailableToBorrow", want.AvailableToBorrow, service.GetAvailableToBorrow(user, assets, assets))
			available, category := service.GetAvailableToBorrowWithEMode(user, assets, assets)
			equal(t, "GetAvailableToBorrowWithEMode", want.AvailableToBorrowEMode, available)
			if category != want.EModeCategory {
				t.Errorf("GetAvailableToBorrowWithEMode category want %d, got %d", want.EModeCategory, category)
			}
			for j, a := range sc.Assets {
				id := a.Name.ID()
				equal(t, "CalculateMaximumWithdrawAmount "+string(a.Name), want.MaxWithdraw[j], service.CalculateMaximumWithdrawAmount(user, assets, assets, id))
				equal(t, "CalculateBorrowLimit "+string(a.Name), want.BorrowLimits[j], service.CalculateBorrowLimit(user, assets, assets, id, false))
				equal(t, "CalculateBorrowLimit eMode "+string(a.Name), want.BorrowLimitsEMode[j], service.CalculateBorrowLimit(user, assets, assets, id, true))
			}

			repay := service.CalculateRepayToExitEMode(user, assets, assets)
			if repay.ActiveHeCategory != want.Repay.ActiveHeCategory || !repay.EnoughPriceData || len(repay.RepayAmounts) != len(want.Repay.Amounts) {
				t.Errorf("CalculateRepayToExitEMode want %+v, got %+v", want.Repay, repay)
			}
			equal(t, "RequiredRepay", want.Repay.RequiredRepay, repay.RequiredRepay)
			for name, amount := range want.Repay.Amounts {
				equal(t, "RepayAmounts "+string(name), amount, repay.RepayAmounts[name.ID()])
			}

			_, liquidationAmount, collateralAmount, ok := service.CalculateLiquidationData(user, assets, assets)
			if ok != (want.Liquidation != nil) {
				t.Fatalf("CalculateLiquidationData ok want %v, got %v", want.Liquidation != nil, ok)
			}
			if ok {
				equal(t, "GreatestLoanAsset", amount{want.Liquidation.LoanAsset.Sha256Hash()}, health.GreatestLoanAsset)
				equal(t, "GreatestLoanValue", want.Liquidation.LoanValue, health.GreatestLoanValue)
				equal(t, "GreatestCollateralAsset", amount{want.Liquidation.CollateralAsset.Sha256Hash()}, health.GreatestCollateralAsset)
				equal(t, "GreatestCollateralValue", want.Liquidation.CollateralValue, health.GreatestCollateralValue)
				equal(t, "liquidationAmount", want.Liquidation.LiquidationAmount, liquidationAmount)
				equal(t, "collateralAmount", want.Liquidation.CollateralAmount, collateralAmount)
			}

			predict := want.Predict
			got := service.PredictHealthFactorAfter(user, assets, assets, predict.Asset.ID(), predict.Change, predict.Amount.Int)
			if math.Abs(got-predict.HealthFactor) > 1e-12 {
				t.Errorf("PredictHealthFactorAfter want %v, got %v", predict.HealthFactor, got)
			}
		})
	}
}

func TestService_PredictHealthFactor(t *testing.T) {
	sc := loadScenarios(t)[0]
	service := NewService(config.GetMainMainnetConfig())
	assets := scenarioAssets{}
	for j := range sc.Assets {
		assets[sc.Assets[j].Name.ID()] = &sc.Assets[j]
	}
	gram, usdt := config.GRAM.ID(), config.USDT.ID()
	user := NewUserSC(nil).SetPrincipals(map[string]*big.Int{gram: big.NewInt(1_000_000_000_000)})

	if hf := service.PredictHealthFactor(user, assets, assets, "", nil); hf != 1 {
		t.Errorf("healthFactor want 1, got %f", hf)
	}
	change := NewCalculator(assets, assets, service.config).PrincipalFromValue(new(big.Int).Neg(service.GetAvailableToBorrow(user, assets, assets)), usdt)
	hf := service.PredictHealthFactor(user, assets, assets, usdt, change)
	if hf <= 0 || hf >= 1 {
		t.Errorf("healthFactor after borrowing the whole limit want between 0 and 1, got %f", hf)
	}
	borrower := user.ChangePrincipal(usdt, change)
	if got := service.PredictHealthFactor(borrower, assets, assets, usdt, big.NewInt(0)); got != hf {
		t.Errorf("healthFactor want %f, got %f", hf, got)
	}
	if left := service.GetAvailableToBorrow(borrower, assets, assets); left.CmpAbs(big.NewInt(config.AssetPriceScale/1000)) > 0 {
		t.Errorf("availableToBorrow want about 0, got %s", left)
	}
}

func TestService_unpriced(t *testing.T) {
	sc := loadScenarios(t)[0]
	service := NewService(config.GetMainMainnetConfig())
	assets := scenarioAssets{}
	for j := range sc.Assets {
		assets[sc.Assets[j].Name.ID()] = &sc.Assets[j]
	}
	gram, usdt := config.GRAM.ID(), config.USDT.ID()
	user := NewUserSC(nil).SetPrincipals(map[string]*big.Int{gram: big.NewInt(1_000_000_000_000), usdt: big.NewInt(-1_000_000)})
	prices := Prices{gram: assets.Get(gram)}

	if health := service.CalculateHealth(user, assets, prices); !health.Unpriced || health.TotalDebt.Sign() != 0 {
		t.Errorf("health want unpriced debt, got %+v", health)
	}
	if available := service.GetAvailableToBorrow(user, assets, prices); available.Sign() != 0 {
		t.Errorf("availableToBorrow want 0, got %s", available)
	}
	if amount := service.CalculateMaximumWithdrawAmount(user, assets, prices, usdt); amount.Sign() != 0 {
		t.Errorf("maximumWithdrawAmount want 0, got %s", amount)
	}
}

type Prices map[string]*big.Int

func (p Prices) Get(asset string) *big.Int {
	return p[asset]
}

func TestService_LiquidationAmounts(t *testing.T) {
	// GRAM secures debts in tsUSDe, the greatest one, and in USDT; the debt is bad, the whole collateral is seized
	sc := loadScenarios(t)[3]
	service := NewService(config.GetMainMainnetConfig())
	assets, user := sc.user()
	gram, tsusde, usdt := config.GRAM.ID(), config.TSUSDE.ID(), config.USDT.ID()
	health := service.CalculateHealth(user, assets, assets)
	if health.GreatestLoanAsset.String() != tsusde || health.GreatestCollateralAsset.String() != gram {
		t.Fatalf("unexpected health %+v", health)
	}
	liquidation, collateral, badDebt := service.LiquidationAmounts(health, tsusde, gram, assets, assets)
	_, wantLiquidation, wantCollateral, _ := service.CalculateLiquidationData(user, assets, assets)
	if liquidation.Cmp(wantLiquidation) != 0 || collateral.Cmp(wantCollateral) != 0 || !badDebt {
		t.Fatalf("the amounts %s, %s differ from the liquidation data %s, %s", liquidation, collateral, wantLiquidation, wantCollateral)
	}

	// the reserve is the one of the collateral: a reserve factor of the loan changes nothing
	assets[tsusde].LiquidationReserveFactor = amount{big.NewInt(0)}
	if same, _, _ := service.LiquidationAmounts(health, tsusde, gram, assets, assets); same.Cmp(liquidation) != 0 {
		t.Errorf("the factor of the loan changed the amount %s to %s", liquidation, same)
	}
	assets[gram].LiquidationReserveFactor = amount{big.NewInt(0)}
	repaid, sameCollateral, _ := service.LiquidationAmounts(health, tsusde, gram, assets, assets)
	if want := mulDiv(liquidation, big.NewInt(10_000-2832), big.NewInt(10_000)); new(big.Int).Sub(repaid, want).CmpAbs(big.NewInt(1)) > 0 || sameCollateral.Cmp(collateral) != 0 {
		t.Errorf("without the reserve of the collateral %s is transferred, want %s", repaid, want)
	}

	// a liquidator repaying USDT only chooses that loan: the amount is of USDT, the collateral is the one
	// the value of that loan buys
	usdtValue := mulDiv(new(big.Int).Neg(user.Balance(usdt, assets.Data(usdt), false, nil)), assets.Get(usdt), assets.Config(usdt).Scale())
	chosen := *health
	chosen.GreatestLoanAsset, chosen.GreatestLoanValue = config.USDT.Sha256Hash(), usdtValue
	usdtAmount, usdtCollateral, _ := service.LiquidationAmounts(&chosen, usdt, gram, assets, assets)
	if want := mulDiv(usdtValue, assets.Config(usdt).Scale(), assets.Get(usdt)); new(big.Int).Sub(usdtAmount, want).CmpAbs(big.NewInt(1)) > 0 {
		t.Errorf("the whole USDT loan %s is transferred, want %s", usdtAmount, want)
	}
	if usdtCollateral.Cmp(collateral) >= 0 {
		t.Errorf("the smaller loan gives %s of the collateral, the greatest one %s", usdtCollateral, collateral)
	}
}

// BenchmarkService_LiquidationAmounts is the work of every liquidation found
func BenchmarkService_LiquidationAmounts(b *testing.B) {
	sc := loadScenarios(&testing.T{})[3]
	service := NewService(config.GetMainMainnetConfig())
	assets, user := sc.user()
	health := service.CalculateHealth(user, assets, assets)
	loan, collateral := health.GreatestLoanAsset.String(), health.GreatestCollateralAsset.String()
	b.ReportAllocs()
	for range b.N {
		service.LiquidationAmounts(health, loan, collateral, assets, assets)
	}
}
