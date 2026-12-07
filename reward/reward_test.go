package reward

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"os"
	"testing"

	"github.com/xssnick/tonutils-go/address"
)

// TestConfig compares reward contracts data with the one calculated by @evaafi/sdk 1.0.2
func TestConfig(t *testing.T) {
	var want struct {
		RewardUsers map[string]struct {
			Address string `json:"address"`
			Claim   string `json:"claim"`
		} `json:"rewardUsers"`
		SignedClaim string `json:"signedClaim"`
	}
	raw, err := os.ReadFile("../config/testdata/addresses.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}

	user := address.MustParseAddr("EQBOq441r0EiLi1VXlH_-ez9piPIe_4Kyzk5zNk04jTgfiIH")
	amount := big.NewInt(123_456_789)
	for name, cfg := range map[string]*Config{
		"MAINNET_MASTER_TON_REWARD_CONFIG":   GetGramMainnetConfig(),
		"MAINNET_MASTER_USDT_REWARD_CONFIG":  GetUsdtMainnetConfig(),
		"MAINNET_MASTER_EVAA_REWARD_CONFIG":  GetEvaaMainnetConfig(),
		"TESTNET_MASTER_REWARD_CONFIG":       GetGramTestnetConfig(),
		"TESTNET_MASTER_EUSDT_REWARD_CONFIG": GetEusdtTestnetConfig(),
	} {
		rewardUser, err := cfg.UserAddress(user)
		if err != nil {
			t.Fatalf("%s: failed to get UserAddress, err: %s", name, err)
		}
		if rewardUser.String() != want.RewardUsers[name].Address {
			t.Errorf("%s: UserAddress want %s, got %s", name, want.RewardUsers[name].Address, rewardUser)
		}
		claim, err := cfg.CreateClaimBody(user, amount)
		if err != nil {
			t.Fatalf("%s: failed to CreateClaimBody, err: %s", name, err)
		}
		if got := hex.EncodeToString(claim.Hash()); got != want.RewardUsers[name].Claim {
			t.Errorf("%s: claim hash want %s, got %s", name, want.RewardUsers[name].Claim, got)
		}
	}

	claim, err := GetGramMainnetConfig().CreateClaimBody(user, amount)
	if err != nil {
		t.Fatal(err)
	}
	signed := SignClaim(claim, ed25519.NewKeyFromSeed(bytes.Repeat([]byte{9}, ed25519.SeedSize)))
	if got := hex.EncodeToString(signed.Hash()); got != want.SignedClaim {
		t.Errorf("signed claim hash want %s, got %s", want.SignedClaim, got)
	}
}
