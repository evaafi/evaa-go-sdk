package asset

import (
	"errors"
	"fmt"
	"math/big"

	"github.com/xssnick/tonutils-go/address"
	"github.com/xssnick/tonutils-go/tvm/cell"

	"github.com/evaafi/evaa-go-sdk/config"
)

var (
	ErrMasterInactive  = errors.New("master contract is not active")
	ErrOutdatedVersion = errors.New("outdated SDK pool version")
)

type UpgradeConfig struct {
	MasterCodeVersion uint64
	UserCodeVersion   uint64
	Timeout           uint64
	UpdateTime        uint64
	FreezeTime        uint64
	UserCode          *cell.Cell
	NewMasterCode     *cell.Cell
	NewUserCode       *cell.Cell
}

type ClassicOracleInfo struct {
	NumOracles uint64
	Threshold  uint64
	Oracles    *cell.Cell
}

type PythOracleInfo struct {
	config.PythOracle
	PricesTTL           uint64
	ComputeBaseGas      uint64
	ComputePerUpdateGas uint64
	SingleUpdateFee     uint64
}

// Master is the parsed storage of a master contract.
// Exactly one of ClassicOracle and PythOracle is set, depending on the pool oracles.
type Master struct {
	Meta          string
	Upgrade       UpgradeConfig
	IfActive      int64
	Admin         *address.Address
	ClassicOracle *ClassicOracleInfo
	PythOracle    *PythOracleInfo
	TokenKeys     *cell.Cell
	Supervisor    *address.Address
	AssetsConfig  *cell.Dictionary
	AssetsData    *cell.Dictionary
}

// ParseMaster parses the storage of a master contract of a classic or a pyth pool
func ParseMaster(data *cell.Cell, pyth bool) (m *Master, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("failed to parse master data: %v", r)
		}
	}()

	master, err := data.BeginParse()
	if err != nil {
		return nil, fmt.Errorf("failed to begin parse: %w", err)
	}
	m = &Master{Meta: master.MustLoadRef().MustLoadStringSnake()}

	upgrade := master.MustLoadRef()
	m.Upgrade = UpgradeConfig{
		MasterCodeVersion: upgrade.MustLoadCoins(),
		UserCodeVersion:   upgrade.MustLoadCoins(),
		Timeout:           upgrade.MustLoadUInt(32),
		UpdateTime:        upgrade.MustLoadUInt(64),
		FreezeTime:        upgrade.MustLoadUInt(64),
		UserCode:          upgrade.MustLoadRef().MustToCell(),
		NewMasterCode:     mustLoadMaybeCell(upgrade),
		NewUserCode:       mustLoadMaybeCell(upgrade),
	}

	masterConfig := master.MustLoadRef()
	m.AssetsConfig = masterConfig.MustLoadDict(256)
	m.AssetsData = master.MustLoadDict(256)
	m.IfActive = masterConfig.MustLoadInt(8)
	if oracles := masterConfig.MustLoadRef(); pyth {
		m.PythOracle = parsePythOracle(oracles)
	} else {
		m.ClassicOracle = &ClassicOracleInfo{
			NumOracles: oracles.MustLoadUInt(16),
			Threshold:  oracles.MustLoadUInt(16),
			Oracles:    mustLoadMaybeCell(oracles),
		}
	}
	m.Admin = masterConfig.MustLoadAddr()
	m.TokenKeys = mustLoadMaybeCell(masterConfig)
	if supervisor := masterConfig.MustLoadAddr(); !supervisor.IsAddrNone() {
		m.Supervisor = supervisor
	}
	return m, nil
}

func parsePythOracle(oracles *cell.Slice) *PythOracleInfo {
	feedData := oracles.MustLoadRef()
	info := &PythOracleInfo{PythOracle: config.PythOracle{
		Address:          oracles.MustLoadAddr(),
		Feeds:            map[string]config.PythFeed{},
		AllowedRefTokens: map[string]*big.Int{},
		Endpoints:        config.DefaultPythEndpoints,
	}}
	for _, kv := range mustLoadAll(feedData.MustLoadDict(256)) {
		feed := config.PythFeed{AssetID: kv.Value.MustLoadBigUInt(256)}
		if refFeed := kv.Value.MustLoadBigUInt(256); refFeed.Sign() != 0 {
			feed.RefFeedID = config.FeedID(refFeed)
		}
		info.Feeds[config.FeedID(kv.Key.MustLoadBigUInt(256))] = feed
	}
	for _, kv := range mustLoadAll(feedData.MustLoadDict(256)) {
		info.AllowedRefTokens[kv.Key.MustLoadBigUInt(256).String()] = kv.Value.MustLoadBigUInt(256)
	}
	info.PricesTTL = oracles.MustLoadUInt(32)
	info.ComputeBaseGas = oracles.MustLoadUInt(64)
	info.ComputePerUpdateGas = oracles.MustLoadUInt(64)
	info.SingleUpdateFee = oracles.MustLoadUInt(64)
	return info
}

// SetMaster parses the storage of the pool master contract, checks that the contract is supported and updates assets info
func (p *Parser) SetMaster(data *cell.Cell) (*Master, error) {
	master, err := ParseMaster(data, p.pool.Pyth != nil)
	if err != nil {
		return nil, err
	}
	if master.IfActive == 0 {
		return nil, ErrMasterInactive
	}
	if version := int64(master.Upgrade.MasterCodeVersion); version != p.pool.MasterVersion {
		return nil, fmt.Errorf("%w: SDK supports version %d, but contract version is %d", ErrOutdatedVersion, p.pool.MasterVersion, version)
	}
	return master, p.SetInfo(master.AssetsData, master.AssetsConfig)
}

func mustLoadMaybeCell(s *cell.Slice) *cell.Cell {
	if ref := s.MustLoadMaybeRef(); ref != nil {
		return ref.MustToCell()
	}
	return nil
}

func mustLoadAll(dict *cell.Dictionary) []cell.DictKV {
	if dict.IsEmpty() {
		return nil
	}
	kvs, err := dict.LoadAll()
	if err != nil {
		panic(err)
	}
	return kvs
}
