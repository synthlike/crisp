package lib

import (
	"crypto/sha256"
	"fmt"
	"math/big"
	"strings"

	"github.com/synthlike/go-chia/bls"
	"github.com/synthlike/go-chia/chia"
	"github.com/synthlike/go-chia/conditions"
	"github.com/synthlike/go-chia/puzzles/standard"

	"github.com/synthlike/crisp/lang"
)

// SecretKey is a BLS secret key, a host value: its public key is an atom.
// Seed is the seed bls/secret-key made it from, as it prints, so that
// the key prints as #<secret-key "alice">.
type SecretKey struct {
	Key  bls.SecretKey
	Seed string
}

func (SecretKey) TypeName() string   { return "secret-key" }
func (k SecretKey) Describe() string { return k.Seed }

// CoinValue is c as crisp sees a coin: (parent-id puzzle-hash amount).
func CoinValue(c chia.Coin) lang.Value {
	return lang.List(lang.Bytes(c.ParentCoinInfo[:]), lang.Bytes(c.PuzzleHash[:]),
		lang.Int(new(big.Int).SetUint64(c.Amount)))
}

// Coin is the coin v, (parent-id puzzle-hash amount).
func Coin(v lang.Value) (chia.Coin, error) {
	items, ok := lang.Items(v)
	if !ok || len(items) != 3 {
		return chia.Coin{}, fmt.Errorf("%s is not a coin: (parent-id puzzle-hash amount)", lang.Format(v))
	}
	parent, err := bytes32(items[0], "the parent ID")
	if err != nil {
		return chia.Coin{}, err
	}
	ph, err := bytes32(items[1], "the puzzle hash")
	if err != nil {
		return chia.Coin{}, err
	}
	amount, err := uint64Of(items[2], "the amount")
	if err != nil {
		return chia.Coin{}, err
	}
	return chia.Coin{ParentCoinInfo: parent, PuzzleHash: ph, Amount: amount}, nil
}

func bytes32(v lang.Value, what string) (chia.Bytes32, error) {
	a, ok := v.(lang.Atom)
	if !ok || len(a.Bytes) != 32 {
		return chia.Bytes32{}, fmt.Errorf("%s is %s, not 32 bytes", what, lang.Format(v))
	}
	return chia.Bytes32(a.Bytes), nil
}

func uint64Of(v lang.Value, what string) (uint64, error) {
	a, ok := v.(lang.Atom)
	if !ok {
		return 0, fmt.Errorf("%s is %s, not a number", what, lang.Format(v))
	}
	n := a.Number()
	if n.Sign() < 0 || !n.IsUint64() {
		return 0, fmt.Errorf("%s is %s, outside 0 to 2^64-1", what, n)
	}
	return n.Uint64(), nil
}

// bytes32Arg is args[i] as 32 bytes.
func bytes32Arg(args []lang.Value, i int) (chia.Bytes32, error) {
	a, ok := args[i].(lang.Atom)
	if !ok || len(a.Bytes) != 32 {
		return chia.Bytes32{}, lang.ArgErr(i, fmt.Errorf("%s is not 32 bytes", lang.Format(args[i])))
	}
	return chia.Bytes32(a.Bytes), nil
}

// uint64Arg is args[i] as a number from 0 to 2^64-1, as amounts are.
func uint64Arg(args []lang.Value, i int) (uint64, error) {
	n, err := lang.IntArg(args, i)
	if err != nil {
		return 0, err
	}
	if n.Sign() < 0 || !n.IsUint64() {
		return 0, lang.ArgErr(i, fmt.Errorf("%s is outside 0 to 2^64-1", n))
	}
	return n.Uint64(), nil
}

func secretKeyArg(args []lang.Value, i int) (bls.SecretKey, error) {
	sk, ok := args[i].(SecretKey)
	if !ok {
		return bls.SecretKey{}, lang.ArgErr(i, fmt.Errorf("%s is not a secret key", lang.Format(args[i])))
	}
	return sk.Key, nil
}

func signatureArg(args []lang.Value, i int) (bls.Signature, error) {
	a, err := lang.AtomArg(args, i)
	if err != nil {
		return bls.Signature{}, err
	}
	sig, err := bls.SignatureFromBytes(a.Bytes)
	if err != nil {
		return bls.Signature{}, lang.ArgErr(i, fmt.Errorf("not a signature: %w", err))
	}
	return sig, nil
}

func publicKeyArg(args []lang.Value, i int) (bls.PublicKey, error) {
	a, err := lang.AtomArg(args, i)
	if err != nil {
		return bls.PublicKey{}, err
	}
	pk, err := bls.PublicKeyFromBytes(a.Bytes)
	if err != nil {
		return bls.PublicKey{}, lang.ArgErr(i, fmt.Errorf("not a public key: %w", err))
	}
	return pk, nil
}

// Opcodes are the condition opcodes by name, as condition_codes.clib has
// them.
func Opcodes() map[string]int64 {
	m := map[string]int64{}
	for op := range 256 {
		name := conditions.Opcode(op).String()
		if name != "" && strings.ToUpper(name) == name && !strings.ContainsAny(name, "()") {
			m[name] = int64(op)
		}
	}
	return m
}

func installChia(in *lang.Interp) {
	for name, op := range Opcodes() {
		in.Define(name, lang.Int64(op))
	}
	in.Builtin("coin/id coin-or-parent-id [puzzle-hash amount]", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		v := args[0]
		if len(args) == 3 {
			v = lang.List(args...)
		} else if len(args) != 1 {
			return nil, fmt.Errorf("coin/id takes a coin, or its parent ID, puzzle hash and amount")
		}
		c, err := Coin(v)
		if err != nil && len(args) == 1 {
			err = lang.ArgErr(0, err)
		}
		if err != nil {
			return nil, err
		}
		id := c.ID()
		return lang.Bytes(id[:]), nil
	})
	coinField := func(name string, field func(chia.Coin) lang.Value) {
		in.Builtin(name+" coin", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
			c, err := Coin(args[0])
			if err != nil {
				return nil, lang.ArgErr(0, err)
			}
			return field(c), nil
		})
	}
	coinField("coin/parent-id", func(c chia.Coin) lang.Value { return lang.Bytes(c.ParentCoinInfo[:]) })
	coinField("coin/puzzle-hash", func(c chia.Coin) lang.Value { return lang.Bytes(c.PuzzleHash[:]) })
	coinField("coin/amount", func(c chia.Coin) lang.Value { return lang.Int(new(big.Int).SetUint64(c.Amount)) })
	in.Builtin("bls/secret-key seed", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		seed, err := lang.AtomArg(args, 0)
		if err != nil {
			return nil, err
		}
		return testKey(seed)
	})
	keyFn := in.Globals
	in.Builtin("gen/key", func(_ *lang.Interp, _ []lang.Value) (lang.Value, error) {
		// keys from the seeds 0 to 2^32-1, shrinking toward 0
		f, _ := keyFn.Lookup("bls/secret-key")
		g := lang.MapGen(f.(*lang.Func), lang.IntGen(big.NewInt(0), big.NewInt(1<<32-1)))
		g.Desc = "(gen/key)"
		return g, nil
	})
	in.Builtin("bls/public-key secret-key", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		sk, err := secretKeyArg(args, 0)
		if err != nil {
			return nil, err
		}
		pk := sk.PublicKey().Bytes()
		return lang.Bytes(pk[:]), nil
	})
	in.Builtin("bls/sign secret-key message", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		sk, err := secretKeyArg(args, 0)
		if err != nil {
			return nil, err
		}
		msg, err := lang.AtomArg(args, 1)
		if err != nil {
			return nil, err
		}
		sig := bls.Sign(sk, msg.Bytes).Bytes()
		return lang.Bytes(sig[:]), nil
	})
	in.Builtin("bls/aggregate signatures...", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		sigs := make([]bls.Signature, len(args))
		for i := range args {
			var err error
			if sigs[i], err = signatureArg(args, i); err != nil {
				return nil, err
			}
		}
		sig := bls.Aggregate(sigs...).Bytes()
		return lang.Bytes(sig[:]), nil
	})
	in.Builtin("standard/puzzle public-key", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		pk, err := publicKeyArg(args, 0)
		if err != nil {
			return nil, err
		}
		return FromProgram(standard.New(pk).Puzzle())
	})
	in.Builtin("standard/solution conditions", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		if _, err := lang.ListArg(args, 0); err != nil {
			return nil, err
		}
		// (() (q . conditions) ()): the delegated puzzle returns them
		return lang.List(lang.Nil, &lang.Pair{First: lang.Atom{Bytes: []byte{1}}, Rest: args[0]}, lang.Nil), nil
	})
}

// testKey is the secret key bls/secret-key makes from seed.
func testKey(seed lang.Atom) (lang.Value, error) {
	h := sha256.Sum256(append([]byte("crisp test key "), seed.Bytes...))
	sk, err := bls.KeyGen(h[:])
	return SecretKey{Key: sk, Seed: lang.Format(seed)}, err
}
