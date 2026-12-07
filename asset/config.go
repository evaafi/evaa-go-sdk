package asset

import (
	"math/big"

	"github.com/xssnick/tonutils-go/tvm/cell"
)

// Config represents the configuration for an asset
type Config struct {
	Oracle                   *big.Int
	Decimals                 *big.Int
	CollateralFactor         *big.Int
	LiquidationThreshold     *big.Int
	LiquidationBonus         *big.Int
	BaseBorrowRate           *big.Int
	BorrowRateSlopeLow       *big.Int
	BorrowRateSlopeHigh      *big.Int
	SupplyRateSlopeLow       *big.Int
	SupplyRateSlopeHigh      *big.Int
	TargetUtilization        *big.Int
	OriginationFee           *big.Int
	Dust                     *big.Int
	MaxTotalSupply           *big.Int
	ReserveFactor            *big.Int
	LiquidationReserveFactor *big.Int
	MinPrincipalForRewards   *big.Int
	BaseTrackingSupplySpeed  *big.Int
	BaseTrackingBorrowSpeed  *big.Int
	BorrowCap                *big.Int
	// HeCategory is the high efficiency (e-mode) category, 0 if the asset has none
	HeCategory             int
	HeCollateralFactor     *big.Int
	HeLiquidationThreshold *big.Int
}

func newConfig(assetConfig *cell.Slice, assetConfigValueRef *cell.Slice) *Config {
	c := &Config{
		Oracle:                   assetConfig.MustLoadBigUInt(256),
		Decimals:                 assetConfig.MustLoadBigUInt(8),
		CollateralFactor:         assetConfigValueRef.MustLoadBigUInt(16),
		LiquidationThreshold:     assetConfigValueRef.MustLoadBigUInt(16),
		LiquidationBonus:         assetConfigValueRef.MustLoadBigUInt(16),
		BaseBorrowRate:           assetConfigValueRef.MustLoadBigUInt(64),
		BorrowRateSlopeLow:       assetConfigValueRef.MustLoadBigUInt(64),
		BorrowRateSlopeHigh:      assetConfigValueRef.MustLoadBigUInt(64),
		SupplyRateSlopeLow:       assetConfigValueRef.MustLoadBigUInt(64),
		SupplyRateSlopeHigh:      assetConfigValueRef.MustLoadBigUInt(64),
		TargetUtilization:        assetConfigValueRef.MustLoadBigUInt(64),
		OriginationFee:           assetConfigValueRef.MustLoadBigUInt(64),
		Dust:                     assetConfigValueRef.MustLoadBigUInt(64),
		MaxTotalSupply:           assetConfigValueRef.MustLoadBigUInt(64),
		ReserveFactor:            assetConfigValueRef.MustLoadBigUInt(16),
		LiquidationReserveFactor: assetConfigValueRef.MustLoadBigUInt(16),
		MinPrincipalForRewards:   assetConfigValueRef.MustLoadBigUInt(64),
		BaseTrackingSupplySpeed:  assetConfigValueRef.MustLoadBigUInt(64),
		BaseTrackingBorrowSpeed:  assetConfigValueRef.MustLoadBigUInt(64),
		BorrowCap:                new(big.Int),
		HeCollateralFactor:       new(big.Int),
		HeLiquidationThreshold:   new(big.Int),
	}
	// fields below are absent in configs of pools older than v9
	if assetConfigValueRef.BitsLeft() >= 64 {
		c.BorrowCap = mustLoadBigInt(assetConfigValueRef, 64)
	}
	if assetConfigValueRef.BitsLeft() >= 8+16+16 {
		c.HeCategory = int(assetConfigValueRef.MustLoadUInt(8))
		c.HeCollateralFactor = assetConfigValueRef.MustLoadBigUInt(16)
		c.HeLiquidationThreshold = assetConfigValueRef.MustLoadBigUInt(16)
	}
	return c
}

// Scale is 10 to the power of the decimals of the asset, a new number the caller may change
func (c *Config) Scale() *big.Int {
	if c.Decimals.IsUint64() && c.Decimals.Uint64() < uint64(len(scales)) {
		return new(big.Int).Set(scales[c.Decimals.Uint64()])
	}
	return new(big.Int).Exp(big.NewInt(10), c.Decimals, nil)
}

// scales are the powers of 10 of the decimals assets have, the health of every user takes them
var scales = func() []*big.Int {
	powers := make([]*big.Int, 39)
	for i := range powers {
		powers[i] = new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(i)), nil)
	}
	return powers
}()

func mustLoadBigInt(s *cell.Slice, sz uint) *big.Int {
	v, err := s.LoadBigInt(sz)
	if err != nil {
		panic(err)
	}
	return v
}
