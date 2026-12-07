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
	"strings"
	"time"

	"github.com/xssnick/tonutils-go/tvm/cell"

	"github.com/evaafi/evaa-go-sdk/config"
)

var (
	DefaultBackendEndpoints = []string{"api.evaa.space", "evaa.space"}
	DefaultICPEndpoints     = []string{"6khmc-aiaaa-aaaap-ansfq-cai.raw.icp0.io"}
)

// Provider is a source of the prices signed by the classic oracles
type Provider interface {
	// GetRawData returns the latest hex-encoded price data of the oracles by their addresses
	GetRawData(ctx context.Context) (map[string]string, error)
}

type provider struct {
	client *http.Client
	url    string
}

// NewProvider returns a provider loading prices from the url
func NewProvider(client *http.Client, url string) Provider {
	if client == nil {
		client = http.DefaultClient
	}
	return &provider{client: client, url: url}
}

// NewBackendProvider returns a provider loading prices from an EVAA backend endpoint
func NewBackendProvider(client *http.Client, endpoint string) Provider {
	return NewProvider(client, "https://"+endpoint+"/api/prices")
}

// NewICPProvider returns a provider loading prices from an Internet Computer endpoint
func NewICPProvider(client *http.Client, endpoint string) Provider {
	return NewProvider(client, "https://"+endpoint+"/prices")
}

// DefaultProviders returns providers of the default backend and ICP endpoints
func DefaultProviders(client *http.Client) []Provider {
	var providers []Provider
	for _, endpoint := range DefaultBackendEndpoints {
		providers = append(providers, NewBackendProvider(client, endpoint))
	}
	for _, endpoint := range DefaultICPEndpoints {
		providers = append(providers, NewICPProvider(client, endpoint))
	}
	return providers
}

func (p *provider) GetRawData(ctx context.Context) (map[string]string, error) {
	var list map[string]string
	if err := getJSON(ctx, p.client, p.url, &list); err != nil {
		return nil, err
	}
	return list, nil
}

func getJSON(ctx context.Context, client *http.Client, url string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("failed to get %s: %s", url, resp.Status)
	}
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		return fmt.Errorf("failed to decode response: %w", err)
	}
	return nil
}

// RawData is price data signed by an oracle
type RawData struct {
	OracleID uint64
	// PricesCell is the signed cell: the timestamp followed by the prices dictionary
	PricesCell *cell.Cell
	PricesDict *cell.Dictionary
	Signature  []byte
	PubKey     []byte
	Timestamp  int64

	prices map[string]*big.Int
}

// Parse parses hex-encoded price data of an oracle
func Parse(data string) (*RawData, error) {
	raw, err := hex.DecodeString(strings.TrimPrefix(data, "0x"))
	if err != nil {
		return nil, fmt.Errorf("failed to decode data from hex, err: %w", err)
	}
	var jsonData struct {
		PackedPrices string `json:"packedPrices"`
		Signature    string `json:"signature"`
		PublicKey    string `json:"publicKey"`
	}
	if err := json.Unmarshal(raw, &jsonData); err != nil {
		return nil, fmt.Errorf("failed to unmarshal data, err: %w", err)
	}

	pricesBoc, err := hex.DecodeString(jsonData.PackedPrices)
	if err != nil {
		return nil, fmt.Errorf("failed to decode prices cell from hex, err: %w", err)
	}
	signature, err := hex.DecodeString(jsonData.Signature)
	if err != nil {
		return nil, fmt.Errorf("failed to decode signature from hex, err: %w", err)
	}
	pubKey, err := hex.DecodeString(jsonData.PublicKey)
	if err != nil {
		return nil, fmt.Errorf("failed to decode pubkey from hex, err: %w", err)
	}
	pricesCell, err := cell.FromBOC(pricesBoc)
	if err != nil {
		return nil, fmt.Errorf("failed to decode prices from BOC, err: %w", err)
	}
	return newRawData(pricesCell, signature, pubKey)
}

func newRawData(pricesCell *cell.Cell, signature, pubKey []byte) (*RawData, error) {
	prices, err := pricesCell.BeginParse()
	if err != nil {
		return nil, fmt.Errorf("failed to parse prices, err: %w", err)
	}
	timestamp, err := prices.LoadUInt(32)
	if err != nil {
		return nil, fmt.Errorf("failed to load timestamp from prices, err: %w", err)
	}
	pricesDict, err := prices.LoadDict(256)
	if err != nil {
		return nil, fmt.Errorf("failed to load dict from prices, err: %w", err)
	}
	return &RawData{
		PricesCell: pricesCell,
		PricesDict: pricesDict,
		Signature:  signature,
		PubKey:     pubKey,
		Timestamp:  int64(timestamp),
	}, nil
}

// Prices returns the signed prices by their keys, nil if the dictionary is malformed.
// The key of a TWAP price is the asset id, the key of a spot price is less by one.
func (d *RawData) Prices() map[string]*big.Int {
	if d.prices != nil {
		return d.prices
	}
	prices := make(map[string]*big.Int)
	if !d.PricesDict.IsEmpty() {
		kvs, err := d.PricesDict.LoadAll()
		if err != nil {
			return nil
		}
		for _, kv := range kvs {
			k, err := kv.Key.LoadBigUInt(256)
			if err != nil {
				return nil
			}
			v, err := kv.Value.LoadVarUInt(16)
			if err != nil {
				return nil
			}
			prices[k.String()] = v
		}
	}
	d.prices = prices
	return d.prices
}

// TTLOracleData is the time oracle prices are accepted by the contracts for
const TTLOracleData = 120 * time.Second

// VerifySignature checks that the data is signed by its public key
func (d *RawData) VerifySignature() bool {
	return len(d.PubKey) == ed25519.PublicKeySize && ed25519.Verify(d.PubKey, d.PricesCell.Hash(), d.Signature)
}

// verify checks that the data is fresh and signed by one of the oracles
func (d *RawData) verify(oracles []*config.OracleNFT, now time.Time) error {
	if now.Sub(time.Unix(d.Timestamp, 0)) >= TTLOracleData {
		return errors.New("prices are outdated")
	}
	for _, oracle := range oracles {
		if bytes.Equal(oracle.PubKey, d.PubKey) {
			if !d.VerifySignature() {
				return errors.New("invalid signature")
			}
			return nil
		}
	}
	return errors.New("unknown public key")
}

// has checks that the data contains positive prices for all the keys
func (d *RawData) has(keys []*big.Int) bool {
	prices := d.Prices()
	for _, key := range keys {
		if price := prices[key.String()]; price == nil || price.Sign() != 1 {
			return false
		}
	}
	return true
}
