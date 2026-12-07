package lib

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	gotime "time"

	"github.com/synthlike/go-chia/chia"
	"github.com/synthlike/go-chia/network"
	"github.com/synthlike/go-chia/rpc"
	"github.com/synthlike/go-chia/sim"

	"github.com/synthlike/crisp/lang"
)

// Net is a Chia network as the chain/* functions see it, through a full
// node's RPC API. It reads coins from the network. What it does with a
// bundle that validates depends on Broadcast: without it, a dry run, it
// sends nothing, and keeps the bundle's removals and additions to itself
// so that later spends in the same run can build on them; with it, it
// sends the bundle to the node.
type Net struct {
	Client  *rpc.Client
	Network network.Network
	// Broadcast sends the bundles that validate to the node.
	Broadcast bool
	// Report receives what Net does with each bundle.
	Report io.Writer
	// Poll is how often, at most, farm asks the node about its peak: it
	// asks after a second, then twice as long each time, up to Poll.
	// Timeout is how long it waits for a block. They default to 5 seconds
	// and 10 minutes.
	Poll, Timeout gotime.Duration

	// a dry run's bundles, which the network doesn't have
	spent   map[chia.Bytes32]bool
	created map[chia.Bytes32]rpc.CoinRecord
	hints   map[chia.Bytes32]chia.Bytes32
	spends  map[chia.Bytes32]chia.CoinSpend
	// the coins broadcast bundles spend, until farm sees them spent
	pending []chia.Bytes32
	warned  bool // the note on rules crisp can't check is printed
	// Pushed counts the bundles that validated.
	Pushed int
}

func (n *Net) TypeName() string { return "net" }

func (n *Net) Describe() string {
	if n.Broadcast {
		return n.Network.Name
	}
	return n.Network.Name + ", dry run"
}

func (n *Net) network() network.Network { return n.Network }

func (n *Net) ctx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 30*gotime.Second)
}

type peak struct {
	height    uint32
	timestamp uint64
}

// peak is the node's latest block, with the time of its latest
// transaction block, or the clock's when it doesn't say.
func (n *Net) peak() (peak, error) {
	ctx, cancel := n.ctx()
	defer cancel()
	st, err := n.Client.BlockchainState(ctx)
	if err != nil {
		return peak{}, err
	}
	p := peak{height: st.Peak.Height, timestamp: uint64(gotime.Now().Unix())}
	if st.Peak.Timestamp != nil {
		p.timestamp = *st.Peak.Timestamp
	}
	return p, nil
}

func (n *Net) height() (uint32, error) {
	p, err := n.peak()
	return p.height, err
}

func (n *Net) time() (uint64, error) {
	p, err := n.peak()
	return p.timestamp, err
}

func (n *Net) coins(ph chia.Bytes32) ([]chia.Coin, error) {
	ctx, cancel := n.ctx()
	defer cancel()
	rs, err := n.Client.CoinRecordsByPuzzleHash(ctx, ph, rpc.CoinQuery{})
	if err != nil {
		return nil, err
	}
	var coins []chia.Coin
	for _, r := range rs {
		if !n.spent[r.Coin.ID()] {
			coins = append(coins, r.Coin)
		}
	}
	for id, r := range n.created {
		if r.Coin.PuzzleHash == ph && !n.spent[id] {
			coins = append(coins, r.Coin)
		}
	}
	return coins, nil
}

func (n *Net) coinsByHint(hint chia.Bytes32) ([]chia.Coin, error) {
	ctx, cancel := n.ctx()
	defer cancel()
	rs, err := n.Client.CoinRecordsByHint(ctx, hint, rpc.CoinQuery{})
	if err != nil {
		return nil, err
	}
	var coins []chia.Coin
	for _, r := range rs {
		if !n.spent[r.Coin.ID()] {
			coins = append(coins, r.Coin)
		}
	}
	for id, h := range n.hints {
		if h == hint && !n.spent[id] {
			coins = append(coins, n.created[id].Coin)
		}
	}
	return coins, nil
}

func (n *Net) parentSpend(coin chia.Coin) (chia.CoinSpend, bool, error) {
	if cs, ok := n.spends[coin.ParentCoinInfo]; ok {
		return cs, true, nil
	}
	ctx, cancel := n.ctx()
	defer cancel()
	parent, err := n.Client.CoinRecord(ctx, coin.ParentCoinInfo)
	if rpc.IsNotFound(err) {
		return chia.CoinSpend{}, false, nil
	}
	if err != nil {
		return chia.CoinSpend{}, false, err
	}
	if !parent.Spent {
		return chia.CoinSpend{}, false, nil
	}
	cs, err := n.Client.PuzzleAndSolution(ctx, coin.ParentCoinInfo, parent.SpentBlockIndex)
	return cs, err == nil, err
}

func (n *Net) record(id chia.Bytes32) (rpc.CoinRecord, bool, error) {
	r, ok := n.created[id]
	if !ok {
		ctx, cancel := n.ctx()
		defer cancel()
		var err error
		r, err = n.Client.CoinRecord(ctx, id)
		if rpc.IsNotFound(err) {
			return rpc.CoinRecord{}, false, nil
		}
		if err != nil {
			return rpc.CoinRecord{}, false, err
		}
	}
	if n.spent[id] {
		r.Spent = true
	}
	return r, true, nil
}

func (n *Net) puzzleAndSolution(id chia.Bytes32) (chia.CoinSpend, bool, error) {
	if cs, ok := n.spends[id]; ok {
		return cs, true, nil
	}
	r, ok, err := n.record(id)
	if err != nil || !ok || !r.Spent {
		return chia.CoinSpend{}, false, err
	}
	ctx, cancel := n.ctx()
	defer cancel()
	cs, err := n.Client.PuzzleAndSolution(ctx, id, r.SpentBlockIndex)
	return cs, err == nil, err
}

// pushSigned checks a bundle as the mempool would: its puzzles, signature
// and cost, that its coins exist unspent, and its time locks at the
// node's peak. A bundle that passes is reported, and on a dry run kept;
// otherwise sent. It gives (err (:mempool "CODE")) for a bundle that
// fails the checks or that the node rejects, (ok "DRY_RUN") for one
// kept, and the node's status for one sent: (ok "SUCCESS") or (ok
// "PENDING").
func (n *Net) pushSigned(in *lang.Interp, sb chia.SpendBundle) (lang.Value, error) {
	p, err := n.peak()
	if err != nil {
		return nil, err
	}
	flags, past := Rules(n.Network, p.height)
	if past && !n.warned && n.Report != nil {
		n.warned = true
		fmt.Fprintf(n.Report, "Note: %s is past hard fork 2, at height %d, and crisp can't check its rules yet.\n"+
			"It checks bundles with the rules before it, so the node may charge another cost, or turn down\n"+
			"a bundle crisp passed.\n", n.Network.Name, Forks[n.Network.Name].HardFork2)
	}
	conds, err := sim.Validate(sb, sim.MaxTxCost, flags, n.Network)
	if err != nil {
		return rejected("mempool", err), nil
	}
	additions := map[chia.Bytes32]chia.Coin{}
	for _, c := range conds.Additions() {
		additions[c.ID()] = c
	}
	records := map[chia.Bytes32]rpc.CoinRecord{}
	for _, s := range conds.Spends {
		if c, ok := additions[s.CoinID]; ok {
			records[s.CoinID] = rpc.CoinRecord{Coin: c, ConfirmedBlockIndex: p.height + 1, Timestamp: p.timestamp}
			continue
		}
		r, ok, err := n.record(s.CoinID)
		if err != nil {
			return nil, err
		}
		switch {
		case !ok:
			return errResult("mempool", sim.UnknownUnspent.String()), nil
		case r.Spent:
			return errResult("mempool", sim.DoubleSpend.String()), nil
		}
		records[s.CoinID] = r
	}
	if err := sim.CheckTimeLocks(records, conds, p.height, p.timestamp, false); err != nil {
		return rejected("mempool", err), nil
	}
	in.AddCost(conds.Cost)
	n.Pushed++

	if !n.Broadcast {
		n.report(sb, conds, "dry run, not sent")
		n.keep(sb, conds, p)
		return &lang.Result{Ok: true, Value: lang.String("DRY_RUN")}, nil
	}
	ctx, cancel := n.ctx()
	defer cancel()
	status, err := n.Client.PushTx(ctx, sb)
	var e *rpc.Error
	if errors.As(err, &e) {
		code, _ := e.Data["error"].(string)
		if code == "" {
			code = e.Message
		}
		n.report(sb, conds, "rejected: "+code)
		return errResult("mempool", code), nil
	}
	if err != nil {
		return nil, err
	}
	n.report(sb, conds, "sent: "+status)
	for _, s := range conds.Spends {
		n.pending = append(n.pending, s.CoinID)
	}
	return &lang.Result{Ok: true, Value: lang.String(status)}, nil
}

// Push offers a signed bundle, as chain/push-signed does in a script,
// and gives its result.
func (n *Net) Push(sb chia.SpendBundle) (*lang.Result, error) {
	v, err := n.pushSigned(lang.New(), sb)
	if err != nil {
		return nil, err
	}
	return v.(*lang.Result), nil
}

// keep records a dry run's bundle, as if it were in the next block.
func (n *Net) keep(sb chia.SpendBundle, conds *sim.BundleConditions, p peak) {
	if n.spent == nil {
		n.spent = map[chia.Bytes32]bool{}
		n.created = map[chia.Bytes32]rpc.CoinRecord{}
		n.spends = map[chia.Bytes32]chia.CoinSpend{}
		n.hints = map[chia.Bytes32]chia.Bytes32{}
	}
	for _, c := range conds.Additions() {
		n.created[c.ID()] = rpc.CoinRecord{Coin: c, ConfirmedBlockIndex: p.height + 1, Timestamp: p.timestamp}
	}
	for _, s := range conds.Spends {
		for _, nc := range s.CreateCoin {
			if len(nc.Hint) == 32 {
				c := chia.Coin{ParentCoinInfo: s.CoinID, PuzzleHash: nc.PuzzleHash, Amount: nc.Amount}
				n.hints[c.ID()] = chia.Bytes32(nc.Hint)
			}
		}
	}
	for _, cs := range sb.CoinSpends {
		id := cs.Coin.ID()
		n.spent[id] = true
		n.spends[id] = cs
	}
}

func (n *Net) report(sb chia.SpendBundle, conds *sim.BundleConditions, what string) {
	if n.Report != nil {
		Describe(n.Report, n.Network, sb, conds, what)
	}
}

// farm waits until the node has spent the coins of the bundles sent
// since it last waited, or, with none, for its next block. A dry run
// doesn't wait. On a network, time only passes: seconds must be 0.
func (n *Net) farm(seconds uint64) (uint32, error) {
	if seconds != 0 {
		return 0, fmt.Errorf("on %s, chain/farm waits for the next block and can't move time on by %d seconds", n.Network.Name, seconds)
	}
	start, err := n.peak()
	if err != nil {
		return 0, err
	}
	if !n.Broadcast {
		return start.height, nil
	}
	poll, timeout := n.Poll, n.Timeout
	if poll == 0 {
		poll = 5 * gotime.Second
	}
	if timeout == 0 {
		timeout = 10 * gotime.Minute
	}
	deadline := gotime.Now().Add(timeout)
	// ask after a second, then less often, up to every poll
	wait := min(gotime.Second, poll)
	for {
		p, err := n.peak()
		if err != nil {
			return 0, err
		}
		done, err := n.settled(p, start)
		if err != nil {
			return 0, err
		}
		if done {
			n.pending = nil
			return p.height, nil
		}
		if gotime.Now().After(deadline) {
			return 0, fmt.Errorf("%s: no block spent the coins sent within %s", n.Network.Name, timeout)
		}
		gotime.Sleep(wait)
		wait = min(2*wait, poll)
	}
}

// settled reports whether every pending coin is spent, or, with none,
// whether the peak has moved past start.
func (n *Net) settled(p, start peak) (bool, error) {
	if len(n.pending) == 0 {
		return p.height > start.height, nil
	}
	ctx, cancel := n.ctx()
	defer cancel()
	rs, err := n.Client.CoinRecordsByNames(ctx, n.pending, rpc.CoinQuery{IncludeSpent: true})
	if err != nil {
		return false, err
	}
	spent := 0
	for _, r := range rs {
		if r.Spent && slices.Contains(n.pending, r.Coin.ID()) {
			spent++
		}
	}
	return spent == len(n.pending), nil
}
