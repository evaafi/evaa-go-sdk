package transaction

import (
	"errors"
	"math/big"
	"strings"

	"github.com/xssnick/tonutils-go/address"
	"github.com/xssnick/tonutils-go/tvm/cell"

	"github.com/evaafi/evaa-go-sdk/config"
	"github.com/evaafi/evaa-go-sdk/price"
)

// PythParameters is the pyth price data attached to operations of pyth pools.
// Operations sending the native asset are proxied by the pyth contract, which checks the publish time range.
// Operations sending jettons are checked by the master against the publish gap and the max staleness.
type PythParameters struct {
	// PriceData is the price update split to a chain of cells
	PriceData      *cell.Cell
	TargetFeeds    []string
	RefAssets      []*big.Int
	MinPublishTime int64
	MaxPublishTime int64
	PublishGap     uint64
	MaxStaleness   uint64
}

const (
	DefaultPythPublishGap   = 10
	DefaultPythMaxStaleness = 180
)

// NewPythParameters returns the parameters for the collected pyth prices, nil if the prices are empty
func NewPythParameters(prices *price.Prices) *PythParameters {
	pyth := prices.Pyth()
	if pyth == nil {
		return nil
	}
	return &PythParameters{
		PriceData:      prices.Data(),
		TargetFeeds:    pyth.TargetFeeds,
		RefAssets:      pyth.RefAssets,
		MinPublishTime: pyth.MinPublishTime,
		MaxPublishTime: pyth.MaxPublishTime,
		PublishGap:     DefaultPythPublishGap,
		MaxStaleness:   DefaultPythMaxStaleness,
	}
}

// refTokens returns the set of the assets priced by other assets
func (p *PythParameters) refTokens() *cell.Dictionary {
	dict := cell.NewDict(256)
	if p != nil {
		for _, asset := range p.RefAssets {
			_ = dict.SetIntKey(asset, cell.BeginCell().EndCell())
		}
	}
	return dict
}

// targetFeeds packs the number of the feeds and their ids to a chain of cells
func (p *PythParameters) targetFeeds() (*cell.Cell, error) {
	var next *cell.Cell
	for i := len(p.TargetFeeds) - 1; i >= 0; i-- {
		id, ok := new(big.Int).SetString(strings.TrimPrefix(p.TargetFeeds[i], "0x"), 16)
		if !ok {
			return nil, errors.New("wrong targetFeeds value")
		}
		feed := cell.BeginCell()
		if i == 0 {
			feed.MustStoreUInt(uint64(len(p.TargetFeeds)), 8)
		}
		feed.MustStoreBigUInt(id, 256)
		if next != nil {
			feed.MustStoreRef(next)
		}
		next = feed.EndCell()
	}
	if next == nil {
		return cell.BeginCell().MustStoreUInt(0, 8).EndCell(), nil
	}
	return next, nil
}

// pythOperation attaches pyth prices to the operation of the master.
// The native asset is sent through the pyth contract, jettons are sent with the prices to the master.
func (s *builder) pythOperation(options *Options, pyth *PythParameters, opcode uint64, asset *config.AssetConfig, amount *big.Int, forwardAmount int64, myAddress *address.Address, operation *cell.Cell) (*cell.Cell, error) {
	if pyth.PriceData == nil {
		return nil, errors.New("wrong priceData value")
	}
	targetFeeds, err := pyth.targetFeeds()
	if err != nil {
		return nil, err
	}
	message := cell.BeginCell().MustStoreUInt(opcode, 32).MustStoreUInt(options.QueryID, 64)

	if !asset.IsGram() {
		message.MustStoreRef(cell.BeginCell().
			MustStoreRef(pyth.PriceData).
			MustStoreRef(targetFeeds).
			MustStoreUInt(pyth.PublishGap, 64).
			MustStoreUInt(pyth.MaxStaleness, 64).
			EndCell()).
			MustStoreRef(operation)
		return s.jettonTransfer(options, amount, forwardAmount, myAddress, message.EndCell()), nil
	}

	return cell.BeginCell().
		MustStoreUInt(config.OpcodePythParsePriceFeedUpdates, 32).
		MustStoreRef(pyth.PriceData).
		MustStoreRef(targetFeeds).
		MustStoreUInt(uint64(pyth.MinPublishTime), 64).
		MustStoreUInt(uint64(pyth.MaxPublishTime), 64).
		MustStoreAddr(s.config.MasterAddress).
		MustStoreRef(message.MustStoreRef(operation).EndCell()).
		EndCell(), nil
}
