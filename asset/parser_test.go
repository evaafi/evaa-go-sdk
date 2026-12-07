package asset

import (
	"encoding/json"
	"errors"
	"math"
	"math/big"
	"os"
	"testing"

	"github.com/evaafi/evaa-go-sdk/config"
)

func readJSON(t *testing.T, path string, v any) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, v); err != nil {
		t.Fatal(err)
	}
}

func equal(t *testing.T, name, want string, got *big.Int) {
	t.Helper()
	if got == nil || got.String() != want {
		t.Errorf("%s want %s, got %s", name, want, got)
	}
}

type masterFixture struct {
	Boc               string
	Now               int64
	Meta              string
	MasterCodeVersion uint64
	UserCodeVersion   uint64
	Timeout           uint64
	HasNewUserCode    bool
	IfActive          int64
	Admin             string
	Supervisor        string
	HasTokenKeys      bool
	NumOracles        uint64
	Threshold         uint64
	PricesTTL         uint64 `json:"pricesTtl"`
	Assets            map[config.Asset]struct {
		Config map[string]json.Number
		Data   map[string]json.Number
	}
}

// TestParser_SetMaster compares the parsed master storages with the result of @evaafi/sdk 1.0.2
func TestParser_SetMaster(t *testing.T) {
	var fixtures map[string]*masterFixture
	readJSON(t, "testdata/master.json", &fixtures)

	for name, cfg := range map[string]*config.Config{"classic": config.GetMainMainnetConfig(), "pyth": config.GetPythTobMainnetConfig()} {
		t.Run(name, func(t *testing.T) {
			want := fixtures[name]
			data, err := config.GetCellFromHex(want.Boc)
			if err != nil {
				t.Fatal(err)
			}
			parser := NewParser(cfg)
			master, err := parser.SetMaster(data)
			if err != nil {
				t.Fatalf("failed to SetMaster, err: %s", err)
			}

			if master.Meta != want.Meta || master.IfActive != want.IfActive || master.Admin.String() != want.Admin {
				t.Errorf("master want %+v, got %+v", want, master)
			}
			if u := master.Upgrade; u.MasterCodeVersion != want.MasterCodeVersion || u.UserCodeVersion != want.UserCodeVersion || u.Timeout != want.Timeout ||
				u.UserCode == nil || u.NewMasterCode != nil || (u.NewUserCode != nil) != want.HasNewUserCode {
				t.Errorf("upgrade config want %+v, got %+v", want, u)
			}
			if (master.TokenKeys != nil) != want.HasTokenKeys {
				t.Errorf("TokenKeys want %v, got %v", want.HasTokenKeys, master.TokenKeys)
			}
			if supervisor := master.Supervisor; (supervisor == nil) != (want.Supervisor == "") || supervisor != nil && supervisor.String() != want.Supervisor {
				t.Errorf("Supervisor want %q, got %s", want.Supervisor, supervisor)
			}
			if cfg.Pyth == nil {
				if o := master.ClassicOracle; master.PythOracle != nil || o.NumOracles != want.NumOracles || o.Threshold != want.Threshold || o.Oracles == nil {
					t.Errorf("classic oracle want %d of %d, got %+v", want.Threshold, want.NumOracles, o)
				}
			} else {
				o := master.PythOracle
				if master.ClassicOracle != nil || o.PricesTTL != want.PricesTTL || o.ComputeBaseGas != 300000 || o.ComputePerUpdateGas != 90000 || o.SingleUpdateFee != 1 ||
					o.Address.String() != config.PythOracleMainnet {
					t.Errorf("pyth oracle got %+v", o)
				}
				if len(o.Feeds) != 2 || o.Feeds[config.FeedGRAM].AssetID.Cmp(config.GRAM.Sha256Hash()) != 0 || o.Feeds[config.FeedGRAM].RefFeedID != "" ||
					o.Feeds[config.FeedTSTON].AssetID.Cmp(config.TSTON.Sha256Hash()) != 0 || o.Feeds[config.FeedTSTON].RefFeedID != config.FeedGRAM {
					t.Errorf("pyth feeds got %+v", o.Feeds)
				}
				if ref := o.AllowedRefTokens[config.JUSDT.ID()]; len(o.AllowedRefTokens) != 1 || ref.Cmp(config.USDT.Sha256Hash()) != 0 {
					t.Errorf("pyth allowed ref tokens got %+v", o.AllowedRefTokens)
				}
			}

			if len(want.Assets) != len(cfg.Assets) {
				t.Fatalf("assets want %d, got %d", len(want.Assets), len(cfg.Assets))
			}
			for assetName, wantAsset := range want.Assets {
				id := assetName.ID()
				c, wc := parser.Config(id), wantAsset.Config
				for field, got := range map[string]*big.Int{
					"jwAddress": c.Oracle, "decimals": c.Decimals, "collateralFactor": c.CollateralFactor, "liquidationThreshold": c.LiquidationThreshold,
					"liquidationBonus": c.LiquidationBonus, "baseBorrowRate": c.BaseBorrowRate, "borrowRateSlopeLow": c.BorrowRateSlopeLow,
					"borrowRateSlopeHigh": c.BorrowRateSlopeHigh, "supplyRateSlopeLow": c.SupplyRateSlopeLow, "supplyRateSlopeHigh": c.SupplyRateSlopeHigh,
					"targetUtilization": c.TargetUtilization, "originationFee": c.OriginationFee, "dust": c.Dust, "maxTotalSupply": c.MaxTotalSupply,
					"reserveFactor": c.ReserveFactor, "liquidationReserveFactor": c.LiquidationReserveFactor, "minPrincipalForRewards": c.MinPrincipalForRewards,
					"baseTrackingSupplySpeed": c.BaseTrackingSupplySpeed, "baseTrackingBorrowSpeed": c.BaseTrackingBorrowSpeed, "borrowCap": c.BorrowCap,
					"heCategory": big.NewInt(int64(c.HeCategory)), "heCollateralFactor": c.HeCollateralFactor, "heLiquidationThreshold": c.HeLiquidationThreshold,
				} {
					equal(t, string(assetName)+" "+field, wc[field].String(), got)
				}

				// rates accrued to the time the fixture is parsed at
				d, supplyInterest, borrowInterest := parser.calculateCurrentRates(id, want.Now)
				wd := wantAsset.Data
				for field, got := range map[string]*big.Int{
					"sRate": d.SRate, "bRate": d.BRate, "totalSupply": d.TotalSupply, "totalBorrow": d.TotalBorrow, "lastAccrual": d.LastAccrual,
					"balance": d.Balance, "trackingSupplyIndex": d.TrackingSupplyIndex, "trackingBorrowIndex": d.TrackingBorrowIndex,
					"awaitedSupply": d.AwaitedSupply, "supplyInterest": supplyInterest, "borrowInterest": borrowInterest, "reserves": d.Reserves(),
				} {
					equal(t, string(assetName)+" "+field, wd[field].String(), got)
				}
				for field, got := range map[string]float64{"supplyApy": APY(supplyInterest), "borrowApy": APY(borrowInterest)} {
					if wantAPY, _ := wd[field].Float64(); math.Abs(got-wantAPY) > 1e-12 {
						t.Errorf("%s %s want %v, got %v", assetName, field, wantAPY, got)
					}
				}
			}
		})
	}

	data, err := config.GetCellFromHex(fixtures["classic"].Boc)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = NewParser(config.GetLpMainnetConfig()).SetMaster(data); !errors.Is(err, ErrOutdatedVersion) {
		t.Errorf("SetMaster err want %v, got %v", ErrOutdatedVersion, err)
	}
	if _, err = ParseMaster(data, true); err == nil {
		t.Error("ParseMaster of a classic master as a pyth one want error")
	}
}

// TestParser_SetInfo_legacy parses the dictionaries of the v6 main pool, which have no fields of the later versions
func TestParser_SetInfo_legacy(t *testing.T) {
	var fixture struct{ AssetsData, AssetsConfig string }
	readJSON(t, "testdata/legacy_v6.json", &fixture)
	assetsData, err := config.GetCellFromHex(fixture.AssetsData)
	if err != nil {
		t.Fatal(err)
	}
	assetsConfig, err := config.GetCellFromHex(fixture.AssetsConfig)
	if err != nil {
		t.Fatal(err)
	}

	cfg := config.GetMainMainnetConfig()
	delete(cfg.Assets, config.USDE.ID())
	delete(cfg.Assets, config.TSUSDE.ID())
	parser := NewParser(cfg)
	if err = parser.SetInfo(assetsData.AsDict(256), assetsConfig.AsDict(256)); err != nil {
		t.Fatalf("failed to SetInfo, err: %s", err)
	}
	for id, asset := range cfg.Assets {
		c := parser.Config(id)
		if c.Decimals.Int64() != int64(asset.Decimals) || c.LiquidationThreshold.Sign() <= 0 || c.LiquidationBonus.Cmp(big.NewInt(config.AssetLiquidationBonusScale)) <= 0 {
			t.Errorf("%s config got %+v", asset.Name, c)
		}
		if c.HeCategory != 0 || c.HeCollateralFactor.Sign() != 0 || c.HeLiquidationThreshold.Sign() != 0 || c.BorrowCap.Sign() != 0 {
			t.Errorf("%s config want no fields of the later versions, got %+v", asset.Name, c)
		}
		if d := parser.Data(id); d.SRate.Sign() <= 0 || d.BRate.Sign() <= 0 || d.TotalSupply.Cmp(d.TotalBorrow) <= 0 {
			t.Errorf("%s data got %+v", asset.Name, d)
		}
	}
	if c := parser.Config(config.GRAM.ID()); c.CollateralFactor.Int64() != 7200 || c.LiquidationThreshold.Int64() != 7800 || c.Dust.Int64() != 1_500_000 {
		t.Errorf("GRAM config got %+v", c)
	}
}

// TestParser_PredictInterest compares the predicted rates with the result of predictAPY of @evaafi/sdk 1.0.2
func TestParser_PredictInterest(t *testing.T) {
	var scenarios []struct {
		Assets []map[string]any
		Want   struct {
			Predict struct {
				Asset  string
				Change BalanceChange
			}
			APY struct {
				Amount, SupplyInterest, BorrowInterest string
				SupplyAPY, BorrowAPY                   float64
			} `json:"apy"`
		}
	}
	readJSON(t, "../principal/testdata/scenarios.json", &scenarios)

	for _, sc := range scenarios {
		parser := &Parser{config: map[string]*Config{}, data: map[string]*Data{}}
		for _, a := range sc.Assets {
			name := a["name"].(string)
			field := func(key string) *big.Int {
				v, _ := new(big.Int).SetString(a[key].(string), 10)
				return v
			}
			parser.config[name] = &Config{
				BaseBorrowRate: field("baseBorrowRate"), BorrowRateSlopeLow: field("borrowRateSlopeLow"), BorrowRateSlopeHigh: field("borrowRateSlopeHigh"),
				TargetUtilization: field("targetUtilization"), ReserveFactor: field("reserveFactor"),
			}
			parser.data[name] = &Data{SRate: field("sRate"), BRate: field("bRate"), TotalSupply: field("totalSupply"), TotalBorrow: field("totalBorrow")}
		}

		want := sc.Want.APY
		amount, _ := new(big.Int).SetString(want.Amount, 10)
		supplyInterest, borrowInterest := parser.PredictInterest(sc.Want.Predict.Asset, sc.Want.Predict.Change, amount)
		equal(t, "supplyInterest", want.SupplyInterest, supplyInterest)
		equal(t, "borrowInterest", want.BorrowInterest, borrowInterest)
		if got := APY(supplyInterest); math.Abs(got-want.SupplyAPY) > 1e-12 {
			t.Errorf("supplyApy want %v, got %v", want.SupplyAPY, got)
		}
		if got := APY(borrowInterest); math.Abs(got-want.BorrowAPY) > 1e-12 {
			t.Errorf("borrowApy want %v, got %v", want.BorrowAPY, got)
		}
	}
}
