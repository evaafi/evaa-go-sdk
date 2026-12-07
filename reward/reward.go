// Package reward is a tool to work with the contracts distributing EVAA rewards.
package reward

import (
	"crypto/ed25519"
	"encoding/hex"
	"fmt"
	"math/big"

	"github.com/xssnick/tonutils-go/address"
	"github.com/xssnick/tonutils-go/tlb"
	"github.com/xssnick/tonutils-go/tvm/cell"

	"github.com/evaafi/evaa-go-sdk/config"
)

// Config describes a reward master contract, which distributes rewards in a single asset
type Config struct {
	MasterAddress *address.Address
	// AssetID is the id of the reward asset
	AssetID *big.Int
	// PublicKey of the admin signing the claims
	PublicKey  ed25519.PublicKey
	MasterCode *cell.Cell
	UserCode   *cell.Cell
}

func newConfig(master string, asset config.Asset, publicKey string) *Config {
	key, err := hex.DecodeString(publicKey)
	if err != nil {
		panic(err)
	}
	return &Config{
		MasterAddress: address.MustParseAddr(master),
		AssetID:       asset.Sha256Hash(),
		PublicKey:     key,
		MasterCode:    mustCell(config.CodeRewardMaster),
		UserCode:      mustCell(config.CodeRewardUser),
	}
}

func mustCell(code string) *cell.Cell {
	c, err := config.GetCellFromHex(code)
	if err != nil {
		panic(err)
	}
	return c
}

func GetGramMainnetConfig() *Config {
	return newConfig(config.RewardsMasterTonMainnet, config.GRAM, "bfe9a30221db4dff4c17e55d985e0b13a8f597bbb28002f311dc4429dad1ca95")
}

func GetUsdtMainnetConfig() *Config {
	return newConfig(config.RewardsMasterUsdtMainnet, config.USDT, "9813725d6cead1c9bbc0e24b21d4fc62a7fa8ac4bb01b6758df30169a71dba67")
}

func GetEvaaMainnetConfig() *Config {
	return newConfig(config.RewardsMasterEvaaMainnet, config.EVAA, "b8eb0e312a9aa6394edceef21573f2d45e7d7a616a924e33190bd52fa31c8bb1")
}

func GetGramTestnetConfig() *Config {
	return newConfig(config.RewardsMasterTestnet, config.GRAM, "c38be45e033419b49cd22c97fbd23610fbc851a931208f8b4a1817dd11cb63ac")
}

func GetEusdtTestnetConfig() *Config {
	return newConfig(config.RewardsMasterTestnet, config.EUSDT, "c38be45e033419b49cd22c97fbd23610fbc851a931208f8b4a1817dd11cb63ac")
}

// UserAddress returns the address of the reward contract of the user
func (c *Config) UserAddress(userAddress *address.Address) (*address.Address, error) {
	if userAddress == nil {
		return nil, fmt.Errorf("userAddress cannot be a nil pointer")
	}
	stateCell, err := tlb.ToCell(&tlb.StateInit{
		Code: c.UserCode,
		Data: cell.BeginCell().
			MustStoreAddr(userAddress).
			MustStoreCoins(0).
			MustStoreRef(cell.BeginCell().
				MustStoreAddr(c.MasterAddress).
				MustStoreBigUInt(c.AssetID, 256).
				MustStoreSlice(c.PublicKey, 256).
				EndCell()).
			EndCell(),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to get state cell: %w", err)
	}
	return address.NewAddress(0, 0, stateCell.Hash()), nil
}

// CreateClaimBody creates the claim of the reward amount accrued by the user, which is to be signed by the admin
func (c *Config) CreateClaimBody(userAddress *address.Address, amount *big.Int) (*cell.Cell, error) {
	rewardUser, err := c.UserAddress(userAddress)
	if err != nil {
		return nil, err
	}
	return cell.BeginCell().MustStoreAddr(rewardUser).MustStoreBigCoins(amount).EndCell(), nil
}

// SignClaim creates the message the user sends with config.FeeRewardUserClaim to its reward contract to get the reward
func SignClaim(claim *cell.Cell, key ed25519.PrivateKey) *cell.Cell {
	return cell.BeginCell().
		MustStoreUInt(config.OpcodeRewardClaim, 32).
		MustStoreUInt(0, 64).
		MustStoreSlice(claim.Sign(key), 512).
		MustStoreRef(claim).
		EndCell()
}

// CreateTopUpBody creates the message topping up the master of native asset rewards with the attached value
func CreateTopUpBody() *cell.Cell {
	return cell.BeginCell().MustStoreUInt(config.OpcodeRewardTonTopUp, 32).MustStoreUInt(0, 64).EndCell()
}

// CreateAdminWithdrawBody creates the message of the admin withdrawing the amount of rewards from the master
func CreateAdminWithdrawBody(destination *address.Address, amount *big.Int) *cell.Cell {
	return cell.BeginCell().
		MustStoreUInt(config.OpcodeRewardAdminWithdraw, 32).
		MustStoreUInt(0, 64).
		MustStoreAddr(destination).
		MustStoreBigCoins(amount).
		EndCell()
}

// CreateDeployBody creates the message deploying the master, the jetton wallet is nil for native asset rewards
func CreateDeployBody(rewardJettonWallet *address.Address) *cell.Cell {
	return cell.BeginCell().
		MustStoreUInt(config.OpcodeRewardDeploy, 32).
		MustStoreUInt(0, 64).
		MustStoreAddr(rewardJettonWallet).
		EndCell()
}
