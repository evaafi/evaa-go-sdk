package config

import (
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"

	"github.com/xssnick/tonutils-go/address"
	"github.com/xssnick/tonutils-go/tlb"
	"github.com/xssnick/tonutils-go/tvm/cell"
)

type MasterParams struct {
	FactorScale                        *big.Int
	AssetCoefficientScale              *big.Int
	AssetPriceScale                    *big.Int
	AssetReserveFactorScale            *big.Int
	AssetLiquidationReserveFactorScale *big.Int
	AssetOriginationFeeScale           *big.Int
	AssetLiquidationThresholdScale     *big.Int
	AssetLiquidationBonusScale         *big.Int
	AssetSRateScale                    *big.Int
	AssetBRateScale                    *big.Int
	CollateralWorthThreshold           *big.Int
}

type AssetConfig struct {
	Name                Asset
	ID                  *big.Int
	Decimals            int
	JettonMasterAddress *address.Address
	JettonWalletCode    *cell.Cell
}

// IsGram reports whether the asset is the native one
func (c *AssetConfig) IsGram() bool {
	return c.JettonMasterAddress == nil
}

func (c *AssetConfig) GetJettonWalletAddress(walletAddress *address.Address) (*address.Address, error) {
	stateInit, err := c.GetJettonWalletStateInit(walletAddress)
	if err != nil {
		return nil, err
	}
	walletAddr := address.NewAddress(0, 0, stateInit.Hash())
	// PT_tsUSDe_18Dec2025 uses close address calculation
	if c.Name.ID() == PT_tsUSDe_18Dec2025.ID() {
		closeAddr, err := calculateCloseAddress(walletAddr, c.JettonMasterAddress)
		if err != nil {
			return nil, fmt.Errorf("failed to calculate close address: %w", err)
		}
		return closeAddr, nil
	}
	return walletAddr, nil
}

// GetJettonWalletStateInit returns the state the jetton wallet of the owner is deployed with.
// It is the one the jetton wallet of a sender attaches to a transfer to the owner.
func (c *AssetConfig) GetJettonWalletStateInit(walletAddress *address.Address) (*cell.Cell, error) {
	if walletAddress == nil {
		return nil, errors.New("user wallet address is nil-pointer")
	}
	if c.IsGram() {
		return nil, errors.New("asset is GRAM")
	}
	if c.JettonWalletCode == nil {
		return nil, errors.New("asset wallet code is nil-pointer")
	}

	var data *cell.Cell
	switch c.Name {
	case USDT, DOGS, NOT, USDE, TGBTC:
		data = cell.BeginCell().
			MustStoreUInt(0, 4).
			MustStoreCoins(0).
			MustStoreAddr(walletAddress).
			MustStoreAddr(c.JettonMasterAddress).
			EndCell()
	case TSTON:
		data = cell.BeginCell().
			MustStoreCoins(0).
			MustStoreAddr(walletAddress).
			MustStoreAddr(c.JettonMasterAddress).
			MustStoreRef(c.JettonWalletCode).
			MustStoreCoins(0).
			MustStoreUInt(0, 48).
			EndCell()
	case PT_tsUSDe_01Sep2025, PT_tsUSDe_18Dec2025:
		data = cell.BeginCell().
			MustStoreCoins(0).
			MustStoreAddr(walletAddress).
			MustStoreAddr(c.JettonMasterAddress).
			EndCell()
	case TSUSDE:
		data = cell.BeginCell().
			MustStoreUInt(0, 4).
			MustStoreCoins(0).
			MustStoreAddr(walletAddress).
			MustStoreAddr(c.JettonMasterAddress).
			MustStoreCoins(0).
			MustStoreUInt(0, 64).
			EndCell()
	default:
		data = cell.BeginCell().
			MustStoreCoins(0).
			MustStoreAddr(walletAddress).
			MustStoreAddr(c.JettonMasterAddress).
			MustStoreRef(c.JettonWalletCode).
			EndCell()
	}
	if c.Name.ID() == PT_tsUSDe_18Dec2025.ID() {
		return cell.BeginCell().
			MustStoreUInt(1, 1).
			MustStoreUInt(8, 5).
			MustStoreUInt(0, 1).
			MustStoreMaybeRef(c.JettonWalletCode).
			MustStoreMaybeRef(data).
			MustStoreUInt(0, 1).
			EndCell(), nil
	}

	stateInit, err := tlb.ToCell(&tlb.StateInit{Code: c.JettonWalletCode, Data: data})
	if err != nil {
		return nil, fmt.Errorf("failed to convert StateInit to Cell, err: %w", err)
	}
	return stateInit, nil
}

const (
	jettonAddressBits = 256
	closeRewriteBits  = 8
)

// calculateCloseAddress calculates a "close address" by combining bits from source and target addresses.
// It takes the lower (jettonAddressBits - closeRewriteBits) bits from source and the upper closeRewriteBits bits from target.
// This is used for PT_tsUSDe_18Dec2025 to create a special wallet address format.
func calculateCloseAddress(source, target *address.Address) (*address.Address, error) {
	if source == nil || target == nil {
		return nil, errors.New("address is nil-pointer")
	}

	sourceData := source.Data()
	targetData := target.Data()

	const hashBytes = jettonAddressBits / 8
	if len(sourceData) != hashBytes || len(targetData) != hashBytes {
		return nil, fmt.Errorf("unexpected address data length")
	}

	curHash := new(big.Int).SetBytes(sourceData)
	desiredHash := new(big.Int).SetBytes(targetData)

	mask := maskForBits(jettonAddressBits - closeRewriteBits)
	maxValue := maskForBits(jettonAddressBits)
	antimask := new(big.Int).Xor(mask, maxValue)

	newHash := new(big.Int).Or(
		new(big.Int).And(curHash, mask),
		new(big.Int).And(desiredHash, antimask),
	)

	hashBytesData, err := bigIntToFixedBytes(newHash, hashBytes)
	if err != nil {
		return nil, err
	}

	return address.NewAddress(0, 0, hashBytesData), nil
}

// maskForBits creates a bitmask with the specified number of bits set to 1.
// For example, maskForBits(8) returns 0xFF (255).
func maskForBits(bits int) *big.Int {
	if bits <= 0 {
		return big.NewInt(0)
	}

	return new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), uint(bits)), big.NewInt(1))
}

// bigIntToFixedBytes converts a big.Int to a byte slice of fixed size.
// The value is right-aligned (padded with zeros on the left if necessary).
func bigIntToFixedBytes(value *big.Int, size int) ([]byte, error) {
	if value == nil {
		return nil, errors.New("big.Int value is nil")
	}
	if value.BitLen() > size*8 {
		return nil, fmt.Errorf("value exceeds %d bits", size*8)
	}

	buf := make([]byte, size)
	value.FillBytes(buf)
	return buf, nil
}

type OracleNFT struct {
	ID      uint64
	Address string
	PubKey  ed25519.PublicKey
}

// HECategory is a high efficiency (e-mode) group of pool assets
type HECategory struct {
	Title    string
	Category int
	Assets   []*big.Int
}

// PythFeed binds a pyth feed to a pool asset.
// RefFeedID is the feed the asset rate is quoted in, empty if the feed is quoted in USD.
type PythFeed struct {
	AssetID   *big.Int
	RefFeedID string
}

// PythOracle is the oracle config of pools priced by Pyth
type PythOracle struct {
	Address *address.Address
	// Feeds maps a pyth feed id to the asset it prices
	Feeds map[string]PythFeed
	// AllowedRefTokens maps an asset id to the id of the asset whose price it shares
	AllowedRefTokens map[string]*big.Int
	// Endpoints of hermes price services
	Endpoints []string
}

// FeedID formats a numeric pyth feed id
func FeedID(id *big.Int) string {
	return fmt.Sprintf("0x%064x", id)
}

var DefaultPythEndpoints = []string{"https://hermes.pyth.network"}

type Config struct {
	MasterAddress  *address.Address
	MasterVersion  int64
	MasterParams   *MasterParams
	Oracles        []*OracleNFT
	MinimalOracles int
	Assets         map[string]*AssetConfig
	HECategories   []*HECategory
	// Pyth is set for pools priced by Pyth instead of the classic oracles
	Pyth        *PythOracle
	LendingCode *cell.Cell
}

// HECategoryOf returns the high efficiency category the pool config assigns to the asset
func (c *Config) HECategoryOf(asset string) (int, bool) {
	if len(c.HECategories) == 0 {
		return 0, false
	}
	id, ok := new(big.Int).SetString(asset, 10)
	if !ok {
		return 0, false
	}
	return c.HECategoryOfID(id)
}

// HECategoryOfID is HECategoryOf by the numeric id of the asset
func (c *Config) HECategoryOfID(asset *big.Int) (int, bool) {
	if asset == nil {
		return 0, false
	}
	for _, he := range c.HECategories {
		for _, id := range he.Assets {
			if id.Cmp(asset) == 0 {
				return he.Category, true
			}
		}
	}
	return 0, false
}

type jetton struct {
	decimals     int
	master, code string
}

var mainnetJettons = map[Asset]jetton{
	USDT:                {6, USDTJettonAddress, CodeWalletUSDT},
	JUSDT:               {6, JUSDTJettonAddress, CodeWalletStandard},
	JUSDC:               {6, JUSDCJettonAddress, CodeWalletStandard},
	STTON:               {9, STTONJettonAddress, CodeWalletSTTON},
	TSTON:               {9, TSTONJettonAddress, CodeWalletTSTON},
	USDE:                {6, USDEJettonAddress, CodeWalletUSDe},
	TSUSDE:              {6, TSUSDEJettonAddress, CodeWalletTsUsde},
	EVAA:                {9, EVAAJettonAddress, CodeWalletEVAA},
	TONUSDT_DEDUST:      {9, TONUSDTDeDustJettonAddress, CodeWalletTonUsdtDeDust},
	TONUSDT_STONFI:      {9, TONUSDTStonfiJettonAddress, CodeWalletTonUsdtSton},
	TON_STORM:           {9, TONStormJettonAddress, CodeWalletTonStorm},
	USDT_STORM:          {9, USDTStormJettonAddress, CodeWalletUsdtStorm},
	CATI:                {9, CATIJettonAddress, CodeWalletCati},
	DOGS:                {9, DOGSJettonAddress, CodeWalletDogs},
	NOT:                 {9, NOTJettonAddress, CodeWalletNot},
	STON:                {9, STONJettonAddress, CodeWalletSTON},
	PT_tsUSDe_01Sep2025: {9, PT_tsUSDe_01Sep2025JettonAddress, CodeWalletPT_tsUSDe_01Sep2025},
	PT_tsUSDe_18Dec2025: {9, PT_tsUSDe_18Dec2025JettonAddress, CodeWalletPT_tsUSDe_18Dec2025},
	TUSDT:               {6, TUSDTJettonAddress, CodeWalletTUSDT},
	TUSDE:               {6, TUSDEJettonAddress, CodeWalletTUSDe},
}

var testnetJettons = map[Asset]jetton{
	JUSDT: {6, JUSDTJettonAddressTestnet, CodeWalletStandardTestnet},
	JUSDC: {6, JUSDCJettonAddressTestnet, CodeWalletStandardTestnet},
	STTON: {9, STTONJettonAddressTestnet, CodeWalletSTTONTestnet},
	TGBTC: {8, TGBTCJettonAddressTestnet, CodeWalletTgBTCTestnet},
	EUSDT: {6, JUSDTJettonAddressTestnet, CodeWalletStandardTestnet},
	EUSDC: {6, JUSDCJettonAddressTestnet, CodeWalletStandardTestnet},
}

// GetAssetConfig returns the config of a known mainnet or testnet asset
func GetAssetConfig(name Asset, testnet bool) (*AssetConfig, error) {
	if name.IsGram() {
		return &AssetConfig{Name: GRAM, ID: GRAM.Sha256Hash(), Decimals: 9}, nil
	}
	jettons := mainnetJettons
	if testnet {
		jettons = testnetJettons
	}
	j, ok := jettons[name]
	if !ok {
		return nil, fmt.Errorf("unknown asset %s", name)
	}
	master, err := address.ParseAddr(j.master)
	if err != nil {
		return nil, err
	}
	code, err := GetCellFromHex(j.code)
	if err != nil {
		return nil, err
	}
	return &AssetConfig{Name: name, ID: name.Sha256Hash(), Decimals: j.decimals, JettonMasterAddress: master, JettonWalletCode: code}, nil
}

func newAssets(testnet bool, names ...Asset) map[string]*AssetConfig {
	assets := make(map[string]*AssetConfig, len(names))
	for _, name := range names {
		asset, err := GetAssetConfig(name, testnet)
		if err != nil {
			panic(err)
		}
		assets[asset.ID.String()] = asset
	}
	return assets
}

func newHECategory(title string, category int, names ...Asset) *HECategory {
	he := &HECategory{Title: title, Category: category}
	for _, name := range names {
		he.Assets = append(he.Assets, name.Sha256Hash())
	}
	return he
}

// GetOracles returns the classic oracles; the set must exactly match the on-chain one
func GetOracles() []*OracleNFT {
	oracle := func(id uint64, address, pubKey string) *OracleNFT {
		key, err := hex.DecodeString(pubKey)
		if err != nil {
			panic(err)
		}
		return &OracleNFT{ID: id, Address: address, PubKey: key}
	}
	return []*OracleNFT{
		oracle(0, "0xd3a8c0b9fd44fd25a49289c631e3ac45689281f2f8cf0744400b4c65bed38e5d", "c6570315a46d718991793a4127b322b6e9eec1cc85aa1a8800205713d2a281ad"),
		oracle(1, "0x2eb258ce7b5d02466ab8a178ad8b0ba6ffa7b58ef21de3dc3b6dd359a1e16af0", "84dfbc6e1a9363fbee5ef4a1546c3c29334d1f5a1b9f012beccc357bc282ea24"),
		oracle(2, "0x2c21cabdaa89739de16bde7bc44e86401fac334a3c7e55305fe5e7563043e191", "e503e02e8a9226b34e7c9deb463cbf7f19bce589362eb448a69a8ee7b2fca631"),
		oracle(3, "0xf9a0769954b4430bca95149fb3d876deb7799d8f74852e0ad4ccc5778ce68b52", "9cbf8374cf1f2cf17110134871d580198416e101683f4a61f54cf2a3e4e32070"),
	}
}

func newConfig(master string, version int64, testnet bool, assets ...Asset) *Config {
	return &Config{
		MasterAddress:  address.MustParseAddr(master),
		MasterVersion:  version,
		MasterParams:   GetMasterParams(),
		Oracles:        GetOracles(),
		MinimalOracles: 3,
		Assets:         newAssets(testnet, assets...),
		LendingCode:    getCellFromHex(CodeLending),
	}
}

func newPythConfig(master string, version int64, testnet bool, pyth *PythOracle, assets ...Asset) *Config {
	cfg := newConfig(master, version, testnet, assets...)
	cfg.Oracles, cfg.MinimalOracles = nil, 0
	pyth.Endpoints = DefaultPythEndpoints
	cfg.Pyth = pyth
	return cfg
}

// GetMainMainnetConfig returns the main pool config, priced by the classic oracles since v11
func GetMainMainnetConfig() *Config {
	cfg := newConfig(MasterMainnet, MainnetVersion, false, GRAM, JUSDT, JUSDC, STTON, TSTON, USDT, USDE, TSUSDE)
	cfg.HECategories = []*HECategory{
		newHECategory("ton", 1, GRAM, TSTON),
		newHECategory("stable", 2, USDT, USDE, TSUSDE),
	}
	return cfg
}

func GetStableMainnetConfig() *Config {
	return newConfig(StableMainnet, StableVersion, false, USDT, USDE, TSUSDE, PT_tsUSDe_01Sep2025, PT_tsUSDe_18Dec2025)
}

func GetLpMainnetConfig() *Config {
	cfg := newConfig(LpMainnet, LpVersion, false, GRAM, USDT, TONUSDT_DEDUST, TON_STORM, USDT_STORM, TONUSDT_STONFI)
	cfg.HECategories = []*HECategory{
		newHECategory("ton", 1, GRAM, TON_STORM),
		newHECategory("stable", 2, USDT, USDT_STORM),
	}
	return cfg
}

func GetLpCopyMainnetConfig() *Config {
	cfg := GetLpMainnetConfig()
	cfg.MasterAddress, cfg.MasterVersion = address.MustParseAddr(LpCopyMainnet), LpCopyVersion
	return cfg
}

func GetAltsMainnetConfig() *Config {
	return newConfig(AltsMainnet, AltsVersion, false, GRAM, USDT, CATI, NOT, DOGS)
}

// GetTobMainnetConfig returns the config of the v8 pool audited by Trail of Bits
func GetTobMainnetConfig() *Config {
	return newConfig(TobMainnet, TobVersion, false, GRAM, USDT)
}

// GetPythTobMainnetConfig returns the config of the v8 pyth pool audited by Trail of Bits
func GetPythTobMainnetConfig() *Config {
	return newPythConfig(PythTobMainnet, PythTobVersion, false, &PythOracle{
		Address: address.MustParseAddr(PythOracleMainnet),
		Feeds: map[string]PythFeed{
			FeedGRAM: {AssetID: GRAM.Sha256Hash()},
			FeedUSDT: {AssetID: USDT.Sha256Hash()},
		},
		AllowedRefTokens: map[string]*big.Int{JUSDT.ID(): USDT.Sha256Hash()},
	}, GRAM, USDT, JUSDT)
}

// GetClassicHEMainnetConfig returns the config of the high efficiency test pool.
// Its oracles are fake: prices are signed locally, see price.NewFakeService.
func GetClassicHEMainnetConfig() *Config {
	cfg := newConfig(ClassicHEMainnet, ClassicHEVersion, false, GRAM, TSTON, TUSDE, TUSDT)
	cfg.Oracles, cfg.MinimalOracles = nil, 0
	cfg.HECategories = []*HECategory{
		newHECategory("ton", 1, GRAM, TSTON),
		newHECategory("stable", 2, TUSDT, TUSDE),
	}
	return cfg
}

func GetAllMainnetConfigs() []*Config {
	return []*Config{GetMainMainnetConfig(), GetLpMainnetConfig(), GetAltsMainnetConfig(), GetStableMainnetConfig()}
}

func GetPythTobTestnetConfig() *Config {
	return newPythConfig(PythTobTestnet, PythTobTestnetVersion, true, &PythOracle{
		Address:          address.MustParseAddr(PythOracleTestnet),
		Feeds:            map[string]PythFeed{FeedGRAM: {AssetID: GRAM.Sha256Hash()}},
		AllowedRefTokens: map[string]*big.Int{JUSDT.ID(): USDT.Sha256Hash()},
	}, GRAM, JUSDC)
}

func GetClassicTobTestnetConfig() *Config {
	return newConfig(ClassicTobTestnet, ClassicTobTestnetVersion, true, GRAM, JUSDC)
}

// GetClassicHETestnetConfig returns the config of the high efficiency testnet pool, which lists mainnet jettons
func GetClassicHETestnetConfig() *Config {
	cfg := newConfig(ClassicHETestnet, ClassicHETestnetVersion, false, GRAM, TSTON, USDT, USDE)
	cfg.MinimalOracles = 1
	return cfg
}

func GetMasterParams() *MasterParams {
	return &MasterParams{
		FactorScale:                        big.NewInt(FactorScale),
		AssetCoefficientScale:              big.NewInt(AssetCoefficientScale),
		AssetPriceScale:                    big.NewInt(AssetPriceScale),
		AssetReserveFactorScale:            big.NewInt(AssetReserveFactorScale),
		AssetLiquidationReserveFactorScale: big.NewInt(AssetLiquidationReserveFactorScale),
		AssetOriginationFeeScale:           big.NewInt(AssetOriginationFeeScale),
		AssetLiquidationThresholdScale:     big.NewInt(AssetLiquidationThresholdScale),
		AssetLiquidationBonusScale:         big.NewInt(AssetLiquidationBonusScale),
		AssetSRateScale:                    big.NewInt(AssetSRateScale),
		AssetBRateScale:                    big.NewInt(AssetBRateScale),
		CollateralWorthThreshold:           big.NewInt(CollateralWorthThreshold),
	}
}
