package config

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/xssnick/tonutils-go/address"
)

// TestGetJettonWalletAddress compares addresses of jetton wallets with the ones calculated by @evaafi/sdk 1.0.2
func TestGetJettonWalletAddress(t *testing.T) {
	var want struct {
		JettonWallets map[string]string `json:"jettonWallets"`
	}
	raw, err := os.ReadFile("testdata/addresses.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	if len(want.JettonWallets) != len(mainnetJettons)+len(testnetJettons) {
		t.Fatalf("jettons want %d, got %d", len(want.JettonWallets), len(mainnetJettons)+len(testnetJettons))
	}

	owner := address.MustParseAddr("EQBOq441r0EiLi1VXlH_-ez9piPIe_4Kyzk5zNk04jTgfiIH")
	for key, wantAddress := range want.JettonWallets {
		network, name, _ := strings.Cut(key, ":")
		asset, err := GetAssetConfig(Asset(name), network == "testnet")
		if err != nil {
			t.Fatalf("failed to get %s config, err: %s", key, err)
		}
		if jettonAddress, err := asset.GetJettonWalletAddress(owner); err != nil {
			t.Errorf("failed to get %s jettonWalletAddress, err: %s", key, err)
		} else if jettonAddress.String() != wantAddress {
			t.Errorf("%s jettonWalletAddress want %s, got %s", key, wantAddress, jettonAddress)
		}
	}
}

func TestAsset_ID(t *testing.T) {
	if GRAM.ID() != TON.ID() || GRAM.ID() != "11876925370864614464799087627157805050745321306404563164673853337929163193738" {
		t.Errorf("GRAM id want the historical id of TON, got %s", GRAM.ID())
	}
	if !GRAM.IsGram() || !TON.IsGram() || USDT.IsGram() {
		t.Error("wrong native asset detection")
	}
	if _, err := GetAssetConfig(GRAM, false); err != nil {
		t.Errorf("failed to get GRAM config, err: %s", err)
	}
}

func TestConfigs(t *testing.T) {
	configs := append(GetAllMainnetConfigs(), GetLpCopyMainnetConfig(), GetTobMainnetConfig(), GetPythTobMainnetConfig(),
		GetClassicHEMainnetConfig(), GetPythTobTestnetConfig(), GetClassicTobTestnetConfig(), GetClassicHETestnetConfig())
	for _, cfg := range configs {
		for id, asset := range cfg.Assets {
			if id != asset.ID.String() {
				t.Errorf("%s: asset %s is keyed by %s", cfg.MasterAddress, asset.Name, id)
			}
		}
		for _, he := range cfg.HECategories {
			for _, id := range he.Assets {
				if category, ok := cfg.HECategoryOf(id.String()); !ok || category != he.Category {
					t.Errorf("%s: asset %s category want %d, got %d", cfg.MasterAddress, id, he.Category, category)
				}
				if _, ok := cfg.Assets[id.String()]; !ok {
					t.Errorf("%s: asset %s of category %d is not in the pool", cfg.MasterAddress, id, he.Category)
				}
			}
		}
		if (cfg.Pyth == nil) == (len(cfg.Oracles) == 0) && cfg.MasterAddress.String() != ClassicHEMainnet {
			t.Errorf("%s: want either classic or pyth oracles", cfg.MasterAddress)
		}
	}
	if _, ok := GetAltsMainnetConfig().HECategoryOf(GRAM.ID()); ok {
		t.Error("alts pool has no high efficiency categories")
	}
}

func TestAssetConfig_GetJettonWalletAddress(t *testing.T) {
	t.Run("AltsMainnetConfigAssets", func(t *testing.T) {
		cfg := GetAltsMainnetConfig()

		if jettonAddress, err := cfg.Assets[USDT.ID()].GetJettonWalletAddress(cfg.MasterAddress); err != nil {
			t.Errorf("failed to get USDT jettonWalletAddress, err: %s", err)
		} else if jettonAddress.String() != "EQC80-XeudkLZ65VkiudrNOKwfU1fUpgF8yj97afIhuzo951" {
			t.Errorf("failed to get USDT jettonWalletAddress, got %s", jettonAddress.String())
		}

		if jettonAddress, err := cfg.Assets[DOGS.ID()].GetJettonWalletAddress(cfg.MasterAddress); err != nil {
			t.Errorf("failed to get DOGS jettonWalletAddress, err: %s", err)
		} else if jettonAddress.String() != "EQBQ0PZtEs2Lbkn-jeu1Z-PMcQ_2KxWQBum6J_tA1S6cMZ6K" {
			t.Errorf("failed to get DOGS jettonWalletAddress, got %s", jettonAddress.String())
		}

		if jettonAddress, err := cfg.Assets[NOT.ID()].GetJettonWalletAddress(cfg.MasterAddress); err != nil {
			t.Errorf("failed to get NOT jettonWalletAddress, err: %s", err)
		} else if jettonAddress.String() != "EQBo-Q2Oxj36A8IGCckDXpGT7kfz5uTfdGd1thwOKhSmmfv-" {
			t.Errorf("failed to get NOT jettonWalletAddress, got %s", jettonAddress.String())
		}

		if jettonAddress, err := cfg.Assets[CATI.ID()].GetJettonWalletAddress(cfg.MasterAddress); err != nil {
			t.Errorf("failed to get CATI jettonWalletAddress, err: %s", err)
		} else if jettonAddress.String() != "EQBreegYC45a6m8XQ_sGb6aXIGWb-Vgrc6DGCSL8lUVAPFW1" {
			t.Errorf("failed to get CATI jettonWalletAddress, got %s", jettonAddress.String())
		}

		/*if jettonAddress, err := cfg.Assets[STON.ID()].GetJettonWalletAddress(cfg.MasterAddress); err != nil {
			t.Errorf("failed to get STON jettonWalletAddress, err: %s", err)
		} else if jettonAddress.String() != "EQDXhXpiRYd5hs8x9FnxfCCLqI5dzoB4Lww8MYVVTeTsOC8s" {
			t.Errorf("failed to get STON jettonWalletAddress, got %s", jettonAddress.String())
		}*/
	})

	t.Run("MainMainnetConfigAssets", func(t *testing.T) {
		cfg := GetMainMainnetConfig()

		if jettonAddress, err := cfg.Assets[USDT.ID()].GetJettonWalletAddress(cfg.MasterAddress); err != nil {
			t.Errorf("failed to get USDT jettonWalletAddress, err: %s", err)
		} else if jettonAddress.String() != "EQD_kMQkK-A9-CQu3CdOnQUDZ2_8bY8Zrh1PvtE3hZpxvdRH" {
			t.Errorf("failed to get USDT jettonWalletAddress, got %s", jettonAddress.String())
		}

		if jettonAddress, err := cfg.Assets[STTON.ID()].GetJettonWalletAddress(cfg.MasterAddress); err != nil {
			t.Errorf("failed to get STTON jettonWalletAddress, err: %s", err)
		} else if jettonAddress.String() != "EQBOn-1b-315ogeCl5lfPYW0ut6sjA2eq4LTdRv5vJJ1SsxX" {
			t.Errorf("failed to get STTON jettonWalletAddress, got %s", jettonAddress.String())
		}

		if jettonAddress, err := cfg.Assets[TSTON.ID()].GetJettonWalletAddress(cfg.MasterAddress); err != nil {
			t.Errorf("failed to get TSTON jettonWalletAddress, err: %s", err)
		} else if jettonAddress.String() != "EQCRC0telhv1QESvTx24nNqUWB72zCysXQ0Bx97lVzucQ3Gr" {
			t.Errorf("failed to get TSTON jettonWalletAddress, got %s", jettonAddress.String())
		}

		if jettonAddress, err := cfg.Assets[JUSDT.ID()].GetJettonWalletAddress(cfg.MasterAddress); err != nil {
			t.Errorf("failed to get JUSDT jettonWalletAddress, err: %s", err)
		} else if jettonAddress.String() != "EQBwbF0otxLyA3VrRjjC1q7i3G7LtoEpdyBjZEuNtrhC4drm" {
			t.Errorf("failed to get JUSDT jettonWalletAddress, got %s", jettonAddress.String())
		}

		if jettonAddress, err := cfg.Assets[JUSDC.ID()].GetJettonWalletAddress(cfg.MasterAddress); err != nil {
			t.Errorf("failed to get JUSDC jettonWalletAddress, err: %s", err)
		} else if jettonAddress.String() != "EQCEHZi-CLX2ghdsNbY35umR1OFODG5ySHrtK6GItMdWv7dS" {
			t.Errorf("failed to get JUSDC jettonWalletAddress, got %s", jettonAddress.String())
		}
	})

	t.Run("StableMainnetConfigAssets", func(t *testing.T) {
		cfg := GetStableMainnetConfig()

		if jettonAddress, err := cfg.Assets[USDE.ID()].GetJettonWalletAddress(cfg.MasterAddress); err != nil {
			t.Errorf("failed to get USDE jettonWalletAddress, err: %s", err)
		} else if jettonAddress.String() != "EQA9G6N4empzLVJ0-7piTttlen0Y_l1xoQCHejYfvowCVGxI" {
			t.Errorf("failed to get USDE jettonWalletAddress, got %s", jettonAddress.String())
		}

		if jettonAddress, err := cfg.Assets[TSUSDE.ID()].GetJettonWalletAddress(cfg.MasterAddress); err != nil {
			t.Errorf("failed to get tsUSDe jettonWalletAddress, err: %s", err)
		} else if jettonAddress.String() != "EQDRbwRmZugGg9ddiJ73BKsz2l9onEHxqaPFIRmsGy73B6EY" {
			t.Errorf("failed to get tsUSDe jettonWalletAddress, got %s", jettonAddress.String())
		}

		if jettonAddress, err := cfg.Assets[PT_tsUSDe_01Sep2025.ID()].GetJettonWalletAddress(cfg.MasterAddress); err != nil {
			t.Errorf("failed to get PT_tsUSDe_01Sep2025 jettonWalletAddress, err: %s", err)
		} else if jettonAddress.String() != "EQByUfN7uMraWujassIak0TVcrpWIOyNkDArcIoolSTxZJ4D" {
			t.Errorf("failed to get PT_tsUSDe_01Sep2025 jettonWalletAddress, got %s", jettonAddress.String())
		}

		if jettonAddress, err := cfg.Assets[PT_tsUSDe_18Dec2025.ID()].GetJettonWalletAddress(cfg.MasterAddress); err != nil {
			t.Errorf("failed to get PT_tsUSDe_18Dec2025 jettonWalletAddress, err: %s", err)
		} else if jettonAddress.String() != "EQBxCS7IeMwyiydeRrdq0IE8g4MX1XoWrMAee_oVnfv88oPV" {
			t.Errorf("failed to get PT_tsUSDe_18Dec2025 jettonWalletAddress, got %s", jettonAddress.String())
		}
	})

	t.Run("LpMainnetConfigAssets", func(t *testing.T) {
		cfg := GetLpMainnetConfig()

		if jettonAddress, err := cfg.Assets[USDT.ID()].GetJettonWalletAddress(cfg.MasterAddress); err != nil {
			t.Errorf("failed to get USDT jettonWalletAddress, err: %s", err)
		} else if jettonAddress.String() != "EQBvqcFlLgTUnjQdeuUt8DOqX6a1By3af5wD-0s6YuKLnKQs" {
			t.Errorf("failed to get USDT jettonWalletAddress, got %s", jettonAddress.String())
		}

		if jettonAddress, err := cfg.Assets[TON_STORM.ID()].GetJettonWalletAddress(cfg.MasterAddress); err != nil {
			t.Errorf("failed to get TON_STORM jettonWalletAddress, err: %s", err)
		} else if jettonAddress.String() != "EQCmyubLpmAmclAA0j6qxkxbToA9z3vai97Cw5bA-tR0lIhb" {
			t.Errorf("failed to get TON_STORM jettonWalletAddress, got %s", jettonAddress.String())
		}

		if jettonAddress, err := cfg.Assets[USDT_STORM.ID()].GetJettonWalletAddress(cfg.MasterAddress); err != nil {
			t.Errorf("failed to get USDT_STORM jettonWalletAddress, err: %s", err)
		} else if jettonAddress.String() != "EQC2ls4q8_NHtGHbAasDjb6ipJMcI0JvagynO4n0k4uUCUbi" {
			t.Errorf("failed to get USDT_STORM jettonWalletAddress, got %s", jettonAddress.String())
		}

		if jettonAddress, err := cfg.Assets[TONUSDT_STONFI.ID()].GetJettonWalletAddress(cfg.MasterAddress); err != nil {
			t.Errorf("failed to get TONUSDT_STONFI jettonWalletAddress, err: %s", err)
		} else if jettonAddress.String() != "EQB6CexyZvvlh-NWP0o0dKdGhbGHHwMGgJS9N1TmVaTEqz4X" {
			t.Errorf("failed to get TONUSDT_STONFI jettonWalletAddress, got %s", jettonAddress.String())
		}

		if jettonAddress, err := cfg.Assets[TONUSDT_DEDUST.ID()].GetJettonWalletAddress(cfg.MasterAddress); err != nil {
			t.Errorf("failed to get TONUSDT_DEDUST jettonWalletAddress, err: %s", err)
		} else if jettonAddress.String() != "EQAXPGjhVFddTZeLDvE14TtYswhwaZJ64P-8EWmRWchcYpI6" {
			t.Errorf("failed to get TONUSDT_DEDUST jettonWalletAddress, got %s", jettonAddress.String())
		}
	})
}
