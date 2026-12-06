package lib

import (
	"fmt"
	"math"
	"math/big"
	"strings"

	"github.com/synthlike/go-chia/address"
	"github.com/synthlike/go-chia/bls"
	"github.com/synthlike/go-chia/keys"

	"github.com/synthlike/crisp/lang"
)

func installAddress(in *lang.Interp) {
	in.Builtin("address/encode chain-or-prefix puzzle-hash", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		var prefix string
		if c, ok := args[0].(chain); ok {
			prefix = c.network().AddressPrefix
		} else {
			a, ok := args[0].(lang.Atom)
			if !ok || len(a.Bytes) == 0 || strings.Trim(string(a.Bytes), "abcdefghijklmnopqrstuvwxyz") != "" {
				return nil, lang.ArgErr(0, fmt.Errorf("%s is not a sim, a net or an address prefix", lang.Format(args[0])))
			}
			prefix = string(a.Bytes)
		}
		ph, err := bytes32Arg(args, 1)
		if err != nil {
			return nil, err
		}
		return lang.String(address.Encode(ph, prefix)), nil
	})
	in.Builtin("address/decode address", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		a, err := lang.AtomArg(args, 0)
		if err != nil {
			return nil, err
		}
		_, ph, err := address.Decode(string(a.Bytes))
		if err != nil {
			return nil, lang.ArgErr(0, err)
		}
		return lang.Bytes(ph[:]), nil
	})
	in.Builtin("chain/fee-estimate chain cost [seconds]", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		c, err := chainArg(args)
		if err != nil {
			return nil, err
		}
		cost, err := uint64Arg(args, 1)
		if err != nil {
			return nil, err
		}
		seconds := uint64(60)
		if len(args) == 3 {
			if seconds, err = uint64Arg(args, 2); err != nil {
				return nil, err
			}
		}
		n, ok := c.(*Net)
		if !ok {
			// the sim's mempool is never full
			return lang.Int64(0), nil
		}
		ctx, cancel := n.ctx()
		defer cancel()
		est, err := n.Client.FeeEstimate(ctx, cost, []uint64{seconds})
		if err != nil {
			return nil, err
		}
		if len(est.Estimates) != 1 {
			return nil, fmt.Errorf("%s gave %d fee estimates for one target time", n.Network.Name, len(est.Estimates))
		}
		return lang.Int(new(big.Int).SetUint64(est.Estimates[0])), nil
	})
}

// InstallWallet adds wallet/key, the keys of a Chia wallet, to in. master
// gives the wallet's master key; it is called when a script first asks
// for a key.
func InstallWallet(in *lang.Interp, master func() (bls.SecretKey, error)) {
	var sk *bls.SecretKey
	in.Builtin("wallet/key index", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		i, err := uint64Arg(args, 0)
		if err != nil {
			return nil, err
		}
		if i > math.MaxUint32 {
			return nil, lang.ArgErr(0, fmt.Errorf("%d is more than 2^32-1", i))
		}
		if sk == nil {
			m, err := master()
			if err != nil {
				return nil, err
			}
			sk = &m
		}
		// the unhardened keys, which Chia's wallet gives addresses for
		return SecretKey{Key: keys.WalletUnhardened(*sk, uint32(i)), Seed: fmt.Sprintf("wallet %d", i)}, nil
	})
}

// TestWalletKey is the master key of the wallet crisp run uses with a
// sim when it has no mnemonic: a key anyone can make, for rehearsals.
func TestWalletKey() (bls.SecretKey, error) {
	v, err := testKey(lang.String("crisp run wallet"))
	if err != nil {
		return bls.SecretKey{}, err
	}
	return v.(SecretKey).Key, nil
}
