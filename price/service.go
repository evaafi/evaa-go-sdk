package price

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"sort"
	"time"

	"github.com/xssnick/tonutils-go/tvm/cell"

	"github.com/evaafi/evaa-go-sdk/config"
)

// Mode is a kind of prices signed by the classic oracles
type Mode int64

const (
	// TWAP prices are time-weighted, they are used by supply and withdraw operations
	TWAP Mode = iota
	// Spot prices are used by liquidations
	Spot
)

// Key returns the key of the asset price in oracle data
func (m Mode) Key(asset *big.Int) *big.Int {
	return new(big.Int).Sub(asset, big.NewInt(int64(m)))
}

// Service collects prices signed by the classic oracles
type Service struct {
	config    *config.Config
	providers []Provider
	now       func() time.Time
}

var _ Collector = (*Service)(nil)

// NewService returns a collector of the classic oracles prices, which are loaded from the default providers if none are passed
func NewService(config *config.Config, providers ...Provider) *Service {
	s := &Service{config: config, now: time.Now}
	for _, p := range providers {
		if p != nil {
			s.providers = append(s.providers, p)
		}
	}
	if len(s.providers) == 0 {
		s.providers = DefaultProviders(nil)
	}
	return s
}

// GetPrices returns TWAP prices of the assets, of all the pool assets by default
func (s *Service) GetPrices(ctx context.Context, assets ...*big.Int) (*Prices, error) {
	if len(assets) == 0 {
		assets = poolAssets(s.config)
	}
	return s.getPrices(ctx, assets, TWAP)
}

// GetPricesForLiquidate returns spot prices of the assets used by the user
func (s *Service) GetPricesForLiquidate(ctx context.Context, principals map[string]*big.Int) (*Prices, error) {
	assets, err := usedAssets(s.config, principals)
	if err != nil {
		return nil, err
	}
	return s.getPrices(ctx, assets, Spot)
}

// GetPricesForSupplyWithdraw returns TWAP prices of the assets used by the user and of the withdrawn asset.
// No prices are required to withdraw a supplied asset by a user with no debt.
func (s *Service) GetPricesForSupplyWithdraw(ctx context.Context, principals map[string]*big.Int, _, withdrawAsset *big.Int, collateralToDebt bool) (*Prices, error) {
	if withdrawAsset != nil && !collateralToDebt && notInDebt(principals) {
		if principal := principals[withdrawAsset.String()]; principal != nil && principal.Sign() > 0 {
			return &Prices{}, nil
		}
	}
	assets, err := usedAssets(s.config, principals)
	if err != nil {
		return nil, err
	}
	if withdrawAsset != nil {
		assets = appendUnique(assets, withdrawAsset)
	}
	if collateralToDebt && len(assets) == 1 {
		return nil, ErrSingleCollateral
	}
	return s.getPrices(ctx, assets, TWAP)
}

func (s *Service) getPrices(ctx context.Context, assets []*big.Int, mode Mode) (*Prices, error) {
	if len(assets) == 0 {
		return &Prices{}, nil
	}
	batches, err := s.collect(ctx, keys(assets, mode))
	if err != nil {
		return nil, err
	}
	return Pack(batches, assets, mode)
}

func keys(assets []*big.Int, mode Mode) []*big.Int {
	keys := make([]*big.Int, len(assets))
	for i, asset := range assets {
		keys[i] = mode.Key(asset)
	}
	return keys
}

// Pack returns medians of the asset prices signed by the oracles and the price data proving them.
// It allows to choose the oracle data on one's own instead of taking the newest one:
// the batches must be valid data of distinct oracles with OracleID set, at least as many as the pool requires.
func Pack(batches []*RawData, assets []*big.Int, mode Mode) (*Prices, error) {
	if len(batches) == 0 {
		return nil, errors.New("no price data")
	}
	keys := keys(assets, mode)
	for _, batch := range batches {
		if !batch.has(keys) {
			return nil, fmt.Errorf("oracle %d: not enough price data", batch.OracleID)
		}
	}
	medians, data, err := packPrices(slices.Clone(batches), keys)
	if err != nil {
		return nil, err
	}

	prices := &Prices{list: make(map[string]*big.Int, len(assets)), data: data, minTimestamp: batches[0].Timestamp}
	for i, asset := range assets {
		prices.list[asset.String()] = medians[i]
	}
	for _, batch := range batches {
		prices.minTimestamp = min(prices.minTimestamp, batch.Timestamp)
	}
	return prices, nil
}

// collect returns the newest valid price data of the minimal number of oracles from the first provider which has it
func (s *Service) collect(ctx context.Context, keys []*big.Int) ([]*RawData, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	type result struct {
		batches []*RawData
		err     error
	}
	results := make(chan result, len(s.providers))
	for _, p := range s.providers {
		go func() {
			batches, err := s.load(ctx, p, keys)
			results <- result{batches, err}
		}()
	}

	var errs []error
	for range s.providers {
		res := <-results
		if res.err == nil {
			return res.batches, nil
		}
		errs = append(errs, res.err)
	}
	return nil, fmt.Errorf("failed to collect prices: %w", errors.Join(errs...))
}

func (s *Service) load(ctx context.Context, p Provider, keys []*big.Int) ([]*RawData, error) {
	if s.config.MinimalOracles < 1 {
		return nil, errors.New("the pool has no classic oracles")
	}
	list, err := p.GetRawData(ctx)
	if err != nil {
		return nil, err
	}

	var batches []*RawData
	var errs []error
	for _, oracle := range s.config.Oracles {
		data, ok := list[oracle.Address]
		if !ok {
			errs = append(errs, fmt.Errorf("oracle %d: no data", oracle.ID))
			continue
		}
		batch, err := Parse(data)
		if err == nil {
			err = batch.verify(s.config.Oracles, s.now())
		}
		if err == nil && !batch.has(keys) {
			err = errors.New("not enough price data")
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("oracle %d: %w", oracle.ID, err))
			continue
		}
		batch.OracleID = oracle.ID
		batches = append(batches, batch)
	}
	if len(batches) < s.config.MinimalOracles {
		err = fmt.Errorf("valid prices of %d oracles, %d required", len(batches), s.config.MinimalOracles)
		return nil, errors.Join(append([]error{err}, errs...)...)
	}

	sort.Slice(batches, func(i, j int) bool { return batches[i].Timestamp > batches[j].Timestamp })
	return batches[:s.config.MinimalOracles], nil
}

// packPrices returns medians of the prices by the keys and the price data cell proving them
func packPrices(batches []*RawData, keys []*big.Int) ([]*big.Int, *cell.Cell, error) {
	medians := make([]*big.Int, len(keys))
	var assetsData *cell.Cell
	for i := len(keys) - 1; i >= 0; i-- {
		medians[i] = median(batches, keys[i].String())
		assetsData = cell.BeginCell().
			MustStoreBigUInt(keys[i], 256).
			MustStoreBigCoins(medians[i]).
			MustStoreMaybeRef(assetsData).
			EndCell()
	}

	sort.Slice(batches, func(i, j int) bool { return batches[i].OracleID > batches[j].OracleID })
	var oraclesData *cell.Cell
	for _, batch := range batches {
		proof, err := batch.proof(keys)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to create proof of oracle %d prices: %w", batch.OracleID, err)
		}
		oraclesData = cell.BeginCell().
			MustStoreUInt(batch.OracleID, 32).
			MustStoreRef(proof).
			MustStoreSlice(batch.Signature, 8*uint(len(batch.Signature))).
			MustStoreMaybeRef(oraclesData).
			EndCell()
	}
	return medians, cell.BeginCell().MustStoreRef(assetsData).MustStoreRef(oraclesData).EndCell(), nil
}

func median(batches []*RawData, key string) *big.Int {
	prices := make([]*big.Int, len(batches))
	for i, batch := range batches {
		prices[i] = batch.Prices()[key]
	}
	sort.Slice(prices, func(i, j int) bool { return prices[i].Cmp(prices[j]) < 0 })

	mid := len(prices) / 2
	if len(prices)%2 == 1 {
		return prices[mid]
	}
	sum := new(big.Int).Add(prices[mid-1], prices[mid])
	return sum.Rsh(sum, 1)
}

// proof returns the merkle proof of the signed prices pruned to the keys
func (d *RawData) proof(keys []*big.Int) (*cell.Cell, error) {
	builder := cell.NewMerkleProofBuilder(d.PricesCell)
	prices, err := builder.Root().BeginParse()
	if err != nil {
		return nil, err
	}
	if _, err = prices.LoadUInt(32); err != nil {
		return nil, err
	}
	dict, err := prices.LoadDict(256)
	if err != nil {
		return nil, err
	}
	for _, key := range keys {
		if _, err = dict.LoadValueByIntKey(key); err != nil {
			return nil, err
		}
	}
	return builder.CreateProof()
}
