# EVAA GO SDK

[![go.dev reference](https://img.shields.io/badge/go.dev-reference-007d9c?logo=go&logoColor=white&style=flat-square)](https://pkg.go.dev/github.com/evaafi/evaa-go-sdk)

## Overview

The EVAA GO SDK is designed to easily integrate with the EVAA lending protocol on TON blockchain.

The SDK follows the TypeScript SDK [@evaafi/sdk](https://github.com/evaafi/sdk) and is in sync with its version 1.0.2.

## Table of contents

* [Installing](#installing)
* [Packages](#packages)
  * [Config](#config)
  * [Asset](#asset)
  * [Price](#price)
  * [Principal](#principal)
  * [Transaction](#transaction)
  * [Reward](#reward)
* [Usage](#usage)
* [Migration](#migration)

### Installing

```bash
go get github.com/evaafi/evaa-go-sdk@latest
```

### Packages

#### Config

The [config](/config) package is an instruction to interacting with different pools such as Main, LP, Alts, Stable and the testnet ones.
A pool config lists the assets, the high efficiency (e-mode) categories and the oracles of the pool: the classic ones or Pyth.

The native asset is named `GRAM` (formerly `TON`), its on-chain id is unchanged.

#### Asset

The [asset](/asset) package is a tool for obtaining information about the data and configuration of the assets used in the selected version of the protocol.
It parses the storage of a master contract, accrues the rates and predicts them after an operation.

#### Price

The [price](/price) package is a tool to get and package prices obtained from oracles used in a selected pool:

* `Service` collects the prices signed by the classic oracles, checks the signatures and packs the minimal required set of them: TWAP prices for supplies and withdrawals, spot prices for liquidations;
* `PythService` collects the prices published by Pyth;
* `FakeService` signs any prices by fake oracles for tests.

`NewCollector` returns the collector matching the pool.

#### Principal

The [principal](/principal) package is a guide for working with the user's principals, such as calculation and prediction of the health factor, checking of liquidatablity, limits of the standard and the high efficiency modes, addresses of user contracts and their subaccounts.

#### Transaction

The [transaction](/transaction) package is an assistant to working with different types of protocol operations such as supply, withdrawal, atomic supply-withdrawal and liquidation, in pools with both kinds of oracles.

#### Reward

The [reward](/reward) package is a tool to work with the contracts distributing rewards: addresses of user reward contracts and claims.

### Usage

```go
cfg := config.GetMainMainnetConfig()

// sync the pool, masterAccount is the state of cfg.MasterAddress
assets := asset.NewParser(cfg)
if _, err := assets.SetMaster(masterAccount.Data); err != nil {
	return err
}

// sync the user, userAccount is the state of the user contract
principals := principal.NewService(cfg)
userAddress, err := principals.CalculateUserSCAddress(w.WalletAddress())
if err != nil {
	return err
}
user := principal.NewUserSC(userAddress)
if _, err = user.SetAccData(userAccount.Data); err != nil {
	return err
}

// withdraw as much USDT as the user limits allow
usdt := config.USDT.Sha256Hash()
prices, err := price.NewCollector(cfg).GetPricesForSupplyWithdraw(ctx, user.Principals(), nil, usdt, false)
if err != nil {
	return err
}
err = transaction.NewWallet(cfg, w, transaction.NewBuilder(cfg)).SendWithdraw(ctx, &transaction.WithdrawParameters{
	Options:   transaction.Options{IncludeUserCode: true},
	Asset:     usdt,
	Amount:    principals.CalculateMaximumWithdrawAmount(user, assets, prices, usdt.String()),
	PriceData: prices.Data(),
}, true)
```

Operations of the pools priced by Pyth take `Pyth: transaction.NewPythParameters(prices)` instead of `PriceData`.

### Migration

The SDK builds the messages of the current contracts (v9 and later), the layouts of the previous versions are not supported:

* `SupplyParameters`, `WithdrawParameters` and `LiquidationParameters` have no `AmountToTransfer` and `PayloadForwardAmount` anymore, the common fields are moved to the embedded `Options`;
* a withdrawal is a supply-withdrawal which supplies nothing, see `SupplyWithdrawParameters`;
* `price.NewService` loads the prices from the EVAA backend and ICP endpoints, the IOTA provider is removed;
* at most a third of the greatest collateral is liquidated at once instead of a half;
* the liquidation amount covers the reserve by `LiquidationReserveFactor` of the collateral asset, as the contract keeps it, not of the loan one; `LiquidationAmounts` counts the amounts by a given health and the ids of its loan and collateral, which the liquidator may choose;
* `config.GetMasterTestnetConfig` is replaced by the configs of the new testnet pools.
