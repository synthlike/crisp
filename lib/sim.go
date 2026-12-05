package lib

import (
	"context"
	"errors"
	"fmt"

	"github.com/synthlike/go-chia/bls"
	"github.com/synthlike/go-chia/chia"
	"github.com/synthlike/go-chia/puzzles/standard"
	"github.com/synthlike/go-chia/rpc"
	"github.com/synthlike/go-chia/sign"
	"github.com/synthlike/go-chia/sim"

	"github.com/synthlike/crisp/lang"
)

// Sim is a go-chia simulator: an in-memory coin set and mempool that
// validates spend bundles as a node does. It is crisp's one value that
// changes.
type Sim struct{ S *sim.Sim }

func (Sim) TypeName() string { return "sim" }

func simArg(args []lang.Value) (*sim.Sim, error) {
	s, ok := args[0].(Sim)
	if !ok {
		return nil, lang.ArgErr(0, fmt.Errorf("%s is not a sim", lang.Format(args[0])))
	}
	return s.S, nil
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
func partialSign(s *sim.Sim, spends []chia.CoinSpend, keys []bls.SecretKey) (bls.Signature, error) {
	reqs, err := sign.RequiredSignatures(spends, s.Network())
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
// bundle to the simulator, as pushSigned does, or gives (err (:sign
// "...")) for a signature no key gives.
func push(in *lang.Interp, s *sim.Sim, spends []chia.CoinSpend, keys []bls.SecretKey) lang.Value {
	sb, err := sign.SpendBundle(context.Background(), spends, s.Network(), signer(keys))
	var missing *sign.MissingKeyError
	switch {
	case errors.As(err, &missing):
		return errResult("sign", err.Error())
	case err != nil:
		// a puzzle that fails to run: let the simulator say why
		sb = chia.SpendBundle{CoinSpends: spends, AggregatedSignature: bls.Aggregate()}
	}
	return pushSigned(in, s, sb)
}

// pushSigned offers a signed bundle to the simulator: (ok "SUCCESS"),
// (err (:pending "CODE")) for a bundle the mempool holds back, waiting on
// a height lock or conflicting with a bundle it has, and (err (:mempool
// "CODE")) for one rejected. The cost of a bundle the mempool accepts is
// added to in's.
func pushSigned(in *lang.Interp, s *sim.Sim, sb chia.SpendBundle) lang.Value {
	status, err := s.PushTx(sb)
	if err == nil {
		if conds, err := sim.Validate(sb, sim.MaxTxCost, sim.MempoolMode, s.Network()); err == nil {
			in.AddCost(conds.Cost)
		}
		return &lang.Result{Ok: true, Value: lang.String(status)}
	}
	kind := "mempool"
	if status == rpc.StatusPending {
		kind = "pending"
	}
	if code := sim.ErrorCode(err); code != 0 {
		return errResult(kind, code.String())
	}
	return errResult(kind, err.Error())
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
	in.Builtin("sim/mint sim puzzle-hash amount", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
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
	in.Builtin("sim/push sim spends [keys]", func(in *lang.Interp, args []lang.Value) (lang.Value, error) {
		s, err := simArg(args)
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
		return push(in, s, spends, keys), nil
	})
	in.Builtin("sim/sign sim spends keys", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		s, err := simArg(args)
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
		sig, err := partialSign(s, spends, keys)
		if err != nil {
			return nil, err
		}
		b := sig.Bytes()
		return lang.Bytes(b[:]), nil
	})
	in.Builtin("sim/push-signed sim spends signature", func(in *lang.Interp, args []lang.Value) (lang.Value, error) {
		s, err := simArg(args)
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
		return pushSigned(in, s, chia.SpendBundle{CoinSpends: spends, AggregatedSignature: sig}), nil
	})
	in.Builtin("sim/farm sim [seconds]", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		s, err := simArg(args)
		if err != nil {
			return nil, err
		}
		var b sim.Block
		if len(args) == 2 {
			seconds, err := uint64Arg(args, 1)
			if err != nil {
				return nil, err
			}
			b = s.FarmAfter(seconds)
		} else {
			b = s.Farm()
		}
		return lang.Int64(int64(b.Height)), nil
	})
	in.Builtin("sim/coins sim puzzle-hash", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		s, err := simArg(args)
		if err != nil {
			return nil, err
		}
		ph, err := bytes32Arg(args, 1)
		if err != nil {
			return nil, err
		}
		var coins []lang.Value
		for _, r := range s.CoinRecordsByPuzzleHash(ph, rpc.CoinQuery{}) {
			coins = append(coins, CoinValue(r.Coin))
		}
		return lang.List(coins...), nil
	})
	in.Builtin("sim/spent? sim coin", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		s, err := simArg(args)
		if err != nil {
			return nil, err
		}
		c, err := Coin(args[1])
		if err != nil {
			return nil, lang.ArgErr(1, err)
		}
		r, ok := s.CoinRecord(c.ID())
		if !ok {
			return nil, fmt.Errorf("the sim has no coin %s", c.ID())
		}
		return lang.Bool(r.Spent), nil
	})
	in.Builtin("sim/puzzle-and-solution sim coin", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		s, err := simArg(args)
		if err != nil {
			return nil, err
		}
		c, err := Coin(args[1])
		if err != nil {
			return nil, lang.ArgErr(1, err)
		}
		cs, ok := s.PuzzleAndSolution(c.ID())
		if !ok {
			return lang.Nil, nil
		}
		puzzle, err := FromProgram(cs.PuzzleReveal)
		if err != nil {
			return nil, err
		}
		solution, err := FromProgram(cs.Solution)
		if err != nil {
			return nil, err
		}
		return lang.List(CoinValue(cs.Coin), puzzle, solution), nil
	})
	in.Builtin("sim/height sim", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		s, err := simArg(args)
		if err != nil {
			return nil, err
		}
		return lang.Int64(int64(s.Height())), nil
	})
	in.Builtin("sim/time sim", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		s, err := simArg(args)
		if err != nil {
			return nil, err
		}
		return lang.Int64(int64(s.Timestamp())), nil
	})
}
