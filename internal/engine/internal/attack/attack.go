// Package attack wires internal/adversary into the engine. An adversary is
// an actor whose profile has an adversary block: Arm arms its agenda with
// the attacks (agenda.WithAttacks), Strike hands a chosen attack to
// adversary.Plan, and the step is built, charged, reserved and logged.
// front-run and sandwich have no turn of their own: the composite hands
// every honest submission to React. A front-runner's outbidding unlock is
// sent ahead of an honest unlock; a sandwich's buy is sent ahead of an
// honest market buy, and Block sends its sale once that buy is in a block
// or has ended.
//
// An attack is one-shot, like a refill: no retry machine drives it, a
// refused attempt is released, and every answer is judged against the
// verdict its step calls for (malformed ones: never an acceptance).
//
// Nothing here runs unless the run's adversary clearance is set (the
// engine refuses an adversary actor otherwise), and every lovelace spent
// is charged against the actor's cost ceiling for the epoch before
// anything is reserved.
//
// The composite orders every call. Strike draws only from the stream it
// is handed; the order of its emits and sends is the determinism contract.
package attack

import (
	"context"
	"fmt"
	"math/rand/v2"

	"github.com/blinklabs-io/gouroboros/ledger/conway"

	"github.com/chrisguiney/cardano-continuum/internal/adversary"
	"github.com/chrisguiney/cardano-continuum/internal/agenda"
	"github.com/chrisguiney/cardano-continuum/internal/build"
	"github.com/chrisguiney/cardano-continuum/internal/chain"
	"github.com/chrisguiney/cardano-continuum/internal/engine/internal/wire"
	"github.com/chrisguiney/cardano-continuum/internal/keys"
	"github.com/chrisguiney/cardano-continuum/internal/mistake"
	"github.com/chrisguiney/cardano-continuum/internal/oracle"
	"github.com/chrisguiney/cardano-continuum/internal/plan"
	"github.com/chrisguiney/cardano-continuum/internal/population"
	"github.com/chrisguiney/cardano-continuum/internal/profile"
	"github.com/chrisguiney/cardano-continuum/internal/sched"
	"github.com/chrisguiney/cardano-continuum/internal/submit"
)

// Cover marks, in Submitted.Attack, an adversary's ordinary intent.
const Cover = "cover"

// DustKind is a dust flood's intent kind, which the intent component
// registers as an extra built by OneShot.
const DustKind = "dust"

// Attack is the adversaries' side of the engine: their accounts, what
// they see, and every attack step.
type Attack struct {
	*Accounts
	*Sight
	mk   *maker
	core *core
}

// New returns the attack component with no adversary armed.
func New(spec Spec, env Env) *Attack {
	c := &core{spec: spec, env: env}
	acct := &Accounts{core: c, advs: map[population.ActorID]adversary.Policy{}, costs: adversary.NewLedger(), contested: map[wire.Ref]bool{}}
	return &Attack{Accounts: acct, Sight: &Sight{core: c, acct: acct}, mk: &maker{core: c}, core: c}
}

// IsKind reports an agenda intent kind that is an attack.
func IsKind(k profile.IntentKind) bool {
	_, ok := adversary.Of(k)
	return ok
}

// OneShot is the rebuild of a one-shot attack's attempt, which never
// happens: no retry machine drives an attack.
func OneShot(context.Context, keys.Wallet, build.Spend, *wire.Pending) (build.Built, error) {
	return build.Built{}, fmt.Errorf("engine: a one-shot attack is never rebuilt")
}

// Strike plans and makes the attack the adversary chose.
func (k *Attack) Strike(ctx context.Context, at sched.Time, a population.Actor, in agenda.Intent, r *rand.Rand) error {
	n, _ := adversary.Of(in.Kind)
	step, why := adversary.Plan(n, k.core.env.View, r)
	if why == "" {
		var err error
		if why, _, err = k.strike(ctx, at, a.ID, step, 0); err != nil {
			return err
		}
	}
	if why != "" {
		k.core.env.Journal.Emit(at, wire.KindSkipped, a.ID, wire.Skipped{Kind: string(n), Why: why})
	}
	return nil
}

// React hands the honest submission p, built with fee, to the attacks
// that react to one: an unlock to the front-runners, a market buy to the
// sandwiches.
func (k *Attack) React(ctx context.Context, at sched.Time, p *wire.Pending, fee uint64) error {
	if p.Attack != "" || len(k.advs) == 0 {
		return nil
	}

	switch {
	case p.Kind == k.core.spec.Unlock && p.Locked != nil:
		return k.outbid(ctx, at, p, fee)
	case p.Kind == k.core.spec.Trade && p.Call == k.core.spec.Buy:
		return k.bracket(ctx, at, p, fee)
	}
	return nil
}

// outbid gives every front-runner the honest unlock p to outbid; the
// first that can afford it does.
func (k *Attack) outbid(ctx context.Context, at sched.Time, p *wire.Pending, fee uint64) error {
	target := adversary.Locked{
		Ref:   adversary.Ref{Tx: p.Locked.Tx, Index: p.Locked.Index},
		Owner: population.ActorID(p.Actor), Lovelace: p.Amount, Busy: true,
	}
	for _, id := range k.core.env.Roster.IDs() {
		if pol := k.advs[id]; !pol.Has(adversary.FrontRun) || k.abandoned(id) {
			continue
		}
		why, _, err := k.strike(ctx, at, id, adversary.Outbid(target, fee), p.ID)
		if err != nil || why == "" {
			return err
		}
		k.core.env.Journal.Emit(at, wire.KindSkipped, id, wire.Skipped{Kind: string(adversary.FrontRun), Why: why})
	}
	return nil
}

// bracket gives every sandwich the honest buy p, seen submitted with fee
// paid: the first whose plan pays sends its front-run ahead of p and
// waits for p to land (Block). The plan's fees are two of p's: a trade's
// script fee is much the same whoever builds it.
func (k *Attack) bracket(ctx context.Context, at sched.Time, p *wire.Pending, fee uint64) error {
	_, d, ok := market(k.core)
	if !ok {
		return nil
	}

	v := adversary.Victim{Buy: true, Amount: p.Amount, MinOut: p.MinOut}
	for _, id := range k.core.env.Roster.IDs() {
		if pol := k.advs[id]; !pol.Has(adversary.Sandwich) || k.abandoned(id) {
			continue
		}

		budget := min(k.Remaining(id), uint64(k.core.env.View.Balance(id))) - min(k.core.spec.ScriptHeadroom, uint64(k.core.env.View.Balance(id)))
		plan, why := adversary.PlanSandwich(d, v, budget, 2*fee)
		if why == "" {
			step := adversary.Step{Attack: adversary.Sandwich, Sandwich: &plan}
			var front *wire.Pending
			var err error
			if why, front, err = k.strike(ctx, at, id, step, p.ID); err != nil {
				return err
			}
			if why == "" {
				k.sandwiches = append(k.sandwiches, wire.Sandwich{
					Adversary: uint64(id),
					Intent:    front.ID,
					Tx:        front.Tx,
					Tokens:    tokensOut(front, k.core.env.Roster.Wallet(id)),
					Victim:    p.ID,
					Bought:    plan.Bought,
					Paid:      front.Amount + feeOf(front),
				})
				return nil
			}
		}
		k.core.env.Journal.Emit(at, wire.KindSkipped, id, wire.Skipped{Kind: string(adversary.Sandwich), Why: why})
	}
	return nil
}

// Block sends the back-run of every sandwich whose victim now has an
// attempt in a block or has ended, oldest first. A victim that traded at
// the pool its front-run left was sandwiched; otherwise (another trader
// took that pool first, or the victim gave up) the adversary still sells
// what it bought, at a loss as like as not. A front-run that never landed
// has nothing to sell.
func (k *Attack) Block(ctx context.Context, at sched.Time) error {
	var open []wire.Sandwich
	for _, s := range k.sandwiches {
		victim := k.pending(s.Victim)
		if victim != nil && victim.M.State < submit.Confirmed {
			open = append(open, s)
			continue
		}
		again, err := k.close(ctx, at, s, victim)
		if err != nil {
			return err
		}
		if again && s.Tries+1 < maxBackRuns {
			s.Tries++
			open = append(open, s)
		}
	}
	k.sandwiches = open
	return nil
}

// maxBackRuns bounds the blocks a back-run is tried at: one the
// adversary cannot fund (its coins still held by its own front-runs) is
// tried again at the next block.
const maxBackRuns = 8

// close sends s's back-run, or says why there is none and whether to try
// again at the next block. The front-run
// landed when the output paying the adversary its tokens is in the view:
// sales here mint what they sell, so nothing spends it but a coin
// selection, and the adversary's coins are far larger.
func (k *Attack) close(ctx context.Context, at sched.Time, s wire.Sandwich, victim *wire.Pending) (bool, error) {
	id := population.ActorID(s.Adversary)
	sandwiched := victim != nil && victim.Locked != nil && victim.Locked.Tx == s.Tx
	if _, landed := k.core.env.Chain.View().Utxo(chain.Ref{Tx: chain.TxID(s.Tokens.Tx), Index: s.Tokens.Index}); !sandwiched && !landed {
		k.core.env.Journal.Emit(at, wire.KindSkipped, id, wire.Skipped{Kind: string(adversary.Sandwich), Why: "the front-run did not land"})
		return false, nil
	}

	step := adversary.Step{Attack: adversary.Sandwich, Sandwich: &adversary.SandwichPlan{Front: s.Paid, Bought: s.Bought}, Back: true}
	why, _, err := k.strike(ctx, at, id, step, s.Victim)
	if err != nil || why == "" {
		return false, err
	}
	k.core.env.Journal.Emit(at, wire.KindSkipped, id, wire.Skipped{Kind: string(adversary.Sandwich), Why: why})
	return true, nil
}

// pending is the unfinished intent id, nil when it has ended.
func (k *Attack) pending(id uint64) *wire.Pending {
	for q := range k.core.env.Flight.All() {
		if q.ID == id {
			return q
		}
	}
	return nil
}

// tokensOut is the output of p's attempt paying w the tokens it bought.
func tokensOut(p *wire.Pending, w keys.Wallet) wire.Ref {
	tx, err := conway.NewConwayTransactionFromCbor(p.Cbor)
	if err != nil {
		return wire.Ref{}
	}
	for i, o := range tx.Outputs() {
		if o.Address().String() == w.Address().String() && o.Assets() != nil {
			return wire.Ref{Tx: p.Tx, Index: uint32(i)}
		}
	}
	return wire.Ref{}
}

// feeOf is the fee p's current attempt pays.
func feeOf(p *wire.Pending) uint64 {
	tx, err := conway.NewConwayTransactionFromCbor(p.Cbor)
	if err != nil {
		return 0
	}
	return tx.Fee().Uint64()
}

// strike builds step for adversary id and, when the cost fits its ceiling,
// reserves and logs it. against is the honest intent a front-run outbids
// or a sandwich brackets; every step against one but a back-run is sent
// ahead of every other submission. It returns why the step was not made,
// if it was not, and the intent it made.
func (k *Attack) strike(ctx context.Context, at sched.Time, id population.ActorID, step adversary.Step, against uint64) (string, *wire.Pending, error) {
	env := &k.core.env
	iid := env.Ledger.Next()
	s, why, err := k.mk.build(ctx, at, id, iid, step)
	if why != "" || err != nil {
		return why, nil, err
	}
	epoch := k.core.spec.Slots.EpochAt(at)
	if left := k.costs.Remaining(id, epoch); s.cost > left {
		return fmt.Sprintf("cost ceiling: step costs %d, %d left this epoch", s.cost, left), nil, nil
	}
	for _, b := range s.txs {
		if err := env.Ledger.Reserve(ctx, iid, id, wire.TxID(b.ID), s.inputs, b.Outputs, s.ttl); err != nil {
			return "reserve: " + err.Error(), nil, nil
		}
	}
	if err := k.costs.Charge(id, epoch, s.cost); err != nil {
		return "", nil, fmt.Errorf("engine: charge attack %d: %w", iid, err)
	}
	env.Ledger.Claim(iid)
	p := s.rec
	p.ID, p.Actor, p.Attack, p.Want = iid, uint64(id), string(step.Attack), wire.WantOf(s.want)
	p.Tx, p.TTL, p.Cbor, p.Awaiting, p.Jump = wire.TxID(s.txs[0].ID), s.ttl, s.txs[0].Tx, true, against != 0 && !step.Back
	body := wire.Attack{Intent: iid, Name: string(step.Attack), Mutation: s.mutation, Cost: s.cost, Against: against, Payees: s.payees, Spend: p.Locked, Profit: s.profit}
	for _, b := range s.txs {
		p.Txs = append(p.Txs, wire.TxID(b.ID))
		body.Txs = append(body.Txs, wire.TxID(b.ID))
	}
	for _, b := range s.txs[1:] {
		p.Rivals = append(p.Rivals, wire.Rival{ID: wire.TxID(b.ID), Tx: b.Tx})
	}
	if step.Spend != nil {
		k.contested[*p.Locked] = true
		body.Value = p.Amount
	}
	env.Ledger.Add(&p)
	env.Pace.Excite(at)
	env.Journal.Emit(at, wire.KindAttack, id, body)
	for _, b := range s.txs {
		env.Maker.Submitted(at, &p, b, s.inputs)
	}
	return "", &p, nil
}

// Result judges and records the node's answers to an attack. A first-send
// rejection writes the attempt off; the intent is released when none is
// left.
func (k *Attack) Result(ctx context.Context, at sched.Time, p *wire.Pending, r wire.SubmitResult) error {
	env := &k.core.env
	out, err := env.Retry.Outcome(r)
	if err != nil {
		return err
	}
	if err := k.judge(at, p, r, out); err != nil {
		return err
	}
	var dead []plan.TxID
	refuse := func(tx wire.TxID) error {
		d, err := env.Flight.Refused(ctx, plan.TxID(tx))
		dead = append(dead, d...)
		return err
	}
	if env.Retry.Refusable(r.Verdict, r.Resend) {
		if err := refuse(p.Tx); err != nil {
			return fmt.Errorf("engine: refuse attack %d: %w", p.ID, err)
		}
	}
	for i, a := range r.Rivals {
		if !env.Retry.Refusable(a.Verdict, r.Resend) || i >= len(p.Rivals) {
			continue
		}
		if err := refuse(p.Rivals[i].ID); err != nil {
			return fmt.Errorf("engine: refuse rival of attack %d: %w", p.ID, err)
		}
	}
	p.Awaiting, p.Cbor, p.Rivals = false, nil, nil
	env.Flight.Unawait(p.ID)
	return env.Retry.Release(ctx, at, dead, env.Retry.Reason(r))
}

// judge holds every answer to the verdict the step called for. A rival
// may be accepted only while no copy of the race was: one accepted beside
// another is a double spend in a mempool.
func (k *Attack) judge(at sched.Time, p *wire.Pending, r wire.SubmitResult, out submit.Outcome) error {
	sp, env := &k.core.spec, &k.core.env
	node := oracle.Node{Impl: "node"}
	if r.Node != nil {
		node = *r.Node
	}
	want := p.Want.Expected()
	if p.TTL <= env.Chain.Tip().Slot+1+sp.BlockEvery {
		want = env.Judge.WithClasses(want, submit.OutsideValidityInterval)
	}
	a := oracle.Attempt{Seq: env.Journal.Seq(), Tx: p.Cbor, ID: chain.TxID(p.Tx), Expected: &want, Answers: []oracle.Answer{{Node: node, Outcome: out}}}
	fs := oracle.Judge(a, sp.Run)
	taken := out.Verdict == submit.Accepted
	for i, ans := range r.Rivals {
		if i >= len(p.Rivals) {
			break
		}
		rw := mistake.Expect(0, true)
		rw.Accept = !taken
		ra := oracle.Attempt{Seq: env.Journal.Seq(), Tx: p.Rivals[i].Tx, ID: chain.TxID(p.Rivals[i].ID), Expected: &rw,
			Answers: []oracle.Answer{{Node: node, Outcome: env.Judge.AnswerOutcome(ans)}}}
		fs = append(fs, oracle.Judge(ra, sp.Run)...)
		taken = taken || ans.Verdict == wire.VerdictAccepted
	}
	return env.Judge.Report(at, fs)
}
