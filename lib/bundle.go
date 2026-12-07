package lib

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/synthlike/go-chia/address"
	"github.com/synthlike/go-chia/bls"
	"github.com/synthlike/go-chia/chia"
	"github.com/synthlike/go-chia/network"
	"github.com/synthlike/go-chia/sign"
	"github.com/synthlike/go-chia/sim"

	"github.com/synthlike/crisp/lang"
)

// BundleFile is a spend bundle on its way to being signed, as crisp sign
// and crisp push read it: the network it is for, the bundle in Chia's
// RPC form, and each signature added so far. Its aggregated signature
// is the aggregate of Signatures, so recording them lets each signer
// sign once, and lets crisp say which signatures are missing.
type BundleFile struct {
	Network     string           `json:"network"`
	SpendBundle chia.SpendBundle `json:"spend_bundle"`
	Signatures  []PartSignature  `json:"signatures"`
}

// PartSignature is one signature of a bundle: of Message, by PublicKey.
type PartSignature struct {
	PublicKey bls.PublicKey `json:"public_key"`
	Message   hexBytes      `json:"message"`
	Signature bls.Signature `json:"signature"`
}

type hexBytes []byte

func (b hexBytes) MarshalText() ([]byte, error) { return []byte("0x" + hex.EncodeToString(b)), nil }

func (b *hexBytes) UnmarshalText(text []byte) error {
	d, err := hex.DecodeString(strings.TrimPrefix(string(text), "0x"))
	*b = d
	return err
}

// Networks are the networks crisp knows, by name.
var Networks = map[string]network.Network{
	network.Mainnet.Name:   network.Mainnet,
	network.Testnet11.Name: network.Testnet11,
}

// ReadBundleFile reads a bundle file, or a spend bundle in Chia's RPC
// form, which has no network or signatures.
func ReadBundleFile(path string) (*BundleFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(data, &probe); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	f := &BundleFile{}
	if _, ok := probe["spend_bundle"]; ok {
		err = json.Unmarshal(data, f)
	} else {
		err = json.Unmarshal(data, &f.SpendBundle)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(f.SpendBundle.CoinSpends) == 0 {
		return nil, fmt.Errorf("%s: no coin spends: not a spend bundle", path)
	}
	return f, nil
}

// Write writes f to path, replacing the file.
func (f *BundleFile) Write(path string) error {
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

func (p PartSignature) covers(r sign.Required) bool {
	return p.PublicKey.Bytes() == r.PublicKey.Bytes() && bytes.Equal(p.Message, r.Message)
}

// Missing are the signatures the bundle needs that f doesn't record.
func (f *BundleFile) Missing(net network.Network) ([]sign.Required, error) {
	reqs, err := sign.RequiredSignatures(f.SpendBundle.CoinSpends, net)
	if err != nil {
		return nil, err
	}
	var missing []sign.Required
	for _, r := range reqs {
		if !f.has(r) {
			missing = append(missing, r)
		}
	}
	return missing, nil
}

func (f *BundleFile) has(r sign.Required) bool {
	for _, p := range f.Signatures {
		if p.covers(r) {
			return true
		}
	}
	return false
}

// ErrUnrecorded is a bundle with a signature that its file doesn't
// record the parts of, so another can't safely be added to it.
var ErrUnrecorded = errors.New("the bundle has a signature this file doesn't record the parts of, so crisp can't add to it")

// Sign adds the signatures keys, and their synthetic keys, can give and
// f doesn't have, and returns how many it added.
func (f *BundleFile) Sign(keys []bls.SecretKey, net network.Network) (int, error) {
	empty := bls.Aggregate().Bytes()
	if len(f.Signatures) == 0 && f.SpendBundle.AggregatedSignature.Bytes() != empty {
		return 0, ErrUnrecorded
	}
	missing, err := f.Missing(net)
	if err != nil {
		return 0, err
	}
	s := signer(keys)
	added := 0
	for _, r := range missing {
		sigs, err := s.Sign(context.Background(), []sign.Required{r})
		var mk *sign.MissingKeyError
		if errors.As(err, &mk) {
			continue
		}
		if err != nil {
			return added, err
		}
		f.Signatures = append(f.Signatures, PartSignature{PublicKey: r.PublicKey, Message: r.Message, Signature: sigs[0]})
		added++
	}
	sigs := make([]bls.Signature, len(f.Signatures))
	for i, p := range f.Signatures {
		sigs[i] = p.Signature
	}
	f.SpendBundle.AggregatedSignature = bls.Aggregate(sigs...)
	return added, nil
}

// Check runs a bundle's puzzles and checks its conditions as the mempool
// would, without its signature or the coin set. Not knowing the height,
// it checks with the rules of the network's newest scheduled fork.
func Check(sb chia.SpendBundle, net network.Network) (*sim.BundleConditions, error) {
	return sim.Validate(sb, sim.MaxTxCost, Rules(net, newestFork(sim.NetworkForks(net)))|sim.DontValidateSignature, net)
}

// unscheduled is the height chia gives a fork it hasn't scheduled.
const unscheduled = 0xFFFF_FFFA

// newestFork is the height of the newest of f's scheduled forks.
func newestFork(f sim.Forks) uint32 {
	h := max(f.SoftFork8, f.SoftFork9)
	if f.HardFork2 < unscheduled {
		h = max(h, f.HardFork2)
	}
	return h
}

// Rules are the rules a bundle is checked against on net when its peak
// is at height: the mempool's, with the network's forks active then.
func Rules(net network.Network, height uint32) sim.Flags {
	return sim.NetworkForks(net).Flags(height) | sim.MempoolMode
}

// Describe writes what a bundle spends and creates, its fee and cost,
// under a headline.
func Describe(w io.Writer, net network.Network, sb chia.SpendBundle, conds *sim.BundleConditions, headline string) {
	var b strings.Builder
	fmt.Fprintf(&b, "bundle %s on %s: %s\n", sb.ID(), net.Name, headline)
	for _, s := range conds.Spends {
		fmt.Fprintf(&b, "  spends  %s  %d\n", s.CoinID, s.Coin.Amount)
	}
	for _, c := range conds.Additions() {
		fmt.Fprintf(&b, "  creates %s  %d  to %s\n", c.ID(), c.Amount, address.Encode(c.PuzzleHash, net.AddressPrefix))
	}
	fmt.Fprintf(&b, "  fee %s, cost %d\n", conds.Fee(), conds.Cost)
	io.WriteString(w, b.String())
}

// InstallBundles adds bundle/write and bundle/read, which crisp run's
// scripts use to hand a bundle to its signers. Paths are relative to the
// current directory.
func InstallBundles(in *lang.Interp) {
	in.Builtin("bundle/write chain path spends", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		c, err := chainArg(args)
		if err != nil {
			return nil, err
		}
		path, err := stringArg(args, 1)
		if err != nil {
			return nil, err
		}
		spends, err := spendsArg(args, 2)
		if err != nil {
			return nil, err
		}
		f := &BundleFile{
			Network:     c.network().Name,
			SpendBundle: chia.SpendBundle{CoinSpends: spends, AggregatedSignature: bls.Aggregate()},
			Signatures:  []PartSignature{},
		}
		if err := f.Write(path); err != nil {
			return nil, err
		}
		return lang.String(path), nil
	})
	in.Builtin("bundle/read path", func(_ *lang.Interp, args []lang.Value) (lang.Value, error) {
		path, err := stringArg(args, 0)
		if err != nil {
			return nil, err
		}
		f, err := ReadBundleFile(path)
		if err != nil {
			return nil, err
		}
		spends := make([]lang.Value, len(f.SpendBundle.CoinSpends))
		for i, cs := range f.SpendBundle.CoinSpends {
			if spends[i], err = spendValue(cs); err != nil {
				return nil, err
			}
		}
		sig := f.SpendBundle.AggregatedSignature.Bytes()
		return lang.List(lang.List(spends...), lang.Bytes(sig[:])), nil
	})
}
