package asset

import (
	"math"
	"math/big"

	"github.com/xssnick/tonutils-go/tvm/cell"

	"github.com/evaafi/evaa-go-sdk/config"
)

// Data represents the structure of asset data
type Data struct {
	SRate               *big.Int
	BRate               *big.Int
	TotalSupply         *big.Int
	TotalBorrow         *big.Int
	LastAccrual         *big.Int
	Balance             *big.Int
	TrackingSupplyIndex *big.Int
	TrackingBorrowIndex *big.Int
	AwaitedSupply       *big.Int
}

func newData(assetData *cell.Slice) *Data {
	return &Data{
		SRate:               assetData.MustLoadBigUInt(64),
		BRate:               assetData.MustLoadBigUInt(64),
		TotalSupply:         mustLoadBigInt(assetData, 64),
		TotalBorrow:         mustLoadBigInt(assetData, 64),
		LastAccrual:         assetData.MustLoadBigUInt(32),
		Balance:             assetData.MustLoadBigUInt(64),
		TrackingSupplyIndex: assetData.MustLoadBigUInt(64),
		TrackingBorrowIndex: assetData.MustLoadBigUInt(64),
		AwaitedSupply:       assetData.MustLoadBigUInt(64),
	}
}

// PresentSupply returns the total supply of the asset with the accrued interest
func (d *Data) PresentSupply() *big.Int {
	return mulDiv(d.SRate, d.TotalSupply, big.NewInt(config.FactorScale))
}

// PresentBorrow returns the total borrow of the asset with the accrued interest
func (d *Data) PresentBorrow() *big.Int {
	return mulDiv(d.BRate, d.TotalBorrow, big.NewInt(config.FactorScale))
}

// Reserves returns the part of the asset balance that belongs to the protocol
func (d *Data) Reserves() *big.Int {
	reserves := new(big.Int).Sub(d.Balance, d.PresentSupply())
	return reserves.Add(reserves, d.PresentBorrow())
}

// LiquidityMinusReserves returns the amount of the asset free to borrow or withdraw
func (d *Data) LiquidityMinusReserves() *big.Int {
	liquidity := new(big.Int).Sub(d.PresentSupply(), d.PresentBorrow())
	if liquidity.Cmp(d.Balance) > 0 {
		return new(big.Int).Set(d.Balance)
	}
	return liquidity
}

// APY converts an interest rate per second to the annual percentage yield compounded daily
func APY(interest *big.Int) float64 {
	rate, _ := new(big.Float).SetInt(interest).Float64()
	return math.Pow(1+rate/config.FactorScale*24*3600, 365) - 1
}
