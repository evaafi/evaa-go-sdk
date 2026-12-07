package asset

import (
	"fmt"
	"maps"
	"math/big"
	"sync"
	"time"

	"github.com/xssnick/tonutils-go/tvm/cell"

	"github.com/evaafi/evaa-go-sdk/config"
)

type Parser struct {
	pool *config.Config
	keys map[string]*big.Int

	mtx    sync.RWMutex
	config map[string]*Config
	data   map[string]*Data
}

func NewParser(config *config.Config) *Parser {
	keys := make(map[string]*big.Int, len(config.Assets))
	for _, asset := range config.Assets {
		keys[asset.ID.String()] = asset.ID
	}
	return &Parser{pool: config, keys: keys}
}

func (p *Parser) Assets() map[string]*big.Int {
	return maps.Clone(p.keys)
}

func (p *Parser) Config(asset string) *Config {
	p.mtx.RLock()
	defer p.mtx.RUnlock()

	return p.config[asset]
}

func (p *Parser) Data(asset string) *Data {
	p.mtx.RLock()
	defer p.mtx.RUnlock()

	return p.data[asset]
}

func (p *Parser) SetInfo(data *cell.Dictionary, config *cell.Dictionary) error {
	p.mtx.Lock()
	defer p.mtx.Unlock()

	if data != nil {
		err := p.setData(data)
		if err != nil {
			return fmt.Errorf("setData err: %w", err)
		}
	}

	if config != nil {
		err := p.setConfig(config)
		if err != nil {
			return fmt.Errorf("setConfig err: %w", err)
		}
	}

	return nil
}

func (p *Parser) setConfig(config *cell.Dictionary) error {
	p.config = make(map[string]*Config, len(p.keys))
	for asset, id := range p.keys {
		assetConfig, err := config.LoadValue(uIntSliceKey(id))
		if err != nil {
			return err
		}

		assetConfigValueRef, err := assetConfig.LoadRef()
		if err != nil {
			return err
		}

		p.config[asset] = newConfig(assetConfig, assetConfigValueRef)
	}
	return nil
}

func (p *Parser) setData(data *cell.Dictionary) error {
	p.data = make(map[string]*Data, len(p.keys))
	for asset, id := range p.keys {
		assetData, err := data.LoadValue(uIntSliceKey(id))
		if err != nil {
			return err
		}

		p.data[asset] = newData(assetData)
	}
	return nil
}

func uIntSliceKey(id *big.Int) *cell.Cell {
	return cell.BeginCell().MustStoreBigUInt(id, 256).EndCell()
}

func (p *Parser) UpdateCurrentRates(forward int64) *Parser {
	p.mtx.Lock()
	defer p.mtx.Unlock()

	ts := time.Now().Unix() + forward
	data := make(map[string]*Data, len(p.keys))
	for asset := range p.keys {
		data[asset], _, _ = p.calculateCurrentRates(asset, ts)
	}

	return &Parser{
		pool:   p.pool,
		keys:   p.keys,
		config: p.config,
		data:   data,
	}
}

func (p *Parser) CalculateCurrentRates(asset string) (*Data, *big.Int, *big.Int) {
	p.mtx.Lock()
	defer p.mtx.Unlock()

	return p.calculateCurrentRates(asset, time.Now().Unix())
}

func (p *Parser) calculateCurrentRates(asset string, ts int64) (_ *Data, supplyInterest, borrowInterest *big.Int) {
	assetData := p.data[asset]
	supplyInterest, borrowInterest = interest(assetData.PresentSupply(), assetData.PresentBorrow(), p.config[asset])

	timeElapsed := big.NewInt(ts - assetData.LastAccrual.Int64())
	if timeElapsed.Sign() <= 0 {
		return assetData, supplyInterest, borrowInterest
	}

	data := *assetData
	data.SRate = new(big.Int).Add(assetData.SRate, mulDiv(assetData.SRate, new(big.Int).Mul(supplyInterest, timeElapsed), big.NewInt(config.FactorScale)))
	data.BRate = new(big.Int).Add(assetData.BRate, mulDiv(assetData.BRate, new(big.Int).Mul(borrowInterest, timeElapsed), big.NewInt(config.FactorScale)))
	data.LastAccrual = big.NewInt(ts)
	return &data, supplyInterest, borrowInterest
}

// interest calculates supply and borrow interest rates per second for the totals with the accrued interest
func interest(totalSupply, totalBorrow *big.Int, assetConfig *Config) (supplyInterest, borrowInterest *big.Int) {
	factorScale := big.NewInt(config.FactorScale)
	utilization := new(big.Int)
	if totalSupply.Sign() != 0 {
		utilization = mulDiv(totalBorrow, factorScale, totalSupply)
	}

	borrowInterest = new(big.Int).Set(assetConfig.BaseBorrowRate)
	if utilization.Cmp(assetConfig.TargetUtilization) <= 0 {
		borrowInterest.Add(borrowInterest, mulDiv(assetConfig.BorrowRateSlopeLow, utilization, factorScale))
	} else {
		borrowInterest.Add(borrowInterest, mulDiv(assetConfig.BorrowRateSlopeLow, assetConfig.TargetUtilization, factorScale))
		borrowInterest.Add(borrowInterest, mulDiv(assetConfig.BorrowRateSlopeHigh, new(big.Int).Sub(utilization, assetConfig.TargetUtilization), factorScale))
	}
	supplyInterest = mulDiv(mulDiv(borrowInterest, utilization, factorScale),
		new(big.Int).Sub(big.NewInt(config.AssetReserveFactorScale), assetConfig.ReserveFactor), big.NewInt(config.AssetReserveFactorScale))
	return supplyInterest, borrowInterest
}

// BalanceChange is a kind of user action changing the totals of an asset
type BalanceChange int

const (
	Borrow BalanceChange = iota
	Repay
	Supply
	Withdraw
)

// PredictInterest predicts supply and borrow interest rates per second after the action with the amount of the asset
func (p *Parser) PredictInterest(asset string, change BalanceChange, amount *big.Int) (supplyInterest, borrowInterest *big.Int) {
	p.mtx.RLock()
	defer p.mtx.RUnlock()

	assetData := p.data[asset]
	totalSupply, totalBorrow := assetData.PresentSupply(), assetData.PresentBorrow()
	switch change {
	case Borrow:
		totalBorrow.Add(totalBorrow, amount)
	case Repay:
		totalBorrow.Sub(totalBorrow, amount)
	case Supply:
		totalSupply.Add(totalSupply, amount)
	case Withdraw:
		totalSupply.Sub(totalSupply, amount)
	}
	return interest(totalSupply, totalBorrow, p.config[asset])
}

// mulDiv calculates x*y/z truncated toward zero
func mulDiv(x, y, z *big.Int) *big.Int {
	return new(big.Int).Quo(new(big.Int).Mul(x, y), z)
}
