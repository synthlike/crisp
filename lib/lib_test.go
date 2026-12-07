package lib

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/synthlike/go-chia/chia"
	"github.com/synthlike/go-chia/network"
	"github.com/synthlike/go-chia/sim"

	"github.com/synthlike/crisp/lang"
)

func newInterp(t *testing.T) *lang.Interp {
	t.Helper()
	in := lang.New()
	in.Out = &bytes.Buffer{}
	in.Dir = "testdata"
	Install(in)
	return in
}

// TestCrisp runs the tests in testdata/lib_test.crisp.
func TestCrisp(t *testing.T) {
	in := newInterp(t)
	src, err := os.ReadFile("testdata/lib_test.crisp")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := in.Load("lib_test.crisp", string(src)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range in.Tests {
		t.Run(tc.Name, func(t *testing.T) {
			if _, err := in.RunTest(tc); err != nil {
				t.Error(err)
			}
		})
	}
}

// TestCurryMatchesGoChia checks curry and tree-hash against go-chia's.
func TestCurryMatchesGoChia(t *testing.T) {
	in := newInterp(t)
	v, err := in.Load("t.crisp", `(curry '(16 2 5) 0xcafe '(1 2) 7)`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Program(v)
	if err != nil {
		t.Fatal(err)
	}
	want := chia.MustProgram("ff10ff02ff0580").Curry(chia.Atom([]byte{0xca, 0xfe}), chia.List(chia.Int(1), chia.Int(2)), chia.Int(7))
	if !got.Equal(want) {
		t.Errorf("curry = %s, want %s", got, want)
	}
	h, err := TreeHash(v)
	if err != nil {
		t.Fatal(err)
	}
	if chia.Bytes32(h) != want.TreeHash() {
		t.Errorf("tree hash %x, want %s", h, want.TreeHash())
	}
}

func TestFaults(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{`(compile "(mod (X) (+ X")`, "compile: "},
		{`(compile-file "puzzles/missing.clsp")`, "no such file"},
		{`(tree-hash (fn (x) x))`, "#<fn> is function, which can't be CLVM data"},
		{`(curry 1 (sim/new))`, "#<sim> is sim, which can't be CLVM data"},
		{`(coin/id '(1 2 3))`, "the parent ID is 1, not 32 bytes"},
		{`(sim/mint (sim/new) 0x01 1)`, "sim/mint: argument 2, puzzle-hash: 0x01 is not 32 bytes"},
		{`(sim/mint (sim/new) (sha256 1) -1)`, "sim/mint: argument 3, amount: -1 is outside 0 to 2^64-1"},
		{`(chain/push (sim/new) '(1))`, "chain/push: argument 2, spends, item 1: 1 is not a spend"},
		{`(sim/mint 1 (sha256 1) 1)`, "sim/mint: argument 1, sim: 1 is not a sim"},
		{`(standard/puzzle 0x01)`, "standard/puzzle: argument 1, public-key: not a public key"},
		{`(chain/push (sim/new) () '(1))`, "chain/push: argument 3, keys, item 1: 1 is not a secret key"},
		{`(curry 1 2 (fn (x) x))`, "curry: argument 3, arguments: #<fn> is function"},
		// a helper that gives one spend where a list of them is wanted
		{`(let ((s (sim/new)) (c (sim/mint s (sha256 1) 1))) (chain/push s (list c 1 ())))`,
			"chain/push: argument 2, spends, item 1: its coin: 0x"},
		{`(cost '(8) ())`, "clvm raise"},
		{`(uncurry (compile "(mod (A) A)"))`, "not a curried program"},
		{`(uncurry '(2 (1 . 5) (4 (1 . 1) 7)))`, "not a curried program"},
		{`(coin/amount '(1 2))`, "coin/amount: argument 1, coin: (1 2) is not a coin"},
		{`(coin/puzzle-hash (list (sha256 1) 0x01 1))`, "coin/puzzle-hash: argument 1, coin: the puzzle hash is 0x01, not 32 bytes"},
		{`(chain/height 1)`, "chain/height: argument 1, chain: 1 is not a sim or a net"},
		{`(address/decode "xch1notanaddress")`, "address/decode: argument 1, address: "},
		{`(address/encode 1 (sha256 1))`, "1 is not a sim, a net or an address prefix"},
		{`(chain/farm (sim/new) -1)`, "chain/farm: argument 2, seconds: -1 is outside"},
	} {
		in := newInterp(t)
		_, err := in.Load("t.crisp", tc.src)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error %v, want %q", tc.src, err, tc.want)
		}
	}
}

// TestCost checks that run and accepted pushes add their cost, and
// rejected pushes don't.
func TestCost(t *testing.T) {
	in := newInterp(t)
	if _, err := in.Load("t.crisp", `
(def anyone 1)
(def s (sim/new))
(def coin (sim/mint s (tree-hash anyone) 1000))
(assert-err (chain/push s (list (coin/spend coin anyone '((73 999))))))`); err != nil {
		t.Fatal(err)
	}
	if in.Cost != 0 {
		t.Errorf("a rejected push cost %d", in.Cost)
	}
	if _, err := in.Load("u.crisp", `(chain/push s (list (coin/spend coin anyone '((73 1000)))))`); err != nil {
		t.Fatal(err)
	}
	pushed := in.Cost
	if pushed == 0 {
		t.Error("an accepted push cost nothing")
	}
	if _, err := in.Load("v.crisp", `(run '(16 (1 . 1) (1 . 2)) ())`); err != nil {
		t.Fatal(err)
	}
	if in.Cost <= pushed {
		t.Errorf("run added no cost: %d", in.Cost)
	}
}

// TestRaiseCost checks that a run that raises still counts the cost it
// spent before raising.
func TestRaiseCost(t *testing.T) {
	in := newInterp(t)
	if _, err := in.Load("t.crisp", `(run '(x (+ (q . 2) (q . 3))) ())`); err != nil {
		t.Fatal(err)
	}
	if in.Cost == 0 {
		t.Error("a raising run counted no cost")
	}
}

// TestPuzzleAndSolution checks that a farmed spend can be read back, as
// a node's get_puzzle_and_solution does, and an unspent coin gives ().
func TestPuzzleAndSolution(t *testing.T) {
	in := newInterp(t)
	if _, err := in.Load("t.crisp", `
(def anyone 1)
(def s (sim/new))
(def coin (sim/mint s (tree-hash anyone) 1000))
(assert-eq (chain/puzzle-and-solution s coin) ())
(def spend (coin/spend coin anyone (list (list 51 (tree-hash anyone) 1000) '(1 "a secret"))))
(assert-eq (chain/push s (list spend)) (ok "SUCCESS"))
(assert-eq (chain/puzzle-and-solution s coin) ())   ; in the mempool, not a block
(chain/farm s)
(assert-eq (chain/puzzle-and-solution s coin) spend)`); err != nil {
		t.Fatal(err)
	}
}

func TestKeyGen(t *testing.T) {
	in := newInterp(t)
	v, err := in.Load("k.crisp", `(list (bls/secret-key "alice") (bls/secret-key 0x01) (gen/key))`)
	if err != nil {
		t.Fatal(err)
	}
	if got := lang.Format(v); got != `(#<secret-key "alice"> #<secret-key 0x01> #<generator (gen/key)>)` {
		t.Errorf("got %s", got)
	}
	// a key gen/key draws is the key of its seed, and shrinks to key 0
	if _, err := in.Load("k.crisp", `(test-property "keys" ((k (gen/key))) (= (bls/public-key k) 0))`); err != nil {
		t.Fatal(err)
	}
	_, err = in.RunProperty(in.Tests[len(in.Tests)-1], 1, 10)
	var pe *lang.PropertyError
	if !errors.As(err, &pe) || pe.Inputs[0] != "k = #<secret-key 0>" {
		t.Errorf("error %v", err)
	}
}

// TestRules checks the rules crisp checks bundles with on each network
// and at its fork heights.
func TestRules(t *testing.T) {
	tn := Forks["testnet11"]
	for _, c := range []struct {
		net    network.Network
		height uint32
		want   sim.Flags
		past   bool
	}{
		{network.Testnet11, tn.SoftFork9 - 1, tn.Flags(tn.SoftFork9 - 1), false},
		{network.Testnet11, tn.SoftFork9, tn.Flags(tn.SoftFork9), false},
		{network.Testnet11, tn.HardFork2 - 1, tn.Flags(tn.HardFork2 - 1), false},
		// past hard fork 2: the rules before it
		{network.Testnet11, tn.HardFork2, tn.Flags(tn.HardFork2 - 1), true},
		{network.Mainnet, 9_000_000, sim.MainnetForks.Flags(9_000_000), false},
		{network.Mainnet, sim.MainnetForks.SoftFork9 - 1, sim.MainnetForks.Flags(sim.MainnetForks.SoftFork9 - 1), false},
	} {
		got, past := Rules(c.net, c.height)
		if got != c.want|sim.MempoolMode || past != c.past {
			t.Errorf("Rules(%s, %d) = %#x, %v; want %#x, %v", c.net.Name, c.height, got, past, c.want|sim.MempoolMode, c.past)
		}
		if got&sim.InternedSpendList != 0 {
			t.Errorf("Rules(%s, %d) has hard fork 2's rules, which sim can't check", c.net.Name, c.height)
		}
	}
	// soft fork 9 changes the rules
	before, _ := Rules(network.Testnet11, tn.SoftFork9-1)
	after, _ := Rules(network.Testnet11, tn.SoftFork9)
	if before == after {
		t.Error("testnet11's rules are the same either side of soft fork 9")
	}
}
