package lib

import (
	"context"
	"errors"
	"fmt"
	"math/big"

	"github.com/synthlike/go-chia/bls"
	"github.com/synthlike/go-chia/chia"
	"github.com/synthlike/go-chia/network"
	"github.com/synthlike/go-chia/puzzles/standard"
	"github.com/synthlike/go-chia/rpc"
	"github.com/synthlike/go-chia/sign"
	"github.com/synthlike/go-chia/sim"

	"github.com/synthlike/crisp/lang"
)

// chain is what the chain/* functions spend coins on and look them up in:
// a simulator (Sim) or a Chia network (Net).
type chain interface {
	lang.Object
	network() network.Network
	// pushSigned offers a signed bundle: (ok status), or (err (:kind
	// "CODE")) for a bundle the chain turns down. An error is a failure
	// to ask, such as a node that doesn't answer.
	pushSigned(in *lang.Interp, sb chia.SpendBundle) (lang.Value, error)
	// farm moves the chain on: seconds is 0 for one block.
	farm(seconds uint64) (uint32, error)
	coins(ph chia.Bytes32) ([]chia.Coin, error)
	// coinsByHint are the unspent coins created with hint as their first
	// memo.
	coinsByHint(hint chia.Bytes32) ([]chia.Coin, error)
	// record is the coin's record, and false for a coin the chain doesn't
	// have.
	record(id chia.Bytes32) (rpc.CoinRecord, bool, error)
	// puzzleAndSolution is the spend of the coin, and false for a coin
	// that isn't spent.
	puzzleAndSolution(id chia.Bytes32) (chia.CoinSpend, bool, error)
	// parentSpend is the spend that created coin, and false for a coin
	// whose parent the chain hasn't seen spent, such as a minted one.
	parentSpend(coin chia.Coin) (chia.CoinSpend, bool, error)
	height() (uint32, error)
	time() (uint64, error)
}

// Sim is a go-chia simulator: an in-memory coin set and mempool that
// validates spend bundles as a node does. It is crisp's one value that
// changes.
type Sim struct{ S *sim.Sim }

func (Sim) TypeName() string { return "sim" }

func (s Sim) network() network.Network { return s.S.Network() }

func (s Sim) farm(seconds uint64) (uint32, error) {
	if seconds == 0 {
		return s.S.Farm().Height, nil
	}
	return s.S.FarmAfter(seconds).Height, nil
}

func (s Sim) coins(ph chia.Bytes32) ([]chia.Coin, error) {
	var coins []chia.Coin
	for _, r := range s.S.CoinRecordsByPuzzleHash(ph, rpc.CoinQuery{}) {
		coins = append(coins, r.Coin)
	}
	return coins, nil
}

func (s Sim) coinsByHint(hint chia.Bytes32) ([]chia.Coin, error) {
	var coins []chia.Coin
	for _, r := range s.S.CoinRecordsByHint(hint, rpc.CoinQuery{}) {
		coins = append(coins, r.Coin)
	}
	return coins, nil
}

func (s Sim) parentSpend(coin chia.Coin) (chia.CoinSpend, bool, error) {
	return s.puzzleAndSolution(coin.ParentCoinInfo)
}

func (s Sim) record(id chia.Bytes32) (rpc.CoinRecord, bool, error) {
	r, ok := s.S.CoinRecord(id)
	return r, ok, nil
}

func (s Sim) puzzleAndSolution(id chia.Bytes32) (chia.CoinSpend, bool, error) {
	cs, ok := s.S.PuzzleAndSolution(id)
	return cs, ok, nil
}

func (s Sim) height() (uint32, error) { return s.S.Height(), nil }
func (s Sim) time() (uint64, error)   { return s.S.Timestamp(), nil }

// pushSigned offers a signed bundle to the simulator: (ok "SUCCESS"),
// (err (:pending "CODE")) for a bundle the mempool holds back, waiting on
// a height lock or conflicting with a bundle it has, and (err (:mempool
// "CODE")) for one rejected. The cost of a bundle the mempool accepts is
// added to in's.
func (s Sim) pushSigned(in *lang.Interp, sb chia.SpendBundle) (lang.Value, error) {
	status, err := s.S.PushTx(sb)
	if err == nil {
		if conds, err := sim.Validate(sb, sim.MaxTxCost, sim.MempoolMode, s.S.Network()); err == nil {
			in.AddCost(conds.Cost)
		}
		return &lang.Result{Ok: true, Value: lang.String(status)}, nil
	}
	kind := "mempool"
	if status == rpc.StatusPending {
		kind = "pending"
	}
	return rejected(kind, err), nil
}

// rejected is (err (:kind "CODE")) for a validation error, or (err (:kind
// "message")) for another.
func rejected(kind string, err error) lang.Value {
	if code := sim.ErrorCode(err); code != 0 {
		return errResult(kind, code.String())
	}
	return errResult(kind, err.Error())
}

func simArg(args []lang.Value) (*sim.Sim, error) {
	s, ok := args[0].(Sim)
	if !ok {
		return nil, lang.ArgErr(0, fmt.Errorf("%s is not a sim", lang.Format(args[0])))
	}
	return s.S, nil
}

func chainArg(args []lang.Value) (chain, error) {
	c, ok := args[0].(chain)
	if !ok {
		return nil, lang.ArgErr(0, fmt.Errorf("%s is not a sim or a net", lang.Format(args[0])))
	}
	return c, nil
}

// CoinSpend is the spend v, (coin puzzle solution).
func CoinSpend(v lang.Value) (chia.CoinSpend, error) {
	items, ok := lang.Items(v)
	if !ok || len(items) != 3 {
		return chia.CoinSpend{}, fmt.Errorf("%s is not a spend: (coin puzzle solution)", lang.Format(v))
	}
	c, err := Coin(items[0])
	if err != nil {
		return chia.CoinSpend{}, fmt.Errorf("its coin: %w", err)
	}
	puzzle, err := Program(items[1])
	if err != nil {
		return chia.CoinSpend{}, err
	}
	solution, err := Program(items[2])
	if err != nil {
		return chia.CoinSpend{}, err
	}
	return chia.NewCoinSpend(c, puzzle, solution), nil
}

// spendValue is cs as crisp sees a spend: (coin puzzle solution).
func spendValue(cs chia.CoinSpend) (lang.Value, error) {
	puzzle, err := FromProgram(cs.PuzzleReveal)
	if err != nil {
		return nil, err
	}
	solution, err := FromProgram(cs.Solution)
	if err != nil {
		return nil, err
	}
	return lang.List(CoinValue(cs.Coin), puzzle, solution), nil
}

func errResult(kind string, msg string) lang.Value {
	return &lang.Result{Value: lang.List(lang.Keyword(kind), lang.String(msg))}
}

// signer is a signer with keys and their synthetic keys, as standard
// puzzles need.
func signer(keys []bls.SecretKey) *sign.KeySigner {
	signer := sign.NewKeySigner()
	for _, sk := range keys {
		signer.Add(sk)
		signer.Add(standard.SyntheticSecretKey(sk))
	}
	return signer
}

// partialSign signs what spends' AGG_SIG_* conditions require that keys,
// or their synthetic keys, can sign, and aggregates the signatures.
func partialSign(net network.Network, spends []chia.CoinSpend, keys []bls.SecretKey) (bls.Signature, error) {
	reqs, err := sign.RequiredSignatures(spends, net)
	if err != nil {
		return bls.Signature{}, err
	}
	signer := signer(keys)
	var sigs []bls.Signature
	for _, r := range reqs {
		sig, err := signer.Sign(context.Background(), []sign.Required{r})
		var missing *sign.MissingKeyError
		if errors.As(err, &missing) {
			continue
		}
		if err != nil {
			return bls.Signature{}, err
		}
		sigs = append(sigs, sig...)
	}
	return bls.Aggregate(sigs...), nil
}

// push signs spends with keys, and their synthetic keys, and offers the
// bundle to c, as pushSigned does, or gives (err (:sign "...")) for a
// signature no key gives.
func push(in *lang.Interp, c chain, spends []chia.CoinSpend, keys []bls.SecretKey) (lang.Value, error) {
	sb, err := sign.SpendBundle(context.Background(), spends, c.network(), signer(keys))
	var missing *sign.MissingKeyError
	switch {
	case errors.As(err, &missing):
		return errResult("sign", err.Error()), nil
	case err != nil:
		// a puzzle that fails to run: let the chain say why
		sb = chia.SpendBundle{CoinSpends: spends, AggregatedSignature: bls.Aggregate()}
	}
	return c.pushSigned(in, sb)
}

// spendsArg is the spends of argument i.
func spendsArg(args []lang.Value, i int) ([]chia.CoinSpend, error) {
	items, err := lang.ListArg(args, i)
	if err != nil {
		return nil, err
	}
	var spends []chia.CoinSpend
	for j, v := range items {
		cs, err := CoinSpend(v)
		if err != nil {
			return nil, lang.ItemErr(i, j, err)
		}
		spends = append(spends, cs)
	}
	return spends, nil
}

// keysArg is the secret keys of argument i.
func keysArg(args []lang.Value, i int) ([]bls.SecretKey, error) {
	ks, err := lang.ListArg(args, i)
	if err != nil {
		return nil, err
	}
	var keys []bls.SecretKey
	for j := range ks {
		sk, err := secretKeyArg(ks, j)
		if err != nil {
			return nil, lang.ItemErr(i, j, err)
		}
		keys = append(keys, sk)
	}
	return keys, nil
}

func installSim(in *lang.Interp) {
	in.Builtin("sim/new", func(_ *lang.Interp, _ []lang.Value) (lang.Value, error) {
		return Sim{sim.New()}, nil
	})
	in.Builtin("sim? value", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		_, ok := args[0].(Sim)
		return lang.Bool(ok), nil
	})
	in.Builtin("sim/mint sim puzzle-hash amount", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		if _, ok := args[0].(chain); ok {
			if _, ok := args[0].(Sim); !ok {
				return nil, lang.ArgErr(0, fmt.Errorf("coins can only be minted in a sim, not on %s", lang.Format(args[0])))
			}
		}
		s, err := simArg(args)
		if err != nil {
			return nil, err
		}
		ph, err := bytes32Arg(args, 1)
		if err != nil {
			return nil, err
		}
		amount, err := uint64Arg(args, 2)
		if err != nil {
			return nil, err
		}
		return CoinValue(s.Mint(ph, amount)), nil
	})
	in.Builtin("coin/spend coin puzzle solution", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		if _, err := Coin(args[0]); err != nil {
			return nil, lang.ArgErr(0, err)
		}
		for i := 1; i < len(args); i++ {
			if _, err := Data(args[i]); err != nil {
				return nil, lang.ArgErr(i, err)
			}
		}
		return lang.List(args...), nil
	})
	in.Builtin("chain/push chain spends [keys]", func(in *lang.Interp, args []lang.Value) (lang.Value, error) {
		c, err := chainArg(args)
		if err != nil {
			return nil, err
		}
		spends, err := spendsArg(args, 1)
		if err != nil {
			return nil, err
		}
		var keys []bls.SecretKey
		if len(args) == 3 {
			if keys, err = keysArg(args, 2); err != nil {
				return nil, err
			}
		}
		return push(in, c, spends, keys)
	})
	in.Builtin("chain/sign chain spends keys", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		c, err := chainArg(args)
		if err != nil {
			return nil, err
		}
		spends, err := spendsArg(args, 1)
		if err != nil {
			return nil, err
		}
		keys, err := keysArg(args, 2)
		if err != nil {
			return nil, err
		}
		sig, err := partialSign(c.network(), spends, keys)
		if err != nil {
			return nil, err
		}
		b := sig.Bytes()
		return lang.Bytes(b[:]), nil
	})
	in.Builtin("chain/push-signed chain spends signature", func(in *lang.Interp, args []lang.Value) (lang.Value, error) {
		c, err := chainArg(args)
		if err != nil {
			return nil, err
		}
		spends, err := spendsArg(args, 1)
		if err != nil {
			return nil, err
		}
		sig, err := signatureArg(args, 2)
		if err != nil {
			return nil, err
		}
		return c.pushSigned(in, chia.SpendBundle{CoinSpends: spends, AggregatedSignature: sig})
	})
	in.Builtin("chain/farm chain [seconds]", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		c, err := chainArg(args)
		if err != nil {
			return nil, err
		}
		var seconds uint64
		if len(args) == 2 {
			if seconds, err = uint64Arg(args, 1); err != nil {
				return nil, err
			}
		}
		h, err := c.farm(seconds)
		if err != nil {
			return nil, err
		}
		return lang.Int64(int64(h)), nil
	})
	in.Builtin("chain/coins chain puzzle-hash", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		c, err := chainArg(args)
		if err != nil {
			return nil, err
		}
		ph, err := bytes32Arg(args, 1)
		if err != nil {
			return nil, err
		}
		coins, err := c.coins(ph)
		if err != nil {
			return nil, err
		}
		vs := make([]lang.Value, len(coins))
		for i, coin := range coins {
			vs[i] = CoinValue(coin)
		}
		return lang.List(vs...), nil
	})
	in.Builtin("chain/coins-by-hint chain hint", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		c, err := chainArg(args)
		if err != nil {
			return nil, err
		}
		hint, err := bytes32Arg(args, 1)
		if err != nil {
			return nil, err
		}
		coins, err := c.coinsByHint(hint)
		if err != nil {
			return nil, err
		}
		vs := make([]lang.Value, len(coins))
		for i, coin := range coins {
			vs[i] = CoinValue(coin)
		}
		return lang.List(vs...), nil
	})
	in.Builtin("chain/parent-spend chain coin", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		c, err := chainArg(args)
		if err != nil {
			return nil, err
		}
		coin, err := Coin(args[1])
		if err != nil {
			return nil, lang.ArgErr(1, err)
		}
		cs, ok, err := c.parentSpend(coin)
		if err != nil || !ok {
			return lang.Nil, err
		}
		return spendValue(cs)
	})
	in.Builtin("chain/spent? chain coin", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		c, err := chainArg(args)
		if err != nil {
			return nil, err
		}
		coin, err := Coin(args[1])
		if err != nil {
			return nil, lang.ArgErr(1, err)
		}
		r, ok, err := c.record(coin.ID())
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("%s has no coin %s", lang.Format(args[0]), coin.ID())
		}
		return lang.Bool(r.Spent), nil
	})
	in.Builtin("chain/puzzle-and-solution chain coin", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		c, err := chainArg(args)
		if err != nil {
			return nil, err
		}
		coin, err := Coin(args[1])
		if err != nil {
			return nil, lang.ArgErr(1, err)
		}
		cs, ok, err := c.puzzleAndSolution(coin.ID())
		if err != nil || !ok {
			return lang.Nil, err
		}
		return spendValue(cs)
	})
	in.Builtin("chain/height chain", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		c, err := chainArg(args)
		if err != nil {
			return nil, err
		}
		h, err := c.height()
		if err != nil {
			return nil, err
		}
		return lang.Int64(int64(h)), nil
	})
	in.Builtin("chain/time chain", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		c, err := chainArg(args)
		if err != nil {
			return nil, err
		}
		t, err := c.time()
		if err != nil {
			return nil, err
		}
		return lang.Int(new(big.Int).SetUint64(t)), nil
	})
}
