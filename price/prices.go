package price

import (
	"context"
	"errors"
	"maps"
	"math/big"

	"github.com/xssnick/tonutils-go/tvm/cell"

	"github.com/evaafi/evaa-go-sdk/config"
)

var (
	ErrAnotherPool      = errors.New("user from another pool")
	ErrSingleCollateral = errors.New("cannot debt only one supplied asset")
)

// Collector collects the prices required by the pool operations
type Collector interface {
	// GetPrices returns prices of the assets, of all the pool assets by default
	GetPrices(ctx context.Context, assets ...*big.Int) (*Prices, error)
	// GetPricesForLiquidate returns prices of the assets used by the user
	GetPricesForLiquidate(ctx context.Context, principals map[string]*big.Int) (*Prices, error)
	// GetPricesForSupplyWithdraw returns prices of the assets used by the user and by the operation.
	// collateralToDebt allows the withdrawal to turn a supplied asset into a debt.
	GetPricesForSupplyWithdraw(ctx context.Context, principals map[string]*big.Int, supplyAsset, withdrawAsset *big.Int, collateralToDebt bool) (*Prices, error)
}

// NewCollector returns the collector matching the pool oracles
func NewCollector(config *config.Config) Collector {
	if config.Pyth != nil {
		return NewPythService(config, nil)
	}
	return NewService(config)
}

// PythData is the pyth part of prices, required to build messages for pyth pools
type PythData struct {
	// TargetFeeds are ids of the feeds included in the update
	TargetFeeds []string
	// RefAssets are ids of the requested assets priced by other assets
	RefAssets []*big.Int
	// BinaryUpdate is the raw price update
	BinaryUpdate   []byte
	MinPublishTime int64
	MaxPublishTime int64
}

type Prices struct {
	list         map[string]*big.Int
	data         *cell.Cell
	minTimestamp int64
	pyth         *PythData
}

// Get returns the price of the asset by its id
func (p *Prices) Get(asset string) *big.Int {
	return p.list[asset]
}

func (p *Prices) List() map[string]*big.Int {
	return maps.Clone(p.list)
}

// Data returns the price data to attach to a message, nil if the operation requires no prices
func (p *Prices) Data() *cell.Cell {
	return p.data
}

// MinTimestamp returns the time the oldest of the used prices was published at
func (p *Prices) MinTimestamp() int64 {
	return p.minTimestamp
}

// Pyth returns the pyth part of prices, nil for prices of the classic oracles
func (p *Prices) Pyth() *PythData {
	return p.pyth
}

// usedAssets returns ids of the pool assets with non-zero principals
func usedAssets(config *config.Config, principals map[string]*big.Int) ([]*big.Int, error) {
	var assets []*big.Int
	for id, principal := range principals {
		if principal.Sign() == 0 {
			continue
		}
		asset, ok := config.Assets[id]
		if !ok {
			return nil, ErrAnotherPool
		}
		assets = append(assets, asset.ID)
	}
	return assets, nil
}

func notInDebt(principals map[string]*big.Int) bool {
	for _, principal := range principals {
		if principal.Sign() < 0 {
			return false
		}
	}
	return true
}

func appendUnique(assets []*big.Int, asset *big.Int) []*big.Int {
	for _, id := range assets {
		if id.Cmp(asset) == 0 {
			return assets
		}
	}
	return append(assets, asset)
}

func poolAssets(config *config.Config) []*big.Int {
	assets := make([]*big.Int, 0, len(config.Assets))
	for _, asset := range config.Assets {
		assets = append(assets, asset.ID)
	}
	return assets
}
