package price

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"math/big"
	"sort"
	"time"

	"github.com/xssnick/tonutils-go/tvm/cell"
)

const fakeOracles = 4

// FakeOracleKey returns the key of a fake oracle, the keys are generated from the fixed seeds
func FakeOracleKey(id uint64) ed25519.PrivateKey {
	return ed25519.NewKeyFromSeed(bytes.Repeat([]byte{byte(id)}, ed25519.SeedSize))
}

// FakeService signs the given prices by fake oracles without any network calls.
// It is intended for testing and for pools whose oracles are fake.
type FakeService struct {
	prices map[string]*big.Int
	now    func() time.Time
}

var _ Collector = (*FakeService)(nil)

// NewFakeService returns a collector of the prices set by asset ids
func NewFakeService(prices map[string]*big.Int) *FakeService {
	return &FakeService{prices: prices, now: time.Now}
}

func (s *FakeService) GetPrices(context.Context, ...*big.Int) (*Prices, error) {
	if len(s.prices) == 0 {
		return &Prices{}, nil
	}

	keys := make([]*big.Int, 0, len(s.prices))
	dict := cell.NewDict(256)
	for asset, price := range s.prices {
		key, _ := new(big.Int).SetString(asset, 10)
		if err := dict.SetIntKey(key, cell.BeginCell().MustStoreBigCoins(price).EndCell()); err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].Cmp(keys[j]) < 0 })

	timestamp := s.now().Unix()
	pricesCell := cell.BeginCell().MustStoreUInt(uint64(timestamp), 32).MustStoreDict(dict).EndCell()
	batches := make([]*RawData, fakeOracles)
	for id := range batches {
		key := FakeOracleKey(uint64(id))
		batch, err := newRawData(pricesCell, pricesCell.Sign(key), key.Public().(ed25519.PublicKey))
		if err != nil {
			return nil, err
		}
		batch.OracleID = uint64(id)
		batches[id] = batch
	}

	_, data, err := packPrices(batches, keys)
	if err != nil {
		return nil, err
	}
	return &Prices{list: s.prices, data: data, minTimestamp: timestamp}, nil
}

func (s *FakeService) GetPricesForLiquidate(ctx context.Context, _ map[string]*big.Int) (*Prices, error) {
	return s.GetPrices(ctx)
}

func (s *FakeService) GetPricesForSupplyWithdraw(ctx context.Context, _ map[string]*big.Int, _, _ *big.Int, _ bool) (*Prices, error) {
	return s.GetPrices(ctx)
}
