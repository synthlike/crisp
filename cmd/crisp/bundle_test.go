package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/synthlike/go-chia/keys"
	"github.com/synthlike/go-chia/network"
	"github.com/synthlike/go-chia/puzzles/standard"
	"github.com/synthlike/go-chia/sim"
	"net/http/httptest"
)

// payScript writes a bundle in which wallet A's key 0 and wallet B's key
// 3 each pay their coin to dave, so it needs a signature from each.
const payScript = `
(def (coin-of pk) (first (chain/coins chain (tree-hash (standard/puzzle pk)))))
(def (pay pk)
  (coin/spend (coin-of pk) (standard/puzzle pk)
              (standard/solution (list (list CREATE_COIN (sha256 "dave") 1_000)))))
(def a (parse-number (nth args 1)))
(print (bundle/write chain (first args)
                     (list (pay (bls/public-key (wallet/key 0))) (pay (parse-bytes (nth args 2))))))
`

func TestSignAndPush(t *testing.T) {
	ma, err := keys.NewMnemonic(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	mb, err := keys.NewMnemonic([]byte("thirty-two bytes of entropy, b!!"))
	if err != nil {
		t.Fatal(err)
	}
	masterB, _ := keys.MasterFromMnemonic(mb)
	pkB := keys.WalletUnhardened(masterB, 3).PublicKey()
	s := sim.New(sim.WithNetwork(network.Testnet11))
	s.Mint(walletPH(t, ma), 1_000)
	s.Mint(standard.New(pkB).PuzzleHash(), 1_000)
	s.Farm()
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	file := filepath.Join(dir, "pay.json")
	script := filepath.Join(dir, "pay.crisp")
	if err := os.WriteFile(script, []byte(payScript), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(mnemonicVar, ma)
	pkBHex := "0x" + pkB.String()
	// a standard coin asks for its synthetic key's signature
	synthB := "0x" + standard.SyntheticPublicKey(pkB).String() + " (for coin "
	if code, out, errOut := crisp("run", "-network", "testnet11", "-rpc", srv.URL, script, file, "1", pkBHex); code != 0 {
		t.Fatalf("run: %d\n%s%s", code, out, errOut)
	}

	step := func(name string, wantCode int, wantOut string, args ...string) {
		t.Helper()
		code, out, errOut := crisp(args...)
		if code != wantCode || !strings.Contains(out+errOut, wantOut) {
			t.Fatalf("%s: %d, want %d and %q:\n%s%s", name, code, wantCode, wantOut, out, errOut)
		}
	}
	step("push unsigned", 1, "it still needs 2 signatures", "push", "-rpc", srv.URL, file)
	step("sign for another network", 1, "the bundle is for testnet11, not mainnet", "sign", "-network", "mainnet", file)
	step("A signs", 0, "Added 1 signature to "+file+".\nIt still needs 1: "+synthB, "sign", file)
	// A again: its signature is recorded, so nothing is added twice
	step("A signs again", 1, "none of the first 100 keys of this wallet signs for this bundle: it needs "+synthB, "sign", file)
	t.Setenv(mnemonicVar, mb)
	step("B signs", 0, "It has every signature it needs: send it with crisp push "+file, "sign", file)
	step("B signs again", 0, "It has every signature it needs.", "sign", file)
	step("dry run", 0, "Dry run: the bundle validated against testnet11; nothing was sent.", "push", "-rpc", srv.URL, file)
	if len(s.Mempool()) != 0 {
		t.Fatal("a dry run sent the bundle")
	}
	step("broadcast", 0, "on testnet11: sent: SUCCESS", "push", "-rpc", srv.URL, "-broadcast", file)
	if len(s.Mempool()) != 1 {
		t.Fatalf("the mempool has %d bundles, not 1", len(s.Mempool()))
	}
	// once it's in a block, the same bundle is a double spend
	s.Farm()
	step("double spend", 1, `the bundle was turned down: (:mempool "DOUBLE_SPEND")`, "push", "-rpc", srv.URL, "-broadcast", file)
}

func TestSignRefusals(t *testing.T) {
	dir := t.TempDir()
	plain := filepath.Join(dir, "plain.json")
	// a bundle in Chia's own form, signed elsewhere, says no network
	bundle := `{"coin_spends": [{"coin": {"parent_coin_info": "0x` + strings.Repeat("11", 32) + `", "puzzle_hash": "0x` + strings.Repeat("22", 32) + `", "amount": 1}, "puzzle_reveal": "0x01", "solution": "0x80"}], "aggregated_signature": "0xc` + strings.Repeat("0", 191) + `"}`
	if err := os.WriteFile(plain, []byte(bundle), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := crisp("sign", plain); code != 2 || !strings.Contains(errOut, "give -network testnet11 or mainnet") {
		t.Errorf("sign without a network: %d %s", code, errOut)
	}
	if code, _, errOut := crisp("push", "-network", "mainnet", "-broadcast", plain); code != 2 || !strings.Contains(errOut, "add -mainnet") {
		t.Errorf("push on mainnet: %d %s", code, errOut)
	}
	if code, _, errOut := crisp("sign", filepath.Join(dir, "missing.json")); code != 1 || !strings.Contains(errOut, "no such file") {
		t.Errorf("sign a missing file: %d %s", code, errOut)
	}
}
