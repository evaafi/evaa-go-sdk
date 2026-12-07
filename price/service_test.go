package price

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/xssnick/tonutils-go/tvm/cell"

	"github.com/evaafi/evaa-go-sdk/config"
)

type oracleProof struct {
	ID        uint64
	Signature string
	// Root is the hash of the proven prices cell
	Root string
}

// priceFixture is price data packed by @evaafi/sdk 1.0.2
type priceFixture struct {
	Now      int64
	Payloads map[string]string
	Oracles  []struct {
		ID      uint64
		Address string
		PubKey  string
	}
	Assets     []config.Asset
	Prices     map[string]string
	Boc        string
	AssetsData string
	Proofs     []oracleProof
}

func loadFixtures(t *testing.T) (fixtures struct {
	Recorded, Fake priceFixture
	Pyth           json.RawMessage
}) {
	raw, err := os.ReadFile("testdata/prices.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &fixtures); err != nil {
		t.Fatal(err)
	}
	return fixtures
}

type staticProvider map[string]string

func (p staticProvider) GetRawData(context.Context) (map[string]string, error) {
	if p == nil {
		return nil, errors.New("unavailable")
	}
	return p, nil
}

// checkPriceData checks the proofs and the signatures of the price data and returns the proven prices and the proofs
func checkPriceData(t *testing.T, data *cell.Cell, pubKeys map[uint64]ed25519.PublicKey) (map[string]*big.Int, []oracleProof) {
	t.Helper()
	slice := data.MustBeginParse()
	assets, oracles := slice.MustLoadRef(), slice.MustLoadRef()

	prices := map[string]*big.Int{}
	var keys []*big.Int
	for assets != nil {
		key := assets.MustLoadBigUInt(256)
		keys = append(keys, key)
		prices[key.String()] = assets.MustLoadBigCoins()
		assets = assets.MustLoadMaybeRef()
	}

	var proofs []oracleProof
	for oracles != nil {
		id := oracles.MustLoadUInt(32)
		proof, err := oracles.LoadRefCell()
		if err != nil {
			t.Fatal(err)
		}
		signature := oracles.MustLoadSlice(512)
		oracles = oracles.MustLoadMaybeRef()

		root := proof.MustBeginParse().MustLoadSlice(8 + 256)[1:]
		signed, err := cell.UnwrapProof(proof, root)
		if err != nil {
			t.Fatalf("oracle %d: invalid proof: %s", id, err)
		}
		if !ed25519.Verify(pubKeys[id], root, signature) {
			t.Errorf("oracle %d: invalid signature", id)
		}
		if n := len(proofs); n > 0 && proofs[n-1].ID >= id {
			t.Errorf("oracle %d follows oracle %d", id, proofs[n-1].ID)
		}
		proofs = append(proofs, oracleProof{ID: id, Signature: hex.EncodeToString(signature), Root: hex.EncodeToString(root)})

		signedSlice := signed.MustBeginParse()
		signedSlice.MustLoadUInt(32)
		dict := signedSlice.MustLoadDict(256)
		for _, key := range keys {
			if _, err = dict.LoadValueByIntKey(key); err != nil {
				t.Errorf("oracle %d: price %s is not proven: %s", id, key, err)
			}
		}
	}
	return prices, proofs
}

func recordedService(t *testing.T) (*Service, *priceFixture) {
	fixture := loadFixtures(t).Recorded
	cfg := config.GetMainMainnetConfig()
	cfg.Oracles = nil
	for _, o := range fixture.Oracles {
		pubKey, err := hex.DecodeString(o.PubKey)
		if err != nil {
			t.Fatal(err)
		}
		cfg.Oracles = append(cfg.Oracles, &config.OracleNFT{ID: o.ID, Address: o.Address, PubKey: pubKey})
	}
	service := NewService(cfg, staticProvider(fixture.Payloads))
	service.now = func() time.Time { return time.Unix(fixture.Now, 0) }
	return service, &fixture
}

// TestService_GetPrices packs the prices recorded from the oracles and compares the result with the one of @evaafi/sdk 1.0.2
func TestService_GetPrices(t *testing.T) {
	service, fixture := recordedService(t)
	pubKeys := map[uint64]ed25519.PublicKey{}
	for _, o := range service.config.Oracles {
		pubKeys[o.ID] = o.PubKey
	}
	var assets []*big.Int
	for _, name := range fixture.Assets {
		assets = append(assets, name.Sha256Hash())
	}

	prices, err := service.GetPrices(context.Background(), assets...)
	if err != nil {
		t.Fatalf("failed to GetPrices, err: %s", err)
	}
	if len(prices.List()) != len(fixture.Prices) {
		t.Errorf("prices want %v, got %v", fixture.Prices, prices.List())
	}
	for id, want := range fixture.Prices {
		if got := prices.Get(id); got == nil || got.String() != want {
			t.Errorf("price of %s want %s, got %s", id, want, got)
		}
	}
	if prices.MinTimestamp() != 1731039202 || prices.Pyth() != nil {
		t.Errorf("MinTimestamp want 1731039202, got %d", prices.MinTimestamp())
	}
	if got := hex.EncodeToString(prices.Data().MustPeekRef(0).Hash()); got != fixture.AssetsData {
		t.Errorf("assets data hash want %s, got %s", fixture.AssetsData, got)
	}
	proven, proofs := checkPriceData(t, prices.Data(), pubKeys)
	if fmt.Sprint(proofs) != fmt.Sprint(fixture.Proofs) {
		t.Errorf("proofs want %v, got %v", fixture.Proofs, proofs)
	}
	for id, price := range proven {
		if price.Cmp(prices.Get(id)) != 0 {
			t.Errorf("packed price of %s want %s, got %s", id, prices.Get(id), price)
		}
	}

	// the same checks accept the data packed by the SDK
	sdkData, err := config.GetCellFromHex(fixture.Boc)
	if err != nil {
		t.Fatal(err)
	}
	if _, sdkProofs := checkPriceData(t, sdkData, pubKeys); fmt.Sprint(sdkProofs) != fmt.Sprint(proofs) {
		t.Errorf("SDK proofs want %v, got %v", proofs, sdkProofs)
	}

	// USDe and tsUSDe were not listed when the prices were recorded
	if _, err = service.GetPrices(context.Background()); err == nil {
		t.Error("GetPrices of the assets without prices want error")
	}
}

func TestService_collect(t *testing.T) {
	service, fixture := recordedService(t)
	ctx := context.Background()
	gram := config.GRAM.Sha256Hash()

	service.providers = []Provider{staticProvider(nil), staticProvider(fixture.Payloads)}
	if _, err := service.GetPrices(ctx, gram); err != nil {
		t.Errorf("failed to GetPrices with a failed provider, err: %s", err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/prices" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(fixture.Payloads)
	}))
	defer server.Close()
	service.providers = []Provider{NewProvider(nil, server.URL+"/prices"), NewProvider(server.Client(), server.URL+"/api/prices")}
	if _, err := service.GetPrices(ctx, gram); err != nil {
		t.Errorf("failed to GetPrices over http, err: %s", err)
	}

	// a spot price is absent in the recorded data
	if _, err := service.GetPricesForLiquidate(ctx, map[string]*big.Int{gram.String(): big.NewInt(1)}); err == nil {
		t.Error("GetPricesForLiquidate without spot prices want error")
	}

	// two of the four oracles are unknown
	service.config.Oracles[0].PubKey, service.config.Oracles[3].PubKey = make([]byte, 32), make([]byte, 32)
	if _, err := service.GetPrices(ctx, gram); err == nil {
		t.Error("GetPrices with unknown oracles want error")
	}

	service, _ = recordedService(t)
	service.now = func() time.Time { return time.Unix(fixture.Now, 0).Add(TTLOracleData) }
	if _, err := service.GetPrices(ctx, gram); err == nil {
		t.Error("GetPrices of outdated prices want error")
	}
}

// signedPayloads returns price data of the oracles with TWAP and spot prices of the assets
func signedPayloads(t *testing.T, cfg *config.Config, now time.Time, twap, spot map[string]int64) map[string]string {
	payloads := map[string]string{}
	for i, oracle := range cfg.Oracles {
		key := FakeOracleKey(oracle.ID)
		oracle.PubKey = key.Public().(ed25519.PublicKey)

		dict := cell.NewDict(256)
		for mode, prices := range map[Mode]map[string]int64{TWAP: twap, Spot: spot} {
			for asset, price := range prices {
				id, _ := new(big.Int).SetString(asset, 10)
				// prices of the oracles differ a bit
				value := cell.BeginCell().MustStoreBigCoins(big.NewInt(price + int64(i))).EndCell()
				if err := dict.SetIntKey(mode.Key(id), value); err != nil {
					t.Fatal(err)
				}
			}
		}
		prices := cell.BeginCell().MustStoreUInt(uint64(now.Unix()-int64(i)), 32).MustStoreDict(dict).EndCell()
		payload, err := json.Marshal(map[string]any{
			"packedPrices": hex.EncodeToString(prices.ToBOC()),
			"signature":    hex.EncodeToString(prices.Sign(key)),
			"publicKey":    hex.EncodeToString(oracle.PubKey),
			"timestamp":    now.Unix(),
		})
		if err != nil {
			t.Fatal(err)
		}
		payloads[oracle.Address] = "0x" + hex.EncodeToString(payload)
	}
	return payloads
}

func TestService_modes(t *testing.T) {
	cfg := config.GetMainMainnetConfig()
	now := time.Unix(1_780_000_000, 0)
	gram, usdt, tston := config.GRAM.Sha256Hash(), config.USDT.Sha256Hash(), config.TSTON.Sha256Hash()
	payloads := signedPayloads(t, cfg, now,
		map[string]int64{gram.String(): 1_300_000_000, usdt.String(): 1_000_000_000, tston.String(): 1_500_000_000},
		map[string]int64{gram.String(): 1_310_000_000, usdt.String(): 1_001_000_000},
	)
	service := NewService(cfg, staticProvider(payloads))
	service.now = func() time.Time { return now }
	ctx := context.Background()
	pubKeys := map[uint64]ed25519.PublicKey{}
	for _, o := range cfg.Oracles {
		pubKeys[o.ID] = o.PubKey
	}
	keys := func(prices *Prices) map[string]*big.Int {
		proven, proofs := checkPriceData(t, prices.Data(), pubKeys)
		// the newest prices are of the first three oracles
		if len(proofs) != 3 || proofs[2].ID != 2 || prices.MinTimestamp() != now.Unix()-2 {
			t.Errorf("proofs want of oracles 0, 1 and 2, got %v", proofs)
		}
		return proven
	}

	debtor := map[string]*big.Int{gram.String(): big.NewInt(5), usdt.String(): big.NewInt(-3), tston.String(): big.NewInt(0)}
	spot, err := service.GetPricesForLiquidate(ctx, debtor)
	if err != nil {
		t.Fatalf("failed to GetPricesForLiquidate, err: %s", err)
	}
	// medians of the prices of three oracles, packed by the keys of spot prices
	if proven := keys(spot); len(proven) != 2 || spot.Get(gram.String()).Int64() != 1_310_000_001 || spot.Get(usdt.String()).Int64() != 1_001_000_001 ||
		proven[Spot.Key(gram).String()].Int64() != 1_310_000_001 || proven[Spot.Key(usdt).String()].Int64() != 1_001_000_001 {
		t.Errorf("spot prices got %v, packed %v", spot.List(), proven)
	}

	twap, err := service.GetPricesForSupplyWithdraw(ctx, debtor, nil, tston, false)
	if err != nil {
		t.Fatalf("failed to GetPricesForSupplyWithdraw, err: %s", err)
	}
	if proven := keys(twap); len(proven) != 3 || proven[gram.String()].Int64() != 1_300_000_001 || twap.Get(tston.String()).Int64() != 1_500_000_001 {
		t.Errorf("twap prices got %v, packed %v", twap.List(), proven)
	}

	// no prices are required to withdraw a supplied asset without a debt
	supplier := map[string]*big.Int{gram.String(): big.NewInt(5), usdt.String(): big.NewInt(0)}
	if prices, err := service.GetPricesForSupplyWithdraw(ctx, supplier, nil, gram, false); err != nil || prices.Data() != nil || len(prices.List()) != 0 {
		t.Errorf("prices of a withdrawal without a debt want empty, got %v, %v", prices, err)
	}
	if prices, err := service.GetPricesForSupplyWithdraw(ctx, supplier, nil, usdt, false); err != nil || len(keys(prices)) != 2 {
		t.Errorf("prices of a borrowing want of 2 assets, got %v, %v", prices, err)
	}
	if _, err = service.GetPricesForSupplyWithdraw(ctx, supplier, nil, gram, true); !errors.Is(err, ErrSingleCollateral) {
		t.Errorf("err want %v, got %v", ErrSingleCollateral, err)
	}
	if _, err = service.GetPricesForLiquidate(ctx, map[string]*big.Int{config.CATI.ID(): big.NewInt(1)}); !errors.Is(err, ErrAnotherPool) {
		t.Errorf("err want %v, got %v", ErrAnotherPool, err)
	}
	if prices, err := service.GetPricesForLiquidate(ctx, nil); err != nil || prices.Data() != nil {
		t.Errorf("prices of an empty user want empty, got %v, %v", prices, err)
	}
}

// TestPack packs prices of the oracles chosen by the caller
func TestPack(t *testing.T) {
	cfg := config.GetMainMainnetConfig()
	now := time.Unix(1_780_000_000, 0)
	gram, usdt := config.GRAM.Sha256Hash(), config.USDT.Sha256Hash()
	payloads := signedPayloads(t, cfg, now, nil, map[string]int64{gram.String(): 1_310_000_000, usdt.String(): 1_001_000_000})
	pubKeys := map[uint64]ed25519.PublicKey{}
	var batches []*RawData
	for _, o := range cfg.Oracles[1:] {
		batch, err := Parse(payloads[o.Address])
		if err != nil || !batch.VerifySignature() {
			t.Fatalf("oracle %d: invalid data, err: %v", o.ID, err)
		}
		batch.OracleID = o.ID
		batches = append(batches, batch)
		pubKeys[o.ID] = o.PubKey
	}

	prices, err := Pack(batches, []*big.Int{gram, usdt}, Spot)
	if err != nil {
		t.Fatalf("failed to Pack, err: %s", err)
	}
	proven, proofs := checkPriceData(t, prices.Data(), pubKeys)
	if len(proofs) != 3 || proofs[0].ID != 1 || batches[0].OracleID != 1 || prices.MinTimestamp() != now.Unix()-3 {
		t.Errorf("proofs want of oracles 1, 2 and 3, got %v", proofs)
	}
	if prices.Get(gram.String()).Int64() != 1_310_000_002 || proven[Spot.Key(usdt).String()].Int64() != 1_001_000_002 {
		t.Errorf("prices got %v, packed %v", prices.List(), proven)
	}

	if _, err = Pack(batches, []*big.Int{gram}, TWAP); err == nil {
		t.Error("Pack of absent prices want error")
	}
	if _, err = Pack(nil, []*big.Int{gram}, Spot); err == nil {
		t.Error("Pack of no data want error")
	}
}

// TestFakeService compares the prices signed by the fake oracles with the ones of FakeCollector of @evaafi/sdk 1.0.2
func TestFakeService(t *testing.T) {
	fixture := loadFixtures(t).Fake
	pubKeys := map[uint64]ed25519.PublicKey{}
	for id := uint64(0); id < fakeOracles; id++ {
		pubKeys[id] = FakeOracleKey(id).Public().(ed25519.PublicKey)
	}
	list := map[string]*big.Int{}
	for id, price := range fixture.Prices {
		list[id], _ = new(big.Int).SetString(price, 10)
	}

	service := NewFakeService(list)
	service.now = func() time.Time { return time.Unix(fixture.Now, 0) }
	prices, err := service.GetPricesForLiquidate(context.Background(), nil)
	if err != nil {
		t.Fatalf("failed to GetPricesForLiquidate, err: %s", err)
	}
	proven, proofs := checkPriceData(t, prices.Data(), pubKeys)
	if fmt.Sprint(proofs) != fmt.Sprint(fixture.Proofs) {
		t.Errorf("proofs want %v, got %v", fixture.Proofs, proofs)
	}

	sdkData, err := config.GetCellFromHex(fixture.Boc)
	if err != nil {
		t.Fatal(err)
	}
	sdkProven, _ := checkPriceData(t, sdkData, pubKeys)
	if fmt.Sprint(proven) != fmt.Sprint(sdkProven) || fmt.Sprint(proven) != fmt.Sprint(list) {
		t.Errorf("prices want %v, got %v", sdkProven, proven)
	}

	if empty, err := NewFakeService(nil).GetPrices(context.Background()); err != nil || empty.Data() != nil {
		t.Errorf("prices of an empty service want empty, got %v, %v", empty, err)
	}
}

func TestParse(t *testing.T) {
	fixture := loadFixtures(t).Recorded
	for _, o := range fixture.Oracles {
		data, err := Parse(fixture.Payloads[o.Address])
		if err != nil {
			t.Fatalf("oracle %d: failed to Parse, err: %s", o.ID, err)
		}
		if !data.VerifySignature() || hex.EncodeToString(data.PubKey) != o.PubKey || len(data.Prices()) != 9 {
			t.Errorf("oracle %d: got %d prices signed by %x", o.ID, len(data.Prices()), data.PubKey)
		}
		data.Signature = bytes.Repeat([]byte{1}, ed25519.SignatureSize)
		if data.VerifySignature() {
			t.Errorf("oracle %d: a wrong signature is accepted", o.ID)
		}
	}
	if _, err := Parse("0x7b7d"); err == nil {
		t.Error("Parse of empty data want error")
	}
}

func TestSingleEndpointProvider(t *testing.T) {
	fixture := loadFixtures(t).Recorded
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(fixture.Payloads)
	}))
	defer server.Close()

	provider := NewSingleEndpointProvider(server.Client())
	if _, err := provider.GetRawData(context.Background()); err == nil {
		t.Error("GetRawData before the first update want error")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { done <- provider.Update(ctx, server.URL, time.Millisecond) }()
	for i := 0; ; i++ {
		if list, err := provider.GetRawData(ctx); err == nil {
			if len(list) != len(fixture.Payloads) {
				t.Errorf("payloads want %d, got %d", len(fixture.Payloads), len(list))
			}
			break
		}
		if i == 1000 {
			t.Fatal("prices are not loaded")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("failed to Update, err: %s", err)
	}
}
