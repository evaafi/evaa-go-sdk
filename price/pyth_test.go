package price

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/evaafi/evaa-go-sdk/config"
)

func pythServer(t *testing.T, response any, requested *string) *httptest.Server {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*requested = r.URL.RequestURI()
		_ = json.NewEncoder(w).Encode(response)
	}))
	t.Cleanup(server.Close)
	return server
}

// TestPythService_GetPrices compares the parsed pyth update with the result of PythCollector of @evaafi/sdk 1.0.2
func TestPythService_GetPrices(t *testing.T) {
	var fixture struct {
		Response       json.RawMessage
		Requested      string
		Assets         []config.Asset
		Prices         map[string]string
		TargetFeeds    []string
		RefAssets      []config.Asset
		MinPublishTime int64
		MaxPublishTime int64
		DataCell       string
		UpdateFee      string
	}
	if err := json.Unmarshal(loadFixtures(t).Pyth, &fixture); err != nil {
		t.Fatal(err)
	}

	var requested string
	cfg := config.GetPythTobMainnetConfig()
	cfg.Pyth.Endpoints = []string{"http://127.0.0.1:1", pythServer(t, fixture.Response, &requested).URL + "/"}
	var assets []*big.Int
	for _, name := range fixture.Assets {
		assets = append(assets, name.Sha256Hash())
	}

	collector := NewCollector(cfg)
	if _, ok := collector.(*PythService); !ok {
		t.Fatalf("collector want *PythService, got %T", collector)
	}
	prices, err := collector.GetPrices(context.Background(), assets...)
	if err != nil {
		t.Fatalf("failed to GetPrices, err: %s", err)
	}
	if want := fixture.Requested[len(config.DefaultPythEndpoints[0]):]; requested != want {
		t.Errorf("request want %s, got %s", want, requested)
	}
	if len(prices.List()) != len(fixture.Prices) {
		t.Errorf("prices want %v, got %v", fixture.Prices, prices.List())
	}
	for id, want := range fixture.Prices {
		if got := prices.Get(id); got == nil || got.String() != want {
			t.Errorf("price of %s want %s, got %s", id, want, got)
		}
	}

	pyth := prices.Pyth()
	if !reflect.DeepEqual(pyth.TargetFeeds, fixture.TargetFeeds) {
		t.Errorf("TargetFeeds want %v, got %v", fixture.TargetFeeds, pyth.TargetFeeds)
	}
	if len(pyth.RefAssets) != len(fixture.RefAssets) || pyth.RefAssets[0].Cmp(fixture.RefAssets[0].Sha256Hash()) != 0 {
		t.Errorf("RefAssets want %v, got %v", fixture.RefAssets, pyth.RefAssets)
	}
	if pyth.MinPublishTime != fixture.MinPublishTime || pyth.MaxPublishTime != fixture.MaxPublishTime || prices.MinTimestamp() != fixture.MinPublishTime {
		t.Errorf("publish time want from %d to %d, got from %d to %d", fixture.MinPublishTime, fixture.MaxPublishTime, pyth.MinPublishTime, pyth.MaxPublishTime)
	}
	if len(pyth.BinaryUpdate) != 300 || hex.EncodeToString(prices.Data().Hash()) != fixture.DataCell {
		t.Errorf("data cell hash want %s, got %x", fixture.DataCell, prices.Data().Hash())
	}
	if pyth.UpdateFee().String() != fixture.UpdateFee {
		t.Errorf("UpdateFee want %s, got %s", fixture.UpdateFee, pyth.UpdateFee())
	}

	// the user supplies jUSDT, which is priced by USDT, and borrows the native asset
	principals := map[string]*big.Int{config.JUSDT.ID(): big.NewInt(1)}
	if prices, err = collector.GetPricesForSupplyWithdraw(context.Background(), principals, nil, config.GRAM.Sha256Hash(), false); err != nil {
		t.Fatalf("failed to GetPricesForSupplyWithdraw, err: %s", err)
	}
	if want := []string{config.FeedUSDT, config.FeedGRAM}; !reflect.DeepEqual(prices.Pyth().TargetFeeds, want) {
		t.Errorf("TargetFeeds want %v, got %v", want, prices.Pyth().TargetFeeds)
	}
	if _, err = collector.GetPricesForLiquidate(context.Background(), map[string]*big.Int{config.CATI.ID(): big.NewInt(1)}); err != ErrAnotherPool {
		t.Errorf("err want %v, got %v", ErrAnotherPool, err)
	}
}

func TestPythService_rates(t *testing.T) {
	type feedPrice struct {
		Price       string `json:"price"`
		Expo        int64  `json:"expo"`
		PublishTime int64  `json:"publish_time"`
	}
	type feed struct {
		ID    string    `json:"id"`
		Price feedPrice `json:"price"`
	}
	response := map[string]any{
		"binary": map[string]any{"data": []string{"00ff"}},
		"parsed": []feed{
			{config.FeedTSTON[2:], feedPrice{"105000000", -8, 1_780_000_000}}, // the rate of tsTON to the native asset
			{config.FeedGRAM[2:], feedPrice{"13", -1, 1_780_000_100}},
		},
	}

	var requested string
	gram, tston, stton := config.GRAM.Sha256Hash(), config.TSTON.Sha256Hash(), config.STTON.Sha256Hash()
	cfg := config.GetMainMainnetConfig()
	cfg.Pyth = &config.PythOracle{
		Feeds: map[string]config.PythFeed{
			config.FeedGRAM:  {AssetID: gram},
			config.FeedTSTON: {AssetID: tston, RefFeedID: config.FeedGRAM},
		},
		AllowedRefTokens: map[string]*big.Int{stton.String(): tston},
		Endpoints:        []string{pythServer(t, response, &requested).URL},
	}
	service := NewPythService(cfg, nil)

	prices, err := service.GetPrices(context.Background(), stton)
	if err != nil {
		t.Fatalf("failed to GetPrices, err: %s", err)
	}
	want := map[string]int64{gram.String(): 1_300_000_000, tston.String(): 1_365_000_000, stton.String(): 1_365_000_000}
	for id, price := range want {
		if got := prices.Get(id); got == nil || got.Int64() != price {
			t.Errorf("price of %s want %d, got %s", id, price, got)
		}
	}
	if feeds := prices.Pyth().TargetFeeds; !reflect.DeepEqual(feeds, []string{config.FeedTSTON, config.FeedGRAM}) {
		t.Errorf("TargetFeeds got %v", feeds)
	}
	if prices.Data().BitsSize() != 16 || prices.Data().RefsNum() != 0 {
		t.Errorf("data cell got %s", prices.Data().Dump())
	}

	if _, err = service.GetPrices(context.Background(), config.USDT.Sha256Hash(), gram); err == nil {
		t.Error("GetPrices of an asset without a feed want error")
	}
	response["parsed"].([]feed)[1].Price.PublishTime += 21
	if _, err = service.GetPrices(context.Background(), stton); err == nil {
		t.Error("GetPrices of feeds published in different windows want error")
	}
}
