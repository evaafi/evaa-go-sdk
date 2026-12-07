package principal

import (
	"fmt"
	"math"
	"math/big"
	"sort"

	"github.com/xssnick/tonutils-go/address"
	"github.com/xssnick/tonutils-go/tlb"
	"github.com/xssnick/tonutils-go/tvm/cell"

	"github.com/evaafi/evaa-go-sdk/asset"
	"github.com/evaafi/evaa-go-sdk/config"
)

type Service struct {
	config *config.Config
}

func NewService(config *config.Config) *Service {
	return &Service{config: config}
}

type UserBalancer interface {
	Principal(asset string) *big.Int
	Balance(asset string, assetData *asset.Data, applyDust bool, assetConfig *asset.Config) *big.Int
	ChangePrincipal(asset string, volume *big.Int) UserBalancer
	CheckNotInDebtAtAll() bool
}

type assetManager interface {
	Assets() map[string]*big.Int
	Config(asset string) *asset.Config
	Data(asset string) *asset.Data
}

type priceProvider interface {
	Get(asset string) *big.Int
}

// position is a non-zero balance of a user in a pool asset
type position struct {
	asset   string
	id      *big.Int
	config  *asset.Config
	price   *big.Int
	balance *big.Int // negative for a debt
	amount  *big.Int // absolute balance
	worth   *big.Int // value of the amount, nil if the price is unknown
}

func (p *position) isDebt() bool {
	return p.balance.Sign() < 0
}

// isCountedDebt reports whether the debt is big enough to be counted by the contract
func (p *position) isCountedDebt() bool {
	return p.isDebt() && p.config.Dust.Cmp(p.amount) < 0
}

func newPosition(asset string, id *big.Int, assets assetManager, prices priceProvider, balance *big.Int) *position {
	p := &position{asset: asset, id: id, config: assets.Config(asset), price: prices.Get(asset), balance: balance, amount: new(big.Int).Abs(balance)}
	if p.price != nil {
		p.worth = mulDiv(p.amount, p.price, p.config.Scale())
	}
	return p
}

// positions returns non-zero balances of the user ordered by asset ids
func (s *Service) positions(user UserBalancer, assets assetManager, prices priceProvider) []*position {
	var positions []*position
	for asset, id := range assets.Assets() {
		assetData := assets.Data(asset)
		if assetData == nil || assets.Config(asset) == nil {
			continue
		}
		if balance := user.Balance(asset, assetData, false, nil); balance.Sign() != 0 {
			positions = append(positions, newPosition(asset, id, assets, prices, balance))
		}
	}
	sort.Slice(positions, func(i, j int) bool { return positions[i].id.Cmp(positions[j].id) < 0 })
	return positions
}

type Health struct {
	GreatestCollateralValue *big.Int
	GreatestCollateralAsset *big.Int
	GreatestLoanValue       *big.Int
	GreatestLoanAsset       *big.Int
	TotalDebt               *big.Int
	TotalLimit              *big.Int
	TotalSupply             *big.Int
	// ActiveHeCategory is the high efficiency category applied to the limit, -1 if the mode is inactive
	ActiveHeCategory int
	// Unpriced is set if a balance is not counted since its price is unknown
	Unpriced bool
}

func (s *Service) CalculateHealth(user UserBalancer, assets assetManager, prices priceProvider) *Health {
	return s.health(s.positions(user, assets, prices))
}

func (s *Service) health(positions []*position) *Health {
	h := &Health{
		GreatestCollateralValue: new(big.Int),
		GreatestLoanValue:       new(big.Int),
		TotalDebt:               new(big.Int),
		TotalLimit:              new(big.Int),
		TotalSupply:             new(big.Int),
		ActiveHeCategory:        s.activeHeCategory(positions),
	}
	for _, p := range positions {
		if p.worth == nil {
			h.Unpriced = true
			continue
		}
		if !p.isDebt() {
			h.TotalSupply.Add(h.TotalSupply, p.worth)
			h.TotalLimit.Add(h.TotalLimit, mulDiv(p.worth, s.liquidationThreshold(p, h.ActiveHeCategory), s.config.MasterParams.AssetLiquidationThresholdScale))
			if p.worth.Cmp(h.GreatestCollateralValue) > 0 {
				h.GreatestCollateralValue, h.GreatestCollateralAsset = p.worth, p.id
			}
			continue
		}
		if p.isCountedDebt() {
			h.TotalDebt.Add(h.TotalDebt, p.worth)
		}
		if p.worth.Cmp(h.GreatestLoanValue) > 0 {
			h.GreatestLoanValue, h.GreatestLoanAsset = p.worth, p.id
		}
	}
	return h
}

func (h *Health) IsBadDebt(liquidationBonus, liquidationBonusScale *big.Int) bool {
	return new(big.Int).Mul(h.TotalSupply, liquidationBonusScale).Cmp(new(big.Int).Mul(h.TotalDebt, liquidationBonus)) == -1
}

func (h *Health) IsLiquidatable() bool {
	return h.TotalLimit.Cmp(h.TotalDebt) == -1
}

func (h *Health) Factor() float64 {
	if h.TotalLimit.Sign() <= 0 {
		return 1
	}
	hf, _ := new(big.Rat).Quo(new(big.Rat).SetInt(h.TotalDebt), new(big.Rat).SetInt(h.TotalLimit)).Float64()
	return math.Min(math.Max(0, 1-hf), 1)
}

// CalculateMaximumWithdrawAmount returns the amount of the asset the user is able to withdraw, or to borrow if it is not supplied
func (s *Service) CalculateMaximumWithdrawAmount(user UserBalancer, assets assetManager, prices priceProvider, asset string) *big.Int {
	cfg, data, price := assets.Config(asset), assets.Data(asset), prices.Get(asset)
	available, heCategory := s.availableToBorrowWithEMode(s.positions(user, assets, prices))

	if user.Principal(asset).Cmp(cfg.Dust) <= 0 {
		if price == nil || price.Sign() == 0 {
			return big.NewInt(0)
		}
		return mulDiv(available, cfg.Scale(), price)
	}

	balance := user.Balance(asset, data, false, nil)
	if user.CheckNotInDebtAtAll() || price != nil && cfg.CollateralFactor.Sign() == 0 {
		return balance
	}
	collateralFactor := s.collateralFactor(assets.Assets()[asset], cfg, heCategory)
	if price == nil || price.Sign() == 0 || collateralFactor.Sign() == 0 {
		return big.NewInt(0)
	}
	return bigIntMin(balance, bigIntMax(big.NewInt(0), new(big.Int).Sub(
		mulDiv(mulDiv(available, s.config.MasterParams.AssetCoefficientScale, collateralFactor), cfg.Scale(), price),
		new(big.Int).Quo(mulDiv(data.SRate, cfg.Dust, s.config.MasterParams.FactorScale), big.NewInt(2)),
	)))
}

// CalculateWithdrawLimit returns the amount of the supplied asset the user is able to withdraw from the pool balance
func (s *Service) CalculateWithdrawLimit(user UserBalancer, assets assetManager, prices priceProvider, asset string) *big.Int {
	return bigIntMin(s.CalculateMaximumWithdrawAmount(user, assets, prices, asset), assets.Data(asset).Balance)
}

// CalculateBorrowLimit returns the amount of the asset the user is able to borrow from the pool liquidity,
// under the limits of the high efficiency mode if eMode is set
func (s *Service) CalculateBorrowLimit(user UserBalancer, assets assetManager, prices priceProvider, asset string, eMode bool) *big.Int {
	price := prices.Get(asset)
	if price == nil || price.Sign() == 0 {
		return big.NewInt(0)
	}
	available := s.GetAvailableToBorrow(user, assets, prices)
	if eMode {
		available, _ = s.GetAvailableToBorrowWithEMode(user, assets, prices)
	}
	return bigIntMax(big.NewInt(0), bigIntMin(mulDiv(available, assets.Config(asset).Scale(), price), assets.Data(asset).LiquidityMinusReserves()))
}

// GetAvailableToBorrow returns the value the user is able to borrow under the standard limits
func (s *Service) GetAvailableToBorrow(user UserBalancer, assets assetManager, prices priceProvider) *big.Int {
	return s.availableToBorrow(s.positions(user, assets, prices), 0, false)
}

// availableToBorrow returns the value left to borrow under the limits of the high efficiency category
func (s *Service) availableToBorrow(positions []*position, heCategory int, ceilDebt bool) *big.Int {
	available := new(big.Int)
	for _, p := range positions {
		switch {
		case p.worth == nil:
			return big.NewInt(0)
		case !p.isDebt():
			available.Add(available, mulDiv(p.worth, s.collateralFactor(p.id, p.config, heCategory), s.config.MasterParams.AssetCoefficientScale))
		case ceilDebt:
			available.Sub(available, mulDivCeil(p.amount, p.price, p.config.Scale()))
		default:
			available.Sub(available, p.worth)
		}
	}
	return available
}

func (s *Service) AggregatedBalances(user UserBalancer, assets assetManager, prices priceProvider) (*big.Int, *big.Int) {
	health := s.CalculateHealth(user, assets, prices)
	return health.TotalSupply, health.TotalDebt
}

// PredictHealthFactor predicts the health factor after the change of the asset principal
func (s *Service) PredictHealthFactor(user UserBalancer, assets assetManager, prices priceProvider, asset string, amount *big.Int) float64 {
	if asset != "" && amount != nil && amount.Sign() != 0 {
		user = user.ChangePrincipal(asset, amount)
	}
	return s.CalculateHealth(user, assets, prices).Factor()
}

// PredictHealthFactorAfter predicts the health factor after the action with the amount of the asset.
// An origination fee is added to a borrowed amount.
func (s *Service) PredictHealthFactorAfter(user UserBalancer, assets assetManager, prices priceProvider, assetID string, change asset.BalanceChange, amount *big.Int) float64 {
	delta := new(big.Int).Set(amount)
	switch change {
	case asset.Borrow:
		delta.Add(delta, mulDivCeil(amount, assets.Config(assetID).OriginationFee, s.config.MasterParams.AssetOriginationFeeScale))
		delta.Neg(delta)
	case asset.Withdraw:
		delta.Neg(delta)
	}

	var positions []*position
	for _, p := range s.positions(user, assets, prices) {
		if p.asset != assetID {
			positions = append(positions, p)
		}
	}
	balance := user.Balance(assetID, assets.Data(assetID), false, nil)
	if balance.Add(balance, delta).Sign() != 0 {
		positions = append(positions, newPosition(assetID, assets.Assets()[assetID], assets, prices, balance))
	}
	return s.health(positions).Factor()
}

// CalculateLiquidationData returns the health of the user and, if it is liquidatable, the amount of its
// greatest loan to transfer and the amount of its greatest collateral the contract gives for it
func (s *Service) CalculateLiquidationData(user UserBalancer, assets assetManager, prices priceProvider) (health *Health, liquidationAmount, collateralAmount *big.Int, ok bool) {
	health = s.CalculateHealth(user, assets, prices)
	if !health.IsLiquidatable() || health.GreatestCollateralAsset == nil || health.GreatestLoanAsset == nil {
		return health, nil, nil, false
	}
	liquidationAmount, collateralAmount, _ = s.LiquidationAmounts(health, health.GreatestLoanAsset.String(), health.GreatestCollateralAsset.String(), assets, prices)
	return health, liquidationAmount, collateralAmount, true
}

// LiquidationAmounts returns the most a liquidator transfers of the loan asset and the collateral the contract
// gives for it, by GreatestLoanValue and GreatestCollateralValue of the health; loanAsset and collateralAsset are
// the ids of GreatestLoanAsset and GreatestCollateralAsset. The caller may choose other assets or values of them
// in the health, as a liquidator repaying only some assets does.
//
// A third of the collateral is seized, or all of it up to CollateralWorthThreshold, or all of it if the debt is
// bad; no more than the loan is repaid. The contract keeps a reserve of the transferred amount by
// liquidation_reserve_factor of the collateral asset (contracts/core/user-liquidate.fc), so the amount covers it.
// It is on the way of every liquidation found: the numbers are changed in place.
func (s *Service) LiquidationAmounts(health *Health, loanAsset, collateralAsset string, assets assetManager, prices priceProvider) (liquidationAmount, collateralAmount *big.Int, badDebt bool) {
	params := s.config.MasterParams
	collateralConfig := assets.Config(collateralAsset)

	allowedCollateralValue := health.GreatestCollateralValue
	if badDebt = health.IsBadDebt(collateralConfig.LiquidationBonus, params.AssetLiquidationBonusScale); !badDebt {
		allowedCollateralValue = bigIntMin(allowedCollateralValue, bigIntMax(
			new(big.Int).Quo(allowedCollateralValue, big.NewInt(3)), params.CollateralWorthThreshold))
	}
	liquidationValue := bigIntMin(health.GreatestLoanValue,
		mulDiv(allowedCollateralValue, params.AssetLiquidationBonusScale, collateralConfig.LiquidationBonus))

	// the value of the collateral and its amount, rounded down as mulDiv does at every step
	collateralAmount = new(big.Int).Mul(liquidationValue, collateralConfig.LiquidationBonus)
	collateralAmount.Quo(collateralAmount, params.AssetLiquidationBonusScale)
	collateralAmount.Mul(collateralAmount, collateralConfig.Scale())
	collateralAmount.Quo(collateralAmount, prices.Get(collateralAsset))

	// the transferred value covers the reserve, the amount is of the loan asset
	liquidationAmount = new(big.Int).Mul(liquidationValue, params.AssetLiquidationReserveFactorScale)
	liquidationAmount.Quo(liquidationAmount, new(big.Int).Sub(params.AssetLiquidationReserveFactorScale, collateralConfig.LiquidationReserveFactor))
	liquidationAmount.Mul(liquidationAmount, assets.Config(loanAsset).Scale())
	liquidationAmount.Quo(liquidationAmount, prices.Get(loanAsset))
	return liquidationAmount, collateralAmount, badDebt
}

// CalculateUserSCAddress returns the address of the user contract, of the subaccount if its id is passed
func (s *Service) CalculateUserSCAddress(userAddress *address.Address, subaccountID ...int) (*address.Address, error) {
	if userAddress == nil {
		return nil, fmt.Errorf("userAddress cannot be a nil pointer")
	}

	lendingData := cell.BeginCell().
		MustStoreAddr(s.config.MasterAddress).
		MustStoreAddr(userAddress).
		MustStoreUInt(0, 8).
		MustStoreBoolBit(false)
	if len(subaccountID) > 0 && subaccountID[0] != 0 {
		if !config.IsValidSubaccountID(subaccountID[0]) {
			return nil, fmt.Errorf("invalid subaccount id %d", subaccountID[0])
		}
		lendingData.MustStoreInt(int64(subaccountID[0]), 16)
	}

	stateInit := &tlb.StateInit{
		Data: lendingData.EndCell(),
		Code: s.config.LendingCode,
	}

	stateCell, err := tlb.ToCell(stateInit)
	if err != nil {
		return nil, fmt.Errorf("failed to get state cell: %w", err)
	}

	return address.NewAddress(0, 0, stateCell.Hash()), nil
}

// mulDiv calculates x*y/z truncated toward zero
func mulDiv(x, y, z *big.Int) *big.Int {
	return new(big.Int).Quo(new(big.Int).Mul(x, y), z)
}

// mulDivCeil calculates x*y/z rounded up
func mulDivCeil(x, y, z *big.Int) *big.Int {
	quo, rem := new(big.Int).QuoRem(new(big.Int).Mul(x, y), z, new(big.Int))
	if rem.Sign() > 0 {
		quo.Add(quo, big.NewInt(1))
	}
	return quo
}

func bigIntMin(first *big.Int, nums ...*big.Int) *big.Int {
	res := first
	for _, num := range nums {
		if num.Cmp(res) < 0 {
			res = num
		}
	}
	return res
}

func bigIntMax(first *big.Int, nums ...*big.Int) *big.Int {
	res := first
	for _, num := range nums {
		if num.Cmp(res) > 0 {
			res = num
		}
	}
	return res
}
