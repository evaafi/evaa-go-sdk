package price

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"strings"

	"github.com/xssnick/tonutils-go/tvm/cell"

	"github.com/evaafi/evaa-go-sdk/config"
)

const (
	pythUpdateBaseGas      = 300_000
	pythUpdatePerUpdateGas = 90_000
	pythGasPrice           = 400 // nanotons per unit of gas in the basechain
	pythChunkSize          = 127 // bytes of an update per cell
)

// PythUpdateFee returns the value the pyth contract requires to parse the number of price updates
func PythUpdateFee(updates int) *big.Int {
	return big.NewInt((pythUpdateBaseGas+pythUpdatePerUpdateGas*int64(updates))*pythGasPrice + int64(updates))
}

// UpdateFee returns the value the pyth contract requires to parse the update
func (d *PythData) UpdateFee() *big.Int {
	return PythUpdateFee(len(d.TargetFeeds))
}

// PythService collects prices published by Pyth
type PythService struct {
	config *config.Config
	client *http.Client
}

var _ Collector = (*PythService)(nil)

func NewPythService(config *config.Config, client *http.Client) *PythService {
	if client == nil {
		client = http.DefaultClient
	}
	return &PythService{config: config, client: client}
}

func (s *PythService) GetPricesForLiquidate(ctx context.Context, principals map[string]*big.Int) (*Prices, error) {
	assets, err := usedAssets(s.config, principals)
	if err != nil {
		return nil, err
	}
	return s.GetPrices(ctx, assets...)
}

func (s *PythService) GetPricesForSupplyWithdraw(ctx context.Context, principals map[string]*big.Int, supplyAsset, withdrawAsset *big.Int, collateralToDebt bool) (*Prices, error) {
	assets, err := usedAssets(s.config, principals)
	if err != nil {
		return nil, err
	}
	for _, asset := range []*big.Int{supplyAsset, withdrawAsset} {
		if asset != nil {
			assets = appendUnique(assets, asset)
		}
	}
	if collateralToDebt && len(assets) == 1 {
		return nil, ErrSingleCollateral
	}
	if len(assets) == 0 {
		return &Prices{}, nil
	}
	return s.GetPrices(ctx, assets...)
}

func (s *PythService) GetPrices(ctx context.Context, assets ...*big.Int) (*Prices, error) {
	if len(assets) == 0 {
		assets = poolAssets(s.config)
	}
	pyth := &PythData{TargetFeeds: s.RequiredFeeds(assets...)}
	for _, asset := range assets {
		if _, ok := s.config.Pyth.AllowedRefTokens[asset.String()]; ok {
			pyth.RefAssets = append(pyth.RefAssets, asset)
		}
	}

	update, err := s.fetch(ctx, pyth.TargetFeeds)
	if err != nil {
		return nil, err
	}
	if len(update.Binary.Data) == 0 || len(update.Parsed) == 0 {
		return nil, errors.New("pyth update missing data")
	}
	if pyth.BinaryUpdate, err = hex.DecodeString(update.Binary.Data[0]); err != nil {
		return nil, fmt.Errorf("failed to decode pyth update from hex: %w", err)
	}

	feedPrices := make(map[string]*big.Int, len(update.Parsed))
	pyth.MinPublishTime = update.Parsed[0].Price.PublishTime
	maxPublishTime := pyth.MinPublishTime
	for _, feed := range update.Parsed {
		price, ok := new(big.Int).SetString(feed.Price.Price, 10)
		if !ok {
			return nil, fmt.Errorf("invalid price %q of feed %s", feed.Price.Price, feed.ID)
		}
		price.Mul(price, big.NewInt(config.AssetPriceScale))
		if scale := new(big.Int).Exp(big.NewInt(10), big.NewInt(abs(feed.Price.Expo)), nil); feed.Price.Expo < 0 {
			price.Quo(price, scale)
		} else {
			price.Mul(price, scale)
		}
		feedPrices["0x"+feed.ID] = price
		pyth.MinPublishTime = min(pyth.MinPublishTime, feed.Price.PublishTime)
		maxPublishTime = max(maxPublishTime, feed.Price.PublishTime)
	}
	ttl := int64(TTLOracleData.Seconds())
	if span := maxPublishTime - pyth.MinPublishTime; span > ttl {
		return nil, fmt.Errorf("price feeds don't fit in a single window: time span is %d seconds of %d allowed", span, ttl)
	}
	pyth.MaxPublishTime = pyth.MinPublishTime + ttl

	prices := &Prices{list: s.assetPrices(feedPrices), minTimestamp: pyth.MinPublishTime, pyth: pyth}
	for _, asset := range assets {
		if ref, ok := s.config.Pyth.AllowedRefTokens[asset.String()]; ok && prices.list[ref.String()] != nil {
			prices.list[asset.String()] = prices.list[ref.String()]
		}
		if prices.list[asset.String()] == nil {
			return nil, fmt.Errorf("missing price for asset %s", asset)
		}
	}

	for i := (len(pyth.BinaryUpdate) - 1) / pythChunkSize * pythChunkSize; i >= 0; i -= pythChunkSize {
		chunk := pyth.BinaryUpdate[i:min(i+pythChunkSize, len(pyth.BinaryUpdate))]
		builder := cell.BeginCell().MustStoreSlice(chunk, 8*uint(len(chunk)))
		if prices.data != nil {
			builder.MustStoreRef(prices.data)
		}
		prices.data = builder.EndCell()
	}
	return prices, nil
}

// assetPrices converts prices of the feeds to prices of the assets bound to them.
// A feed quoted in another feed holds a rate, which is multiplied by the price of the base feed.
func (s *PythService) assetPrices(feedPrices map[string]*big.Int) map[string]*big.Int {
	list := make(map[string]*big.Int, len(feedPrices))
	for feedID, feed := range s.config.Pyth.Feeds {
		price := feedPrices[feedID]
		if price == nil {
			continue
		}
		if feed.RefFeedID != "" {
			base := feedPrices[feed.RefFeedID]
			if base == nil {
				continue
			}
			price = new(big.Int).Quo(new(big.Int).Mul(price, base), big.NewInt(config.AssetPriceScale))
		}
		list[feed.AssetID.String()] = price
	}
	return list
}

// RequiredFeeds returns ids of the feeds required to price the assets
func (s *PythService) RequiredFeeds(assets ...*big.Int) []string {
	var feeds []string
	add := func(feedID string) {
		for _, id := range feeds {
			if id == feedID {
				return
			}
		}
		feeds = append(feeds, feedID)
	}
	addAsset := func(asset *big.Int) {
		for feedID, feed := range s.config.Pyth.Feeds {
			if feed.AssetID.Cmp(asset) != 0 {
				continue
			}
			add(feedID)
			if feed.RefFeedID != "" {
				add(feed.RefFeedID)
			}
		}
	}
	for _, asset := range assets {
		if ref, ok := s.config.Pyth.AllowedRefTokens[asset.String()]; ok {
			addAsset(ref)
		}
		addAsset(asset)
	}
	return feeds
}

type pythUpdate struct {
	Binary struct {
		Data []string `json:"data"`
	} `json:"binary"`
	Parsed []struct {
		ID    string `json:"id"`
		Price struct {
			Price       string `json:"price"`
			Expo        int64  `json:"expo"`
			PublishTime int64  `json:"publish_time"`
		} `json:"price"`
	} `json:"parsed"`
}

// fetch returns the latest update of the feeds from the first endpoint which has it
func (s *PythService) fetch(ctx context.Context, feeds []string) (*pythUpdate, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	query := url.Values{"encoding": {"hex"}, "ids[]": feeds}.Encode()
	type result struct {
		update *pythUpdate
		err    error
	}
	results := make(chan result, len(s.config.Pyth.Endpoints))
	for _, endpoint := range s.config.Pyth.Endpoints {
		go func() {
			update := new(pythUpdate)
			err := getJSON(ctx, s.client, strings.TrimSuffix(endpoint, "/")+"/v2/updates/price/latest?"+query, update)
			results <- result{update, err}
		}()
	}

	var errs []error
	for range s.config.Pyth.Endpoints {
		res := <-results
		if res.err == nil {
			return res.update, nil
		}
		errs = append(errs, res.err)
	}
	return nil, fmt.Errorf("failed to fetch pyth updates: %w", errors.Join(errs...))
}

func abs(x int64) int64 {
	if x < 0 {
		return -x
	}
	return x
}
