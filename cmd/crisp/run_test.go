package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/synthlike/go-chia/address"
	"github.com/synthlike/go-chia/chia"
	"github.com/synthlike/go-chia/keys"
	"github.com/synthlike/go-chia/network"
	"github.com/synthlike/go-chia/puzzles/standard"
	"github.com/synthlike/go-chia/rpc"
	"github.com/synthlike/go-chia/sim"
)

// sendScript sends all of the wallet's first coin, less a fee, to the
// address it is given. In a sim, it mints the coin first.
const sendScript = `
(def wallet (wallet/key 0))
(def puzzle (standard/puzzle (bls/public-key wallet)))
(def from (tree-hash puzzle))
(def to (address/decode (first args)))
(def FEE 1_000_000)

(when (sim? chain) (sim/mint chain from 1_000_000_000))

(def coin (first (chain/coins chain from)))
(def amount (- (coin/amount coin) FEE))
(def spend (coin/spend coin puzzle (standard/solution (list (list CREATE_COIN to amount)))))
(print "sending" amount "to" (address/encode chain to))
(assert (ok? (chain/push chain (list spend) (list wallet))))
(chain/farm chain)
(print "spent" (chain/spent? chain coin) "received" (length (chain/coins chain to)))
`

// mnemonic is a test wallet's: the words of 32 zero bytes.
func testMnemonic(t *testing.T) string {
	t.Helper()
	m, err := keys.NewMnemonic(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func walletPH(t *testing.T, mnemonic string) chia.Bytes32 {
	t.Helper()
	master, err := keys.MasterFromMnemonic(mnemonic)
	if err != nil {
		t.Fatal(err)
	}
	return standard.New(keys.WalletUnhardened(master, 0).PublicKey()).PuzzleHash()
}

var daveAddr = address.Encode(chia.MustBytes32("da7eda7eda7eda7eda7eda7eda7eda7eda7eda7eda7eda7eda7eda7eda7eda7e"), "txch")

// testnet is a sim that signs for testnet11, served over RPC, with a
// coin in the wallet of mnemonic.
// testnet11Sim is a sim with testnet11's genesis and forks, at a peak
// before its hard fork 2.
func testnet11Sim() *sim.Sim {
	return sim.New(sim.WithNetwork(network.Testnet11), sim.WithPeak(5_000_000, 1_800_000_000))
}

func testnet(t *testing.T, mnemonic string) (*sim.Sim, string) {
	t.Helper()
	s := testnet11Sim()
	s.Mint(walletPH(t, mnemonic), 1_000_000_000)
	s.Farm()
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return s, srv.URL
}

func writeScript(t *testing.T, src string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "send.crisp")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRunInSim(t *testing.T) {
	t.Setenv(mnemonicVar, "")
	code, out, errOut := crisp("run", writeScript(t, sendScript), daveAddr)
	if code != 0 {
		t.Fatalf("run: %d\n%s%s", code, out, errOut)
	}
	// the sim signs for mainnet, so the address comes back as xch
	want := "sending 999000000 to " + address.Encode(chia.MustBytes32("da7eda7eda7eda7eda7eda7eda7eda7eda7eda7eda7eda7eda7eda7eda7eda7e"), "xch") + "\nspent #t received 1\n"
	if out != want {
		t.Errorf("run printed\n%s\nwant\n%s", out, want)
	}
}

func TestRunDryRun(t *testing.T) {
	m := testMnemonic(t)
	t.Setenv(mnemonicVar, m)
	s, url := testnet(t, m)
	code, out, errOut := crisp("run", "-network", "testnet11", "-rpc", url, writeScript(t, sendScript), daveAddr)
	if code != 0 {
		t.Fatalf("run: %d\n%s%s", code, out, errOut)
	}
	for _, want := range []string{
		"sending 999000000 to " + daveAddr,
		"on testnet11: dry run, not sent",
		"  creates ",
		"  fee 1000000, cost ",
		// the dry run keeps the coin it would create
		"spent #t received 1\n",
		"Dry run: 1 bundle validated against testnet11; nothing was sent. Add -broadcast to send it.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("run's output lacks %q:\n%s", want, out)
		}
	}
	if len(s.Mempool()) != 0 {
		t.Errorf("a dry run sent %d bundles", len(s.Mempool()))
	}
	if coins := s.CoinRecordsByPuzzleHash(walletPH(t, m), rpc.CoinQuery{}); len(coins) != 1 {
		t.Errorf("after a dry run, the wallet has %d coins, not 1", len(coins))
	}
}

// TestRunAcrossHardFork2 runs one script on testnet11 before and after
// its hard fork 2: the bundle validates on both sides, at the cost each
// side's rules give it.
func TestRunAcrossHardFork2(t *testing.T) {
	m := testMnemonic(t)
	t.Setenv(mnemonicVar, m)
	costs := map[uint32]string{}
	fork := sim.Testnet11Forks.HardFork2
	for _, height := range []uint32{fork - 10, fork + 10} {
		s := sim.New(sim.WithNetwork(network.Testnet11), sim.WithPeak(height, 1_800_000_000))
		s.Mint(walletPH(t, m), 1_000_000_000)
		s.Farm()
		srv := httptest.NewServer(s.Handler())
		code, out, errOut := crisp("run", "-network", "testnet11", "-rpc", srv.URL, writeScript(t, sendScript), daveAddr)
		srv.Close()
		if code != 0 || !strings.Contains(out, "Dry run: 1 bundle validated") {
			t.Fatalf("at height %d: %d\n%s%s", height, code, out, errOut)
		}
		costs[height] = regexp.MustCompile(`cost (\d+)`).FindString(out)
	}
	if costs[fork-10] == "" || costs[fork-10] == costs[fork+10] {
		t.Errorf("the same bundle's %q before hard fork 2 and %q after", costs[fork-10], costs[fork+10])
	}
}

// farmer farms a block of s every 20ms while its mempool has a bundle,
// and makes crisp ask about blocks every 5ms, until stopped.
func farmer(t *testing.T, s *sim.Sim) (stop func()) {
	t.Helper()
	netPoll = 5 * time.Millisecond
	t.Cleanup(func() { netPoll = 0 })
	quit := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-quit:
				return
			case <-time.After(20 * time.Millisecond):
				if len(s.Mempool()) > 0 {
					s.Farm()
				}
			}
		}
	}()
	return func() { close(quit); <-done }
}

func TestRunBroadcast(t *testing.T) {
	m := testMnemonic(t)
	t.Setenv(mnemonicVar, m)
	s, url := testnet(t, m)
	stop := farmer(t, s)
	code, out, errOut := crisp("run", "-network", "testnet11", "-rpc", url, "-broadcast", writeScript(t, sendScript), daveAddr)
	stop()
	if code != 0 {
		t.Fatalf("run: %d\n%s%s", code, out, errOut)
	}
	for _, want := range []string{"on testnet11: sent: SUCCESS", "spent #t received 1\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("run's output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Dry run") {
		t.Errorf("a broadcast run says it is a dry run:\n%s", out)
	}
	_, dave, _ := address.Decode(daveAddr)
	if coins := s.CoinRecordsByPuzzleHash(dave, rpc.CoinQuery{}); len(coins) != 1 || coins[0].Coin.Amount != 999_000_000 {
		t.Errorf("dave has %v", coins)
	}
}

func TestRunRefusals(t *testing.T) {
	script := writeScript(t, "(print (chain/height chain))")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"-broadcast", script}, "-broadcast and -rpc need -network"},
		{[]string{"-network", "mainnet", "-broadcast", script}, "add -mainnet to allow it"},
		{[]string{"-network", "testnet10", script}, `unknown network "testnet10"`},
		{nil, "usage: crisp run"},
	} {
		code, _, errOut := crisp(append([]string{"run"}, tc.args...)...)
		if code != 2 || !strings.Contains(errOut, tc.want) {
			t.Errorf("run %q: %d %q, want 2 and %q", tc.args, code, errOut, tc.want)
		}
	}
}

// fakeTerminal makes readMnemonic fail as it does without a terminal, or,
// given words, type them.
func fakeTerminal(t *testing.T, words string) *bytes.Buffer {
	t.Helper()
	var prompt bytes.Buffer
	old := readMnemonic
	readMnemonic = func(w io.Writer) (string, error) {
		if words == "" {
			return "", errors.New("no terminal to ask on")
		}
		fmt.Fprint(w, "Your wallet's mnemonic (it won't be shown): ")
		prompt.WriteString("asked")
		return words, nil
	}
	t.Cleanup(func() { readMnemonic = old })
	return &prompt
}

func TestRunNetworkNeedsMnemonic(t *testing.T) {
	t.Setenv(mnemonicVar, "")
	fakeTerminal(t, "")
	_, url := testnet(t, testMnemonic(t))
	code, _, errOut := crisp("run", "-network", "testnet11", "-rpc", url, writeScript(t, sendScript), daveAddr)
	if code != 1 || !strings.Contains(errOut, "set CRISP_MNEMONIC to your wallet's mnemonic, or run crisp on a terminal to type it") {
		t.Errorf("run without a mnemonic: %d %s", code, errOut)
	}
	t.Setenv(mnemonicVar, "not a mnemonic at all")
	code, _, errOut = crisp("run", "-network", "testnet11", "-rpc", url, writeScript(t, sendScript), daveAddr)
	if code != 1 || !strings.Contains(errOut, "that is not a valid mnemonic") || strings.Contains(errOut, "at all") {
		t.Errorf("run with a bad mnemonic: %d %s", code, errOut)
	}
}

func TestRunAsksForMnemonic(t *testing.T) {
	m := testMnemonic(t)
	t.Setenv(mnemonicVar, "")
	asked := fakeTerminal(t, "  "+m+"\n")
	_, url := testnet(t, m)
	code, out, errOut := crisp("run", "-network", "testnet11", "-rpc", url, writeScript(t, sendScript), daveAddr)
	if code != 0 || asked.String() != "asked" || !strings.Contains(errOut, "mnemonic (it won't be shown)") {
		t.Errorf("run asking for the mnemonic: %d %q\n%s%s", code, asked, out, errOut)
	}
}

// lookupScript spends the wallet's coin into a coin hinted to dave, then
// finds it by its hint and reads back the spend that made it.
const lookupScript = `
(def wallet (wallet/key 0))
(def puzzle (standard/puzzle (bls/public-key wallet)))
(def coin (first (chain/coins chain (tree-hash puzzle))))
(def dave (sha256 "dave"))
(def spend (coin/spend coin puzzle (standard/solution (list (list CREATE_COIN dave 999_000_000 (list dave))))))
(unwrap (chain/push chain (list spend) (list wallet)))
(chain/farm chain)
(def found (chain/coins-by-hint chain dave))
(print "found" (length found))
(print "parent spend matches" (= (chain/parent-spend chain (first found)) spend))
`

func TestRunLookups(t *testing.T) {
	m := testMnemonic(t)
	t.Setenv(mnemonicVar, m)
	s, url := testnet(t, m)
	want := "found 1\nparent spend matches #t\n"
	// on a dry run, the bundle's own coins; broadcast, the node's
	code, out, errOut := crisp("run", "-network", "testnet11", "-rpc", url, writeScript(t, lookupScript))
	if code != 0 || !strings.Contains(out, want) {
		t.Errorf("dry run: %d\n%s%s", code, out, errOut)
	}
	stop := farmer(t, s)
	code, out, errOut = crisp("run", "-network", "testnet11", "-rpc", url, "-broadcast", writeScript(t, lookupScript))
	stop()
	if code != 0 || !strings.Contains(out, want) {
		t.Errorf("broadcast: %d\n%s%s", code, out, errOut)
	}
}

func TestRunNetworkCantMint(t *testing.T) {
	_, url := testnet(t, testMnemonic(t))
	script := writeScript(t, "(sim/mint chain (sha256 1) 1)")
	code, _, errOut := crisp("run", "-network", "testnet11", "-rpc", url, script)
	if code != 1 || !strings.Contains(errOut, "coins can only be minted in a sim, not on #<net testnet11, dry run>") {
		t.Errorf("mint on a network: %d %s", code, errOut)
	}
}
