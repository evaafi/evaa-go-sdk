package principal

import (
	"math/big"

	"github.com/evaafi/evaa-go-sdk/asset"
)

// heCategory returns the high efficiency category of the asset, the pool config has priority over the asset config
func (s *Service) heCategory(id *big.Int, cfg *asset.Config) int {
	if category, ok := s.config.HECategoryOfID(id); ok {
		return category
	}
	return cfg.HeCategory
}

func (s *Service) collateralFactor(id *big.Int, cfg *asset.Config, heCategory int) *big.Int {
	if heCategory > 0 && s.heCategory(id, cfg) == heCategory {
		return cfg.HeCollateralFactor
	}
	return cfg.CollateralFactor
}

func (s *Service) liquidationThreshold(p *position, heCategory int) *big.Int {
	if heCategory > 0 && s.heCategory(p.id, p.config) == heCategory {
		return p.config.HeLiquidationThreshold
	}
	return p.config.LiquidationThreshold
}

// DetermineHeCategory returns the high efficiency category all the user debts belong to, -1 if there is none
func (s *Service) DetermineHeCategory(user UserBalancer, assets assetManager, prices priceProvider) int {
	return s.determineHeCategory(s.positions(user, assets, prices))
}

func (s *Service) determineHeCategory(positions []*position) int {
	heCategory := -1
	for _, p := range positions {
		if !p.isDebt() {
			continue
		}
		category := s.heCategory(p.id, p.config)
		if category <= 0 || heCategory != -1 && heCategory != category {
			return -1
		}
		heCategory = category
	}
	return heCategory
}

// ExceedsStandardBorrowLimit reports whether the user debt is over the limit of the standard mode
func (s *Service) ExceedsStandardBorrowLimit(user UserBalancer, assets assetManager, prices priceProvider) bool {
	return s.exceedsStandardBorrowLimit(s.positions(user, assets, prices))
}

func (s *Service) exceedsStandardBorrowLimit(positions []*position) bool {
	available := new(big.Int)
	for _, p := range positions {
		switch {
		case p.worth == nil:
		case !p.isDebt():
			available.Add(available, mulDiv(p.worth, p.config.CollateralFactor, s.config.MasterParams.AssetCoefficientScale))
		case p.isCountedDebt():
			available.Sub(available, p.worth)
		}
	}
	return available.Sign() < 0
}

// ActiveHeCategory returns the high efficiency category applied to the user, -1 if the mode is inactive.
// The mode is active when all the debts belong to a single category and exceed the limit of the standard mode.
func (s *Service) ActiveHeCategory(user UserBalancer, assets assetManager, prices priceProvider) int {
	return s.activeHeCategory(s.positions(user, assets, prices))
}

func (s *Service) activeHeCategory(positions []*position) int {
	if heCategory := s.determineHeCategory(positions); heCategory > 0 && s.exceedsStandardBorrowLimit(positions) {
		return heCategory
	}
	return -1
}

// GetAvailableToBorrowWithEMode returns the value the user is able to borrow under the limits of the high efficiency mode
// and the category providing it: the category of the debts, or the best category of the supplies of a user with no debt.
func (s *Service) GetAvailableToBorrowWithEMode(user UserBalancer, assets assetManager, prices priceProvider) (*big.Int, int) {
	return s.availableToBorrowWithEMode(s.positions(user, assets, prices))
}

func (s *Service) availableToBorrowWithEMode(positions []*position) (*big.Int, int) {
	if heCategory := s.determineHeCategory(positions); heCategory > 0 {
		return s.availableToBorrow(positions, heCategory, true), heCategory
	}

	available, heCategory := s.availableToBorrow(positions, 0, true), 0
	for _, p := range positions {
		if p.isDebt() {
			return available, 0
		}
	}
	for _, p := range positions {
		category := s.heCategory(p.id, p.config)
		if category <= 0 {
			continue
		}
		if value := s.availableToBorrow(positions, category, true); value.Cmp(available) > 0 {
			available, heCategory = value, category
		}
	}
	return available, heCategory
}

// RepayToExitEMode describes the repayment returning a user from the high efficiency mode to the standard one
type RepayToExitEMode struct {
	// ActiveHeCategory is -1 if the mode is inactive and nothing is to be repaid
	ActiveHeCategory int
	// RequiredRepay is the value of the debt exceeding the limit of the standard mode
	RequiredRepay *big.Int
	// RepayAmounts splits the required repay between the debts in proportion to their values, by asset ids
	RepayAmounts map[string]*big.Int
	// EnoughPriceData is unset if a debt has no price, so the amounts are unknown
	EnoughPriceData bool
}

func (s *Service) CalculateRepayToExitEMode(user UserBalancer, assets assetManager, prices priceProvider) *RepayToExitEMode {
	positions := s.positions(user, assets, prices)
	res := &RepayToExitEMode{
		ActiveHeCategory: s.activeHeCategory(positions),
		RequiredRepay:    new(big.Int),
		RepayAmounts:     map[string]*big.Int{},
		EnoughPriceData:  true,
	}
	if res.ActiveHeCategory <= 0 {
		return res
	}
	res.RequiredRepay = bigIntMax(res.RequiredRepay, new(big.Int).Neg(s.availableToBorrow(positions, 0, false)))
	if res.RequiredRepay.Sign() == 0 {
		return res
	}

	var debts []*position
	totalDebt := new(big.Int)
	for _, p := range positions {
		if !p.isDebt() {
			continue
		}
		if p.worth == nil {
			res.EnoughPriceData = false
			return res
		}
		debts = append(debts, p)
		totalDebt.Add(totalDebt, p.worth)
	}
	if totalDebt.Sign() == 0 {
		return res
	}

	// the last debt takes the remainder left by rounding
	left := new(big.Int).Set(res.RequiredRepay)
	for i, p := range debts {
		repay := left
		if i < len(debts)-1 {
			repay = mulDiv(res.RequiredRepay, p.worth, totalDebt)
			left.Sub(left, repay)
		}
		if amount := bigIntMin(p.amount, mulDivCeil(repay, p.config.Scale(), p.price)); amount.Sign() > 0 {
			res.RepayAmounts[p.asset] = amount
		}
	}
	return res
}
